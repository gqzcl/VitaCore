package dream

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/pgvector/pgvector-go"
	"github.com/vitacore/vitacore/internal/store"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

type rowKey struct {
	Table  string    `json:"table"`
	ID     uuid.UUID `json:"id"`
	Scope  string    `json:"scope_domain,omitempty"`
	Slug   string    `json:"topic_slug,omitempty"`
	Second uuid.UUID `json:"second_id,omitzero"`
}

type rowSnapshot struct {
	Key    rowKey          `json:"key"`
	Before json.RawMessage `json:"before,omitempty"`
	After  json.RawMessage `json:"after"`
}

func snapshotMatches(key rowKey, current, expected json.RawMessage) bool {
	if bytes.Equal(current, expected) {
		return true
	}
	if key.Table != modelsTable || len(current) == 0 || len(expected) == 0 {
		return false
	}
	// Migration 0008 adds empty lineage to existing rows. Older snapshots
	// can still match when those newly added columns have never been populated.
	var live, saved map[string]json.RawMessage
	if json.Unmarshal(current, &live) != nil || json.Unmarshal(expected, &saved) != nil {
		return false
	}
	for _, field := range []string{"evidence_session_ids", "evidence_turn_ids"} {
		if _, exists := saved[field]; !exists && bytes.Equal(live[field], []byte("[]")) {
			delete(live, field)
		}
	}
	return maps.EqualFunc(live, saved, func(a, b json.RawMessage) bool { return bytes.Equal(a, b) })
}

func readRow(ctx context.Context, tx pgx.Tx, tenant string, key rowKey, lock bool) (json.RawMessage, error) {
	var query string
	args := []any{tenant, key.ID}
	switch key.Table {
	case episodesTable:
		query = `SELECT to_jsonb(t) FROM memory_episodes t WHERE tenant_id = $1 AND episode_id = $2`
	case edgesTable:
		query = `SELECT to_jsonb(t) FROM kg_edges t WHERE tenant_id = $1 AND edge_id = $2`
	case rulesTable:
		query = `SELECT to_jsonb(t) FROM experience_rules t WHERE tenant_id = $1 AND rule_id = $2`
	case modelsTable:
		query = `SELECT to_jsonb(t) FROM mental_models t WHERE tenant_id = $1 AND model_page_id = $2`
		if key.ID == uuid.Nil {
			query = `SELECT to_jsonb(t) FROM mental_models t WHERE tenant_id = $1 AND scope_domain = $2 AND topic_slug = $3`
			args = []any{tenant, key.Scope, key.Slug}
		}
	case pairsTable:
		query = `SELECT to_jsonb(t) FROM kg_entity_cooccurrences t WHERE tenant_id = $1
			AND entity_id_1 = $2 AND scope_domain = $3 AND entity_id_2 = $4`
		args = append(args, key.Scope, key.Second)
	default:
		return nil, fmt.Errorf("unsupported dream target table %q", key.Table)
	}
	if lock {
		query += " FOR UPDATE"
	}
	var row json.RawMessage
	err := tx.QueryRow(ctx, query, args...).Scan(&row)
	return row, err
}

func lockRun(ctx context.Context, tx pgx.Tx, tenant string, id uuid.UUID) (string, json.RawMessage, time.Time, error) {
	// Share the memory writer lock with ingestion and forgetting so review
	// cannot race a session tombstone or a concurrent memory edit.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, "vitacore:memory:"+tenant); err != nil {
		return "", nil, time.Time{}, err
	}
	if _, err := tx.Exec(ctx, "SET LOCAL TIME ZONE 'UTC'"); err != nil {
		return "", nil, time.Time{}, err
	}
	var status string
	var snapshot json.RawMessage
	var watermark time.Time
	err := tx.QueryRow(ctx, `SELECT status, rollback_snapshot, watermark_to FROM dream_runs
		WHERE tenant_id = $1 AND dream_run_id = $2 FOR UPDATE`, tenant, id).Scan(&status, &snapshot, &watermark)
	return status, snapshot, watermark, err
}

func (e *Engine) ApplyDecision(ctx context.Context, dreamRunID, action string, excludeProposalIDs []string) error {
	if e == nil || e.pool == nil {
		return errDreamDBUnavailable
	}
	return e.ApplyDecisionForTenant(ctx, "", dreamRunID, action, excludeProposalIDs)
}

func (e *Engine) ApplyDecisionForTenant(ctx context.Context, tenantID, dreamRunID, action string, excludeProposalIDs []string) error {
	return e.applyDecision(ctx, tenantID, dreamRunID, action, excludeProposalIDs, nil)
}

