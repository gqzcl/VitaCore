package dream

import (
	"math"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

func ebbinghaus(days float64, recalls int32, importance, arousal float64, contradictions int32) (strength, retention float64) {
	strength = 7 * (1 + 1.5*math.Log1p(float64(max(0, recalls))) + 2.5*importance + arousal) *
		math.Pow(0.5, float64(max(0, contradictions)))
	return strength, math.Exp(-max(0, days) / max(strength, 1))
}

func lifecycleTarget(retention float64, pinned bool) string {
	if retention < 0.08 && !pinned {
		return "archived"
	}
	if retention < 0.25 {
		return "deprioritised"
	}
	return ""
}

func episodeRetention(ep sqlcgen.MemoryEpisode, at time.Time) float64 {
	_, retention := ebbinghaus(at.Sub(ep.LastAccessedAt.Time).Hours()/24, ep.RecallCount,
		float64(ep.ImportanceScore), float64(ep.ArousalScore), ep.ContradictionCnt)
	return retention
}

type promotionGate struct {
	minScore                                   float64
	minRecurrence, minRecall, minUniqueQueries int
}

type ruleMetrics struct {
	evidenceDensity                    float64
	recurrence, recalls, uniqueQueries int
	blessed, clean                     bool
	specificity                        float64
}

func (g promotionGate) evaluate(m ruleMetrics) (float64, bool) {
	recurs := m.recurrence >= g.minRecurrence || m.blessed
	unit := func(v float64) float64 { return min(1, max(0, v)) }
	ratio := func(n, threshold int) float64 { return unit(float64(n) / float64(max(1, threshold))) }

	score := 0.25*unit(m.evidenceDensity) + 0.15*ratio(m.recalls, g.minRecall) +
		0.10*ratio(m.uniqueQueries, g.minUniqueQueries) + 0.10*unit(m.specificity)
	if recurs {
		score += 0.20
	}
	if m.clean {
		score += 0.20
	}
	return score, m.clean && recurs && score >= g.minScore
}

func cleanTier(tier sqlcgen.SourceTrustTierEnum) bool {
	switch core.TrustTier(tier) {
	case core.TrustUserExplicit, core.TrustUserImplicit, core.TrustAssistantDerived:
		return true
	default:
		return false
	}
}

func interactive(turn sqlcgen.ConversationTurn, tenant string, forgotten map[string]bool) bool {
	return turn.TenantID == tenant && turn.SessionKind == "interactive" && !turn.ErasedAt.Valid && !forgotten[turn.SessionID]
}

type quoteRef struct {
	TurnID uuid.UUID `json:"turn_id"`
	Text   string    `json:"text"`
}

// Require a literal substring in the named turn. Evidence from a different
// turn, even when it has identical text, cannot ground the cited claim.
func verifiedQuotes(refs []quoteRef, turns map[uuid.UUID]sqlcgen.ConversationTurn) []quoteRef {
	verified := make([]quoteRef, 0, len(refs))
	seen := make(map[quoteRef]bool)
	for _, ref := range refs {
		turn, exists := turns[ref.TurnID]
		if exists && strings.TrimSpace(ref.Text) != "" && strings.Contains(turn.CleanContent, ref.Text) && !seen[ref] {
			verified = append(verified, ref)
			seen[ref] = true
		}
	}
	return verified
}

const maxPriorEntryLossFraction = 0.25
const modelMergeAttempts = 3

var markdownEntry = regexp.MustCompile(`^\s*(#{1,6}[ \t]+|[-*+][ \t]+|[0-9]+[.)][ \t]+)(\S.*)$`)

func markdownEntries(markdown string) map[string]string {
	entries := make(map[string]string)
	var fence byte
	for _, line := range strings.Split(markdown, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			if fence == 0 {
				fence = trimmed[0]
			} else if fence == trimmed[0] {
				fence = 0
			}
			continue
		}
		if fence != 0 {
			continue
		}
		if m := markdownEntry.FindStringSubmatch(line); m != nil {
			// Ignore marker formatting and whitespace, while preserving qualifiers
			// in the text, including punctuation and case.
			key := strings.Join(strings.Fields(m[2]), " ")
			entries[key] = strings.TrimSpace(line)
		}
	}
	return entries
}

func retainModel(prior, draft string) (string, bool) {
	return mergeModel(prior, draft, func(markdown string, missing []string) string {
		return strings.TrimRight(markdown, "\n") + "\n\n" + strings.Join(missing, "\n") + "\n"
	})
}

func mergeModel(prior, draft string, merge func(string, []string) string) (string, bool) {
	old := markdownEntries(prior)
	if len(old) == 0 {
		return draft, true
	}
	for attempt := 0; attempt <= modelMergeAttempts; attempt++ {
		next := markdownEntries(draft)
		var missing []string
		// Recover original order to preserve the relationship of headings to bullets.
		for _, line := range strings.Split(prior, "\n") {
			line = strings.TrimSpace(line)
			match := markdownEntry.FindStringSubmatch(line)
			if match == nil {
				continue
			}
			key := strings.Join(strings.Fields(match[2]), " ")
			if old[key] == line && next[key] == "" {
				missing = append(missing, line)
				next[key] = line
			}
		}
		if float64(len(missing))/float64(len(old)) <= maxPriorEntryLossFraction {
			return draft, true
		}
		if attempt < modelMergeAttempts {
			draft = merge(draft, missing)
		}
	}
	return draft, false
}

func words(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r) && !unicode.IsMark(r)
	})
}

func tokenSet(text string) map[string]bool {
	result := make(map[string]bool)
	for _, word := range words(text) {
		var previous rune
		for _, r := range word {
			if unicode.Is(unicode.Han, r) && unicode.Is(unicode.Han, previous) {
				result[string([]rune{previous, r})] = true
			}
			previous = r
		}
		result[word] = true
	}
	return result
}

func similar(a, b map[string]bool) bool {
	matches := 0
	for token := range a {
		if b[token] {
			matches++
		}
	}
	union := len(a) + len(b) - matches
	return union > 0 && matches*5 >= union*4
}
