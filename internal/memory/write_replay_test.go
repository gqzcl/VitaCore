package memory

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

// WriteReplay substitutes only the row/edge source for the MCP transport test.
// Each lesson is written once and links form a linear, same-scope chain.
type WriteReplay struct {
	core.MemoryService
	rows  []sqlcgen.HybridRecallRow
	links []correctionEdge
}

func (r *WriteReplay) RecordInsight(_ context.Context, in core.InsightInput) (core.InsightResult, error) {
	id := uuid.New()
	r.rows = append(r.rows, sqlcgen.HybridRecallRow{ItemID: id, ItemKind: "episode", ScopeDomain: in.ScopeDomain, Content: in.Summary,
		SourceSessionID: in.SessionID, TimeStart: timestamp(time.Unix(1700000000+86400*int64(len(r.rows)), 0)), DisclosureChannel: "explicit",
		MentionPolicy: mentionPolicy(in.MentionPolicy), LexicalRank: int32(len(r.rows) + 1), Modulation: 1, IsLesson: in.ThematicScope == "lesson"})
	return core.InsightResult{EpisodeID: id.String(), TrustState: "verified"}, nil
}
func (r *WriteReplay) LinkMemory(_ context.Context, scopes []string, l Link) error {
	if l.Relation != "corrects" || !slices.Contains(scopes, "project") {
		return errors.New("expected project correction")
	}
	from, to := uuid.MustParse(l.From), uuid.MustParse(l.To)
	for i, row := range r.rows {
		if row.ItemID == to {
			r.rows[i].HasCorrection = true
		}
		if row.ItemID == from {
			for _, edge := range r.links {
				if edge.next.ItemID == to {
					r.links = append(r.links, correctionEdge{edge.root, to, row})
				}
			}
			r.links = append(r.links, correctionEdge{to, to, row})
		}
	}
	return nil
}
func (r *WriteReplay) Recall(_ context.Context, req core.RecallRequest) (core.RecallPacket, error) {
	rows := replaceCorrected(append([]sqlcgen.HybridRecallRow(nil), r.rows...), r.links, map[string]bool{})
	p, _ := packRecall(req, req.AllowedScopes, rankRecall(rows, req, false), nil, nil, nil, nil)
	observeRecall(&p, rows, nil, req.BudgetTokens)
	return p, nil
}