// An automatic decision applies only to the exact snapshot reviewed by Codex.
// Check it under the same tenant and run locks as the actual writes.
func (e *Engine) applyDecision(ctx context.Context, tenantID, dreamRunID, action string, excludeProposalIDs []string, reviewed *assessment) error {
	if e == nil || e.pool == nil {
		return errDreamDBUnavailable
	}
	switch action {
	case "accept", "partial_accept", "reject":
	default:
		return fmt.Errorf("invalid dream decision %q", action)
	}
	id, err := uuid.Parse(dreamRunID)
	if err != nil {
		return err
	}
	excluded := make(map[uuid.UUID]bool, len(excludeProposalIDs))
	if action != "reject" {
		for _, raw := range excludeProposalIDs {
			proposalID, err := uuid.Parse(raw)
			if err != nil {
				return fmt.Errorf("invalid excluded proposal %q: %w", raw, err)
			}
			excluded[proposalID] = true
		}
	}

	tenant := tenantOrDefault(tenantID, e.tenantID)
	e.embeddingMu.RLock()
	embedder, embeddingModel := e.embedder, e.embeddingModel
	e.embeddingMu.RUnlock()
	var vectors map[uuid.UUID]*pgvector.HalfVector
	if action != "reject" && embedder != nil {
		vectors, err = e.prepareRuleVectors(ctx, embedder, embeddingModel, tenant, id, excluded)
		if err != nil {
			return err
		}
	}
	return store.WithTx(ctx, e.pool, func(tx pgx.Tx, q *sqlcgen.Queries) error {
		return e.commitDecision(ctx, tx, q, tenant, id, action, excluded, reviewed, embeddingModel, vectors)
	})
}

func (e *Engine) commitDecision(ctx context.Context, tx pgx.Tx, q *sqlcgen.Queries, tenant string, id uuid.UUID, action string, excluded map[uuid.UUID]bool, reviewed *assessment, embeddingModel string, vectors map[uuid.UUID]*pgvector.HalfVector) error {
	status, _, watermark, err := lockRun(ctx, tx, tenant, id)
	if err != nil {
		return err
	}
	if status != "staged" {
		if reviewed != nil {
			return ErrReviewChanged
		}
		return fmt.Errorf("dream %s cannot be decided in status %q", id, status)
	}
	proposals, err := q.ListDreamProposalsByRun(ctx, id)
	if err != nil {
		return err
	}
	if reviewed != nil {
		if err := reviewed.verify(ctx, tx, tenant, proposals); err != nil {
			return err
		}
	}
	pending := make(map[uuid.UUID]bool, len(proposals))
	for _, p := range proposals {
		pending[p.ProposalID] = p.Decision == "pending"
	}
	for proposalID := range excluded {
		if !pending[proposalID] {
			return fmt.Errorf("excluded proposal %s is not pending in dream %s", proposalID, id)
		}
	}

	snapshot := make([]rowSnapshot, 0)
	for _, p := range proposals {
		if p.Decision != "pending" {
			continue
		}
		decision := "rejected"
		if action != "reject" && !excluded[p.ProposalID] {
			change, err := e.applyProposal(ctx, tx, q, tenant, watermark, p, embeddingModel, vectors[p.ProposalID])
			if err != nil {
				return fmt.Errorf("apply %s %s: %w", p.ActionType, p.ProposalID, err)
			}
			snapshot = append(snapshot, change...)
			decision = "accepted"
		}
		var reason string
		if reviewed != nil {
			vote := reviewed.votes[p.ProposalID]
			if (vote.Decision == "accept") != (decision == "accepted") {
				return ErrReviewChanged
			}
			reason = vote.Reason
		}
		if err := q.UpdateDreamProposalDecision(ctx, sqlcgen.UpdateDreamProposalDecisionParams{
			DreamRunID: id, ProposalID: p.ProposalID, Decision: decision, CodexReason: reason,
		}); err != nil {
			return err
		}
	}
	var raw []byte
	status = "discarded"
	if action != "reject" {
		status = "applied"
		if action == "partial_accept" || len(excluded) > 0 {
			status = "partial_applied"
		}
		raw, err = json.Marshal(snapshot)
		if err != nil {
			return err
		}
	}
	return q.UpdateDreamRunDecision(ctx, sqlcgen.UpdateDreamRunDecisionParams{
		TenantID: tenant, DreamRunID: id, Status: status, RollbackSnapshot: raw,
	})
}

