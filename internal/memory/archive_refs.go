package memory

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/pgvector/pgvector-go"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/store"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

func recallBudget(n int) int {
	if n <= 0 {
		return 1500
	}
	return min(n, 1800)
}

// Only explicit, undated lookups may suggest current documents. Never expand
// from a silent hint, and keep the optional lookup inside the recall deadline.
func (r *PGTRetriever) archiveRefs(ctx context.Context, req core.RecallRequest, scopes []string, vector *pgvector.HalfVector) ([]core.ArchiveRef, int, error) {
	topic := strings.TrimSpace(req.QueryText)
	budget := recallBudget(req.BudgetTokens) / 6
	if !req.IncludeArchives || req.Automatic || req.TimeWindow != nil || req.AsOfTime != nil || utf8.RuneCountInString(topic) < 2 || len(topic) > 512 || budget < 32 {
		return nil, 0, nil
	}
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < 30*time.Millisecond {
		return nil, 0, context.DeadlineExceeded
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	var rows []sqlcgen.RecallArchiveRefsRow
	err := store.WithReadOnlyIterativeScanTx(ctx, r.pool, func(q *sqlcgen.Queries) error {
		var err error
		rows, err = q.RecallArchiveRefs(ctx, sqlcgen.RecallArchiveRefsParams{TenantID: req.TenantID, AllowedScopes: scopes, Topic: topic, QVec: vector, EmbeddingModel: embeddingSpace(r.embedder)})
		return err
	})
	if err != nil {
		return nil, 0, err
	}
	var refs []core.ArchiveRef
	cost := 0
	for _, row := range rows {
		title := strings.Join(strings.Fields(row.Title), " ")
		n := core.EstimateTokens(fmt.Sprintf("- %s · v%d · %s · %s\n", row.RecordCode, row.CurrentVersion, row.ScopeDomain, title))
		if row.Semantic {
			n += core.EstimateTokens("（语义相近）")
		}
		if cost+n > budget {
			continue
		}
		refs = append(refs, core.ArchiveRef{Semantic: row.Semantic, RecordCode: row.RecordCode, Version: row.CurrentVersion, ScopeDomain: row.ScopeDomain, Title: title})
		cost += n
	}
	return refs, cost, nil
}

// Re-evaluate on read: a correction, erasure or dossier revision takes effect
// immediately without leaving an unowned, stale copy in a second queue.
func (s *Service) archiveReviews(ctx context.Context, tenant string, scopes []string, topic string, names Participants) ([]core.ArchiveReview, error) {
	topic, _ = s.clean(strings.TrimSpace(topic))
	if len(topic) > 512 {
		return nil, nil
	}
	if _, window := resolveRecallTime(topic, core.RecallRequest{}, time.Now()); window != nil {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Millisecond)
	defer cancel()
	rows, err := sqlcgen.New(s.pool).ArchiveReviewHints(ctx, sqlcgen.ArchiveReviewHintsParams{TenantID: tenant, AllowedScopes: scopes, Topic: topic, ReviewDay: pgtype.Date{Time: time.Now(), Valid: true}})
	if err != nil {
		return nil, err
	}
	var out []core.ArchiveReview
	for _, v := range rows {
		if len(out) == 0 || out[len(out)-1].RecordCode != v.RecordCode {
			out = append(out, core.ArchiveReview{SampleID: v.SampleID, RecordCode: v.RecordCode, ScopeDomain: v.ScopeDomain, Version: v.CurrentVersion, Sessions: v.Sessions, HasLesson: v.HasLesson})
		}
		if topic == "" {
			continue
		}
		r := &out[len(out)-1]
		r.Sources = append(r.Sources, core.ArchiveSource{ID: v.SampleID, Kind: v.SourceKind, OccurredAt: v.OccurredAt.Time.In(time.Local), RecordedAt: v.RecordedAt.Time.In(time.Local), TimeBasis: v.TimeBasis, PredatesVersion: v.PredatesVersion, Excerpt: strings.Join(strings.Fields(names.render(v.Excerpt, v.ScopeDomain)), " ")})
	}
	return out, nil
}
