package memory

import (
	"strings"
	"testing"
	"time"

	"github.com/vitacore/vitacore/internal/core"
)

func TestResolveRecallTimeChineseNaturalQueries(t *testing.T) {
	tz := time.FixedZone("UTC+8", 8*3600)
	// 2026-03-02 is Monday (cleanly exercises cross-month boundaries back to Feb 2026).
	anchor := time.Date(2026, 3, 2, 14, 30, 0, 0, tz)
	req := core.RecallRequest{QueryTimestamp: &anchor}

	tests := []struct {
		name  string
		input string
		topic string
		start string
		end   string
	}{
		// Prompt core examples
		{"last_wednesday_bare", "上周三", "", "2026-02-25 00:00", "2026-02-26 00:00"},
		{"day_before_yesterday_evening_bare", "前天晚上", "", "2026-02-28 18:00", "2026-03-01 00:00"},
		{"yesterday_together_overview", "昨天我们一起做了什么", "", "2026-03-01 00:00", "2026-03-02 00:00"},
		{"yesterday_together_overview_punct", "昨天我们一起做了什么？", "", "2026-03-01 00:00", "2026-03-02 00:00"},
		{"last_month_bare", "上个月", "", "2026-02-01 00:00", "2026-03-01 00:00"},
		{"recent_three_days_bare", "最近三天", "", "2026-02-28 00:00", "2026-03-03 00:00"},
		{"last_week_why_bookmarks", "上周我们为什么调整书签", "我们为什么调整书签", "2026-02-23 00:00", "2026-03-02 00:00"},
		{"last_week_why_bookmarks_punct", "上周我们为什么调整书签？", "我们为什么调整书签", "2026-02-23 00:00", "2026-03-02 00:00"},

		// Subject-before-time and lead-in phrasing
		{"subject_before_last_week_question", "我们上周为什么调整书签", "我们为什么调整书签", "2026-02-23 00:00", "2026-03-02 00:00"},
		{"subject_before_yesterday_overview", "我们昨天一起做了什么", "", "2026-03-01 00:00", "2026-03-02 00:00"},
		{"subject_with_zai_overview", "我在前天晚上做了什么", "", "2026-02-28 18:00", "2026-03-01 00:00"},
		{"lead_in_recall_bare", "回忆一下上周三", "", "2026-02-25 00:00", "2026-02-26 00:00"},
		{"lead_in_lookup_topic", "查一下上周三的书签", "书签", "2026-02-25 00:00", "2026-02-26 00:00"},
		{"lead_in_overview", "帮我看看前天晚上发生了什么", "", "2026-02-28 18:00", "2026-03-01 00:00"},
		{"last_month_recap", "上个月的回顾", "", "2026-02-01 00:00", "2026-03-01 00:00"},
		{"recent_three_days_overview", "最近三天都做了啥？", "", "2026-02-28 00:00", "2026-03-03 00:00"},

		// Weekday & quantifier disambiguation
		{"last_week_together_not_monday", "上周一起做了什么", "", "2026-02-23 00:00", "2026-03-02 00:00"},
		{"last_week_three_bookmarks_not_wed", "上周三个书签为什么删了", "三个书签为什么删了", "2026-02-23 00:00", "2026-03-02 00:00"},
		{"last_week_sunday", "上周天", "", "2026-03-01 00:00", "2026-03-02 00:00"},
		{"last_weekend", "上周末的聚餐", "聚餐", "2026-02-28 00:00", "2026-03-02 00:00"},
		{"two_weeks_ago_wednesday", "上上周三", "", "2026-02-18 00:00", "2026-02-19 00:00"},
		{"last_xingqi_three", "上个星期三的部署", "部署", "2026-02-25 00:00", "2026-02-26 00:00"},
		{"last_libai_five_afternoon", "上礼拜五下午", "", "2026-02-27 12:00", "2026-02-27 18:00"},
		{"bare_weekday_past", "周三我们聊了什么", "", "2026-02-25 00:00", "2026-02-26 00:00"},
		{"this_week_monday", "本周一", "", "2026-03-02 00:00", "2026-03-03 00:00"},

		// Day parts & shortcuts
		{"last_night_shortcut", "昨晚我们聊了什么", "", "2026-03-01 18:00", "2026-03-02 00:00"},
		{"this_morning_shortcut", "今早的会议", "会议", "2026-03-02 06:00", "2026-03-02 12:00"},
		{"day_before_yesterday_shortcut", "前晚的故障", "故障", "2026-02-28 18:00", "2026-03-01 00:00"},
		{"three_days_ago_bare", "大前天", "", "2026-02-27 00:00", "2026-02-28 00:00"},
		{"yesterday_early_morning", "昨天凌晨", "", "2026-03-01 00:00", "2026-03-01 06:00"},
		{"yesterday_noon", "昨天中午", "", "2026-03-01 11:00", "2026-03-01 14:00"},
		{"yesterday_afternoon_topic", "昨天下午 书签", "书签", "2026-03-01 12:00", "2026-03-01 18:00"},
		{"yesterday_dusk", "昨天傍晚", "", "2026-03-01 17:00", "2026-03-01 20:00"},
		{"yesterday_late_night", "昨天深夜", "", "2026-03-01 22:00", "2026-03-02 00:00"},

		// Rolling windows & ago offsets
		{"recent_7_days_arabic", "近7天的变更", "变更", "2026-02-24 00:00", "2026-03-03 00:00"},
		{"past_two_weeks", "过去两周", "", "2026-02-17 00:00", "2026-03-03 00:00"},
		{"these_two_days", "这两天发生了什么", "", "2026-03-01 00:00", "2026-03-03 00:00"},
		{"recent_one_month", "最近一个月", "", "2026-02-03 00:00", "2026-03-03 00:00"},
		{"recent_three_hours", "最近3小时", "", "2026-03-02 11:30", "2026-03-02 14:30"},
		{"three_days_ago_evening", "三天前晚上", "", "2026-02-27 18:00", "2026-02-28 00:00"},
		{"two_weeks_ago", "两周前的讨论", "讨论", "2026-02-16 00:00", "2026-02-23 00:00"},
		{"two_months_ago", "两个月前", "", "2026-01-01 00:00", "2026-02-01 00:00"},
		{"last_month_day_15", "上个月15号", "", "2026-02-15 00:00", "2026-02-16 00:00"},
		{"last_year_december", "去年12月", "", "2025-12-01 00:00", "2026-01-01 00:00"},
		{"last_year_december_day", "去年12月5日晚上", "", "2025-12-05 18:00", "2025-12-06 00:00"},

		// Calendar formats & yearless dates
		{"slash_date", "2026/02/28的发布", "发布", "2026-02-28 00:00", "2026-03-01 00:00"},
		{"chinese_hao_date", "2024年2月29号", "", "2024-02-29 00:00", "2024-03-01 00:00"},
		{"yearless_month_day", "2月28号", "", "2026-02-28 00:00", "2026-03-01 00:00"},
		{"yearless_cross_year_day", "12月28日", "", "2025-12-28 00:00", "2025-12-29 00:00"},
		{"yearless_month_past", "2月份的账单", "账单", "2026-02-01 00:00", "2026-03-01 00:00"},
		{"yearless_month_cross_year", "12月", "", "2025-12-01 00:00", "2026-01-01 00:00"},
		{"yearless_date_range", "2月25日到3月1日 书签", "书签", "2026-02-25 00:00", "2026-03-01 00:00"},
		{"year_only", "2025年的总结", "", "2025-01-01 00:00", "2026-01-01 00:00"},
		{"topic_before_time", "调整书签 上周三", "调整书签", "2026-02-25 00:00", "2026-02-26 00:00"},
	}

	const layout = "2006-01-02 15:04"
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			topic, window := resolveRecallTime(tt.input, req, time.Time{})
			if window == nil {
				t.Fatalf("%q: expected window, got nil (topic=%q)", tt.input, topic)
			}
			if topic != tt.topic {
				t.Errorf("%q: topic = %q, want %q", tt.input, topic, tt.topic)
			}
			if got := window.Start.Format(layout); got != tt.start {
				t.Errorf("%q: start = %s, want %s", tt.input, got, tt.start)
			}
			if got := window.End.Format(layout); got != tt.end {
				t.Errorf("%q: end = %s, want %s", tt.input, got, tt.end)
			}
			if window.Start.Location() != tz || window.End.Location() != tz {
				t.Errorf("%q: location mismatch: start=%v end=%v want=%v", tt.input, window.Start.Location(), window.End.Location(), tz)
			}
		})
	}
}