func (e *Engine) applyProposal(ctx context.Context, tx pgx.Tx, q *sqlcgen.Queries, tenant string, watermark time.Time, p sqlcgen.DreamProposal, embeddingModel string, vector *pgvector.HalfVector) ([]rowSnapshot, error) {
	change := rowSnapshot{Key: rowKey{Table: p.TargetTable, ID: uuid.UUID(p.TargetID.Bytes)}}
	var (
		episode episodeChange
		edge    edgeChange
		rule    ruleChange
		model   modelChange
		pair    pairChange
		payload any
	)
	switch p.ActionType {
	case "dedup_episode", "lifecycle_demote":
		payload = &episode
	case "promote_l1_edge":
		payload = &edge
	case "create_l3_rule":
		payload = &rule
	case "upsert_mental_model":
		payload = &model
	case "update_cooccurrence":
		payload = &pair
	default:
		return nil, fmt.Errorf("unsupported dream action %q", p.ActionType)
	}
	if err := json.Unmarshal(p.AfterState, payload); err != nil {
		return nil, err
	}
	key := &change.Key
	switch payload {
	case &pair:
		*key = rowKey{Table: pairsTable, Scope: pair.Scope, ID: pair.First, Second: pair.Second}
	case &model:
		key.Scope, key.Slug = model.Evidence.Scope, model.TopicSlug
	}
	expected := map[string]string{
		"dedup_episode": episodesTable, "lifecycle_demote": episodesTable,
		"promote_l1_edge": edgesTable, "create_l3_rule": rulesTable,
		"upsert_mental_model": modelsTable, "update_cooccurrence": pairsTable,
	}
	if p.TargetTable != expected[p.ActionType] {
		return nil, fmt.Errorf("unexpected table %q for %s", p.TargetTable, p.ActionType)
	}

	if payload == &edge {
		return promoteEdge(ctx, tx, q, tenant, key.ID, edge, p.BeforeState)
	}

	var err error
	if key.Table != rulesTable || key.ID != uuid.Nil {
		change.Before, err = readRow(ctx, tx, tenant, *key, true)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
	}
	if !snapshotMatches(*key, change.Before, p.BeforeState) {
		return nil, fmt.Errorf("target changed since staging")
	}

	switch payload {
	case &episode:
		err = applyEpisode(ctx, tx, q, tenant, *key, change.Before, episode)
	case &rule:
		key.ID, err = e.applyRule(ctx, tx, q, tenant, key.ID, rule, embeddingModel, vector)
	case &model:
		if key.ID != uuid.Nil {
			if err := store.SaveModelVersion(ctx, tx, tenant, key.ID, "prior", nil); err != nil {
				return nil, err
			}
		}
		key.ID, err = applyModel(ctx, tx, q, tenant, key.ID, watermark, change.Before, model)
		if err == nil {
			err = store.SaveModelVersion(ctx, tx, tenant, key.ID, "dream", &p.DreamRunID)
		}
	case &pair:
		err = applyPair(ctx, tx, tenant, change.Before != nil, pair)
	}
	if err != nil {
		return nil, err
	}
	change.After, err = readRow(ctx, tx, tenant, *key, false)
	return []rowSnapshot{change}, err
}

