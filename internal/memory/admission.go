package memory

import (
	"regexp"
	"strings"
	"time"

	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

// An extraction is a decision, not an obligation to write an episode. Keep the
// explanation vocabulary server-owned so audit records never copy the transcript.
var (
	controlOnly = regexp.MustCompile(`(?i)^(?:(?:好的?|嗯+|行|可以|没问题|收到|谢谢|小薇|please|ok(?:ay)?)[，, ]*)*(?:继续(?:执行|吧|做|一下|下去|优化|开发|处理|刚才的任务)?|接着(?:做|来|说|吧)|下一步|去做吧|开始吧|再试(?:一下|一次)|重试|还有吗|好嘞|知道了|明白了|没问题|辛苦啦|go ahead|continue|keep going|try again|proceed)[啊呀啦哦吧~～。！!？?.,， ]*$`)
	transient   = regexp.MustCompile(`(?i)^(?:小薇[，, ]*)?(?:(?:请|麻烦你)?帮我|能不能帮我|请你|could you |can you |please )(?:看|查|检查|读|执行|跑|搜索|找|打开|解释|总结|整理|测试|重启|给|run|check|open|read|search|explain)`)
	archiveCue  = regexp.MustCompile(`(?i)(?:写入|记入|收录到|更新|存入|保存到|整理成|加入|补充到|归入).{0,12}(?:知识库|档案|操作手册|SOP)|(?:请|帮我|需要)归档|(?:add|save|update).{0,20}(?:knowledge base|archive|runbook)`)
	lessonCue   = regexp.MustCompile(`(?i)经验是|教训是|解决办法是|有效的做法|修复方法|解决了|验证有效|这次踩坑|失败后改用|以后遇到|重试前|下次遇到|worked after|the fix was|lesson learned`)
	everydayCue = regexp.MustCompile(`^(?:小薇[，, ]*)?(?:我(?:们)?|咱们)?(?:刚才|刚刚|今天|昨天|昨晚|今晚|今早|下午|傍晚|早上)(?:我(?:们)?|咱们)?(?:和你|跟你|又|一起|刚|终于|在.{1,8}?)?(?:散了步|散步回来了|看到了|看见了|遇到了|聊了|听了|吃了|喝了|做了|拍到了|捡到了|陪.{1,8}了|笑了)`)
	eventCue    = regexp.MustCompile(`(?i)我们.{0,16}(一起|完成|做了|解决|去了)|我.{0,16}(完成了|做了|去了|参加了|通过了|拿到|很开心|很难过|终于|决定了)|成功了|已经.{0,12}(好|完成|解决)了|我们约定|we (?:finished|visited|agreed|fixed)|i (?:went|finished|visited)`)
	durableCue  = regexp.MustCompile(`(?i)以后都|今后都|我的习惯|我希望以后|我(?:更)?喜欢|请记住|我习惯|我偏好|我决定|我住在|我搬到|我使用|我改用|I (?:live|moved|prefer|use|like|decided)|remember that`)
)

const (
	routeSkip    = "skip"
	routeFact    = "fact"
	routeEvent   = "event"
	routeLesson  = "lesson"
	routeArchive = "archive"
	routeBlocked = "blocked"
)

// Dedicated assistant imports and quarantined tool material have a separate
// trust path. Never use these to pad a short user message.
func standaloneImport(turns []sqlcgen.ConversationTurn) bool {
	if len(turns) == 0 {
		return false
	}
	for _, t := range turns {
		if !eligibleTurn(t) || t.Channel == "codex" || (t.Role != "assistant" && t.Role != "tool") {
			return false
		}
	}
	return true
}

func userMaterial(turns []sqlcgen.ConversationTurn) string {
	var texts []string
	for _, t := range turns {
		if !eligibleTurn(t) || (t.Role != "user" && t.Role != "") {
			continue
		}
		s := strings.TrimSpace(t.CleanContent)
		if s != "" && !isFiller(s) && !controlOnly.MatchString(s) {
			texts = append(texts, s)
		}
	}
	return strings.Join(texts, "\n")
}

func everydayMoment(text string) bool {
	return !strings.ContainsAny(text, "?？") && !strings.Contains(text, "如果") && everydayCue.MatchString(text)
}

func disposition(turns []sqlcgen.ConversationTurn, b ExtractedBatch) ExtractedBatch {
	text := userMaterial(turns)
	if b.Method == "" {
		b.Method = "rules"
	}
	skip := func(reason string) ExtractedBatch {
		return ExtractedBatch{Kind: routeSkip, Method: b.Method, Reason: reason}
	}
	if b.Kind == routeSkip {
		return skip("未发现值得长期保留的内容")
	}
	if text == "" && standaloneImport(turns) && b.Summary != "" {
		b.Kind, b.Reason = "conversation", "独立导入的摘要"
		b.Facts = nil
		return b
	}
	if text == "" {
		return skip("仅寒暄、续聊或没有用户依据")
	}
	if b.Kind == routeArchive || archiveCue.MatchString(text) {
		return ExtractedBatch{Kind: routeArchive, Method: b.Method, Reason: "档案建议，先检索同主题资料再复核合并", ArchiveTitle: b.ArchiveTitle, ArchiveBody: b.ArchiveBody, ArchiveCategory: b.ArchiveCategory}
	}
	if b.Summary == "" {
		return skip("没有有效摘要")
	}
	if !HasStandaloneContent(b.Summary) {
		return skip("摘要仅为指针，缺少独立可读的内容")
	}
	if len(b.Facts) > 0 && b.Kind != routeEvent && b.Kind != routeLesson {
		b.Kind, b.Reason = routeFact, "用户原话支持的事实或决定"
		return b
	}
	// A model's classification alone cannot promote a paraphrase to an L1 fact.
	if b.Kind == routeFact {
		return skip("缺少可核对的用户事实原句")
	}
	if b.Kind == routeLesson || lessonCue.MatchString(text) {
		b.Kind, b.Reason = routeLesson, "含处理条件和结果的经验，尚未晋升为规则"
	} else if b.Kind == routeEvent || everydayMoment(text) || eventCue.MatchString(text) || durableCue.MatchString(text) {
		b.Kind, b.Reason = routeEvent, "发生过的事情、反馈或约定"
	} else {
		for _, t := range turns {
			if t.Channel == "codex" {
				return skip("日常任务或提问，缺少持久信息")
			}
		}
		// Older clients also explicitly submit curated summaries without a kind.
		b.Kind, b.Reason = "conversation", "兼容旧版会话摘要"
	}
	// A citation is optional for L2. Discard a bad quote, never invent one.
	if b.Evidence != "" && !strings.Contains(text, b.Evidence) {
		b.Evidence = ""
	}
	return b
}

// A calendar day is an index into the timeline, not a fabricated exact time.
// Do not backdate an experience using a date supplied only by the assistant.
func episodeAnchor(turns []sqlcgen.ConversationTurn, b ExtractedBatch) time.Time {
	fallback := turns[len(turns)-1].CreatedAt.Time
	if b.Kind != routeEvent && b.Kind != routeLesson {
		return fallback
	}
	for _, t := range turns {
		if t.Role != "user" || !eligibleTurn(t) || !t.CreatedAt.Valid {
			continue
		}
		if b.Evidence != "" && !strings.Contains(t.CleanContent, b.Evidence) {
			continue
		}
		source := t.CleanContent
		if b.Evidence != "" && len(recallTimeTokenRe.FindAllString(t.CleanContent, 2)) > 1 {
			source = b.Evidence
		}
		at := t.CreatedAt.Time.In(time.Local)
		m, ok := extractRecallTemporalBounds(source, at)
		if !ok || m.start.After(at) || m.end.After(m.start.AddDate(0, 0, 1)) {
			return fallback
		}
		if strings.ContainsAny(source, "?？") || strings.Contains(source, "计划") || strings.Contains(source, "打算") {
			return fallback
		}
		return m.start
	}
	return fallback
}

var pointerOnly = regexp.MustCompile(`(?i)^(?:详见|请看|请参见|参考|见|see|refer to)?[：: ]*(?:https?://|file://|/|~/|[a-z]:[\\/]|\.{1,2}/)[^\s]+[。.]?$`)

// HasStandaloneContent rejects empty material and a bare location masquerading as content.
func HasStandaloneContent(text string) bool {
	s := strings.TrimSpace(text)
	return s != "" && !pointerOnly.MatchString(s)
}