func TestResolveRecallTimeCrossMonthLeapAndYearBoundaries(t *testing.T) {
	tz := time.FixedZone("UTC+8", 8*3600)
	const layout = "2006-01-02 15:04"

	tests := []struct {
		name   string
		anchor time.Time
		input  string
		start  string
		end    string
	}{
		// Leap year March 1 (Friday): yesterday is Feb 29, recent 3 days crosses Feb 28-29.
		{"leap_mar1_yesterday", time.Date(2024, 3, 1, 9, 0, 0, 0, tz), "昨天", "2024-02-29 00:00", "2024-03-01 00:00"},
		{"leap_mar1_day_before_evening", time.Date(2024, 3, 1, 9, 0, 0, 0, tz), "前天晚上", "2024-02-28 18:00", "2024-02-29 00:00"},
		{"leap_mar1_recent_3_days", time.Date(2024, 3, 1, 9, 0, 0, 0, tz), "最近三天", "2024-02-28 00:00", "2024-03-02 00:00"},
		{"leap_mar1_last_month", time.Date(2024, 3, 1, 9, 0, 0, 0, tz), "上个月", "2024-02-01 00:00", "2024-03-01 00:00"},

		// Non-leap March 31: previous month MUST be Feb 1..Mar 1 (never Mar 3 overflow!).
		{"mar31_last_month", time.Date(2026, 3, 31, 15, 0, 0, 0, tz), "上个月", "2026-02-01 00:00", "2026-03-01 00:00"},
		{"mar31_recent_one_month", time.Date(2026, 3, 31, 15, 0, 0, 0, tz), "最近一个月", "2026-03-01 00:00", "2026-04-01 00:00"},
		{"mar30_recent_one_month_clamped", time.Date(2026, 3, 30, 15, 0, 0, 0, tz), "最近一个月", "2026-02-28 00:00", "2026-03-31 00:00"},
		{"leap_mar30_recent_one_month_clamped", time.Date(2024, 3, 30, 15, 0, 0, 0, tz), "最近一个月", "2024-02-29 00:00", "2024-03-31 00:00"},

		// Sunday March 1 (non-leap): this week started Mon Feb 23, last week Mon Feb 16.
		{"sun_mar1_this_week", time.Date(2026, 3, 1, 23, 0, 0, 0, tz), "本周", "2026-02-23 00:00", "2026-03-02 00:00"},
		{"sun_mar1_last_wednesday", time.Date(2026, 3, 1, 23, 0, 0, 0, tz), "上周三", "2026-02-18 00:00", "2026-02-19 00:00"},

		// New Year's Day (Thursday 2026-01-01): crosses year boundary cleanly.
		{"jan1_last_wednesday", time.Date(2026, 1, 1, 0, 30, 0, 0, tz), "上周三", "2025-12-24 00:00", "2025-12-25 00:00"},
		{"jan1_day_before_evening", time.Date(2026, 1, 1, 0, 30, 0, 0, tz), "前天晚上", "2025-12-30 18:00", "2025-12-31 00:00"},
		{"jan1_last_month", time.Date(2026, 1, 1, 0, 30, 0, 0, tz), "上个月", "2025-12-01 00:00", "2026-01-01 00:00"},
		{"jan1_recent_3_days", time.Date(2026, 1, 1, 0, 30, 0, 0, tz), "最近三天", "2025-12-30 00:00", "2026-01-02 00:00"},
		{"jan1_last_quarter", time.Date(2026, 1, 1, 0, 30, 0, 0, tz), "上个季度", "2025-10-01 00:00", "2026-01-01 00:00"},
		{"jan10_cross_year_range", time.Date(2026, 1, 10, 10, 0, 0, 0, tz), "12月28日到1月2日", "2025-12-28 00:00", "2026-01-02 00:00"},
		{"jan10_prev_leap_day", time.Date(2025, 1, 10, 10, 0, 0, 0, tz), "2月29日", "2024-02-29 00:00", "2024-03-01 00:00"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			anchor := tt.anchor
			topic, window := resolveRecallTime(tt.input, core.RecallRequest{QueryTimestamp: &anchor}, time.Time{})
			if window == nil || topic != "" {
				t.Fatalf("%q: topic=%q window=%+v", tt.input, topic, window)
			}
			if got := window.Start.Format(layout); got != tt.start {
				t.Errorf("%q: start=%s want=%s", tt.input, got, tt.start)
			}
			if got := window.End.Format(layout); got != tt.end {
				t.Errorf("%q: end=%s want=%s", tt.input, got, tt.end)
			}
		})
	}
}