func applyEpisode(ctx context.Context, tx pgx.Tx, q *sqlcgen.Queries, tenant string, key rowKey, before json.RawMessage, change episodeChange) error {
	var old struct {
		Pinned  bool   `json:"is_pinned"`
		Session string `json:"source_session_id"`
		Scope   string `json:"scope_domain"`
		State   string `json:"lifecycle_state"`
		Summary string `json:"summary_text"`
		Channel string `json:"disclosure_channel"`
		Policy  string `json:"mention_policy"`
		Trust   string `json:"trust_state"`
	}
	if err := json.Unmarshal(before, &old); err != nil {
		return err
	}
	if old.State != "active" && old.State != "deprioritised" {
		return fmt.Errorf("episode cannot be demoted in state %s", old.State)
	}
	if change.TargetState != "deprioritised" && (change.TargetState != "archived" || old.Pinned) {
		return fmt.Errorf("invalid lifecycle target %q", change.TargetState)
	}
	var forgotten bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM forgotten_sessions
		WHERE tenant_id = $1 AND session_id = $2)`, tenant, old.Session).Scan(&forgotten); err != nil {
		return err
	}
	if forgotten {
		return fmt.Errorf("target episode belongs to a forgotten session")
	}
	if change.KeepID != nil {
		var candidate = old
		raw, err := readRow(ctx, tx, tenant, rowKey{Table: episodesTable, ID: *change.KeepID}, true)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(raw, &candidate); err != nil {
			return err
		}
		if old.Pinned || candidate.State != "active" || candidate.Scope != old.Scope ||
			candidate.Channel != old.Channel || candidate.Policy != old.Policy || candidate.Trust != old.Trust ||
			!similar(tokenSet(candidate.Summary), tokenSet(old.Summary)) {
			return fmt.Errorf("canonical episode is no longer eligible")
		}
	}
	return q.UpdateEpisodeLifecycleAndRetention(ctx, sqlcgen.UpdateEpisodeLifecycleAndRetentionParams{
		TenantID: tenant, EpisodeID: key.ID, LifecycleState: sqlcgen.LifecycleStateEnum(change.TargetState), RetentionScore: change.Retention,
	})
}

type evidenceTurn struct {
	ID                      uuid.UUID
	Scope, Session, Content string
}

func lockCleanTurns(ctx context.Context, tx pgx.Tx, tenant, scope string, ids []uuid.UUID) ([]evidenceTurn, error) {
	rows, err := tx.Query(ctx, `SELECT t.turn_id, t.scope_domain, t.session_id, t.clean_content
		FROM conversation_turns t WHERE t.tenant_id = $1 AND t.scope_domain = $2 AND t.turn_id = ANY($3::uuid[])
		AND t.session_kind = 'interactive' AND t.erased_at IS NULL
		AND t.source_trust_tier IN ('user_explicit','user_implicit','assistant_derived')
		AND NOT EXISTS (SELECT 1 FROM forgotten_sessions fs WHERE fs.tenant_id = t.tenant_id AND fs.session_id = t.session_id)
		ORDER BY t.turn_id FOR SHARE OF t`, tenant, scope, ids)
	if err != nil {
		return nil, err
	}
	turns, err := pgx.CollectRows(rows, pgx.RowToStructByPos[evidenceTurn])
	if err != nil {
		return nil, err
	}
	unique := make(map[uuid.UUID]bool, len(ids))
	for _, id := range ids {
		unique[id] = true
	}
	if len(turns) == 0 || len(turns) != len(unique) {
		return nil, fmt.Errorf("source turns are unavailable or tainted")
	}
	return turns, nil
}

func checkSynthesizedEvidence(ctx context.Context, tx pgx.Tx, tenant string, change modelChange) (map[uuid.UUID]sqlcgen.ConversationTurn, error) {
	ev := change.Evidence
	if strings.TrimSpace(change.Title) == "" || strings.TrimSpace(change.TopicSlug) == "" ||
		strings.TrimSpace(change.Markdown) == "" || strings.TrimSpace(ev.Scope) == "" {
		return nil, errors.New("synthesized mental model missing required fields")
	}
	if len(ev.Turns) == 0 && len(ev.Episodes) == 0 && len(ev.Events) == 0 && len(change.EdgeIDs) == 0 {
		return nil, errors.New("synthesized mental model has no source evidence")
	}
	byID := make(map[uuid.UUID]sqlcgen.ConversationTurn)
	if len(ev.Turns) > 0 {
		turns, err := lockCleanTurns(ctx, tx, tenant, ev.Scope, ev.Turns)
		if err != nil {
			return nil, err
		}
		for _, t := range turns {
			byID[t.ID] = sqlcgen.ConversationTurn{SessionID: t.Session, CleanContent: t.Content}
		}
	}
	if len(ev.Episodes) > 0 {
		unique := make(map[uuid.UUID]bool, len(ev.Episodes))
		for _, id := range ev.Episodes {
			unique[id] = true
		}
		rows, err := tx.Query(ctx, `SELECT episode_id FROM memory_episodes e
			WHERE tenant_id = $1 AND scope_domain = $2 AND episode_id = ANY($3::uuid[])
			AND lifecycle_state IN ('active','deprioritised') AND trust_state IN ('verified','corroborated')
			AND source_trust_tier IN ('user_explicit','user_implicit','assistant_derived')
			AND disclosure_channel = 'explicit' AND mention_policy = 'proactive_ok'
			AND NOT EXISTS (SELECT 1 FROM forgotten_sessions fs WHERE fs.tenant_id = e.tenant_id AND fs.session_id = e.source_session_id)
			ORDER BY episode_id FOR SHARE OF e`, tenant, ev.Scope, ev.Episodes)
		if err != nil {
			return nil, err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		if err != nil {
			return nil, err
		}
		if len(ids) != len(unique) {
			return nil, errors.New("source episodes are unavailable or tainted")
		}
	}
	if len(ev.Events) > 0 {
		unique := make(map[uuid.UUID]bool, len(ev.Events))
		for _, id := range ev.Events {
			unique[id] = true
		}
		rows, err := tx.Query(ctx, `SELECT event_id FROM experience_events e
			WHERE tenant_id = $1 AND scope_domain = $2 AND event_id = ANY($3::uuid[])
			AND NOT EXISTS (SELECT 1 FROM forgotten_sessions fs WHERE fs.tenant_id = e.tenant_id AND fs.session_id = e.source_session_id)
			ORDER BY event_id FOR SHARE OF e`, tenant, ev.Scope, ev.Events)
		if err != nil {
			return nil, err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		if err != nil {
			return nil, err
		}
		if len(ids) != len(unique) {
			return nil, errors.New("source events are unavailable or forgotten")
		}
	}
	blocked, err := tombstonedTexts(ctx, tx, tenant, ev.Scope, []string{change.Title, change.Markdown})
	if err != nil {
		return nil, err
	}
	if blocked {
		return nil, errors.New("synthesized mental model matches a memory tombstone")
	}
	return byID, nil
}

func checkEvidence(ctx context.Context, tx pgx.Tx, tenant string, ev evidence) error {
	_, err := checkedEvidenceTurns(ctx, tx, tenant, ev)
	return err
}

func checkedEvidenceTurns(ctx context.Context, tx pgx.Tx, tenant string, ev evidence) (map[uuid.UUID]sqlcgen.ConversationTurn, error) {
	turns, err := lockCleanTurns(ctx, tx, tenant, ev.Scope, ev.Turns)
	if err != nil {
		return nil, err
	}
	byID := make(map[uuid.UUID]sqlcgen.ConversationTurn, len(turns))
	for _, t := range turns {
		byID[t.ID] = sqlcgen.ConversationTurn{SessionID: t.Session, CleanContent: t.Content}
	}
	if len(ev.Quotes) == 0 || len(verifiedQuotes(ev.Quotes, byID)) != len(ev.Quotes) {
		return nil, fmt.Errorf("staged quotes no longer match their source turns")
	}
	blocked, err := tombstonedEvidence(ctx, tx, tenant, ev)
	if err != nil {
		return nil, err
	}
	if blocked {
		return nil, fmt.Errorf("staged evidence matches a memory tombstone")
	}
	if len(ev.Episodes) > 0 {
		rows, err := tx.Query(ctx, `SELECT episode_id FROM memory_episodes e
			WHERE tenant_id = $1 AND scope_domain = $2 AND episode_id = ANY($3::uuid[])
			AND lifecycle_state <> 'forgotten' AND trust_state IN ('verified','corroborated')
			AND source_trust_tier IN ('user_explicit','user_implicit','assistant_derived')
			AND disclosure_channel = 'explicit' AND mention_policy = 'proactive_ok'
			AND cardinality(source_turn_ids) > 0 AND source_turn_ids <@ $4::uuid[]
			AND NOT EXISTS (SELECT 1 FROM forgotten_sessions fs WHERE fs.tenant_id = e.tenant_id AND fs.session_id = e.source_session_id)
			ORDER BY episode_id FOR SHARE OF e`, tenant, ev.Scope, ev.Episodes, ev.Turns)
		if err != nil {
			return nil, err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		if err != nil {
			return nil, err
		}
		if len(ids) != len(ev.Episodes) {
			return nil, fmt.Errorf("source episodes are unavailable or tainted")
		}
	}
	return byID, nil
}

func applyPair(ctx context.Context, tx pgx.Tx, tenant string, existed bool, change pairChange) error {
	turns, err := lockCleanTurns(ctx, tx, tenant, change.Scope, change.Turns)
	if err != nil {
		return err
	}
	for _, t := range turns {
		if !slices.Contains(change.Sessions, t.Session) {
			return fmt.Errorf("co-occurrence session changed")
		}
	}
	rows, err := tx.Query(ctx, `SELECT entity_id FROM kg_entities WHERE tenant_id = $1 AND scope_domain = $2
		AND entity_id = ANY($3::uuid[]) FOR SHARE`, tenant, change.Scope, []uuid.UUID{change.First, change.Second})
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return err
	}
	if len(ids) != 2 {
		return fmt.Errorf("co-occurring entities are unavailable")
	}
	args := []any{tenant, change.Scope, change.First, change.Second, change.Count, change.Last}
	if existed {
		_, err = tx.Exec(ctx, `UPDATE kg_entity_cooccurrences SET cooccurrence_count = $5, last_cooccurred_at = $6
			WHERE tenant_id = $1 AND scope_domain = $2 AND entity_id_1 = $3 AND entity_id_2 = $4`, args...)
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO kg_entity_cooccurrences
		(tenant_id, scope_domain, entity_id_1, entity_id_2, cooccurrence_count, last_cooccurred_at)
		VALUES ($1, $2, $3, $4, $5, $6)`, args...)
	return err
}

