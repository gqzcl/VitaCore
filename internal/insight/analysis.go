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
	sentenceBreak     = regexp.MustCompile(`[。！!；;\n]+|\.\s+`)
	uncertain         = regexp.MustCompile(`(?i)[?？]|是否|可能|猜测|猜想|推测|怀疑|也许|或许|大概|似乎|好像|貌似|估计|恐怕|兴许|多半|说不定|难说|看起来|看上去|疑似|大概率|小概率|待确认|待验证|未证实|尚未证实|如果|假如|假设|若是|要是|万一|倘若|未必|不一定|并非|绝非|据说|据称|听说|传闻|网传|不确定|并不认为|不是|为什么|为何|怎么|难道|请问|是不是|有没有|会不会|能不能|吗|呢|吧\s*$|\b(if|might|may|could|possibly|perhaps|probably|would|should|unless|not sure|unsure|uncertain|think|believe|guess|suppose|assume|suspect|seem|seems|seemed|appear|appears|likely|unlikely|maybe|presumably|apparently|allegedly|rumor|rumour|doubt|whether|why|how)\b|^\s*(?:is|are|was|were|do|does|did|can|could|will|would|has|have|had|what|which|who|when|where)\b`)
	causalAttribution = regexp.MustCompile(`(?i)觉得|认为|以为|感觉|据悉|据报道|据反映|据反馈|声称|宣称|自称|号称|转述|引用|原话|写道|写着|(?:他|她|它|对方|别人|有人|同事|用户|客户|文档|报告|日志|文章|新闻|作者|老师|朋友|群里|网上|上面|原文|消息|媒体)(?:曾|曾经|还|也|都|一直)?(?:说|称|讲|表示|指出|提到|提及|反映|反馈)|\b(said|says|saying|told|claimed|claims|alleged|alleges|quoted|quotes|wrote|writes|stated|states|reportedly|according to|heard that|rumored|rumoured)\b`)
	because           = regexp.MustCompile(`^因为([^，,]+)[，,]\s*所以(.+)$`)
	whyBecause        = regexp.MustCompile(`^([^，,]{0,24}?)之所以([^，,]+?)[，,]?\s*是因为(.+)$`)
	dueTo             = regexp.MustCompile(`^由于([^，,]+)[，,]\s*(?:(?:所以|因此|因而|导致了?|引发了?|造成了?)\s*)?(.+)$`)
	therefore         = regexp.MustCompile(`^([^，,]+)[，,]\s*因此(?:(?:导致了?|引发了?|造成了?)\s*)?(.+)$`)
	englishBecause    = regexp.MustCompile(`(?i)^(.+?)\s+because\s+(.+)$`)
	leads             = regexp.MustCompile(`(?i)^(.+?)((?:并没有|并不会|并未|没有|不会|未能|未|不)?(?:导致|引发|造成)了?|\s+(?:(?:did|does|do) not (?:cause|lead to)|caused|causes|led to|leads to)\s+)(.+)$`)
	nestedCausal      = regexp.MustCompile(`(?i)因为|所以|之所以|由于|因此|因而|导致|引发|造成|\b(because|therefore|caused|causes|led to|leads to)\b`)
	sequenceConnector = regexp.MustCompile(`然后|^(?:接着|紧接着)`)
	negative          = regexp.MustCompile(`(?i)不|没有|没能|没法|还没|未|并未|未能|未曾|并非|绝非|避免|防止|阻止|杜绝|免得|以免|假设|疑似|并无|无法|无需|毫无|无证据|否认|排除|\b(no|never|not|cannot|avoid|prevent|suspect|allegedly|deny|denied|denies|rule out|ruled out)\b|n't`)
	conditional       = regexp.MustCompile(`^(?:每次|当|在)([^，,]{2,48}?)(?:时|后)[，,]\s*(?:我(?:们)?(?:都会|会)?)?(.{4,80})$`)
	directive         = regexp.MustCompile(`(?i)^(.{0,60}?)(必须|务必|禁止|不得|严禁|\bmust not\b|\bmust\b|\bnever\b|\balways\b)\s*(.{2,80})$`)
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

func isStandardUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := 0; i < 36; i++ {
		c := s[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
				return false
			}
		}
	}
	return true
}