func TestResolveRecallTimeTimezoneAndDSTBoundaries(t *testing.T) {
	// Same UTC instant: 2026-03-01T01:30:00Z
	// - In UTC+8: 2026-03-01 09:30:00 (March, Sunday)
	// - In UTC-7: 2026-02-28 18:30:00 (February, Saturday)
	instant := time.Date(2026, 3, 1, 1, 30, 0, 0, time.UTC)
	plus8 := instant.In(time.FixedZone("UTC+8", 8*3600))
	minus7 := instant.In(time.FixedZone("UTC-7", -7*3600))

	_, wPlus8Month := resolveRecallTime("上个月", core.RecallRequest{QueryTimestamp: &plus8}, time.Time{})
	_, wMinus7Month := resolveRecallTime("上个月", core.RecallRequest{QueryTimestamp: &minus7}, time.Time{})
	if wPlus8Month == nil || wPlus8Month.Start.Format(time.RFC3339) != "2026-02-01T00:00:00+08:00" ||
		wPlus8Month.End.Format(time.RFC3339) != "2026-03-01T00:00:00+08:00" {
		t.Fatalf("UTC+8 last month = %+v", wPlus8Month)
	}
	if wMinus7Month == nil || wMinus7Month.Start.Format(time.RFC3339) != "2026-01-01T00:00:00-07:00" ||
		wMinus7Month.End.Format(time.RFC3339) != "2026-02-01T00:00:00-07:00" {
		t.Fatalf("UTC-7 last month = %+v", wMinus7Month)
	}

	// Same UTC instant across week boundary: 2026-03-01T20:00:00Z
	// - In UTC+8: 2026-03-02 04:00 (Monday) -> 上周三 = 2026-02-25
	// - In UTC-7: 2026-03-01 13:00 (Sunday) -> 上周三 = 2026-02-18
	weekInstant := time.Date(2026, 3, 1, 20, 0, 0, 0, time.UTC)
	monPlus8 := weekInstant.In(time.FixedZone("UTC+8", 8*3600))
	sunMinus7 := weekInstant.In(time.FixedZone("UTC-7", -7*3600))
	_, wMonWed := resolveRecallTime("上周三", core.RecallRequest{QueryTimestamp: &monPlus8}, time.Time{})
	_, wSunWed := resolveRecallTime("上周三", core.RecallRequest{QueryTimestamp: &sunMinus7}, time.Time{})
	if wMonWed == nil || wMonWed.Start.Format(time.DateOnly) != "2026-02-25" {
		t.Fatalf("UTC+8 Monday 上周三 = %+v", wMonWed)
	}
	if wSunWed == nil || wSunWed.Start.Format(time.DateOnly) != "2026-02-18" {
		t.Fatalf("UTC-7 Sunday 上周三 = %+v", wSunWed)
	}

	// DST transition in America/Los_Angeles (2026-03-08 spring forward).
	la, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Skipf("America/Los_Angeles tzdata unavailable: %v", err)
	}
	dstAnchor := time.Date(2026, 3, 9, 10, 0, 0, 0, la)
	_, wDstYest := resolveRecallTime("昨天", core.RecallRequest{QueryTimestamp: &dstAnchor}, time.Time{})
	if wDstYest == nil || wDstYest.Start.Format(time.RFC3339) != "2026-03-08T00:00:00-08:00" ||
		wDstYest.End.Format(time.RFC3339) != "2026-03-09T00:00:00-07:00" {
		t.Fatalf("DST yesterday = %+v", wDstYest)
	}
	_, wDstEve := resolveRecallTime("前天晚上", core.RecallRequest{QueryTimestamp: &dstAnchor}, time.Time{})
	if wDstEve == nil || wDstEve.Start.Format(time.RFC3339) != "2026-03-07T18:00:00-08:00" ||
		wDstEve.End.Format(time.RFC3339) != "2026-03-08T00:00:00-08:00" {
		t.Fatalf("DST 前天晚上 = %+v", wDstEve)
	}
}

