package dream

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/insight"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

func isUserTurn(turn sqlcgen.ConversationTurn) bool {
	role := strings.ToLower(strings.TrimSpace(turn.Role))
	return role == "" || role == "user"
}

func isCodexIDSegment(s string) bool {
	if len(s) == 0 || len(s) > 100 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

func isCodexSessionID(sessionID string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(sessionID)), "codex:")
}

func isCodexTurn(turn sqlcgen.ConversationTurn) bool {
	return strings.EqualFold(strings.TrimSpace(turn.Channel), "codex") || isCodexSessionID(turn.SessionID)
}

// logicalSessionID folds codex:<thread>:<turn> to codex:<thread> when counting
// independent sessions while leaving raw session lineage untouched.
func logicalSessionID(sessionID string) string {
	trimmed := strings.TrimSpace(sessionID)
	if len(trimmed) > len("codex:") && strings.EqualFold(trimmed[:len("codex:")], "codex:") {
		rest := trimmed[len("codex:"):]
		if thread, turn, ok := strings.Cut(rest, ":"); ok && isCodexIDSegment(thread) && isCodexIDSegment(turn) {
			return "codex:" + thread
		}
	}
	return trimmed
}

func countDistinctSessions(sessions []string) int {
	distinct := make(map[string]bool, len(sessions))
	for _, session := range sessions {
		if id := logicalSessionID(session); id != "" {
			distinct[id] = true
		}
	}
	return len(distinct)
}

func observeModelPatterns(scope string, quotes []quoteRef, byTurn map[uuid.UUID]sqlcgen.ConversationTurn) []core.Observation {
	sources := make([]insight.Source, 0, len(quotes))
	for _, ref := range quotes {
		turn, ok := byTurn[ref.TurnID]
		if !ok || !isUserTurn(turn) || turn.ScopeDomain != scope {
			continue
		}
		sources = append(sources, insight.Source{
			ID:      ref.TurnID.String(),
			Session: logicalSessionID(turn.SessionID),
			Scope:   scope,
			Text:    ref.Text,
		})
	}
	return insight.Observe(sources)
}

// splitVerbatimSentences splits text into bounded verbatim slices so every
// returned sentence remains an exact substring of the original turn content.
// Semicolons are preserved intact so multi-clause lessons (such as graveyard
// records) remain whole.
func splitVerbatimSentences(text string) []string {
	var parts []string
	start := 0
	push := func(end int) {
		if s := strings.TrimSpace(text[start:end]); s != "" {
			parts = append(parts, s)
		}
	}
	for i, r := range text {
		end := i + utf8.RuneLen(r)
		switch r {
		case '\n', '\r':
			push(i)
			start = end
		case '。', '！', '？', '!', '?':
			push(end)
			start = end
		case '.':
			if end == len(text) {
				push(end)
				start = end
			} else {
				next, _ := utf8.DecodeRuneInString(text[end:])
				if unicode.IsSpace(next) {
					push(end)
					start = end
				}
			}
		}
	}
	push(len(text))
	return parts
}

func hasStandaloneSubstance(s string) bool {
	return len(s) <= 1600 && (len(words(s)) >= 4 || utf8.RuneCountInString(s) >= 12)
}

func hasGroundedSubstance(s string) bool {
	return len(s) <= 1600 && (len(words(s)) >= 3 || utf8.RuneCountInString(s) >= 8)
}