func (e *Engine) applyRule(ctx context.Context, tx pgx.Tx, q *sqlcgen.Queries, tenant string, id uuid.UUID, change ruleChange, embeddingModel string, vector *pgvector.HalfVector) (uuid.UUID, error) {
	if err := checkEvidence(ctx, tx, tenant, change.Evidence); err != nil {
		return id, err
	}
	if !change.Blessed && change.Recurrence < e.gate.minRecurrence || change.Score < e.gate.minScore {
		return id, fmt.Errorf("rule does not meet promotion requirements")
	}
	if id == uuid.Nil {
		var exists bool
		err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM experience_rules WHERE tenant_id = $1 AND scope_domain = $2
			AND rule_kind = $3 AND title = $4 AND guidance_body = $5 AND superseded_by_id IS NULL
			AND COALESCE(abandoned_approach, '') = $6 AND COALESCE(failure_reason, '') = $7)`,
			tenant, change.Evidence.Scope, change.RuleKind, change.Title, change.Guidance, change.Abandoned, change.Failure).Scan(&exists)
		if err != nil {
			return id, err
		}
		if exists {
			return id, fmt.Errorf("equivalent rule appeared since staging")
		}
		boundary, err := json.Marshal(change.ActionBoundary)
		if err != nil {
			return id, err
		}
		id, err = q.InsertExperienceRule(ctx, sqlcgen.InsertExperienceRuleParams{
			TenantID: tenant, ScopeDomain: change.Evidence.Scope, RuleKind: change.RuleKind, Title: change.Title,
			TriggerCondition: change.Trigger, GuidanceBody: change.Guidance, ActionBoundary: boundary,
			AbandonedApproach: optionalText(change.Abandoned), FailureReason: optionalText(change.Failure),
			WorkingAlternative: optionalText(change.Alternative), RecurrenceSessions: int32(change.Recurrence),
			IsUserBlessed: change.Blessed, TrustState: "candidate", EvidenceSessionIds: change.Sessions,
			EvidenceTurnIds: change.Turns, EmbeddingModel: embeddingModel, EmbeddingDim: ruleEmbeddingDim, Embedding: vector,
		})
		if err != nil {
			return id, err
		}
	}
	_, err := tx.Exec(ctx, `UPDATE experience_rules SET trust_state = 'verified', approved_at = now(),
		evidence_session_ids = $3, evidence_turn_ids = $4, recurrence_sessions = $5
		WHERE tenant_id = $1 AND rule_id = $2`, tenant, id, change.Sessions, change.Turns, change.Recurrence)
	return id, err
}

func applyModel(ctx context.Context, tx pgx.Tx, q *sqlcgen.Queries, tenant string, id uuid.UUID, watermark time.Time, before json.RawMessage, change modelChange) (uuid.UUID, error) {
	var byTurn map[uuid.UUID]sqlcgen.ConversationTurn
	var err error
	if change.Evidence.SummaryDigest != "" {
		if id != uuid.Nil {
			return id, errors.New("summary review cannot replace a model")
		}
		err = checkSummaries(ctx, tx, tenant, change)
	} else if change.Evidence.Synthesized {
		byTurn, err = checkSynthesizedEvidence(ctx, tx, tenant, change)
	} else {
		byTurn, err = checkedEvidenceTurns(ctx, tx, tenant, change.Evidence)
	}
	if err != nil {
		return id, err
	}
	// Older staged drafts have quotes but no explicit lineage fields.
	sessions, turns := quoteLineage(change.Evidence.Quotes, byTurn)
	sessions = append(sessions, change.EvidenceSessionIDs...)
	turns = append(turns, change.EvidenceTurnIDs...)
	var standaloneSessions []string
	if change.Evidence.Synthesized {
		standaloneSessions = change.EvidenceSessionIDs
	}
	eligible, err := priorModelEdges(ctx, tx, tenant, change.Evidence.Scope, change.EdgeIDs, standaloneSessions)
	if err != nil {
		return id, err
	}
	if len(eligible) != len(change.EdgeIDs) {
		return id, fmt.Errorf("source edge lineage changed")
	}
	if id == uuid.Nil {
		sessions, turns = normalizeLineage(sessions, turns)
		// A concurrent insertion must not replace an unreviewed prior page.
		err := tx.QueryRow(ctx, `INSERT INTO mental_models
			(tenant_id, scope_domain, topic_slug, title, markdown_content, source_edge_ids, evidence_count, watermark_ts, is_pinned_briefing,
			 evidence_session_ids, evidence_turn_ids)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) RETURNING model_page_id`,
			tenant, change.Evidence.Scope, change.TopicSlug, change.Title, change.Markdown,
			change.EdgeIDs, change.EvidenceCount, watermark, change.Pinned, sessions, turns).Scan(&id)
		return id, err
	}
	var prior struct {
		Markdown string      `json:"markdown_content"`
		Sessions []string    `json:"evidence_session_ids"`
		Turns    []uuid.UUID `json:"evidence_turn_ids"`
	}
	if err := json.Unmarshal(before, &prior); err != nil {
		return id, err
	}
	if retained, ok := retainModel(prior.Markdown, change.Markdown); !ok || retained != change.Markdown {
		return id, fmt.Errorf("reviewed mental model draft loses prior entries")
	}
	sessions, turns = normalizeLineage(append(sessions, prior.Sessions...), append(turns, prior.Turns...))
	page, err := q.UpsertMentalModel(ctx, sqlcgen.UpsertMentalModelParams{
		TenantID: tenant, ScopeDomain: change.Evidence.Scope, TopicSlug: change.TopicSlug, Title: change.Title,
		MarkdownContent: change.Markdown, SourceEdgeIds: change.EdgeIDs, EvidenceCount: change.EvidenceCount,
		WatermarkTs: timestamp(watermark), IsPinnedBriefing: change.Pinned,
		EvidenceSessionIds: sessions, EvidenceTurnIds: turns,
	})
	return page.ModelPageID, err
}

func (e *Engine) Rollback(ctx context.Context, dreamRunID string) error {
	if e == nil || e.pool == nil {
		return errDreamDBUnavailable
	}
	return e.RollbackForTenant(ctx, "", dreamRunID)
}

func (e *Engine) RollbackForTenant(ctx context.Context, tenantID, dreamRunID string) error {
	if e == nil || e.pool == nil {
		return errDreamDBUnavailable
	}
	id, err := uuid.Parse(dreamRunID)
	if err != nil {
		return err
	}
	tenant := tenantOrDefault(tenantID, e.tenantID)
	return store.WithTx(ctx, e.pool, func(tx pgx.Tx, q *sqlcgen.Queries) error {
		status, raw, _, err := lockRun(ctx, tx, tenant, id)
		if err != nil {
			return err
		}
		if status == "rolled_back" {
			return nil
		}
		if status != "applied" && status != "partial_applied" {
			return fmt.Errorf("dream %s cannot be rolled back in status %q", id, status)
		}
		var snapshots []rowSnapshot
		if err := json.Unmarshal(raw, &snapshots); err != nil || snapshots == nil {
			return fmt.Errorf("invalid rollback snapshot for dream %s", id)
		}
		for i := len(snapshots) - 1; i >= 0; i-- {
			snap := snapshots[i]
			current, err := readRow(ctx, tx, tenant, snap.Key, true)
			if err != nil {
				return err
			}
			if !snapshotMatches(snap.Key, current, snap.After) {
				return fmt.Errorf("cannot roll back %s %s after a subsequent change", snap.Key.Table, snap.Key.ID)
			}
			if err := restoreRow(ctx, tx, q, tenant, snap); err != nil {
				return fmt.Errorf("restore %s %s: %w", snap.Key.Table, snap.Key.ID, err)
			}
		}
		return q.MarkDreamRunRolledBack(ctx, sqlcgen.MarkDreamRunRolledBackParams{TenantID: tenant, DreamRunID: id})
	})
}

func restoreRow(ctx context.Context, tx pgx.Tx, q *sqlcgen.Queries, tenant string, snap rowSnapshot) error {
	key := snap.Key
	if len(snap.Before) == 0 {
		switch key.Table {
		case rulesTable:
			return q.DeleteExperienceRuleByID(ctx, sqlcgen.DeleteExperienceRuleByIDParams{TenantID: tenant, RuleID: key.ID})
		case modelsTable:
			return q.DeleteMentalModelByID(ctx, sqlcgen.DeleteMentalModelByIDParams{TenantID: tenant, ModelPageID: key.ID})
		case pairsTable:
			_, err := tx.Exec(ctx, `DELETE FROM kg_entity_cooccurrences WHERE tenant_id = $1
				AND scope_domain = $2 AND entity_id_1 = $3 AND entity_id_2 = $4`, tenant, key.Scope, key.ID, key.Second)
			return err
		default:
			return fmt.Errorf("unsupported created row %s", key.Table)
		}
	}

	switch key.Table {
	case episodesTable:
		var prior sqlcgen.RestoreEpisodeStateParams
		if err := json.Unmarshal(snap.Before, &prior); err != nil {
			return err
		}
		return q.RestoreEpisodeState(ctx, prior)
	case edgesTable:
		// The generated restore reconstructs the range. Restore the exact
		// original range instead, including its lower-bound inclusivity.
		_, err := tx.Exec(ctx, `UPDATE kg_edges t SET trust_state = prior.trust_state, conflict_flag = prior.conflict_flag,
			system_period = prior.system_period, valid_period = prior.valid_period,
			superseded_by_edge_id = prior.superseded_by_edge_id FROM jsonb_populate_record(NULL::kg_edges, $3) prior
			WHERE t.tenant_id = $1 AND t.edge_id = $2`, tenant, key.ID, snap.Before)
		return err
	case rulesTable:
		var prior struct {
			Trust      sqlcgen.TrustStateEnum `json:"trust_state"`
			Approved   *time.Time             `json:"approved_at"`
			Blessed    bool                   `json:"is_user_blessed"`
			Sessions   []string               `json:"evidence_session_ids"`
			Turns      []uuid.UUID            `json:"evidence_turn_ids"`
			Recurrence int                    `json:"recurrence_sessions"`
		}
		if err := json.Unmarshal(snap.Before, &prior); err != nil {
			return err
		}
		var approved pgtype.Timestamptz
		if prior.Approved != nil {
			approved = timestamp(*prior.Approved)
		}
		if err := q.RestoreExperienceRuleState(ctx, sqlcgen.RestoreExperienceRuleStateParams{
			TenantID: tenant, RuleID: key.ID, TrustState: prior.Trust, ApprovedAt: approved, IsUserBlessed: prior.Blessed,
		}); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE experience_rules SET evidence_session_ids = $3, evidence_turn_ids = $4,
			recurrence_sessions = $5 WHERE tenant_id = $1 AND rule_id = $2`,
			tenant, key.ID, prior.Sessions, prior.Turns, prior.Recurrence)
		return err
	case modelsTable:
		if _, err := tx.Exec(ctx, `DELETE FROM mental_model_versions WHERE model_page_id=$1 AND version_no>($2::jsonb->>'version_no')::int`, key.ID, snap.Before); err != nil {
			return err
		}
		// UpsertMentalModel increments version_no and sets updated_at. Exact
		// rollback restores both values as well as the page content.
		_, err := tx.Exec(ctx, `UPDATE mental_models t SET title = prior.title, markdown_content = prior.markdown_content,
			source_edge_ids = prior.source_edge_ids, evidence_count = prior.evidence_count, watermark_ts = prior.watermark_ts,
			evidence_session_ids = COALESCE(prior.evidence_session_ids, '{}'::text[]),
			evidence_turn_ids = COALESCE(prior.evidence_turn_ids, '{}'::uuid[]),
			version_no = prior.version_no, is_pinned_briefing = prior.is_pinned_briefing, updated_at = prior.updated_at
			FROM jsonb_populate_record(NULL::mental_models, $3) prior
			WHERE t.tenant_id = $1 AND t.model_page_id = $2`, tenant, key.ID, snap.Before)
		return err
	case pairsTable:
		var prior pairChange
		if err := json.Unmarshal(snap.Before, &prior); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE kg_entity_cooccurrences SET cooccurrence_count = $5, last_cooccurred_at = $6
			WHERE tenant_id = $1 AND scope_domain = $2 AND entity_id_1 = $3 AND entity_id_2 = $4`,
			tenant, key.Scope, key.ID, key.Second, prior.Count, prior.Last)
		return err
	default:
		return fmt.Errorf("unsupported rollback target %q", key.Table)
	}
}
