package dream

import (
	"context"
	"encoding/json"
	"math"

	"github.com/google/uuid"
	"github.com/pgvector/pgvector-go"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

const ruleEmbeddingDim = 1024

// prepareRuleVectors runs before acquiring the tenant's memory writer lock.
func (e *Engine) prepareRuleVectors(ctx context.Context, embedder core.VectorEmbedder, model, tenant string, id uuid.UUID, excluded map[uuid.UUID]bool) (map[uuid.UUID]*pgvector.HalfVector, error) {
	if space := embedder.EmbeddingSpace(); space != "" && space != model {
		return nil, nil
	}
	q := sqlcgen.New(e.pool)
	run, err := q.GetDreamRunByID(ctx, sqlcgen.GetDreamRunByIDParams{TenantID: tenant, DreamRunID: id})
	if err != nil || run.Status != "staged" {
		return nil, err
	}
	proposals, err := q.ListDreamProposalsByRun(ctx, id)
	if err != nil {
		return nil, err
	}
	vectors := make(map[uuid.UUID]*pgvector.HalfVector)
	for _, p := range proposals {
		if p.Decision != "pending" || p.ActionType != "create_l3_rule" || p.TargetTable != rulesTable ||
			p.TargetID.Valid || excluded[p.ProposalID] {
			continue
		}
		var change ruleChange
		if err := json.Unmarshal(p.AfterState, &change); err != nil {
			return nil, err
		}
		vectors[p.ProposalID] = normalizedRuleVector(ctx, embedder, change.Guidance)
	}
	return vectors, ctx.Err()
}

func normalizedRuleVector(ctx context.Context, embedder core.VectorEmbedder, text string) *pgvector.HalfVector {
	values, err := embedder.Embed(ctx, text)
	if err != nil || len(values) != ruleEmbeddingDim {
		return nil
	}
	var sum float64
	for _, value := range values {
		v := float64(value)
		sum += v * v
	}
	if sum == 0 || math.IsInf(sum, 0) || math.IsNaN(sum) {
		return nil
	}
	norm := math.Sqrt(sum)
	normalized := make([]float32, ruleEmbeddingDim)
	for i, value := range values {
		normalized[i] = float32(float64(value) / norm)
	}
	vector := pgvector.NewHalfVector(normalized)
	return &vector
}
