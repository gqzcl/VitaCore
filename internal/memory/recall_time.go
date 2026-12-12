package memory

import (
	"regexp"
	"strings"
	"time"

	"github.com/vitacore/vitacore/internal/core"
)

var overviewQuery = regexp.MustCompile(`(?i)^(?:(?:我|我们)?(?:都)?(?:做了什么|做了啥|发生了什么|聊了什么|干了什么|有哪些事)|回顾|时间线|what happened|what did (?:we|i) do|timeline)?$`)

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
		start, end, evidence := ExtractTemporalBounds(query, now)
		if start == nil || end == nil {
			return query, nil
		}
		before, after, _ := strings.Cut(query, evidence)
		if dateSingle.MatchString(before + after) {
			return query, nil
		}
		const separators = " \t,，:：?？。!！"
		prefix, suffix := strings.Trim(before, separators), strings.Trim(after, separators)
		switch {
		case prefix == "" && strings.HasPrefix(after, "的") && len(suffix) > len("的"):
			query = strings.TrimSpace(strings.TrimPrefix(suffix, "的"))
		case prefix == "" && (overviewQuery.MatchString(suffix) || strings.TrimLeft(after, separators) != after):
			query = suffix
		case suffix == "" && (overviewQuery.MatchString(prefix) || strings.TrimRight(before, separators) != before):
			query = prefix
		default:
			return query, nil
		}
		window = &core.RecallWindow{Start: *start, End: *end}
	}
	if overviewQuery.MatchString(strings.Trim(query, " ?？。!！")) {
		return "", window
	}
	return query, window
}