var chitchatExact = map[string]bool{
	"": true, "hi": true, "hello": true, "hey": true, "yo": true,
	"good morning": true, "good afternoon": true, "good evening": true, "good night": true,
	"thanks": true, "thank you": true, "thx": true, "ty": true, "ok": true, "okay": true,
	"sure": true, "got it": true, "sounds good": true, "makes sense": true,
	"no problem": true, "np": true, "welcome": true, "you are welcome": true,
	"bye": true, "goodbye": true, "see you": true, "lol": true, "haha": true, "hehe": true,
	"nice": true, "great": true, "awesome": true, "cool": true, "alright": true,
	"all good": true, "never mind": true, "nvm": true,
	"你好": true, "您好": true, "早安": true, "早上好": true, "上午好": true,
	"中午好": true, "下午好": true, "晚上好": true, "晚安": true, "嗨": true, "哈喽": true,
	"在吗": true, "谢谢": true, "谢谢你": true, "多谢": true, "感谢": true, "不客气": true,
	"不用谢": true, "不要客气": true, "别客气": true, "收到": true, "好的": true, "好": true,
	"好滴": true, "好哒": true, "行": true, "行的": true, "可以": true, "没问题": true,
	"明白": true, "知道了": true, "懂了": true, "了解": true, "辛苦了": true, "太好了": true,
	"太棒了": true, "厉害": true, "不错": true, "哈哈": true, "哈哈哈": true, "嘿嘿": true,
	"嗯": true, "嗯嗯": true, "哦": true, "哦哦": true, "哇": true, "拜拜": true,
	"再见": true, "回头见": true, "一会儿见": true, "没事": true, "没事了": true,
	"就这样吧": true, "先这样吧": true, "聊聊天": true, "随便聊聊": true,
}

var (
	chitchatPhraseRE = regexp.MustCompile(`(?i)今天天气|周末过得|吃午饭了吗|吃晚饭了吗|早点休息|不要客气|别客气|随便聊聊|聊聊天|\b(?:how are you|nice weather|have a nice day|talk to you later)\b`)
	enQuestionHeadRE = regexp.MustCompile(`(?i)^(?:(?:what|why|how|where|who)\s+(?:is|are|was|were|do|does|did|can|could|should|would|will|to)\b|can you\b|could you\b|would you\b|will you\b|should i\b|should we\b|do you\b|did you\b|does this\b|is there\b|are there\b|when did\b|when does\b|when is\b)`)
	zhQuestionTailRE = regexp.MustCompile(`(?:吗|呢|么)$`)
	ephemeralScopeRE = regexp.MustCompile(`(?i)这次|本次|本轮|这一轮|这一回|先暂时|暂时|临时|今天先|现在先|眼下先|先别|先不要|先跳过|仅这次|就这一次|\b(?:for now|this time|just this once|temporarily|right now|at the moment|for today|for this pr|for this commit|in this turn|just now)\b`)
	persistentCueRE  = regexp.MustCompile(`(?i)请记住|记住[：:,，\s]|以后|今后|此后|永远|每次|总是|一律|长期|规则[：:]|规范[：:]|原则[：:]|\b(?:remember\s*:|remember that|from now on|going forward|in general|rule\s*:|always|never)\b`)
	zhEphemeralReqRE = regexp.MustCompile(`^(?:请|麻烦|顺便|先|再)?(?:帮我|帮忙|替我|给我|看一下|看看|查一下|查查|找一下|改一下|修一下|修复一下|写一个|写一下|跑一下|运行一下|执行一下|测试一下|试一下|总结一下|翻译一下|解释一下|检查一下|梳理一下|整理一下|重启一下|提交一下|把这[个段条份行些]|把上面|把下面|把刚才|把当前|把第)`)
	zhEphemeralMidRE = regexp.MustCompile(`帮我(?:改|修|查|看|写|跑|运行|执行|测试|翻译|总结|解释|检查|提交|重启|整理|删)`)
	enEphemeralReqRE = regexp.MustCompile(`(?i)^(?:(?:please|just|now)\s+)*(?:help me|fix (?:this|the)|check (?:this|the)|look at|explain (?:this|the)|translate (?:this|the)|summarize (?:this|the)|refactor (?:this|the)|update (?:this|the)|edit (?:this|the)|delete (?:this|the)|remove (?:this|the)|run (?:this|the test)|show me|tell me|read (?:this|the)|open (?:this|the)|use this)\b`)
)

func isRepeatedSingleRune(s string) bool {
	var first rune
	for _, r := range s {
		if first == 0 {
			first = r
		} else if first != r {
			return false
		}
	}
	return true
}

