package memory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pgvector/pgvector-go"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/store"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

type Service struct {
	*PGTRetriever
	Defense
	reflections reflectionQuota
}

var errMemoryDB = errors.New("memory database is unavailable")

var _ core.MemoryService = (*Service)(nil)

func NewService(pool *pgxpool.Pool, embedder Embedder, tenantID string) *Service {
	retriever := NewPGTRetriever(pool, embedder, recallTimeout)
	retriever.tenantID = tenantID
	return &Service{PGTRetriever: retriever}
}

func (s *Service) tenant(requested string) string {
	if requested != "" {
		return requested
	}
	if s.tenantID != "" {
		return s.tenantID
	}
	return core.DefaultTenantID
}

type jobPayload struct {
	TenantID  string      `json:"tenant_id"`
	SessionID string      `json:"session_id"`
	Scope     string      `json:"scope_domain"`
	TurnIDs   []uuid.UUID `json:"turn_ids"`
}

// Lock tenant writes so session erasure and tombstone creation serialize with persistence.
func lockMemoryWrites(ctx context.Context, tx pgx.Tx, tenant string) error {
	_, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", "vitacore:memory:"+tenant)
	return err
}

func sessionForgotten(ctx context.Context, q *sqlcgen.Queries, tenant, session string) (bool, error) {
	return q.IsSessionForgotten(ctx, sqlcgen.IsSessionForgottenParams{TenantID: tenant, SessionID: session})
}

func scopeDomain(s string) string {
	if scope := strings.ToLower(strings.TrimSpace(s)); scope != "" {
		return scope
	}
	return "general"
}

func trustedTier(tier core.TrustTier) sqlcgen.SourceTrustTierEnum {
	switch tier {
	case core.TrustUserExplicit, core.TrustUserImplicit, core.TrustAssistantDerived, core.TrustExternalUntrusted, core.TrustSystemRuntime:
		return sqlcgen.SourceTrustTierEnum(tier)
	default:
		return sqlcgen.SourceTrustTierEnumAssistantDerived
	}
}

