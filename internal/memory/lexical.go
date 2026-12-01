package memory

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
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

// BuildLexicalEpisodeSQL binds tenant, scopes, query, and result limit as $1–$4.
func BuildLexicalEpisodeSQL(backend string) (string, error) {
	return buildLexicalSQL(backend, "memory_episodes", "episode_id", "summary_text", "episode",
		"r.lifecycle_state = 'active'", "r.occurred_at DESC", 0.25, `EXP(
			-GREATEST(EXTRACT(EPOCH FROM (now() - r.last_accessed_at)) / 86400.0, 0.0) /
			GREATEST(7.0 * (1.0 + 1.5 * LN(1.0 + r.recall_count) + 2.5 * r.importance_score
			+ r.arousal_score) * POWER(0.5, r.contradiction_cnt), 1.0))`)
}

// BuildLexicalFactSQL binds tenant, scopes, query, limit, and valid-time as $1–$5.
func BuildLexicalFactSQL(backend string) (string, error) {
	return buildLexicalSQL(backend, "kg_edges", "edge_id", "fact_sentence", "fact",
		"r.valid_period @> COALESCE($5::timestamptz, now()) AND upper_inf(r.system_period)", "r.confidence DESC", 0.20, "1.0")
}

func buildLexicalSQL(backend, table, key, column, kind, eligibility, tieBreaker string, trigramThreshold float64, retention string) (string, error) {
	profile, err := parseLexicalBackend(backend)
	if err != nil {
		return "", err
	}
	content := "r." + column
	var match, score string
	switch profile {
	case LexicalPGroonga:
		match = content + " &@~ $3::text"
		score = "pgroonga_score(r.tableoid, r.ctid)"
	case LexicalPGSearch:
		match = content + " @@@ $3::text"
		score = "paradedb.score(r." + key + ")"
	case LexicalFTSSimpleTrgm:
		query := "plainto_tsquery('simple', $3::text)"
		match = fmt.Sprintf(`(r.fts_tsv @@ %s OR %s %% $3::text OR word_similarity($3::text, %s) >= %.2f
			OR (length($3::text) >= 2 AND strpos(lower(%s), lower($3::text)) > 0))`, query, content, content, trigramThreshold, content)
		score = fmt.Sprintf("GREATEST(ts_rank_cd(r.fts_tsv, %s), similarity(%s, $3::text), word_similarity($3::text, %s))", query, content, content)
	}
	return fmt.Sprintf(`SELECT r.%s, '%s'::text, r.scope_domain, %s, r.disclosure_channel, r.mention_policy,
			(%s)::double precision AS match_score, (%s)::double precision AS retention
		FROM %s r
		WHERE r.tenant_id = $1 AND r.scope_domain = ANY($2::text[])
		  AND r.trust_state IN ('verified','corroborated') AND %s AND %s
		ORDER BY match_score DESC NULLS LAST, %s, r.%s
		LIMIT $4`, key, kind, content, score, retention, table, eligibility, match, tieBreaker, key), nil
}

func extensionRecall(ctx context.Context, tx pgx.Tx, backend, tenant string, scopes []string, query string, asOf pgtype.Timestamptz, semantic bool, rows []sqlcgen.HybridRecallLexicalRow) ([]sqlcgen.HybridRecallLexicalRow, error) {
	byID := make(map[uuid.UUID]int, len(rows))
	for i, row := range rows {
		byID[row.ItemID] = i
	}
	episodeSQL, err := BuildLexicalEpisodeSQL(backend)
	if err != nil {
		return nil, err
	}
	factSQL, err := BuildLexicalFactSQL(backend)
	if err != nil {
		return nil, err
	}
	episodeWeight, factWeight := 0.45, 0.25
	if semantic {
		episodeWeight, factWeight = 0.20, 0.20
	}
	for _, arm := range []struct {
		query  string
		args   []any
		weight float64
	}{
		{episodeSQL, []any{tenant, scopes, query, 30}, episodeWeight},
		{factSQL, []any{tenant, scopes, query, 20, asOf}, factWeight},
	} {
		matches, err := tx.Query(ctx, arm.query, arm.args...)
		if err != nil {
			return nil, err
		}
		rank := 0.0
		for matches.Next() {
			var item sqlcgen.HybridRecallLexicalRow
			var score pgtype.Float8
			var retention float64
			if err := matches.Scan(&item.ItemID, &item.ItemKind, &item.ScopeDomain, &item.Content,
				&item.DisclosureChannel, &item.MentionPolicy, &score, &retention); err != nil {
				matches.Close()
				return nil, err
			}
			rank++
			item.FinalScore = arm.weight * retention / (60 + rank)
			if i, ok := byID[item.ItemID]; ok {
				rows[i].FinalScore += item.FinalScore
			} else {
				byID[item.ItemID] = len(rows)
				rows = append(rows, item)
			}
		}
		if err := matches.Err(); err != nil {
			return nil, err
		}
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].FinalScore > rows[j].FinalScore })
	return rows[:min(len(rows), 60)], nil
}

func lexicalGraphRows(ctx context.Context, tx pgx.Tx, tenant string, graph []sqlcgen.QueryGraphNeighborhoodRow) ([]sqlcgen.HybridRecallLexicalRow, error) {
	if len(graph) == 0 {
		return nil, nil
	}
	ids := make([]uuid.UUID, 0, len(graph))
	ranks := make(map[uuid.UUID]int, len(graph))
	for i, edge := range graph {
		ids = append(ids, edge.EdgeID)
		ranks[edge.EdgeID] = i
	}
	rows, err := tx.Query(ctx, `SELECT edge_id, scope_domain, fact_sentence, disclosure_channel, mention_policy
		FROM kg_edges WHERE tenant_id = $1 AND edge_id = ANY($2::uuid[])
		  AND trust_state IN ('verified','corroborated') AND upper_inf(system_period)`, tenant, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []sqlcgen.HybridRecallLexicalRow
	for rows.Next() {
		item := sqlcgen.HybridRecallLexicalRow{ItemKind: "fact"}
		if err := rows.Scan(&item.ItemID, &item.ScopeDomain, &item.Content, &item.DisclosureChannel, &item.MentionPolicy); err != nil {
			return nil, err
		}
		item.FinalScore = 0.30 / float64(61+ranks[item.ItemID])
		result = append(result, item)
	}
	return result, rows.Err()
}