func isChitchatPart(s string) bool {
	cleaned := strings.TrimFunc(strings.ToLower(s), func(r rune) bool {
		return unicode.IsPunct(r) || unicode.IsSpace(r) || unicode.IsSymbol(r)
	})
	return chitchatExact[cleaned] || isRepeatedSingleRune(cleaned)
}

func isChitchatOrEphemeral(text string) bool {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return true
	}
	// Structured graveyard lessons may legitimately describe a temporary hack
	// that was abandoned in favor of a durable alternative.
	if approach, reason, alternative := graveyardFields(trimmed); approach != "" && reason != "" && alternative != "" {
		return false
	}
	if isChitchatPart(trimmed) || chitchatPhraseRE.MatchString(trimmed) {
		return true
	}
	parts := strings.FieldsFunc(trimmed, func(r rune) bool {
		return r == ',' || r == '，' || r == '、' || r == '!' || r == '！' || r == '~' || r == '～'
	})
	if len(parts) > 1 {
		allChitchat := true
		for _, part := range parts {
			if !isChitchatPart(part) {
				allChitchat = false
				break
			}
		}
		if allChitchat {
			return true
		}
	}
	if strings.HasSuffix(trimmed, "?") || strings.HasSuffix(trimmed, "？") {
		return true
	}
	noTailPunct := strings.TrimRightFunc(trimmed, func(r rune) bool {
		return unicode.IsPunct(r) || unicode.IsSpace(r)
	})
	if enQuestionHeadRE.MatchString(noTailPunct) || zhQuestionTailRE.MatchString(noTailPunct) {
		return true
	}
	if ephemeralScopeRE.MatchString(trimmed) {
		return true
	}
	if !persistentCueRE.MatchString(trimmed) {
		if zhEphemeralReqRE.MatchString(trimmed) || zhEphemeralMidRE.MatchString(trimmed) || enEphemeralReqRE.MatchString(trimmed) {
			return true
		}
	}
	return false
}

var enStopwords = map[string]bool{
	"a": true, "an": true, "the": true, "and": true, "or": true, "but": true, "if": true,
	"in": true, "on": true, "at": true, "to": true, "for": true, "of": true, "by": true,
	"with": true, "from": true, "into": true, "as": true, "is": true, "are": true, "was": true,
	"were": true, "be": true, "been": true, "being": true, "have": true, "has": true, "had": true,
	"do": true, "does": true, "did": true, "will": true, "would": true, "shall": true, "should": true,
	"can": true, "could": true, "may": true, "might": true, "must": true, "that": true, "this": true,
	"these": true, "those": true, "it": true, "its": true, "we": true, "us": true, "our": true,
	"you": true, "your": true, "they": true, "them": true, "their": true, "he": true, "she": true,
	"user": true, "assistant": true, "said": true, "says": true, "say": true, "mention": true,
	"mentions": true, "mentioned": true, "note": true, "notes": true, "noted": true, "state": true,
	"states": true, "stated": true, "insist": true, "insists": true, "prefer": true, "prefers": true,
	"require": true, "requires": true, "emphasize": true, "emphasizes": true, "discuss": true,
	"discussed": true, "discussion": true, "conversation": true, "always": true, "never": true,
	"when": true, "before": true, "after": true, "prior": true, "during": true, "about": true,
	"please": true, "remember": true, "use": true, "using": true, "used": true, "avoid": true,
	"not": true, "no": true, "only": true, "also": true, "just": true, "very": true, "more": true,
}

var zhMetaWords = map[string]bool{
	"用户": true, "助手": true, "提到": true, "表示": true, "强调": true, "指出": true,
	"认为": true, "觉得": true, "说明": true, "讨论": true, "对话": true, "希望": true,
	"要求": true, "建议": true, "偏好": true, "习惯": true, "需要": true, "应该": true,
	"应当": true, "必须": true, "务必": true, "可以": true, "不要": true, "避免": true,
	"禁止": true, "严禁": true, "不得": true, "因为": true, "所以": true, "如果": true,
	"但是": true, "而且": true, "并且": true, "然后": true, "另外": true, "顺便": true,
	"平时": true, "通常": true, "一般": true, "每次": true, "总是": true, "一直": true,
	"以后": true, "今后": true, "之前": true, "之后": true, "时候": true, "这个": true,
	"那个": true, "这些": true, "那些": true, "一个": true, "一些": true, "自己": true,
	"我们": true, "你们": true, "他们": true, "使用": true, "进行": true, "开始": true,
	"重点": true, "关注": true, "坚持": true, "保持": true, "采用": true, "选择": true,
	"记住": true, "请记": true, "关于": true,
}