func (s *Service) IngestTurnsAtomic(ctx context.Context, turns []core.TurnIngestRecord, jobType string) (int, error) {
	if len(turns) == 0 {
		return 0, nil
	}
	if s.pool == nil {
		return 0, errors.New("memory database is unavailable")
	}
	p := jobPayload{TenantID: s.tenant(turns[0].TenantID), SessionID: turns[0].SessionID, Scope: scopeDomain(turns[0].ScopeDomain)}
	if p.SessionID == "" {
		return 0, errors.New("session ID is required")
	}
	if jobType == "" {
		jobType = "extract"
	}
	forgotten, err := sessionForgotten(ctx, sqlcgen.New(s.pool), p.TenantID, p.SessionID)
	if err != nil || forgotten {
		return 0, err
	}
	sanitized := make([]sqlcgen.InsertTurnIdempotentParams, 0, len(turns))
	for _, input := range turns {
		if s.tenant(input.TenantID) != p.TenantID || input.SessionID != p.SessionID || scopeDomain(input.ScopeDomain) != p.Scope {
			return 0, errors.New("all turns must belong to one tenant, session and scope")
		}
		kind := input.SessionKind
		if kind == "" {
			kind = "interactive"
		}
		tier := trustedTier(input.TrustTier)
		if input.Role == "tool" {
			tier = sqlcgen.SourceTrustTierEnumExternalToolUntrusted
		}
		turn, err := s.SanitizeTurn(ctx, input.RawContent, "genesis", core.SanitizedTurn{Role: input.Role, ReasoningText: input.ReasoningSummary})
		if err != nil {
			return 0, err
		}
		tools, err := s.cleanToolCalls(input.ToolCallsJSON)
		if err != nil {
			return 0, err
		}
		tokenCount := input.TokenCount
		if tokenCount <= 0 {
			tokenCount = core.EstimateTokens(turn.CleanContent)
		}
		sanitized = append(sanitized, sqlcgen.InsertTurnIdempotentParams{
			TenantID: p.TenantID, SessionID: p.SessionID, ScopeDomain: p.Scope, SessionKind: kind,
			Channel: input.Channel, Role: input.Role, ModelFamily: optionalText(input.ModelFamily), ModelID: optionalText(input.ModelID),
			PersonaCommitSha: optionalText(input.PersonaCommitSHA), CleanContent: turn.CleanContent, ReasoningSummary: optionalText(turn.ReasoningText),
			ToolCallsJson: tools, SourceTrustTier: tier, TokenCount: int32(min(tokenCount, math.MaxInt32)),
		})
	}
	err = store.WithTx(ctx, s.pool, func(tx pgx.Tx, q *sqlcgen.Queries) error {
		if err := lockMemoryWrites(ctx, tx, p.TenantID); err != nil {
			return err
		}
		forgotten, err := sessionForgotten(ctx, q, p.TenantID, p.SessionID)
		if err != nil || forgotten {
			return err
		}
		previous, skip, err := s.sessionChain(ctx, tx, p, sanitized)
		if err != nil {
			return err
		}
		var lastInsertedHash string
		for i := skip; i < len(sanitized); i++ {
			turn := sanitized[i]
			hash := s.ComputeChainHash(previous, turn.Role, turn.CleanContent)
			branch := canonicalHash(previous + "\x1f" + p.SessionID + "\x1f" + fmt.Sprintf("%d", i))
			if previous == "genesis" {
				// Preserve the established hash for identical session openings.
				branch = canonicalHash("genesis\x1f" + p.SessionID)
			}
			for attempt := 0; ; attempt++ {
				turn.TurnChainHash = hash
				id, err := q.InsertTurnIdempotent(ctx, turn)
				if err == nil {
					p.TurnIDs = append(p.TurnIDs, id)
					lastInsertedHash = hash
					break
				}
				if !errors.Is(err, pgx.ErrNoRows) {
					return fmt.Errorf("insert conversation turn: %w", err)
				}
				var replay bool
				err = tx.QueryRow(ctx, `SELECT EXISTS (
					SELECT 1 FROM conversation_turns WHERE tenant_id = $1 AND session_id = $2
					  AND turn_chain_hash = $3 AND erased_at IS NULL
					  AND role = $4 AND clean_content = $5
				)`, p.TenantID, p.SessionID, hash, turn.Role, turn.CleanContent).Scan(&replay)
				if err != nil {
					return err
				}
				if replay {
					break
				}
				hash = s.ComputeChainHash(branch, turn.Role, turn.CleanContent)
				branch = canonicalHash(branch + "\x1f" + fmt.Sprintf("%d", attempt))
			}
			previous = hash
		}
		if len(p.TurnIDs) == 0 {
			return nil
		}
		payload, err := json.Marshal(p)
		if err != nil {
			return err
		}
		if _, err := q.EnqueueMemoryJob(ctx, sqlcgen.EnqueueMemoryJobParams{
			TenantID: p.TenantID, JobType: jobType, IdempotencyKey: "extract:" + lastInsertedHash, Payload: payload, Priority: 100,
		}); err != nil {
			return err
		}
		return q.NotifyMemoryJobsWakeup(ctx, p.TenantID)
	})
	if err != nil {
		return 0, err
	}
	return len(p.TurnIDs), nil
}

