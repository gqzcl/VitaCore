package insight

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/vitacore/vitacore/internal/core"
)

type Source struct {
	ID, Session, Scope, Text string
}

type Link struct {
	Cause, Effect string
	Denied        bool
}

var (
	sentenceBreak  = regexp.MustCompile(`[。！!；;\n]+|\.\s+`)
	uncertain      = regexp.MustCompile(`(?i)[?？]|是否|可能|猜测|怀疑|也许|如果|假如|未必|不一定|并非|据说|不确定|并不认为|不是|假设|\b(if|might|may|could|possibly|perhaps|probably|would|unless|not sure|think|believe|whether|why|how)\b`)
	because        = regexp.MustCompile(`^因为([^，,]+)[，,]\s*所以(.+)$`)
	englishBecause = regexp.MustCompile(`(?i)^(.+?)\s+because\s+(.+)$`)
	leads          = regexp.MustCompile(`(?i)^(.+?)(并未导致|没有导致|不会导致|未导致|不导致|导致了?|引发了?|造成了?|\s+(?:(?:did|does|do) not cause|caused|causes|led to|leads to)\s+)(.+)$`)
	negative       = regexp.MustCompile(`(?i)不|没有|未|没能|并非|避免|防止|假设|疑似|并无|无法|否认|\b(no|never|not|cannot|avoid|prevent|suspect|allegedly)\b|n't`)
	conditional    = regexp.MustCompile(`^(?:每次|当|在)([^，,]{2,48}?)(?:时|后)[，,]\s*(?:我(?:们)?(?:都会|会)?)?(.{4,80})$`)
	directive      = regexp.MustCompile(`(?i)^(.{0,60}?)(必须|务必|禁止|不得|严禁|\bmust not\b|\bmust\b|\bnever\b|\balways\b)\s*(.{2,80})$`)
)

type Directive struct {
	Context, Action string
	Forbidden       bool
}

func Directives(text string) []Directive {
	var out []Directive
	for _, sentence := range sentences(text) {
		if uncertain.MatchString(sentence) {
			continue
		}
		match := directive.FindStringSubmatch(strings.TrimSpace(sentence))
		if match == nil || negative.MatchString(match[1]) || negative.MatchString(match[3]) || directive.MatchString(match[3]) {
			continue
		}
		entry := Directive{Context: strings.TrimSpace(match[1]), Action: strings.TrimSpace(match[3])}
		switch Key(match[2]) {
		case "禁止", "不得", "严禁", "must not", "never":
			entry.Forbidden = true
		}
		if entry.Action != "" {
			out = append(out, entry)
		}
		if len(out) == 4 {
			break
		}
	}
	return out
}

func Key(text string) string {
	return strings.ToLower(strings.Join(strings.Fields(text), " "))
}

func parseLink(text string) (Link, bool) {
	var link Link
	if match := because.FindStringSubmatch(text); match != nil {
		link.Cause, link.Effect = match[1], match[2]
	} else if match := englishBecause.FindStringSubmatch(text); match != nil {
		link.Cause, link.Effect = match[2], match[1]
	} else if match := leads.FindStringSubmatch(text); match != nil {
		link.Cause, link.Effect, link.Denied = match[1], match[3], negative.MatchString(match[2])
	} else {
		return link, false
	}
	link.Cause = strings.TrimSpace(link.Cause)
	link.Effect = strings.TrimSpace(link.Effect)
	for _, value := range []string{link.Cause, link.Effect} {
		if utf8.RuneCountInString(value) < 2 || utf8.RuneCountInString(value) > 80 || negative.MatchString(value) ||
			strings.ContainsAny(value, "，,：:「」“”\"") || leads.MatchString(value) || strings.Contains(value, "因为") {
			return Link{}, false
		}
	}
	return link, Key(link.Cause) != Key(link.Effect)
}

func sentences(text string) []string {
	if len(text) > 4096 {
		return nil
	}
	return sentenceBreak.Split(strings.TrimSuffix(strings.TrimSpace(text), "."), -1)
}

func Links(text string) []Link {
	var links []Link
	for _, sentence := range sentences(text) {
		if uncertain.MatchString(sentence) {
			continue
		}
		if link, ok := parseLink(strings.TrimSpace(sentence)); ok && !slices.Contains(links, link) {
			links = append(links, link)
			if len(links) == 4 {
				break
			}
		}
	}
	return links
}

type pattern struct {
	scope, kind, key string
}

type support struct {
	label    string
	sessions map[string]bool
	ids      []string
	contexts []string
}

func Observe(sources []Source) []core.Observation {
	groups := make(map[pattern]*support)
	var order []pattern
	for _, source := range sources {
		if strings.TrimSpace(source.Session) == "" || source.ID == "" {
			continue
		}
		for _, sentence := range sentences(source.Text) {
			sentence = strings.TrimSpace(sentence)
			if uncertain.MatchString(sentence) || utf8.RuneCountInString(sentence) > 160 || utf8.RuneCountInString(sentence) < 4 {
				continue
			}
			kind, label, context := "重复表述", sentence, ""
			if link, ok := parseLink(sentence); ok {
				if link.Denied {
					continue
				}
				kind, label, context = "记录了相同结果", link.Effect, link.Cause
			} else if match := conditional.FindStringSubmatch(sentence); match != nil {
				kind, label, context = "提到相同做法", match[2], match[1]
			}
			key := pattern{source.Scope, kind, Key(label)}
			group := groups[key]
			if group == nil {
				group = &support{label: label, sessions: make(map[string]bool)}
				groups[key] = group
				order = append(order, key)
			}
			if group.sessions[source.Session] || len(group.ids) >= 6 {
				continue
			}
			group.sessions[source.Session] = true
			group.ids = append(group.ids, source.ID)
			if context != "" && !slices.Contains(group.contexts, context) && len(group.contexts) < 3 {
				group.contexts = append(group.contexts, context)
			}
		}
	}
	var out []core.Observation
	for _, key := range order {
		group := groups[key]
		if len(group.ids) < 2 {
			continue
		}
		summary := fmt.Sprintf("%d 个不同会话%s「%s」", len(group.ids), key.kind, group.label)
		if len(group.contexts) > 0 {
			summary += "，相关情境：" + strings.Join(group.contexts, "、")
		}
		out = append(out, core.Observation{Scope: key.scope, Summary: summary, EvidenceIDs: group.ids})
		if len(out) == 4 {
			break
		}
	}
	return out
}