// Only split Chinese runs on pure structural/modal particles that rarely form
// compound technical nouns (unlike 前/后/上/下/中/时/用/写 in 前端/后端/上线/超时/应用/写入).
var zhParticleRunes = map[rune]bool{
	'的': true, '了': true, '着': true, '过': true, '吗': true, '呢': true,
	'吧': true, '啊': true, '呀': true, '哦': true, '嗯': true, '嘛': true,
}

func stemEnglish(word string) string {
	if len(word) < 4 {
		return word
	}
	for _, r := range word {
		if r < 'a' || r > 'z' {
			return word
		}
	}
	switch {
	case strings.HasSuffix(word, "ies") && len(word) >= 5:
		word = word[:len(word)-3] + "y"
	case strings.HasSuffix(word, "ied") && len(word) >= 5:
		word = word[:len(word)-3] + "y"
	case strings.HasSuffix(word, "ations") && len(word) >= 9:
		word = word[:len(word)-6]
	case strings.HasSuffix(word, "ation") && len(word) >= 8:
		word = word[:len(word)-5]
	case strings.HasSuffix(word, "tions") && len(word) >= 8:
		word = word[:len(word)-5]
	case strings.HasSuffix(word, "tion") && len(word) >= 7:
		word = word[:len(word)-4]
	case strings.HasSuffix(word, "ing") && len(word) >= 6:
		word = word[:len(word)-3]
	case strings.HasSuffix(word, "ed") && len(word) >= 5:
		word = word[:len(word)-2]
	case strings.HasSuffix(word, "es") && len(word) >= 5:
		word = word[:len(word)-2]
	case strings.HasSuffix(word, "s") && len(word) >= 4 && !strings.HasSuffix(word, "ss"):
		word = word[:len(word)-1]
	}
	if strings.HasSuffix(word, "e") && len(word) >= 5 {
		word = word[:len(word)-1]
	}
	return word
}

type groundingFeatures struct {
	english     map[string]bool
	hanBigrams  map[string]bool
	hanSegments [][]rune
	units       int
}

func extractGroundingFeatures(text string) groundingFeatures {
	f := groundingFeatures{
		english:    make(map[string]bool),
		hanBigrams: make(map[string]bool),
	}
	lower := strings.ToLower(text)
	var latin []rune
	var han []rune
	flushLatin := func() {
		if len(latin) == 0 {
			return
		}
		raw := string(latin)
		latin = latin[:0]
		if len(raw) < 2 || enStopwords[raw] {
			return
		}
		stemmed := stemEnglish(raw)
		if len(stemmed) < 2 || enStopwords[stemmed] {
			return
		}
		f.english[stemmed] = true
	}
	flushHan := func() {
		if len(han) == 0 {
			return
		}
		seg := make([]rune, len(han))
		copy(seg, han)
		han = han[:0]
		// Split only on meta-narrative bigrams and pure particles so compound
		// nouns (e.g., 后端, 上线, 超时, 写入) stay intact.
		var kept []rune
		for i := 0; i < len(seg); {
			if i+1 < len(seg) && zhMetaWords[string(seg[i:i+2])] {
				if len(kept) >= 2 {
					f.hanSegments = append(f.hanSegments, kept)
				}
				kept = nil
				i += 2
				continue
			}
			if zhParticleRunes[seg[i]] {
				if len(kept) >= 2 {
					f.hanSegments = append(f.hanSegments, kept)
				}
				kept = nil
				i++
				continue
			}
			kept = append(kept, seg[i])
			i++
		}
		if len(kept) >= 2 {
			f.hanSegments = append(f.hanSegments, kept)
		}
	}
	for _, r := range lower {
		switch {
		case unicode.Is(unicode.Han, r):
			flushLatin()
			han = append(han, r)
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			flushHan()
			latin = append(latin, r)
		default:
			flushLatin()
			flushHan()
		}
	}
	flushLatin()
	flushHan()

	for _, seg := range f.hanSegments {
		f.units += len(seg) / 2
		for i := 0; i+1 < len(seg); i++ {
			f.hanBigrams[string(seg[i:i+2])] = true
		}
	}
	f.units += len(f.english)
	return f
}

