package memory

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/vitacore/vitacore/internal/core"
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
func (r *PGTRetriever) archiveRefs(ctx context.Context, req core.RecallRequest, scopes []string) ([]core.ArchiveRef, int, error) {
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
	rows, err := sqlcgen.New(r.pool).RecallArchiveRefs(ctx, sqlcgen.RecallArchiveRefsParams{TenantID: req.TenantID, AllowedScopes: scopes, Topic: topic})
	if err != nil {
		return nil, 0, err
	}
	var refs []core.ArchiveRef
	cost := 0
	for _, row := range rows {
		title := strings.Join(strings.Fields(row.Title), " ")
		n := core.EstimateTokens(fmt.Sprintf("- %s · v%d · %s · %s\n", row.RecordCode, row.CurrentVersion, row.ScopeDomain, title))
		if cost+n > budget {
			continue
		}
		refs = append(refs, core.ArchiveRef{RecordCode: row.RecordCode, Version: row.CurrentVersion, ScopeDomain: row.ScopeDomain, Title: title})
		cost += n
	}
	return refs, cost, nil
}