func TestResolveRecallTimeRejectsAmbiguousAndRedundantNumbers(t *testing.T) {
	anchor := time.Date(2026, 3, 2, 14, 30, 0, 0, time.FixedZone("UTC+8", 8*3600))
	req := core.RecallRequest{QueryTimestamp: &anchor}

	negatives := []string{
		// Multiple times
		"昨天和今天",
		"昨天和前天做了什么",
		"上周三和上周五",
		"上个月和这个月对比",
		"最近三天和上周的区别",
		"昨天和明天",
		"2025-01-01至2025-02-01 2024-12-23",
		"两年前的今天",
		"昨天 2025-02-29",

		// Redundant numbers & identifiers
		"修复3个书签",
		"端口 8080 和 9090",
		"HTTP 502 错误",
		"耗时3天",
		"第3天复盘",
		"3个月的计划",
		"2024",
		"最近",
		"最近几天",
		"最近0天",
		"最近999天",
		"最近3.5天",
		"第3天前",
		"build-2025-10-01",
		"v2024-02-01",
		"2024-02-01-rc1",
		"http://example.com/2026/03/01",
		"log_2026-03-01.txt",
		"2026-03-01T10:00:00Z",

		// Imperatives & casual non-recall statements
		"今天帮我改代码",
		"今天帮我改代码？",
		"今天请帮我写测试",
		"今天天气真好",
		"我昨天在写代码",

		// Future, recurring, open-ended, and invalid dates
		"明天做什么",
		"下周三开会",
		"下个月的计划",
		"每周三例会",
		"每天的日报",
		"since yesterday",
		"从昨天起",
		"从上周三开始",
		"上周三之前的会议",
		"2024年以来的变更",
		"昨天以后",
		"before yesterday",
		"截至 昨天",
		"2025-02-29",
		"2026-02-30",
		"2024年2月30日",
		"2024年2月310日",
		"上个月31号",
		"13月",
		"0月",
		"2024-03-01至2024-02-01 部署",
	}

	for _, input := range negatives {
		topic, window := resolveRecallTime(input, req, anchor)
		if window != nil || topic != input {
			t.Errorf("unexpected window for %q: topic=%q window=%+v", input, topic, window)
		}
	}

	// Zero anchor must not resolve relative expressions.
	if topic, window := resolveRecallTime("上周三", core.RecallRequest{}, time.Time{}); window != nil || topic != "上周三" {
		t.Errorf("resolved relative date without anchor: topic=%q window=%+v", topic, window)
	}
	// AsOfTime disables time window inference.
	asOf := anchor
	if topic, window := resolveRecallTime("上周三", core.RecallRequest{AsOfTime: &asOf, QueryTimestamp: &anchor}, anchor); window != nil || topic != "上周三" {
		t.Errorf("inferred window with AsOfTime set: topic=%q window=%+v", topic, window)
	}
	// Queries > 512 bytes disable inference.
	longQuery := "昨天 " + strings.Repeat("a", 520)
	if topic, window := resolveRecallTime(longQuery, req, anchor); window != nil || topic != longQuery {
		t.Errorf("inferred window for >512 byte query: window=%+v", window)
	}
}