func overlapUnits(target, ref groundingFeatures) int {
	matched := 0
	for word := range target.english {
		if ref.english[word] {
			matched++
		}
	}
	for _, seg := range target.hanSegments {
		hit := make([]bool, len(seg))
		for i := 0; i+1 < len(seg); i++ {
			if ref.hanBigrams[string(seg[i:i+2])] {
				hit[i], hit[i+1] = true, true
			}
		}
		run := 0
		for _, ok := range hit {
			if ok {
				run++
			} else {
				matched += run / 2
				run = 0
			}
		}
		matched += run / 2
	}
	return matched
}

var (
	prohibitionCue = regexp.MustCompile(`(?i)(?:^|[\s,，;；:：])(?:never|do not|don't|must not|mustn't|should not|shouldn't|avoid|forbid|prohibit)\b|不要|禁止|严禁|不得|切勿|避免|别用|不可`)
	affirmativeCue = regexp.MustCompile(`(?i)(?:^|[\s,，;；:：])(?:always|must)\b|必须|务必|总是|一律|始终`)
)

func polarityConflict(summaryClause, userSentence string) bool {
	sumNeg := prohibitionCue.MatchString(summaryClause)
	userNeg := prohibitionCue.MatchString(userSentence)
	if sumNeg == userNeg {
		return false
	}
	// A summary may legitimately condense only the affirmative clause of a
	// mixed rule ("must do A, avoid B" -> "must do A"), while direct polarity
	// inversions ("never do X" <-> "always do X") are rejected.
	if userNeg && !sumNeg && affirmativeCue.MatchString(userSentence) {
		return false
	}
	if sumNeg && !userNeg && affirmativeCue.MatchString(summaryClause) {
		return false
	}
	return true
}

func groundedPair(clause string, cf groundingFeatures, userSentence string, uf groundingFeatures, minUnits int) bool {
	if uf.units == 0 || cf.units == 0 || cf.units < minUnits {
		return false
	}
	if polarityConflict(clause, userSentence) {
		return false
	}
	matchedUser := overlapUnits(uf, cf)
	matchedClause := overlapUnits(cf, uf)
	matched := min(matchedUser, matchedClause)
	if matched < minUnits {
		return false
	}
	userCov := float64(matchedUser) / float64(uf.units)
	clauseCov := float64(matchedClause) / float64(cf.units)
	return clauseCov >= 0.45 && (userCov >= 0.40 || (matched >= 4 && clauseCov >= 0.60))
}

type summaryCandidate struct {
	text     string
	features groundingFeatures
	minUnits int
}

func buildSummaryCandidates(summary string) []summaryCandidate {
	trimmed := strings.TrimSpace(summary)
	if trimmed == "" {
		return nil
	}
	seen := make(map[string]bool)
	var out []summaryCandidate
	add := func(text string, minUnits int) {
		text = strings.TrimSpace(text)
		if text == "" || seen[text] {
			return
		}
		seen[text] = true
		f := extractGroundingFeatures(text)
		if f.units >= minUnits {
			out = append(out, summaryCandidate{text: text, features: f, minUnits: minUnits})
		}
	}
	add(trimmed, 2)
	for _, sent := range splitVerbatimSentences(trimmed) {
		add(sent, 2)
		for _, semi := range strings.FieldsFunc(sent, func(r rune) bool { return r == ';' || r == '；' }) {
			add(semi, 2)
			// Only split on commas for substantial independent clauses so short
			// topical lead-ins ("Regarding Redis cache, ...") cannot bypass grounding.
			for _, comma := range strings.FieldsFunc(semi, func(r rune) bool { return r == ',' || r == '，' }) {
				add(comma, 3)
			}
		}
	}
	return out
}

