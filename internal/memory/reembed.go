package memory

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/pgvector/pgvector-go"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/store"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

// Bound the candidate snapshot so dry runs and failed rows do not require offset
// pagination through a changing set. Subsequent runs can process remaining rows.
const reembedTableLimit = 10000

var reembedTables = []string{"episodes", "edges", "rules", "tombstones", "entities", "style_anchors", "kb_records"}

type reembedRow struct {
	id          uuid.UUID
	text, model string
}

func (s *Service) Reembed(ctx context.Context, req core.ReembedRequest) (core.ReembedResult, error) {
	active := embeddingSpace(s.embedder)
	req.TargetModel, req.SourceModel = strings.TrimSpace(req.TargetModel), strings.TrimSpace(req.SourceModel)
	if req.TargetModel == "" {
		req.TargetModel = active
	}
	result := core.ReembedResult{TenantID: s.tenant(req.TenantID), TargetModel: req.TargetModel, DryRun: req.DryRun}
	if req.BatchSize < 0 || req.Limit < 0 {
		return result, errors.New("batch size and limit must be nonnegative")
	}
	if req.BatchSize == 0 {
		req.BatchSize = 25
	}
	// Small transactions limit the row locks held against ingestion and forgetting.
	req.BatchSize = min(req.BatchSize, 25)
	if len(req.Tables) == 0 {
		req.Tables = reembedTables
	}
	for i, table := range req.Tables {
		if !slices.Contains(reembedTables, table) || slices.Contains(req.Tables[:i], table) {
			return result, fmt.Errorf("unknown or duplicate reembed table %q", table)
		}
	}
	if !req.DryRun {
		if s.embedder == nil {
			return result, errors.New("reembed requires an embedder")
		}
		if e, ok := s.embedder.(*HTTPEmbedder); ok && e == nil {
			return result, errors.New("reembed requires an embedder")
		}
		if req.TargetModel != active {
			return result, fmt.Errorf("target embedding space %q differs from configured space %q. Configure the target embedder to prefill or use dry-run to preview", req.TargetModel, active)
		}
	}
	if s.pool == nil {
		return result, errMemoryDB
	}
	return s.runReembed(ctx, sqlcgen.New(s.pool), req, result)
}

func (s *Service) runReembed(ctx context.Context, q sqlcgen.Querier, req core.ReembedRequest, result core.ReembedResult) (core.ReembedResult, error) {
	for _, table := range req.Tables {
		limit := reembedTableLimit
		if req.Limit > 0 {
			limit = min(limit, req.Limit-result.TotalSeen)
		}
		stats := core.ReembedTableStats{Table: table}
		var rows []reembedRow
		var err error
		if limit > 0 {
			rows, err = listReembedRows(ctx, q, table, result.TenantID, req.TargetModel, req.SourceModel, int32(limit))
			if err != nil {
				return result, fmt.Errorf("list %s for reembed: %w", table, err)
			}
			stats.Candidate = len(rows)
		}
		if !req.DryRun {
			for batch := range slices.Chunk(rows, req.BatchSize) {
				if err = s.reembedBatch(ctx, result.TenantID, req.TargetModel, table, batch, &stats); err != nil {
					break
				}
			}
		}
		result.Tables = append(result.Tables, stats)
		result.TotalSeen += stats.Candidate
		result.TotalDone += stats.Updated
		if err != nil {
			return result, fmt.Errorf("reembed %s: %w", table, err)
		}
	}
	return result, nil
}