func (s *Service) sessionChain(ctx context.Context, tx pgx.Tx, p jobPayload, incoming []sqlcgen.InsertTurnIdempotentParams) (string, int, error) {
	rows, err := tx.Query(ctx, `SELECT turn_chain_hash, role, clean_content, scope_domain
		FROM (
			SELECT turn_chain_hash, role, clean_content, scope_domain, created_at, turn_id
			FROM conversation_turns WHERE tenant_id = $1 AND session_id = $2 AND erased_at IS NULL
			ORDER BY created_at DESC, turn_id DESC LIMIT $3
		) sub ORDER BY created_at ASC, turn_id ASC`, p.TenantID, p.SessionID, max(len(incoming)*4, 1024))
	if err != nil {
		return "", 0, err
	}
	type turnKey struct{ hash, role, content, scope string }
	defer rows.Close()
	var stored []turnKey
	byHash := make(map[string]turnKey)
	for rows.Next() {
		var turn turnKey
		if err := rows.Scan(&turn.hash, &turn.role, &turn.content, &turn.scope); err != nil {
			return "", 0, err
		}
		stored = append(stored, turn)
		byHash[turn.hash] = turn
	}
	if err := rows.Err(); err != nil {
		return "", 0, err
	}
	if len(stored) == 0 {
		return "genesis", 0, nil
	}
	// Follow the original chain through forks regardless of the incoming scope.
	prev, matched := "genesis", 0
	for i, next := range incoming {
		hash := s.ComputeChainHash(prev, next.Role, next.CleanContent)
		if turn, ok := byHash[hash]; !ok || turn.role != next.Role || turn.content != next.CleanContent {
			break
		}
		prev, matched = hash, i+1
	}
	if matched > 0 {
		return prev, matched, nil
	}

	// A collision at genesis can give the chronological prefix a different hash.
	matches := func(turn turnKey, next sqlcgen.InsertTurnIdempotentParams) bool {
		return turn.role == next.Role && turn.content == next.CleanContent
	}
	limit := min(len(stored), len(incoming))
	for matched < limit && matches(stored[matched], incoming[matched]) {
		matched++
	}
	if matched > 0 {
		return stored[matched-1].hash, matched, nil
	}

	// Sliding history windows may begin at the persisted suffix.
	last := stored[len(stored)-1].hash
	for overlap := limit; overlap > 0; overlap-- {
		suffix := stored[len(stored)-overlap:]
		matched = 0
		for i, turn := range suffix {
			if !matches(turn, incoming[i]) {
				break
			}
			matched++
		}
		if matched == overlap {
			return last, overlap, nil
		}
	}
	return last, 0, nil
}

