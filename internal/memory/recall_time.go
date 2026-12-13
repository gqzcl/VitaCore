package memory

import (
	"regexp"
	"strings"
	"time"

	"github.com/vitacore/vitacore/internal/core"
)

const recallTimeSeparators = " \t,，:：?？。!！"

var (
	overviewQuery = regexp.MustCompile(`(?i)^(?:$|` +
		`(?:请|麻烦)?(?:帮我|给我)?(?:查一下|查查|查看|看看|看下|回忆一下|回忆|回顾一下|回顾|复盘一下|复盘|总结一下|梳理一下)|` +
		`(?:(?:请|麻烦)?(?:帮我|给我)?(?:查一下|查查|查看|看看|看下|回忆一下|回忆|回顾一下|回顾|复盘一下|复盘|总结一下|梳理一下))?` +
		`(?:(?:我|我们|咱|咱们|大家)?(?:都|一起|一块儿?|共同|一共|总共|大致|大概|主要|到底|究竟)*` +
		`(?:做了什么|做了啥|做过什么|做过啥|发生了什么|发生了啥|发生过什么|发生过啥|聊了什么|聊了啥|聊过什么|聊过啥|谈了什么|谈了啥|谈过什么|讨论了什么|讨论过什么|说了什么|说了啥|说过什么|干了什么|干了啥|干过什么|干过啥|干嘛了|忙了什么|忙了啥|有哪些事(?:情)?|有什么事(?:情)?|有啥事(?:情)?|出了什么事|出了啥事|有哪些记录|有什么记录|有什么进展|有啥进展|有什么动态)` +
		`|(?:的)?(?:回顾|时间线|总结|汇总|记录|日志|概览|纪要|大事记)` +
		`|what happened|what did (?:we|i) do|what did (?:we|i) talk about|what was discussed|recap|summary|timeline)` +
		`(?:来着|呀|啊|呢|吗)?)$`)

	recallLeadInRe           = regexp.MustCompile(`^(?:(?:请|麻烦)?(?:帮我|给我)?(?:查一下|查查|查看|看看|看下|找一下|找找|回忆一下|回忆|回顾一下|回顾|复盘一下|复盘|总结一下|梳理一下|请问|问一下)|在|关于)$`)
	recallSubjectPrefixRe    = regexp.MustCompile(`^(?:(?:请|麻烦)?(?:帮我|给我)?(?:查一下|查查|查看|看看|看下|回忆一下|回忆|回顾一下|请问|问一下))?(我|我们|咱|咱们|大家)(?:在)?$`)
	imperativeActionRe       = regexp.MustCompile(`^(?:请|麻烦)?(?:帮我|给我|替我|帮咱|帮忙|帮着|请帮|麻烦帮|能不能帮|可以帮)`)
	recallActionVerbRe       = regexp.MustCompile(`^(?:请|麻烦)?(?:帮我|给我|替我|帮咱)?(?:查一下|查查|查看|看看|看下|找一下|找找|回忆|回顾|复盘|总结|梳理)`)
	recallQuestionOrCueRe    = regexp.MustCompile(`(?:为什么|为何|为啥|怎么|咋|什么|啥|哪些|哪个|哪里|哪儿|谁|有没有|是否|是不是|几点|几次|多少|提到|提及|聊过|聊到|说过|说起|讨论过|讨论的|决定过|决定的|调整过|调整的|改过|改的|写过|做的|关于|有关|回忆|回顾|复盘|查一下|查查|看看|看下|找一下|(?:吗|呢)$)`)
	recallOpenPrepositionRe  = regexp.MustCompile(`(?i)(?:^|\s)(?:截至|截止|直到|至|到|before|after|until|since|from)$`)
	recallOpenPostpositionRe = regexp.MustCompile(`^(?:以前|之前|以后|之后|以来|起|开始|为止)`)
)

func resolveRecallTime(query string, req core.RecallRequest, now time.Time) (string, *core.RecallWindow) {
	query = strings.TrimSpace(query)
	if req.AsOfTime != nil {
		return query, nil
	}
	window := req.TimeWindow
	if window == nil {
		if len(query) > 512 {
			return query, nil
		}
		if req.QueryTimestamp != nil {
			now = *req.QueryTimestamp
		}
		match, ok := extractRecallTemporalBounds(query, now)
		if !ok {
			return query, nil
		}
		before := query[:match.startIdx]
		after := query[match.endIdx:]
		topic, matched := stripRecallTemporalContext(before, after)
		if !matched {
			return query, nil
		}
		query = topic
		window = &core.RecallWindow{Start: match.start, End: match.end}
	}
	if overviewQuery.MatchString(strings.Trim(query, " ?？。!！")) {
		return "", window
	}
	return query, window
}

func stripRecallTemporalContext(before, after string) (string, bool) {
	prefix := strings.Trim(before, recallTimeSeparators)
	suffix := strings.Trim(after, recallTimeSeparators)
	if recallOpenPrepositionRe.MatchString(prefix) || recallOpenPostpositionRe.MatchString(strings.TrimLeft(after, " \t")) {
		return "", false
	}
	hasLeftSep := strings.TrimRight(before, recallTimeSeparators) != before
	hasRightSep := strings.TrimLeft(after, recallTimeSeparators) != after
	endsWithQuestion := strings.HasSuffix(strings.TrimSpace(after), "?") || strings.HasSuffix(strings.TrimSpace(after), "？")

	switch {
	case prefix == "" && suffix == "":
		return "", true
	case prefix == "" && strings.HasPrefix(after, "的") && len(suffix) > len("的"):
		return strings.TrimSpace(strings.TrimPrefix(suffix, "的")), true
	case prefix == "" && (overviewQuery.MatchString(suffix) || hasRightSep):
		return suffix, true
	case prefix == "" && isChineseRecallQuery(suffix, endsWithQuestion):
		return suffix, true
	case suffix == "" && (overviewQuery.MatchString(prefix) || hasLeftSep || recallLeadInRe.MatchString(prefix)):
		if recallLeadInRe.MatchString(prefix) {
			return "", true
		}
		return prefix, true
	case prefix != "" && suffix != "":
		if recallLeadInRe.MatchString(prefix) {
			if strings.HasPrefix(after, "的") && len(suffix) > len("的") {
				return strings.TrimSpace(strings.TrimPrefix(suffix, "的")), true
			}
			if overviewQuery.MatchString(suffix) || hasRightSep || isChineseRecallQuery(suffix, endsWithQuestion) {
				return suffix, true
			}
		}
		if m := recallSubjectPrefixRe.FindStringSubmatch(prefix); m != nil {
			combined := m[1] + suffix
			if overviewQuery.MatchString(combined) || isChineseRecallQuery(combined, endsWithQuestion) {
				return combined, true
			}
		}
	}
	return "", false
}

func isChineseRecallQuery(text string, endsWithQuestion bool) bool {
	if text == "" {
		return false
	}
	if imperativeActionRe.MatchString(text) && !recallActionVerbRe.MatchString(text) {
		return false
	}
	return endsWithQuestion || recallQuestionOrCueRe.MatchString(text)
}