func TestFactValiditySemanticsUnchanged(t *testing.T) {
	anchor := time.Date(2026, 3, 2, 14, 30, 0, 0, time.FixedZone("UTC+8", 8*3600))

	// Existing fact validity bounds remain unchanged.
	from, to, ev := ExtractTemporalBounds("从2024年2月起我住在成都", anchor)
	if from == nil || from.Format(time.DateOnly) != "2024-02-01" || to != nil || ev != "从2024年2月起" {
		t.Fatalf("since fact changed: %v %v %q", from, to, ev)
	}
	from, to, ev = ExtractTemporalBounds("上周我住在成都", anchor)
	if from == nil || to == nil || from.Format(time.DateOnly) != "2026-02-23" || to.Format(time.DateOnly) != "2026-03-02" || ev != "上周" {
		t.Fatalf("last week fact changed: %v %v %q", from, to, ev)
	}

	// Recall-only colloquial windows must not alter fact validity extraction.
	for _, sentence := range []string{"最近三天我住在成都", "前天晚上我住在成都", "上个月我住在成都"} {
		if f, t2, e := ExtractTemporalBounds(sentence, anchor); f != nil || t2 != nil || e != "" {
			t.Errorf("fact validity unexpectedly parsed recall-only expression %q: %v %v %q", sentence, f, t2, e)
		}
	}
}