func listReembedRows(ctx context.Context, q sqlcgen.Querier, table, tenant, target, source string, limit int32) ([]reembedRow, error) {
	var out []reembedRow
	switch table {
	case "episodes":
		rows, err := q.ListEpisodesNeedingEmbedding(ctx, sqlcgen.ListEpisodesNeedingEmbeddingParams{TenantID: tenant, TargetModel: target, SourceModel: source, BatchLimit: limit})
		for _, row := range rows {
			out = append(out, reembedRow{row.EpisodeID, row.SummaryText, row.EmbeddingModel})
		}
		return out, err
	case "edges":
		rows, err := q.ListEdgesNeedingEmbedding(ctx, sqlcgen.ListEdgesNeedingEmbeddingParams{TenantID: tenant, TargetModel: target, SourceModel: source, BatchLimit: limit})
		for _, row := range rows {
			out = append(out, reembedRow{row.EdgeID, row.FactSentence, row.EmbeddingModel})
		}
		return out, err
	case "rules":
		rows, err := q.ListRulesNeedingEmbedding(ctx, sqlcgen.ListRulesNeedingEmbeddingParams{TenantID: tenant, TargetModel: target, SourceModel: source, BatchLimit: limit})
		for _, row := range rows {
			out = append(out, reembedRow{row.RuleID, row.EmbedText, row.EmbeddingModel})
		}
		return out, err
	case "tombstones":
		rows, err := q.ListTombstonesNeedingEmbedding(ctx, sqlcgen.ListTombstonesNeedingEmbeddingParams{TenantID: tenant, TargetModel: target, SourceModel: source, BatchLimit: limit})
		for _, row := range rows {
			out = append(out, reembedRow{row.TombstoneID, row.RejectedClaim, row.EmbeddingModel})
		}
		return out, err
	case "entities":
		rows, err := q.ListEntitiesNeedingEmbedding(ctx, sqlcgen.ListEntitiesNeedingEmbeddingParams{TenantID: tenant, TargetModel: target, SourceModel: source, BatchLimit: limit})
		for _, row := range rows {
			out = append(out, reembedRow{row.EntityID, row.CanonicalName, row.EmbeddingModel})
		}
		return out, err
	case "style_anchors":
		rows, err := q.ListStyleAnchorsNeedingEmbedding(ctx, sqlcgen.ListStyleAnchorsNeedingEmbeddingParams{TenantID: tenant, TargetModel: target, SourceModel: source, BatchLimit: limit})
		for _, row := range rows {
			out = append(out, reembedRow{row.AnchorID, row.EmbedText, row.EmbeddingModel})
		}
		return out, err
	case "kb_records":
		rows, err := q.ListKBRecordsNeedingEmbedding(ctx, sqlcgen.ListKBRecordsNeedingEmbeddingParams{TenantID: tenant, TargetModel: target, SourceModel: source, BatchLimit: limit})
		for _, row := range rows {
			out = append(out, reembedRow{row.RecordID, row.EmbedText, row.EmbeddingModel})
		}
		return out, err
	}
	return nil, fmt.Errorf("unknown reembed table %q", table)
}

// These predicates recheck the snapshot before embedding untrusted content and
// again under a row lock before writing. Table names never come from raw input.
var reembedRowChecks = map[string]string{
	"episodes": `SELECT summary_text, embedding_model, embedding IS NULL OR embedding_dim <> 1024,
		lifecycle_state <> 'forgotten' AND trust_state NOT IN ('quarantined','rejected')
		FROM memory_episodes WHERE tenant_id = $1 AND episode_id = $2`,
	"edges": `SELECT fact_sentence, embedding_model, embedding IS NULL OR embedding_dim <> 1024,
		upper_inf(system_period) AND trust_state NOT IN ('quarantined','rejected')
		FROM kg_edges WHERE tenant_id = $1 AND edge_id = $2`,
	"rules": `SELECT title || ' ' || trigger_condition || ' ' || guidance_body, embedding_model, embedding IS NULL OR embedding_dim <> 1024,
		superseded_by_id IS NULL AND trust_state NOT IN ('quarantined','rejected')
		FROM experience_rules WHERE tenant_id = $1 AND rule_id = $2`,
	"tombstones": `SELECT rejected_claim, COALESCE(embedding_model,''), embedding IS NULL OR COALESCE(embedding_dim,0) <> 1024, true
		FROM memory_tombstones WHERE tenant_id = $1 AND tombstone_id = $2`,
	"entities": `SELECT canonical_name, embedding_model, embedding IS NULL OR embedding_dim <> 1024, true
		FROM kg_entities WHERE tenant_id = $1 AND entity_id = $2`,
	"style_anchors": `SELECT user_utterance || ' ' || assistant_exemplar, embedding_model, embedding IS NULL OR embedding_dim <> 1024, is_active
		FROM style_anchors WHERE tenant_id = $1 AND anchor_id = $2`,
	"kb_records": `SELECT record_code || E'\n' || title || E'\n' || summary || E'\n' || body_markdown, embedding_model, embedding IS NULL OR embedding_dim <> 1024, deleted_at IS NULL AND status <> 'archived'
		FROM kb_records WHERE tenant_id = $1 AND record_id = $2`,
}

