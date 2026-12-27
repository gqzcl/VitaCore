package memory

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

type LexicalBackend string

const (
	LexicalFTSSimpleTrgm = "fts_simple_trgm"
	LexicalPGroonga      = "pgroonga"
	LexicalPGSearch      = "pg_search"
)

func parseLexicalBackend(raw string) (LexicalBackend, error) {
	switch backend := LexicalBackend(strings.TrimSpace(raw)); backend {
	case "":
		return LexicalFTSSimpleTrgm, nil
	case LexicalFTSSimpleTrgm, LexicalPGroonga, LexicalPGSearch:
		return backend, nil
	default:
		return "", fmt.Errorf("unknown lexical backend %q", raw)
	}
}

var errLexicalExtensionConflict = errors.New("pg_search and vchord_bm25 cannot be installed in the same database")

func lexicalExtensions(backend LexicalBackend, installed []string) (string, string, error) {
	if slices.Contains(installed, "pg_search") && slices.Contains(installed, "vchord_bm25") {
		return "", "", errLexicalExtensionConflict
	}
	if backend != LexicalFTSSimpleTrgm && !slices.Contains(installed, string(backend)) {
		return string(LexicalFTSSimpleTrgm), fmt.Sprintf("lexical extension %s is missing; using %s", backend, LexicalFTSSimpleTrgm), nil
	}
	return string(backend), "", nil
}

// ValidateLexicalExtensions validates the configured profile against the live database.
func ValidateLexicalExtensions(ctx context.Context, pool *pgxpool.Pool, backend string) (effectiveBackend string, warning string, err error) {
	requested, err := parseLexicalBackend(backend)
	if err != nil {
		return "", "", err
	}
	if requested == LexicalFTSSimpleTrgm {
		return string(requested), "", nil
	}
	if pool == nil {
		return "", "", errMemoryDB
	}
	var installed []string
	err = pool.QueryRow(ctx, `SELECT ARRAY(SELECT extname::text FROM pg_catalog.pg_extension
		WHERE extname IN ('pgroonga','pg_search','vchord_bm25'))`).Scan(&installed)
	if err != nil {
		return "", "", err
	}
	return lexicalExtensions(requested, installed)
}

type lexicalValidation struct {
	requested, effective, warning string
	err                           error
	expires                       time.Time
}

func (r *PGTRetriever) recallLexicalBackend(ctx context.Context, configured string) (string, string, error) {
	if configured == "" || configured == string(LexicalFTSSimpleTrgm) {
		return string(LexicalFTSSimpleTrgm), "", nil
	}
	if entry := r.lexicalValidation.Load(); entry != nil && entry.requested == configured && time.Now().Before(entry.expires) {
		return entry.effective, entry.warning, entry.err
	}

	// An optional catalog probe must leave most of the recall deadline for the data paths.
	deadline, _ := ctx.Deadline()
	probe, cancel := context.WithTimeout(ctx, min(time.Until(deadline)/4, 20*time.Millisecond))
	defer cancel()
	effective, warning, err := ValidateLexicalExtensions(probe, r.pool, configured)
	ttl := 30 * time.Second
	if err != nil && !errors.Is(err, errLexicalExtensionConflict) {
		effective, warning, err = string(LexicalFTSSimpleTrgm), "lexical extension validation unavailable", nil
		ttl = time.Second
	}
	r.lexicalValidation.Store(&lexicalValidation{configured, effective, warning, err, time.Now().Add(ttl)})
	return effective, warning, err
}

// SetLexicalBackend changes the configured profile for subsequent recalls.
func (r *PGTRetriever) SetLexicalBackend(backend string) error {
	parsed, err := parseLexicalBackend(backend)
	if err != nil {
		return err
	}
	r.lexicalBackend.Store(&parsed)
	return nil
}

// A short project query can match thousands of records on the name alone.
// Bound and validate both terms before using them as PostgreSQL and Go patterns.
// Ignore trailing prose after a revision, but do not parse arbitrary sentences.
var compactProjectQuery = regexp.MustCompile(`^([a-zA-Z][a-zA-Z0-9]{3,47})[ \t]+(?:([0-9a-fA-F]{7,40})(?:[ \t].*)?|([\p{Han}]{2,24}))$`)

func projectPatterns(query string) []string {
	if len(query) > 256 {
		return nil
	}
	m := compactProjectQuery.FindStringSubmatch(strings.TrimSpace(query))
	if m == nil {
		return nil
	}
	feature := m[3]
	if m[2] != "" {
		feature = "(^|[^a-z0-9])" + strings.ToLower(m[2]) + "([^a-z0-9]|$)"
	}
	return []string{"(^|[^a-z0-9_-])" + strings.ToLower(m[1]) + "([^a-z0-9_:-]|$)", feature}
}

