package memory

import (
	"regexp"
	"slices"
	"strings"

	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/insight"
)

// Above the compact Hook replay budget, preserve normal recall ranking.
const compactProgressBudget = 720

var resultCue = regexp.MustCompile(`最终|结论|结果|已验证|测试通过|已解决|已修复`)
var nextCue = regexp.MustCompile(`下一步|后续|待办|待部署|待验证`)

// Never shorten a source before checking disclosure against the original.
// Restrict both selections to the same high-confidence task.
func progressItems(query string, items []core.MemoryItem, scopes []string, budget int) []core.MemoryItem {
	if !eventQuestion.MatchString(query) {
		return nil
	}
	topic := namedEventTopic(core.RecallRequest{QueryText: query})
	if topic.phrase == "" {
		return nil
	}
	project := regexp.MustCompile(topic.phrase)
	var qualifier *regexp.Regexp
	if topic.qualifier != "" {
		qualifier = regexp.MustCompile(topic.qualifier)
	}
	var matched []core.MemoryItem
	for _, m := range items {
		if m.OccurredAt == nil || m.HasCorrection || m.DisclosureChannel != core.ChannelExplicit || m.MentionPolicy != "proactive_ok" ||
			(m.Kind != "episode" && m.Kind != "event") || !slices.Contains(scopes, m.ScopeDomain) || !project.MatchString(strings.ToLower(m.Content)) {
			continue
		}
		if qualifier != nil && !qualifier.MatchString(strings.ToLower(m.Content)) {
			continue
		}
		if resultCue.MatchString(m.Content) || nextCue.MatchString(m.Content) {
			matched = append(matched, m)
		}
	}
	slices.SortStableFunc(matched, func(a, b core.MemoryItem) int { return b.OccurredAt.Compare(*a.OccurredAt) })
	var out []core.MemoryItem
	var anchor core.MemoryItem
	for _, cue := range []*regexp.Regexp{resultCue, nextCue} {
		for _, m := range matched {
			if !cue.MatchString(m.Content) {
				continue
			}
			if len(out) > 0 {
				a := anchor
				if a.ID == m.ID {
					break
				}
				if len(insight.Clusters([]insight.Moment{
					{Source: insight.Source{Scope: a.ScopeDomain, Text: a.Content}, At: *a.OccurredAt},
					{Source: insight.Source{Scope: m.ScopeDomain, Text: m.Content}, At: *m.OccurredAt},
				}, 2)) != 1 {
					continue
				}
			}
			if len(out) == 0 {
				anchor = m
			}
			cost := core.EstimateTokens(m.DatedContent())
			if cost > budget/(2-len(out)) {
				var keep []string
				for _, line := range strings.Split(m.Content, "。") {
					if resultCue.MatchString(line) || nextCue.MatchString(line) {
						keep = append(keep, line)
					}
				}
				excerpt := m
				excerpt.Content = "〔摘录〕" + strings.Join(keep, "。")
				if core.EstimateTokens(excerpt.DatedContent()) < cost {
					m = excerpt
					cost = core.EstimateTokens(m.DatedContent())
				}
			}
			if cost <= budget {
				out = append(out, m)
				budget -= cost
			}
			break
		}
	}
	return out
}