func summaryGroundedInSentence(candidates []summaryCandidate, userSentence string) bool {
	if len(candidates) == 0 {
		return false
	}
	uf := extractGroundingFeatures(userSentence)
	if uf.units == 0 {
		return false
	}
	for _, c := range candidates {
		if groundedPair(c.text, c.features, userSentence, uf, c.minUnits) {
			return true
		}
	}
	return false
}

// verifyEpisodeQuotes grounds an episode exclusively against original user
// sentences in its same-scope, same-session source turns. Paraphrased LLM
// summaries are never emitted as quotes; ungrounded summaries are dropped.
func verifyEpisodeQuotes(ep *sqlcgen.MemoryEpisode, byTurn map[uuid.UUID]sqlcgen.ConversationTurn) []quoteRef {
	summary := strings.TrimSpace(ep.SummaryText)
	if summary == "" {
		return nil
	}
	seenTurn := make(map[uuid.UUID]bool, len(ep.SourceTurnIds))
	userTurns := make([]sqlcgen.ConversationTurn, 0, len(ep.SourceTurnIds))
	for _, id := range ep.SourceTurnIds {
		if seenTurn[id] {
			continue
		}
		seenTurn[id] = true
		turn, ok := byTurn[id]
		if !ok || turn.SessionID != ep.SourceSessionID || turn.ScopeDomain != ep.ScopeDomain ||
			!cleanTier(turn.SourceTrustTier) || !isUserTurn(turn) {
			continue
		}
		userTurns = append(userTurns, turn)
	}
	if len(userTurns) == 0 {
		return nil
	}

	// Fast path: preserve exact verbatim user quotes when the summary itself
	// appears verbatim in a clean user turn (and is not chitchat/ephemeral).
	var exact []quoteRef
	if len(summary) <= 1600 && !isChitchatOrEphemeral(summary) {
		for _, turn := range userTurns {
			if strings.Contains(turn.CleanContent, summary) {
				exact = append(exact, quoteRef{TurnID: turn.TurnID, Text: summary})
			}
		}
	}
	if len(exact) > 0 {
		return verifiedQuotes(exact, byTurn)
	}

	// Paraphrased or multi-sentence summaries must be grounded to verbatim user
	// sentences from the source turns rather than emitting the summary itself.
	candidates := buildSummaryCandidates(summary)
	if len(candidates) == 0 {
		return nil
	}
	var refs []quoteRef
	for _, turn := range userTurns {
		for _, sentence := range splitVerbatimSentences(turn.CleanContent) {
			if !hasGroundedSubstance(sentence) || isChitchatOrEphemeral(sentence) {
				continue
			}
			if summaryGroundedInSentence(candidates, sentence) {
				refs = append(refs, quoteRef{TurnID: turn.TurnID, Text: sentence})
			}
		}
	}
	return verifiedQuotes(refs, byTurn)
}

func remTimeline(scope string, quotes []quoteRef, byTurn map[uuid.UUID]sqlcgen.ConversationTurn) []core.Observation {
	var input []insight.Moment
	for _, q := range quotes {
		t, ok := byTurn[q.TurnID]
		if !ok || !isUserTurn(t) || t.ScopeDomain != scope || t.ErasedAt.Valid || !t.CreatedAt.Valid || !strings.Contains(t.CleanContent, q.Text) {
			continue
		}
		input = append(input, insight.Moment{Stream: streamOf(t.SessionID), Source: insight.Source{ID: q.TurnID.String(), Scope: scope, Session: logicalSessionID(t.SessionID), Text: q.Text}, At: t.CreatedAt.Time})
	}
	return insight.Thread(input)
}