func BuildLexicalEpisodeSQL(backend string) (string, error) {
	return lexicalEpisodeSQL(backend, false)
}

func lexicalEpisodeSQL(backend string, qualified bool) (string, error) {
	return buildLexicalSQL(backend, "memory_episodes", "episode_id", "summary_text",
		`r.lifecycle_state = 'active' AND ($5::timestamptz IS NULL OR
		(r.occurred_at >= $5 AND r.occurred_at < $6::timestamptz))`, "r.importance_score DESC, r.occurred_at DESC", qualified)
}

func BuildLexicalFactSQL(backend string) (string, error) {
	return lexicalFactSQL(backend, false)
}

func lexicalFactSQL(backend string, qualified bool) (string, error) {
	return buildLexicalSQL(backend, "kg_edges", "edge_id", "fact_sentence",
		`upper_inf(r.system_period) AND CASE WHEN $5::timestamptz IS NULL THEN r.valid_period @> $7::timestamptz
		ELSE r.valid_period && tstzrange($5, $6::timestamptz, '[)') END`, "r.confidence DESC", qualified)
}

func buildLexicalSQL(backend, table, key, column, eligibility, tieBreaker string, qualified bool) (string, error) {
	profile, err := parseLexicalBackend(backend)
	if err != nil {
		return "", err
	}
	content := "r." + column
	var match, score, priority string
	switch profile {
	case LexicalPGroonga:
		match = content + " &@~ $3::text"
		score = "pgroonga_score(r.tableoid, r.ctid)"
	case LexicalPGSearch:
		match = content + " @@@ $3::text"
		score = "paradedb.score(r." + key + ")"
	case LexicalFTSSimpleTrgm:
		query := "plainto_tsquery('simple', $3::text)"
		match = fmt.Sprintf(`($3::text = '' OR r.fts_tsv @@ %s OR %s %% $3::text OR word_similarity($3::text, %s) >= 0.20
			OR (length($3::text) >= 2 AND strpos(lower(%s), lower($3::text)) > 0))`, query, content, content, content)
		score = fmt.Sprintf("GREATEST(ts_rank_cd(r.fts_tsv, %s), similarity(%s, $3::text), word_similarity($3::text, %s))", query, content, content)
		if qualified {
			arg := "$7"
			if table == "kg_edges" {
				arg = "$8" // Facts also bind the validity timestamp.
			}
			both := "lower(" + content + ") ~ ALL (" + arg + "::text[])"
			match = "(" + match + " OR " + both + ")"
			priority = "(" + both + ") DESC, "
		}
	}
	return fmt.Sprintf(`SELECT r.%s FROM %s r
		WHERE r.tenant_id = $1 AND r.scope_domain = ANY($2::text[])
		  AND r.trust_state IN ('verified','corroborated')
		  AND %s AND %s
		ORDER BY %s DESC NULLS LAST, %s, r.%s
		LIMIT $4`, key, table, eligibility, match, priority+score, tieBreaker, key), nil
}

func lexicalIDs(ctx context.Context, tx pgx.Tx, backend, query string, params *sqlcgen.HybridRecallParams, patterns []string) error {
	qualified := len(patterns) > 0 && backend == string(LexicalFTSSimpleTrgm)
	episodeSQL, err := lexicalEpisodeSQL(backend, qualified)
	if err != nil {
		return err
	}
	factSQL, err := lexicalFactSQL(backend, qualified)
	if err != nil {
		return err
	}
	var batch pgx.Batch
	episodes := []any{params.TenantID, params.AllowedScopes, query, 30, params.WindowStart, params.WindowEnd}
	facts := []any{params.TenantID, params.AllowedScopes, query, 20, params.WindowStart, params.WindowEnd, params.AsOfTs}
	if qualified {
		episodes = append(episodes, patterns)
		facts = append(facts, patterns)
	}
	batch.Queue(episodeSQL, episodes...)
	batch.Queue(factSQL, facts...)
	results := tx.SendBatch(ctx, &batch)
	defer results.Close()
	for _, ids := range []*[]uuid.UUID{&params.LexEpisodes, &params.LexFacts} {
		rows, err := results.Query()
		if err != nil {
			return err
		}
		*ids, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		if err != nil {
			return err
		}
	}
	return results.Close()
}