func reembedEligible(row pgx.Row, snapshot reembedRow, target string) (bool, error) {
	var text, model string
	var needsVector, eligible bool
	err := row.Scan(&text, &model, &needsVector, &eligible)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return eligible && text == snapshot.text && model == snapshot.model && (needsVector || model != target), err
}

func (s *Service) reembedBatch(ctx context.Context, tenant, target, table string, batch []reembedRow, stats *core.ReembedTableStats) error {
	check := reembedRowChecks[table]
	type pending struct {
		reembedRow
		vector *pgvector.HalfVector
	}
	var updates []pending
	for _, row := range batch {
		eligible, err := reembedEligible(s.pool.QueryRow(ctx, check, tenant, row.id), row, target)
		if err != nil {
			return err
		}
		text, _ := s.clean(row.text)
		if !eligible || strings.TrimSpace(text) == "" {
			stats.Skipped++
			continue
		}
		vector := s.embed(ctx, text)
		if vector == nil {
			stats.Failed++
			if ctx.Err() != nil {
				return ctx.Err()
			}
			continue
		}
		updates = append(updates, pending{row, vector})
	}
	if len(updates) == 0 {
		return nil
	}
	var updated, skipped int
	err := store.WithTx(ctx, s.pool, func(tx pgx.Tx, q *sqlcgen.Queries) error {
		if _, err := tx.Exec(ctx, "SET LOCAL lock_timeout = '2s'"); err != nil {
			return err
		}
		for _, row := range updates {
			eligible, err := reembedEligible(tx.QueryRow(ctx, check+" FOR UPDATE", tenant, row.id), row.reembedRow, target)
			if err != nil {
				return err
			}
			if !eligible {
				skipped++
				continue
			}
			count, err := updateReembedRow(ctx, q, table, tenant, row.id, target, row.vector)
			if err != nil {
				return err
			}
			updated += int(count)
			skipped += 1 - int(count)
		}
		return nil
	})
	if err != nil {
		stats.Failed += len(updates)
		return err
	}
	stats.Updated += updated
	stats.Skipped += skipped
	return nil
}

func updateReembedRow(ctx context.Context, q *sqlcgen.Queries, table, tenant string, id uuid.UUID, model string, vector *pgvector.HalfVector) (int64, error) {
	switch table {
	case "episodes":
		return q.UpdateEpisodeEmbedding(ctx, sqlcgen.UpdateEpisodeEmbeddingParams{TenantID: tenant, EpisodeID: id, EmbeddingModel: model, EmbeddingDim: embeddingDim, Embedding: vector})
	case "edges":
		return q.UpdateEdgeEmbedding(ctx, sqlcgen.UpdateEdgeEmbeddingParams{TenantID: tenant, EdgeID: id, EmbeddingModel: model, EmbeddingDim: embeddingDim, Embedding: vector})
	case "rules":
		return q.UpdateRuleEmbedding(ctx, sqlcgen.UpdateRuleEmbeddingParams{TenantID: tenant, RuleID: id, EmbeddingModel: model, EmbeddingDim: embeddingDim, Embedding: vector})
	case "tombstones":
		return q.UpdateTombstoneEmbedding(ctx, sqlcgen.UpdateTombstoneEmbeddingParams{TenantID: tenant, TombstoneID: id, EmbeddingModel: optionalText(model), EmbeddingDim: pgtype.Int2{Int16: embeddingDim, Valid: true}, Embedding: vector})
	case "entities":
		return q.UpdateEntityEmbedding(ctx, sqlcgen.UpdateEntityEmbeddingParams{TenantID: tenant, EntityID: id, EmbeddingModel: model, EmbeddingDim: embeddingDim, Embedding: vector})
	case "style_anchors":
		return q.UpdateStyleAnchorEmbedding(ctx, sqlcgen.UpdateStyleAnchorEmbeddingParams{TenantID: tenant, AnchorID: id, EmbeddingModel: model, EmbeddingDim: embeddingDim, Embedding: vector})
	case "kb_records":
		return q.UpdateKBRecordEmbedding(ctx, sqlcgen.UpdateKBRecordEmbeddingParams{TenantID: tenant, RecordID: id, EmbeddingModel: model, EmbeddingDim: embeddingDim, Embedding: vector})
	}
	return 0, fmt.Errorf("unknown reembed table %q", table)
}