func (s *Service) RecordBypassFingerprints(ctx context.Context, tenantID, sessionID string, fingerprints []string) error {
	if s.pool == nil || sessionID == "" || !slices.ContainsFunc(fingerprints, func(fp string) bool { return fp != "" }) {
		return nil
	}
	tenant := s.tenant(tenantID)
	return store.WithTx(ctx, s.pool, func(_ pgx.Tx, q *sqlcgen.Queries) error {
		for _, fingerprint := range fingerprints {
			if fingerprint == "" {
				continue
			}
			if err := q.InsertProxyBypassFingerprint(ctx, sqlcgen.InsertProxyBypassFingerprintParams{
				TenantID: tenant, SessionID: sessionID, TurnFingerprint: fingerprint,
			}); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Service) ListBypassFingerprints(ctx context.Context, tenantID, sessionID string) ([]string, error) {
	if s.pool == nil || sessionID == "" {
		return nil, nil
	}
	return sqlcgen.New(s.pool).ListProxyBypassFingerprints(ctx, sqlcgen.ListProxyBypassFingerprintsParams{
		TenantID: s.tenant(tenantID), SessionID: sessionID, Limit: 512,
	})
}

func (s *Service) ClearBypassFingerprint(ctx context.Context, tenantID, sessionID, fingerprint string) error {
	if s.pool == nil || sessionID == "" || fingerprint == "" {
		return nil
	}
	return sqlcgen.New(s.pool).DeleteProxyBypassFingerprint(ctx, sqlcgen.DeleteProxyBypassFingerprintParams{
		TenantID: s.tenant(tenantID), SessionID: sessionID, TurnFingerprint: fingerprint,
	})
}

func (d Defense) cleanToolCalls(raw json.RawMessage) ([]byte, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var value any
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.UseNumber()
	if !json.Valid(raw) || decoder.Decode(&value) != nil {
		return nil, errors.New("invalid tool calls JSON")
	}
	var cleanValue func(any) any
	cleanValue = func(value any) any {
		switch v := value.(type) {
		case string:
			if json.Valid([]byte(v)) && strings.HasPrefix(strings.TrimSpace(v), "{") {
				if nested, err := d.cleanToolCalls([]byte(v)); err == nil {
					return string(nested)
				}
			}
			clean, _ := d.clean(v)
			return clean
		case []any:
			for i := range v {
				v[i] = cleanValue(v[i])
			}
		case map[string]any:
			cleaned := make(map[string]any, len(v))
			for key, item := range v {
				key, _ = d.clean(key)
				if _, count := d.RedactSecrets(key + "=placeholder"); count != 0 {
					cleaned[key] = redactedSecret
				} else {
					cleaned[key] = cleanValue(item)
				}
			}
			return cleaned
		}
		return value
	}
	return json.Marshal(cleanValue(value))
}

func trustState(tier sqlcgen.SourceTrustTierEnum) sqlcgen.TrustStateEnum {
	if tier == sqlcgen.SourceTrustTierEnumExternalToolUntrusted || tier == sqlcgen.SourceTrustTierEnumSystemRuntime {
		return sqlcgen.TrustStateEnumQuarantined
	}
	return sqlcgen.TrustStateEnumVerified
}

func disclosure(channel core.DisclosureChannel) sqlcgen.DisclosureChannelEnum {
	if channel == "" || channel == core.ChannelExplicit {
		return sqlcgen.DisclosureChannelEnumExplicit
	}
	return sqlcgen.DisclosureChannelEnumSubconscious
}

func mentionPolicy(policy string) sqlcgen.MentionPolicyEnum {
	switch policy {
	case "proactive_ok", "implicit_only", "explicit_ask_only", "never_cross_domain":
		return sqlcgen.MentionPolicyEnum(policy)
	default:
		return sqlcgen.MentionPolicyEnumExplicitAskOnly
	}
}

func boundedScore(score float32) float32 {
	if math.IsNaN(float64(score)) {
		return 0
	}
	return min(1, max(0, score))
}

func (s *Service) RecordInsight(ctx context.Context, in core.InsightInput) (core.InsightResult, error) {
	if s.pool == nil {
		return core.InsightResult{}, errors.New("memory database is unavailable")
	}
	summary, redacted := s.Defense.clean(in.Summary)
	summary = strings.TrimSpace(summary)
	names := readNames(ctx, s.pool, s.tenant(in.TenantID))
	summary = names.encode(summary)
	if summary == "" {
		return core.InsightResult{}, errors.New("insight summary is required")
	}
	if !HasStandaloneContent(summary) {
		return core.InsightResult{}, errors.New("summarize the content; a link or path alone cannot be recalled independently")
	}
	in.ThematicScope, _ = s.Defense.clean(in.ThematicScope)
	in.SubjectEntity, _ = s.Defense.clean(in.SubjectEntity)
	in.Predicate, _ = s.Defense.clean(in.Predicate)
	in.ObjectValue, _ = s.Defense.clean(in.ObjectValue)
	in.ObjectEntityType, _ = s.Defense.clean(in.ObjectEntityType)
	in.SubjectEntity = strings.TrimSpace(in.SubjectEntity)
	in.Predicate = strings.TrimSpace(in.Predicate)
	in.ObjectValue = strings.TrimSpace(in.ObjectValue)
	in.ObjectEntityType = strings.TrimSpace(in.ObjectEntityType)
	if in.TrustTier != "" && string(trustedTier(in.TrustTier)) != string(in.TrustTier) {
		return core.InsightResult{}, errors.New("unknown insight trust tier")
	}
	tier := trustedTier(in.TrustTier)
	state := trustState(tier)
	var vector *pgvector.HalfVector
	if state != sqlcgen.TrustStateEnumQuarantined {
		vector = s.embed(ctx, summary)
	}
	episode := sqlcgen.InsertMemoryEpisodeParams{
		TenantID: s.tenant(in.TenantID), ScopeDomain: scopeDomain(in.ScopeDomain), ThematicScope: in.ThematicScope,
		SummaryText: summary, SourceSessionID: in.SessionID, SourceTurnIds: []uuid.UUID{}, OccurredAt: timestamp(time.Now()),
		SourceTrustTier: tier, TrustState: state, DisclosureChannel: disclosure(in.DisclosureChannel), MentionPolicy: mentionPolicy(in.MentionPolicy),
		ImportanceScore: boundedScore(in.ImportanceScore), ArousalScore: boundedScore(in.ArousalScore),
		EmbeddingModel: embeddingSpace(s.embedder), EmbeddingDim: embeddingDim, Embedding: vector,
	}
	if in.OccurredAt != nil {
		if in.OccurredAt.IsZero() || in.OccurredAt.After(time.Now().Add(time.Minute)) {
			return core.InsightResult{}, errors.New("occurred_at must refer to an actual past event")
		}
		episode.OccurredAt = timestamp(*in.OccurredAt)
	}
	hasFact := in.SubjectEntity != "" && in.Predicate != "" && in.ObjectValue != ""
	fact := groundFact(FactTriple{Subject: in.SubjectEntity, Predicate: in.Predicate, Object: in.ObjectValue, Sentence: summary}, episode.OccurredAt.Time)
	if in.ValidFrom != nil || in.ValidTo != nil {
		fact.ValidFrom, fact.ValidTo = in.ValidFrom, in.ValidTo
	}
	if in.StanceDelta != "" {
		fact.StanceDelta, _ = s.clean(in.StanceDelta)
	}
	var vectors map[string]*pgvector.HalfVector
	if hasFact {
		vectors = s.factVectors(ctx, []FactTriple{fact}, func(FactTriple) bool { return in.IsObjectEntity }, state, summary, vector)
	}
	result := core.InsightResult{TrustState: string(state), RedactedSecrets: redacted}
	err := store.WithTx(ctx, s.pool, func(tx pgx.Tx, q *sqlcgen.Queries) error {
		if err := lockMemoryWrites(ctx, tx, episode.TenantID); err != nil {
			return err
		}
		forgotten, err := sessionForgotten(ctx, q, episode.TenantID, in.SessionID)
		if err != nil || forgotten {
			result.BlockedByTombstone = forgotten
			if forgotten {
				result.TombstoneReason = "forgotten session"
			}
			return err
		}
		blocked, reason, err := checkTombstone(ctx, tx, q, episode.TenantID, episode.ScopeDomain, summary, episode.EmbeddingModel, vector)
		if err != nil || blocked {
			result.BlockedByTombstone, result.TombstoneReason = blocked, reason
			return err
		}
		if hasFact {
			claim := in.SubjectEntity + " " + in.Predicate + " " + in.ObjectValue
			blocked, reason, err := checkTombstone(ctx, tx, q, episode.TenantID, episode.ScopeDomain, claim, "", nil)
			if err != nil || blocked {
				result.BlockedByTombstone, result.TombstoneReason = blocked, reason
				return err
			}
		}
		if in.Kind == "event" {
			if episode.DisclosureChannel != "explicit" || (episode.MentionPolicy == "implicit_only" || episode.MentionPolicy == "never_cross_domain") || state != "verified" {
				return errors.New("event requires an explicit trusted account")
			}
			basis := "recorded"
			if in.OccurredAt != nil {
				basis = "explicit"
			}
			eventID, err := saveEvent(ctx, tx, jobPayload{TenantID: episode.TenantID, SessionID: in.SessionID, Scope: episode.ScopeDomain}, summary, episode.OccurredAt.Time, basis)
			if err == nil {
				result.EventID = eventID.String()
			}
			return err
		}
		if hasFact {
			info, err := q.GetPredicateInfo(ctx, fact.Predicate)
			if err != nil {
				return err
			}
			if info.DefaultPolicy == "implicit_only" || info.DefaultPolicy == "never_cross_domain" || (info.DefaultPolicy == "explicit_ask_only" && episode.MentionPolicy == "proactive_ok") {
				episode.MentionPolicy = info.DefaultPolicy
			}
		}
		id, err := q.InsertMemoryEpisode(ctx, episode)
		if err != nil {
			return err
		}
		result.EpisodeID = id.String()
		if strings.HasPrefix(in.SessionID, "codex:") && strings.Count(in.SessionID, ":") == 2 {
			if _, err := tx.Exec(ctx, `INSERT INTO memory_links(tenant_id,from_id,to_id,relation) SELECT tenant_id,$4,event_id,'related' FROM experience_events WHERE tenant_id=$1 AND scope_domain=$2 AND source_session_id=$3 ON CONFLICT DO NOTHING`, episode.TenantID, episode.ScopeDomain, in.SessionID, id); err != nil {
				return err
			}
		}
		if !hasFact {
			return nil
		}
		entities, err := loadEntityBatch(ctx, tx, episode, state)
		if err != nil {
			return err
		}
		edge, conflicted, conflictingIDs, err := persistFact(ctx, tx, q, episode, fact, in.IsObjectEntity, in.ObjectEntityType, state, vectors, &entities)
		if err != nil {
			return err
		}
		if conflicted {
			if _, err := tx.Exec(ctx, `UPDATE memory_episodes SET trust_state = 'candidate' WHERE tenant_id = $1 AND episode_id = $2`, episode.TenantID, id); err != nil {
				return err
			}
			result.TrustState = string(sqlcgen.TrustStateEnumCandidate)
			result.ConflictFlag = true
			result.ConflictingEdgeIDs = conflictingIDs
		}
		if edge != uuid.Nil {
			if _, err := tx.Exec(ctx, "INSERT INTO memory_links(tenant_id,from_id,to_id,relation) VALUES($1,$2,$3,'derived_from') ON CONFLICT DO NOTHING", episode.TenantID, edge, id); err != nil {
				return err
			}
		}
		result.EdgeID = edge.String()
		return entities.recordCooccurrences(ctx, q, episode.TenantID, episode.ScopeDomain)
	})
	if err != nil {
		return core.InsightResult{}, err
	}
	return result, nil
}

func (s *Service) embed(ctx context.Context, text string) *pgvector.HalfVector {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return bgeVector(ctx, s.embedder, text)
}

func checkTombstone(ctx context.Context, tx pgx.Tx, q *sqlcgen.Queries, tenant, scope, summary, model string, vector *pgvector.HalfVector) (bool, string, error) {
	exact, err := q.CheckTombstoneByHash(ctx, sqlcgen.CheckTombstoneByHashParams{
		TenantID: tenant, ScopeDomain: scope, CanonicalKeyHash: canonicalHash(summary),
	})
	if err == nil {
		return true, exact.Reason, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return false, "", err
	}
	// Claim forgetting also removes containing summaries. Apply the same literal match on writes.
	var reason string
	err = tx.QueryRow(ctx, `SELECT reason FROM memory_tombstones
		WHERE tenant_id = $1 AND scope_domain = $2 AND rejected_claim <> ''
		  AND strpos(lower($3::text), lower(rejected_claim)) > 0
		ORDER BY created_at DESC LIMIT 1`, tenant, scope, summary).Scan(&reason)
	if err == nil {
		return true, reason, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) || vector == nil {
		if errors.Is(err, pgx.ErrNoRows) {
			err = nil
		}
		return false, "", err
	}
	if _, err := tx.Exec(ctx, "SET LOCAL hnsw.iterative_scan = relaxed_order; SET LOCAL hnsw.max_scan_tuples = 20000; SET LOCAL plan_cache_mode = force_custom_plan;"); err != nil {
		return false, "", err
	}
	similar, err := q.CheckTombstoneByVectorBgeM3(ctx, sqlcgen.CheckTombstoneByVectorBgeM3Params{
		TenantID: tenant, ScopeDomain: scope, EmbeddingModel: model, QVec: *vector, Threshold: 0.90,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, "", nil
	}
	return err == nil, similar.Reason, err
}

func persistFact(ctx context.Context, tx pgx.Tx, q *sqlcgen.Queries, ep sqlcgen.InsertMemoryEpisodeParams, fact FactTriple,
	objectEntity bool, objectType string, state sqlcgen.TrustStateEnum, vectors map[string]*pgvector.HalfVector, entities *entityBatch) (uuid.UUID, bool, []string, error) {
	predicate, err := q.GetPredicateInfo(ctx, fact.Predicate)
	if err != nil {
		return uuid.Nil, false, nil, err
	}
	quarantined := state == sqlcgen.TrustStateEnumQuarantined
	if !quarantined && len(vectors) > 0 {
		if _, err := tx.Exec(ctx, "SET LOCAL hnsw.iterative_scan = relaxed_order; SET LOCAL hnsw.max_scan_tuples = 20000; SET LOCAL plan_cache_mode = force_custom_plan;"); err != nil {
			return uuid.Nil, false, nil, err
		}
	}
	subject, err := resolveFactEntity(ctx, q, ep, fact.Subject, "person", vectors, entities.peers(), quarantined)
	if err != nil {
		return uuid.Nil, false, nil, err
	}
	if !quarantined {
		addEntity(&entities.current, subject)
	}
	validFrom := optionalTimestamp(fact.ValidFrom)
	if !validFrom.Valid {
		validFrom = ep.OccurredAt
	}
	validTo := optionalTimestamp(fact.ValidTo)
	if validTo.Valid && !validTo.Time.After(validFrom.Time) {
		return uuid.Nil, false, nil, errors.New("fact validity must end after it starts")
	}
	edge := sqlcgen.InsertKGEdgeParams{
		TenantID: ep.TenantID, ScopeDomain: ep.ScopeDomain, SrcEntityID: subject, Predicate: fact.Predicate,
		LiteralValue: optionalText(fact.Object), FactSentence: fact.Sentence, IsExclusive: predicate.IsExclusive,
		SourceSessionID: ep.SourceSessionID, SourceTurnIds: ep.SourceTurnIds, SourceTrustTier: ep.SourceTrustTier, TrustState: state,
		DisclosureChannel: ep.DisclosureChannel, MentionPolicy: predicate.DefaultPolicy, Confidence: 0.7,
		EmbeddingModel: ep.EmbeddingModel, EmbeddingDim: embeddingDim, Embedding: vectors[fact.Sentence],
		ValidFrom: validFrom, ValidTo: validTo, StanceDelta: optionalText(fact.StanceDelta),
	}
	if _, alias := extractEntityAlias(fact.Object); objectEntity || alias != "" {
		if objectType == "" {
			objectType = "entity"
		}
		id, err := resolveFactEntity(ctx, q, ep, fact.Object, objectType, vectors, entities.peers(), quarantined)
		if err != nil {
			return uuid.Nil, false, nil, err
		}
		if !quarantined {
			addEntity(&entities.current, id)
		}
		edge.DstEntityID = pgtype.UUID{Bytes: id, Valid: true}
		edge.LiteralValue = pgtype.Text{}
	}
	// A turnless non-explicit insight cannot contribute independent evidence for another edge.
	canCorroborate := ep.SourceTrustTier == sqlcgen.SourceTrustTierEnumUserExplicit || len(edge.SourceTurnIds) > 0
	if !quarantined && canCorroborate && edge.SourceSessionID != "" && cleanProofTier(edge.SourceTrustTier) {
		id, err := corroborateFact(ctx, tx, q, edge)
		if err != nil || id != uuid.Nil {
			return id, false, nil, err
		}
	}
	if state == sqlcgen.TrustStateEnumQuarantined || !edge.IsExclusive {
		id, err := q.InsertKGEdge(ctx, edge)
		return id, false, nil, err
	}
	overlapping, err := exclusiveOverlaps(ctx, q, ep.TenantID, ep.ScopeDomain, subject, fact.Predicate, edge.ValidFrom, edge.ValidTo)
	if err != nil {
		return uuid.Nil, false, nil, err
	}
	if len(overlapping) == 1 {
		same, err := isSameExclusiveTarget(ctx, tx, ep.TenantID, overlapping[0].EdgeID, edge.DstEntityID, edge.LiteralValue)
		if err != nil {
			return uuid.Nil, false, nil, err
		}
		if same {
			return overlapping[0].EdgeID, false, nil, nil
		}
	}
	if len(overlapping) > 0 && (state == sqlcgen.TrustStateEnumCandidate || ep.SourceTrustTier != sqlcgen.SourceTrustTierEnumUserExplicit) {
		edge.TrustState = sqlcgen.TrustStateEnumCandidate
		edge.ConflictFlag = true
		id, err := q.InsertKGEdge(ctx, edge)
		if err != nil {
			return uuid.Nil, false, nil, err
		}
		conflictIDs := make([]string, 0, len(overlapping))
		for _, old := range overlapping {
			conflictIDs = append(conflictIDs, old.EdgeID.String())
		}
		return id, true, conflictIDs, nil
	}
	if err := truncateOverlapping(ctx, q, ep.TenantID, edge.ValidFrom, overlapping); err != nil {
		return uuid.Nil, false, nil, err
	}
	id, err := q.InsertKGEdge(ctx, edge)
	if err != nil {
		return uuid.Nil, false, nil, err
	}
	return id, false, nil, linkSuperseded(ctx, q, ep.TenantID, id, overlapping)
}

func isSameExclusiveTarget(ctx context.Context, tx pgx.Tx, tenant string, existingID uuid.UUID, dst pgtype.UUID, literal pgtype.Text) (bool, error) {
	var oldDst pgtype.UUID
	var oldLiteral pgtype.Text
	if err := tx.QueryRow(ctx, `SELECT dst_entity_id, literal_value FROM kg_edges WHERE tenant_id = $1 AND edge_id = $2`,
		tenant, existingID).Scan(&oldDst, &oldLiteral); err != nil {
		return false, err
	}
	if dst.Valid || oldDst.Valid {
		return dst.Valid && oldDst.Valid && dst.Bytes == oldDst.Bytes, nil
	}
	return strings.EqualFold(strings.TrimSpace(literal.String), strings.TrimSpace(oldLiteral.String)), nil
}

func truncateOverlapping(ctx context.Context, q *sqlcgen.Queries, tenant string, from pgtype.Timestamptz, overlapping []sqlcgen.FindActiveExclusiveEdgesRow) error {
	for _, old := range overlapping {
		var err error
		if old.ValidPeriod.Lower.Valid && old.ValidPeriod.Lower.Time.Before(from.Time) {
			err = q.TruncateEdgeValidPeriod(ctx, sqlcgen.TruncateEdgeValidPeriodParams{TenantID: tenant, EdgeID: old.EdgeID, EndTs: from})
		} else {
			err = q.CloseEdgeSystemPeriod(ctx, sqlcgen.CloseEdgeSystemPeriodParams{TenantID: tenant, EdgeID: old.EdgeID})
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func linkSuperseded(ctx context.Context, q *sqlcgen.Queries, tenant string, id uuid.UUID, overlapping []sqlcgen.FindActiveExclusiveEdgesRow) error {
	for _, old := range overlapping {
		if err := q.SetEdgeSupersededBy(ctx, sqlcgen.SetEdgeSupersededByParams{
			TenantID: tenant, EdgeID: old.EdgeID, SupersededByEdgeID: pgtype.UUID{Bytes: id, Valid: true},
		}); err != nil {
			return err
		}
	}
	return nil
}