// SessionKey normalizes standard turn-scoped Codex session IDs
// ("codex:<threadUUID>:<turnUUID>") to their thread key ("codex:<threadUUID>"),
// returning non-standard IDs verbatim.
func SessionKey(id string) string {
	rest, ok := strings.CutPrefix(id, "codex:")
	if !ok {
		return id
	}
	thread, turn, ok := strings.Cut(rest, ":")
	if !ok || !isStandardUUID(thread) || !isStandardUUID(turn) {
		return id
	}
	return "codex:" + strings.ToLower(thread)
}

func isASCIILetter(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
}

func quoteCloser(r rune) rune {
	switch r {
	case '“':
		return '”'
	case '‘':
		return '’'
	case '「':
		return '」'
	case '『':
		return '』'
	case '《':
		return '》'
	case '"', '`', '\'':
		return r
	default:
		return 0
	}
}

func maskQuoted(text string) string {
	var cleaned strings.Builder
	for i, line := range strings.Split(text, "\n") {
		if i > 0 {
			cleaned.WriteByte('\n')
		}
		if strings.HasPrefix(strings.TrimSpace(line), ">") {
			cleaned.WriteByte(0)
			continue
		}
		cleaned.WriteString(line)
	}
	runes := []rune(cleaned.String())
	var out strings.Builder
	out.Grow(len(text))
	var closing rune
	for i, r := range runes {
		if closing != 0 {
			if r == closing {
				if r == '\'' && i > 0 && i+1 < len(runes) && isASCIILetter(runes[i-1]) && isASCIILetter(runes[i+1]) {
					continue
				}
				closing = 0
			}
			continue
		}
		if closer := quoteCloser(r); closer != 0 {
			if r == '\'' && i > 0 && i+1 < len(runes) && isASCIILetter(runes[i-1]) && isASCIILetter(runes[i+1]) {
				out.WriteRune(r)
				continue
			}
			closing = closer
			out.WriteByte(0)
			continue
		}
		out.WriteRune(r)
	}
	return out.String()
}

func hasOuterSingleQuote(s string) bool {
	runes := []rune(s)
	for i, r := range runes {
		if r == '\'' && !(i > 0 && i+1 < len(runes) && isASCIILetter(runes[i-1]) && isASCIILetter(runes[i+1])) {
			return true
		}
	}
	return false
}

func parseLink(text string) (Link, bool) {
	if causalAttribution.MatchString(text) {
		return Link{}, false
	}
	var link Link
	if match := because.FindStringSubmatch(text); match != nil {
		link.Cause, link.Effect = match[1], match[2]
	} else if match := whyBecause.FindStringSubmatch(text); match != nil {
		link.Effect, link.Cause = match[1]+match[2], match[3]
	} else if match := dueTo.FindStringSubmatch(text); match != nil {
		link.Cause, link.Effect = match[1], match[2]
	} else if match := therefore.FindStringSubmatch(text); match != nil {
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
			strings.ContainsAny(value, "，,：:「」『』“”‘’\"`《》") || hasOuterSingleQuote(value) ||
			leads.MatchString(value) || nestedCausal.MatchString(value) || sequenceConnector.MatchString(value) {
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

func unquotedSentences(text string) []string {
	if len(text) > 4096 {
		return nil
	}
	var out []string
	for _, sentence := range sentences(maskQuoted(text)) {
		if strings.IndexByte(sentence, 0) >= 0 {
			continue
		}
		out = append(out, sentence)
	}
	return out
}

func Links(text string) []Link {
	var links []Link
	for _, sentence := range unquotedSentences(text) {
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

var taskHeading = regexp.MustCompile(`(?i)^[a-z][a-z0-9_-]*[一-龥]{2,8}\s*#\d+$`)

func Observe(sources []Source) []core.Observation {
	groups := make(map[pattern]*support)
	var order []pattern
	for _, source := range sources {
		if strings.TrimSpace(source.Session) == "" || source.ID == "" {
			continue
		}
		session := SessionKey(source.Session)
		for _, sentence := range unquotedSentences(source.Text) {
			sentence = strings.TrimSpace(sentence)
			if taskHeading.MatchString(sentence) || uncertain.MatchString(sentence) || utf8.RuneCountInString(sentence) > 160 || utf8.RuneCountInString(sentence) < 4 {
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
			if group.sessions[session] || len(group.ids) >= 6 {
				continue
			}
			group.sessions[session] = true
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
