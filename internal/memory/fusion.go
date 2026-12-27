package memory

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

func reciprocalRank(rank int32, weight float64) float64 {
	if rank <= 0 {
		return 0
	}
	return weight / (60 + float64(rank))
}

func rankRecall(rows []sqlcgen.HybridRecallRow, req core.RecallRequest, semantic bool) []core.MemoryItem {
	return rankRecallWithPatterns(rows, req, semantic, nil)
}

func rankRecallWithPatterns(rows []sqlcgen.HybridRecallRow, req core.RecallRequest, semantic bool, patterns []string) []core.MemoryItem {
	var project, qualifier *regexp.Regexp
	var exact map[string]bool
	if len(patterns) == 2 {
		project, qualifier = regexp.MustCompile(patterns[0]), regexp.MustCompile(patterns[1])
		exact = make(map[string]bool)
	}
	episodeLex, factLex, graph := 0.45, 0.25, 0.30
	if semantic {
		episodeLex, factLex, graph = 0.20, 0.20, 0.25
	}
	items := make([]core.MemoryItem, 0, len(rows))
	for _, row := range rows {
		if row.TemporalRank > 0 {
			row.Modulation = 1
		}
		lexical, vector := episodeLex, 0.35
		if row.ItemKind == "fact" {
			lexical, vector = factLex, 0.20
		}
		rrf := reciprocalRank(row.LexicalRank, lexical) + reciprocalRank(row.SemanticRank, vector) +
			reciprocalRank(row.GraphRank, graph) + reciprocalRank(row.TemporalRank, 1)
		item := core.MemoryItem{ID: row.ItemID.String(), Kind: row.ItemKind, IsLesson: row.IsLesson, HasCorrection: row.HasCorrection && req.AsOfTime == nil, Content: row.Content, ScopeDomain: row.ScopeDomain,
			DisclosureChannel: core.DisclosureChannel(row.DisclosureChannel), MentionPolicy: string(row.MentionPolicy), Score: rrf * row.Modulation}
		if req.Trace {
			item.Trace = &core.RecallTrace{LexicalRank: row.LexicalRank, SemanticRank: row.SemanticRank,
				GraphRank: row.GraphRank, TemporalRank: row.TemporalRank, RRF: rrf, Modulation: row.Modulation}
		}
		if window := req.TimeWindow; window != nil || req.AccessTrack == "mcp" || req.Automatic {
			loc := time.Local
			if req.QueryTimestamp != nil {
				loc = req.QueryTimestamp.Location()
			}
			if window != nil {
				loc = window.Start.Location()
			}
			local := func(value pgtype.Timestamptz) *time.Time {
				if !value.Valid {
					return nil
				}
				stamp := value.Time.In(loc)
				return &stamp
			}
			if item.Kind == "episode" || item.Kind == "impression" {
				item.OccurredAt = local(row.TimeStart)
			} else {
				item.ValidFrom, item.ValidTo = local(row.TimeStart), local(row.TimeEnd)
			}
		}
		if exact != nil {
			body := strings.ToLower(item.Content)
			exact[item.ID] = project.MatchString(body) && qualifier.MatchString(body)
		}
		items = append(items, item)
	}
	slices.SortFunc(items, func(left, right core.MemoryItem) int {
		if left.HasCorrection != right.HasCorrection {
			if left.HasCorrection {
				return 1
			}
			return -1
		}
		// Preserve the lexical preference through vector/graph fusion. Never
		// override the correction boundary or change the disclosure policy.
		if exact[left.ID] != exact[right.ID] {
			if exact[left.ID] {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(right.Score, left.Score), cmp.Compare(left.ID, right.ID))
	})
	return items[:min(len(items), 60)]
}
