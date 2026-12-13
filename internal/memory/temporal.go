package memory

import (
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"
)

const calendarDate = `(?:[0-9]{4}-[0-9]{2}(?:-[0-9]{2})?|[0-9]{4}年[0-9]{1,2}月(?:[0-9]{1,2}日)?)`

const relativeDate = `昨天|今天|去年|上周|\b(?:yesterday|today|last year|last week)\b`

var (
	dateRange    = regexp.MustCompile(`(?i)(?:\bfrom\s+|从\s+)?(` + calendarDate + `)\s*(?:\bto\b|至|到)\s*(` + calendarDate + `)(?:止)?`)
	dateSince    = regexp.MustCompile(`(?i)(?:\bsince\s+(` + calendarDate + `|` + relativeDate + `)|从\s*(` + calendarDate + `|` + relativeDate + `)\s*(?:起|开始|以来))`)
	dateSingle   = regexp.MustCompile(`(?i)` + calendarDate + `|` + relativeDate)
	isoDate      = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}(?:-[0-9]{2})?$`)
	changeStance = regexp.MustCompile(`(?i)改为|改用|搬到|不再|\b(?:switched to|moved to|no longer)\b`)
)

// ExtractTemporalBounds interprets dates in the anchor's calendar. Explicit
// range endpoints are exclusive. A standalone date denotes its calendar day
// or month, and a "since" expression leaves the upper endpoint open.
func ExtractTemporalBounds(sentence string, anchor time.Time) (*time.Time, *time.Time, string) {
	if m := dateRange.FindStringSubmatch(sentence); m != nil {
		from, _, ok := parseCalendarDate(m[1], anchor.Location())
		to, _, valid := parseCalendarDate(m[2], anchor.Location())
		if ok && valid && from.Before(to) {
			return &from, &to, m[0]
		}
		return nil, nil, ""
	}
	if m := dateSince.FindStringSubmatch(sentence); m != nil {
		from, _, _ := ExtractTemporalBounds(m[1]+m[2], anchor)
		if from != nil {
			return from, nil, m[0]
		}
		return nil, nil, ""
	}
	evidence := dateSingle.FindString(sentence)
	// Multiple independent dates do not establish a single truth interval.
	if evidence == "" || len(dateSingle.FindAllString(sentence, 2)) != 1 {
		return nil, nil, ""
	}
	var from, to time.Time
	switch strings.ToLower(evidence) {
	case "昨天", "yesterday", "今天", "today", "去年", "last year", "上周", "last week":
		if anchor.IsZero() {
			return nil, nil, ""
		}
		today := time.Date(anchor.Year(), anchor.Month(), anchor.Day(), 0, 0, 0, 0, anchor.Location())
		switch strings.ToLower(evidence) {
		case "昨天", "yesterday":
			from, to = today.AddDate(0, 0, -1), today
		case "今天", "today":
			from, to = today, today.AddDate(0, 0, 1)
		case "去年", "last year":
			to = time.Date(anchor.Year(), 1, 1, 0, 0, 0, 0, anchor.Location())
			from = to.AddDate(-1, 0, 0)
		default:
			to = today.AddDate(0, 0, -(int(today.Weekday())+6)%7)
			from = to.AddDate(0, 0, -7)
		}
	default:
		var ok bool
		from, to, ok = parseCalendarDate(evidence, anchor.Location())
		if !ok {
			return nil, nil, ""
		}
	}
	return &from, &to, evidence
}

func parseCalendarDate(raw string, loc *time.Location) (time.Time, time.Time, bool) {
	if raw == "" {
		return time.Time{}, time.Time{}, false
	}
	parts := strings.Split(strings.NewReplacer("年", "-", "月", "-", "日", "").Replace(strings.TrimSuffix(raw, "月")), "-")
	if !strings.Contains(raw, "年") && !isoDate.MatchString(raw) {
		return time.Time{}, time.Time{}, false
	}
	year, _ := strconv.Atoi(parts[0])
	month, _ := strconv.Atoi(parts[1])
	day := 1
	if len(parts) == 3 {
		day, _ = strconv.Atoi(parts[2])
	}
	from := time.Date(year, time.Month(month), day, 0, 0, 0, 0, loc)
	if year == 0 || from.Day() != day || int(from.Month()) != month {
		return time.Time{}, time.Time{}, false
	}
	if len(parts) == 2 {
		return from, from.AddDate(0, 1, 0), true
	}
	return from, from.AddDate(0, 0, 1), true
}

func groundFact(fact FactTriple, anchor time.Time) FactTriple {
	fact.ValidFrom, fact.ValidTo, fact.TimeEvidence = ExtractTemporalBounds(fact.Sentence, anchor)
	fact.StanceDelta = changeStance.FindString(fact.Sentence)
	return fact
}

func optionalTimestamp(t *time.Time) pgtype.Timestamptz {
	if t == nil {
		return pgtype.Timestamptz{}
	}
	return timestamp(*t)
}

type recallTemporalMatch struct {
	start    time.Time
	end      time.Time
	raw      string
	startIdx int
	endIdx   int
}

const (
	recallDayPartPattern = `凌晨|清晨|早上|早晨|早间|上午|中午|午间|下午|午后|傍晚|晚上|晚间|夜里|夜间|深夜|半夜`
	recallSmallNum       = `(?:[0-9]+|[二三四五六七八九]十[一二三四五六七八九]?|十[一二三四五六七八九]?|[一二两三四五六七八九])`
	recallRollingMulti   = `(?:[2-9]|[1-9][0-9]+|[二三四五六七八九]十[一二三四五六七八九]?|十[一二三四五六七八九]?|[二两三四五六七八九])`
	recallRangeDate      = `(?:[0-9]{4}-[0-9]{2}(?:-[0-9]{2})?|[0-9]{4}/[0-9]{1,2}(?:/[0-9]{1,2})?|[0-9]{4}年[0-9]{1,2}月(?:[0-9]{1,2}[日号]|份)?|[0-9]{1,2}月[0-9]{1,2}[日号])`
	recallRelSinceTarget = `(?:大前天|前天|前日|昨天|昨日|今天|今日|(?:上上(?:一)?(?:个)?|上(?:一)?(?:个)?|本|这(?:一)?(?:个)?)(?:周|星期|礼拜)(?:[一二三四五六日天末])?|上上(?:一)?个?月|上(?:一)?个?月|本月|这(?:一)?个?月|去年|今年|前年|\b(?:yesterday|today|last week|last month|last year)\b)`
)

var (
	recallSinceRe = regexp.MustCompile(`(?i)^(?:\bsince\s+(?:` + recallRangeDate + `|` + recallRelSinceTarget + `)|从\s*(?:` + recallRangeDate + `|` + recallRelSinceTarget + `)\s*(?:起|开始|以来))$`)
	recallRangeRe = regexp.MustCompile(`(?i)^(?:\bfrom\s+|从\s*)?(` + recallRangeDate + `)\s*(?:\bto\b|至|到)\s*(` + recallRangeDate + `)(?:止)?$`)
	recallDisqRe  = regexp.MustCompile(`(?i)^(?:大后天|后天|明日|明天|下(?:一)?(?:个)?(?:周|星期|礼拜)(?:[一二三四五六日天末])?|下(?:一)?个?月|明年|后年|每(?:天|日|(?:个)?(?:周|星期|礼拜)(?:[一二三四五六日天末])?|(?:个)?月|年)|\b(?:tomorrow|next\s+(?:week|month|year)|every\s+(?:day|week|month|year))\b)$`)

	recallRollingZhRe = regexp.MustCompile(`^(?:最近|近|过去)(` + recallSmallNum + `)(天|日|(?:个)?(?:周|星期|礼拜)|个月|(?:个)?小时|年)$`)
	recallRollingThis = regexp.MustCompile(`^这(` + recallRollingMulti + `)(天|日|(?:个)?(?:周|星期|礼拜)|个月)$`)
	recallRollingEnRe = regexp.MustCompile(`(?i)^(?:last|past)\s+([0-9]+)\s+(days?|weeks?|months?|hours?|years?)$`)
	recallAgoZhRe     = regexp.MustCompile(`^(` + recallSmallNum + `)(天|日|(?:个)?(?:周|星期|礼拜)|个月|年)前(` + recallDayPartPattern + `)?$`)
	recallAgoEnRe     = regexp.MustCompile(`(?i)^([0-9]+)\s+(days?|weeks?|months?|years?)\s+ago$`)

	recallRelYearDateRe  = regexp.MustCompile(`^(今年|去年|前年)([0-9]{1,2})月(?:([0-9]{1,2})[日号](` + recallDayPartPattern + `)?|份)?$`)
	recallRelMonthDateRe = regexp.MustCompile(`^(上上(?:一)?个?月|上(?:一)?个?月|本月|这(?:一)?个?月)([0-9]{1,2})[日号](` + recallDayPartPattern + `)?$`)
	recallRelWeekRe      = regexp.MustCompile(`^(上上(?:一)?(?:个)?|上(?:一)?(?:个)?|本|这(?:一)?(?:个)?)(?:周|星期|礼拜)(?:([一二三四五六日天])(` + recallDayPartPattern + `)?|(末))?$`)
	recallBareWeekdayRe  = regexp.MustCompile(`^(?:星期|礼拜|周)([一二三四五六日天])(` + recallDayPartPattern + `)?$`)
	recallRelDayRe       = regexp.MustCompile(`^(大前天|前天|前日|昨天|昨日|今天|今日)(` + recallDayPartPattern + `)?$`)
	recallCalWithPartRe  = regexp.MustCompile(`^([0-9]{4}-[0-9]{2}-[0-9]{2}|[0-9]{4}/[0-9]{1,2}/[0-9]{1,2}|[0-9]{4}年[0-9]{1,2}月[0-9]{1,2}[日号]|[0-9]{1,2}月[0-9]{1,2}[日号])(` + recallDayPartPattern + `)?$`)
	recallMonthOnlyRe    = regexp.MustCompile(`^([0-9]{1,2})月份?$`)
	recallYearOnlyRe     = regexp.MustCompile(`^([0-9]{4})年$`)

	recallTimeTokenRe = regexp.MustCompile(`(?i)` + strings.Join([]string{
		`(?:\bsince\s+(?:` + recallRangeDate + `|` + recallRelSinceTarget + `)|从\s*(?:` + recallRangeDate + `|` + recallRelSinceTarget + `)\s*(?:起|开始|以来))`,
		`(?:\bfrom\s+|从\s*)?` + recallRangeDate + `\s*(?:\bto\b|至|到)\s*` + recallRangeDate + `(?:止)?`,
		`(?:大后天|后天|明日|明天|下(?:一)?(?:个)?(?:周|星期|礼拜)(?:[一二三四五六日天末])?|下(?:一)?个?月|明年|后年|每(?:天|日|(?:个)?(?:周|星期|礼拜)(?:[一二三四五六日天末])?|(?:个)?月|年)|\b(?:tomorrow|next\s+(?:week|month|year)|every\s+(?:day|week|month|year))\b)`,
		`(?:最近|近|过去)` + recallSmallNum + `(?:天|日|(?:个)?(?:周|星期|礼拜)|个月|(?:个)?小时|年)`,
		`这` + recallRollingMulti + `(?:天|日|(?:个)?(?:周|星期|礼拜)|个月)`,
		`\b(?:last|past)\s+[0-9]+\s+(?:days?|weeks?|months?|hours?|years?)\b`,
		recallSmallNum + `(?:(?:天|日)前(?:` + recallDayPartPattern + `)?|(?:(?:个)?(?:周|星期|礼拜)|个月|年)前)`,
		`\b[0-9]+\s+(?:days?|weeks?|months?|years?)\s+ago\b`,
		`(?:今年|去年|前年)[0-9]{1,2}月(?:[0-9]{1,2}[日号](?:` + recallDayPartPattern + `)?|份)?`,
		`(?:上上(?:一)?个?月|上(?:一)?个?月|本月|这(?:一)?个?月)[0-9]{1,2}[日号](?:` + recallDayPartPattern + `)?`,
		`(?:上上(?:一)?(?:个)?|上(?:一)?(?:个)?|本|这(?:一)?(?:个)?)(?:周|星期|礼拜)(?:[一二三四五六日天](?:` + recallDayPartPattern + `)?|末)?`,
		`(?:星期|礼拜|周)[一二三四五六日天](?:` + recallDayPartPattern + `)?`,
		`昨晚|今晚|前晚|昨早|今早|昨夜|今夜`,
		`(?:大前天|前天|前日|昨天|昨日|今天|今日)(?:` + recallDayPartPattern + `)?`,
		`上上(?:一)?个?月|上(?:一)?个?月|本月|这(?:一)?个?月|上个?季度|本季度|这个季度|今年|去年|前年|\b(?:yesterday|today|this week|last week|this month|last month|this year|last year)\b`,
		`[0-9]{4}-[0-9]{2}-[0-9]{2}(?:` + recallDayPartPattern + `)?`,
		`[0-9]{4}-[0-9]{2}`,
		`[0-9]{4}/[0-9]{1,2}/[0-9]{1,2}(?:` + recallDayPartPattern + `)?`,
		`[0-9]{4}/[0-9]{1,2}`,
		`[0-9]{4}年[0-9]{1,2}月[0-9]{1,2}[日号](?:` + recallDayPartPattern + `)?`,
		`[0-9]{4}年[0-9]{1,2}月(?:份)?`,
		`[0-9]{4}年`,
		`[0-9]{1,2}月[0-9]{1,2}[日号](?:` + recallDayPartPattern + `)?`,
		`[0-9]{1,2}月(?:份)?`,
	}, "|"))
)

func extractRecallTemporalBounds(query string, anchor time.Time) (recallTemporalMatch, bool) {
	rawMatches := recallTimeTokenRe.FindAllStringIndex(query, -1)
	if len(rawMatches) == 0 {
		return recallTemporalMatch{}, false
	}
	var valid [][2]int
	for _, span := range rawMatches {
		start, end := span[0], span[1]
		if !validRecallTokenBoundary(query, start, end) {
			continue
		}
		if trimmedEnd, ok := adjustAmbiguousWeekdaySpan(query, start, end); ok {
			end = trimmedEnd
		} else {
			continue
		}
		valid = append(valid, [2]int{start, end})
	}
	// Multiple temporal expressions are ambiguous and must not silently filter recall.
	if len(valid) != 1 {
		return recallTemporalMatch{}, false
	}
	span := valid[0]
	raw := query[span[0]:span[1]]
	start, end, ok := parseRecallTemporalToken(raw, anchor)
	if !ok || !start.Before(end) {
		return recallTemporalMatch{}, false
	}
	return recallTemporalMatch{
		start:    start,
		end:      end,
		raw:      raw,
		startIdx: span[0],
		endIdx:   span[1],
	}, true
}

func validRecallTokenBoundary(query string, start, end int) bool {
	raw := query[start:end]
	first, _ := utf8DecodeFirstRune(raw)
	last, _ := utf8DecodeLastRune(raw)
	var prev, next rune
	if start > 0 {
		prev, _ = utf8DecodeLastRune(query[:start])
	}
	if end < len(query) {
		next, _ = utf8DecodeFirstRune(query[end:])
	}
	if isASCIITokenChar(first) && isASCIITokenJoiner(prev) {
		return false
	}
	if isASCIITokenChar(last) && isASCIITokenJoiner(next) {
		return false
	}
	// Prevent matching YYYY年 / YYYY年M月 when followed directly by malformed digits (e.g. 2024年2月310日).
	if (last == '年' || last == '月') && next >= '0' && next <= '9' {
		return false
	}
	// Avoid matching ordinal or compound numerals (e.g. 第3天前, 每三天前, 一百三天前).
	if recallAgoZhRe.MatchString(raw) {
		if prev != 0 && strings.ContainsRune("第每近一二三四五六七八九十两零百千万", prev) {
			return false
		}
	}
	// Avoid matching bare M月 when attached to counters, ordinals, or relative prefixes.
	if recallMonthOnlyRe.MatchString(raw) {
		if prev != 0 && (isASCIITokenJoiner(prev) || strings.ContainsRune("个第每上下本这去今前年正腊", prev)) {
			return false
		}
	}
	// Avoid matching bare 周一..周日 when preceded by counters/prefixes (e.g. 每周三, 两周一起).
	if recallBareWeekdayRe.MatchString(raw) {
		if prev != 0 && strings.ContainsRune("上下本这每个一二两三四五六七八九十第", prev) {
			return false
		}
	}
	return true
}

// adjustAmbiguousWeekdaySpan prevents phrases like "上周一起做了什么" or "上周三个书签"
// from consuming the leading numeral of the next phrase as a weekday suffix.
func adjustAmbiguousWeekdaySpan(query string, start, end int) (int, bool) {
	if end >= len(query) {
		return end, true
	}
	raw := query[start:end]
	next, _ := utf8DecodeFirstRune(query[end:])
	const nonWeekdayFollow = "个天日次直起些点共半整趟回遍周月年条项名位家台套篇版期万千百十"
	if !strings.ContainsRune(nonWeekdayFollow, next) {
		return end, true
	}
	if m := recallRelWeekRe.FindStringSubmatch(raw); m != nil && m[2] != "" && m[3] == "" {
		return end - len(m[2]), true
	}
	if m := recallBareWeekdayRe.FindStringSubmatch(raw); m != nil && m[2] == "" {
		return 0, false
	}
	return end, true
}

func parseRecallTemporalToken(raw string, anchor time.Time) (time.Time, time.Time, bool) {
	if recallSinceRe.MatchString(raw) || recallDisqRe.MatchString(raw) {
		return time.Time{}, time.Time{}, false
	}
	if recallRangeRe.MatchString(raw) {
		return parseRecallRange(raw, anchor)
	}
	if from, to, ok := parseRecallRolling(raw, anchor); ok {
		return from, to, true
	}
	if from, to, ok := parseRecallAgo(raw, anchor); ok {
		return from, to, true
	}
	if from, to, ok := parseRecallCompoundRelative(raw, anchor); ok {
		return from, to, true
	}
	if from, to, ok := parseRecallWeek(raw, anchor); ok {
		return from, to, true
	}
	if from, to, ok := parseRecallDay(raw, anchor); ok {
		return from, to, true
	}
	if from, to, ok := parseRecallPeriod(raw, anchor); ok {
		return from, to, true
	}
	return parseRecallCalendar(raw, anchor)
}

func parseRecallRange(raw string, anchor time.Time) (time.Time, time.Time, bool) {
	m := recallRangeRe.FindStringSubmatch(raw)
	if m == nil {
		return time.Time{}, time.Time{}, false
	}
	from, _, _, ok1 := parseRecallDateEndpoint(m[1], anchor)
	to, _, _, ok2 := parseRecallDateEndpoint(m[2], anchor)
	if !ok1 || !ok2 || !from.Before(to) {
		return time.Time{}, time.Time{}, false
	}
	return from, to, true
}

func parseRecallRolling(raw string, anchor time.Time) (time.Time, time.Time, bool) {
	var numStr, unit string
	if m := recallRollingZhRe.FindStringSubmatch(raw); m != nil {
		numStr, unit = m[1], m[2]
	} else if m := recallRollingThis.FindStringSubmatch(raw); m != nil {
		numStr, unit = m[1], m[2]
	} else if m := recallRollingEnRe.FindStringSubmatch(raw); m != nil {
		numStr, unit = m[1], strings.ToLower(m[2])
	} else {
		return time.Time{}, time.Time{}, false
	}
	if anchor.IsZero() {
		return time.Time{}, time.Time{}, false
	}
	n, ok := parseSmallInt(numStr)
	if !ok || n <= 0 {
		return time.Time{}, time.Time{}, false
	}
	today := calendarDayStart(anchor)
	tomorrow := today.AddDate(0, 0, 1)
	switch {
	case unit == "天" || unit == "日" || unit == "day" || unit == "days":
		if n > 366 {
			return time.Time{}, time.Time{}, false
		}
		return today.AddDate(0, 0, -(n - 1)), tomorrow, true
	case strings.HasSuffix(unit, "周") || strings.HasSuffix(unit, "星期") || strings.HasSuffix(unit, "礼拜") || unit == "week" || unit == "weeks":
		if n > 52 {
			return time.Time{}, time.Time{}, false
		}
		return today.AddDate(0, 0, -(n*7 - 1)), tomorrow, true
	case unit == "个月" || unit == "month" || unit == "months":
		if n > 24 {
			return time.Time{}, time.Time{}, false
		}
		return shiftMonthsClamped(tomorrow, -n), tomorrow, true
	case unit == "年" || unit == "year" || unit == "years":
		if n > 10 {
			return time.Time{}, time.Time{}, false
		}
		return shiftMonthsClamped(tomorrow, -12*n), tomorrow, true
	case strings.HasSuffix(unit, "小时") || unit == "hour" || unit == "hours":
		if n > 72 {
			return time.Time{}, time.Time{}, false
		}
		return anchor.Add(-time.Duration(n) * time.Hour), anchor, true
	default:
		return time.Time{}, time.Time{}, false
	}
}

func parseRecallAgo(raw string, anchor time.Time) (time.Time, time.Time, bool) {
	var numStr, unit, part string
	if m := recallAgoZhRe.FindStringSubmatch(raw); m != nil {
		numStr, unit, part = m[1], m[2], m[3]
	} else if m := recallAgoEnRe.FindStringSubmatch(raw); m != nil {
		numStr, unit = m[1], strings.ToLower(m[2])
	} else {
		return time.Time{}, time.Time{}, false
	}
	if anchor.IsZero() {
		return time.Time{}, time.Time{}, false
	}
	n, ok := parseSmallInt(numStr)
	if !ok || n <= 0 {
		return time.Time{}, time.Time{}, false
	}
	today := calendarDayStart(anchor)
	switch {
	case unit == "天" || unit == "日" || unit == "day" || unit == "days":
		if n > 366 {
			return time.Time{}, time.Time{}, false
		}
		day := today.AddDate(0, 0, -n)
		if part != "" {
			return applyDayPart(day, part)
		}
		return day, day.AddDate(0, 0, 1), true
	case strings.HasSuffix(unit, "周") || strings.HasSuffix(unit, "星期") || strings.HasSuffix(unit, "礼拜") || unit == "week" || unit == "weeks":
		if n > 52 {
			return time.Time{}, time.Time{}, false
		}
		start := mondayOfWeek(today).AddDate(0, 0, -7*n)
		return start, start.AddDate(0, 0, 7), true
	case unit == "个月" || unit == "month" || unit == "months":
		if n > 24 {
			return time.Time{}, time.Time{}, false
		}
		monthStart := time.Date(anchor.Year(), anchor.Month(), 1, 0, 0, 0, 0, anchor.Location())
		start := monthStart.AddDate(0, -n, 0)
		return start, start.AddDate(0, 1, 0), true
	case unit == "年" || unit == "year" || unit == "years":
		if n > 10 {
			return time.Time{}, time.Time{}, false
		}
		yearStart := time.Date(anchor.Year(), 1, 1, 0, 0, 0, 0, anchor.Location())
		start := yearStart.AddDate(-n, 0, 0)
		return start, start.AddDate(1, 0, 0), true
	default:
		return time.Time{}, time.Time{}, false
	}
}

func parseRecallCompoundRelative(raw string, anchor time.Time) (time.Time, time.Time, bool) {
	if m := recallRelYearDateRe.FindStringSubmatch(raw); m != nil {
		if anchor.IsZero() {
			return time.Time{}, time.Time{}, false
		}
		year := anchor.Year()
		switch m[1] {
		case "去年":
			year--
		case "前年":
			year -= 2
		}
		month, err := strconv.Atoi(m[2])
		if err != nil || month < 1 || month > 12 {
			return time.Time{}, time.Time{}, false
		}
		if m[3] == "" {
			start := time.Date(year, time.Month(month), 1, 0, 0, 0, 0, anchor.Location())
			return start, start.AddDate(0, 1, 0), true
		}
		day, err := strconv.Atoi(m[3])
		if err != nil {
			return time.Time{}, time.Time{}, false
		}
		d := time.Date(year, time.Month(month), day, 0, 0, 0, 0, anchor.Location())
		if d.Year() != year || int(d.Month()) != month || d.Day() != day {
			return time.Time{}, time.Time{}, false
		}
		if m[4] != "" {
			return applyDayPart(d, m[4])
		}
		return d, d.AddDate(0, 0, 1), true
	}
	if m := recallRelMonthDateRe.FindStringSubmatch(raw); m != nil {
		if anchor.IsZero() {
			return time.Time{}, time.Time{}, false
		}
		monthStart := time.Date(anchor.Year(), anchor.Month(), 1, 0, 0, 0, 0, anchor.Location())
		switch {
		case strings.HasPrefix(m[1], "上上"):
			monthStart = monthStart.AddDate(0, -2, 0)
		case strings.HasPrefix(m[1], "上"):
			monthStart = monthStart.AddDate(0, -1, 0)
		}
		day, err := strconv.Atoi(m[2])
		if err != nil {
			return time.Time{}, time.Time{}, false
		}
		d := time.Date(monthStart.Year(), monthStart.Month(), day, 0, 0, 0, 0, anchor.Location())
		if d.Year() != monthStart.Year() || d.Month() != monthStart.Month() || d.Day() != day {
			return time.Time{}, time.Time{}, false
		}
		if m[3] != "" {
			return applyDayPart(d, m[3])
		}
		return d, d.AddDate(0, 0, 1), true
	}
	return time.Time{}, time.Time{}, false
}

func parseRecallWeek(raw string, anchor time.Time) (time.Time, time.Time, bool) {
	if m := recallRelWeekRe.FindStringSubmatch(raw); m != nil {
		if anchor.IsZero() {
			return time.Time{}, time.Time{}, false
		}
		monday := mondayOfWeek(calendarDayStart(anchor))
		switch {
		case strings.HasPrefix(m[1], "上上"):
			monday = monday.AddDate(0, 0, -14)
		case strings.HasPrefix(m[1], "上"):
			monday = monday.AddDate(0, 0, -7)
		}
		if m[4] == "末" {
			return monday.AddDate(0, 0, 5), monday.AddDate(0, 0, 7), true
		}
		if m[2] != "" {
			r, _ := utf8DecodeFirstRune(m[2])
			offset, ok := parseWeekdayOffset(r)
			if !ok {
				return time.Time{}, time.Time{}, false
			}
			day := monday.AddDate(0, 0, offset)
			if m[3] != "" {
				return applyDayPart(day, m[3])
			}
			return day, day.AddDate(0, 0, 1), true
		}
		return monday, monday.AddDate(0, 0, 7), true
	}
	if m := recallBareWeekdayRe.FindStringSubmatch(raw); m != nil {
		if anchor.IsZero() {
			return time.Time{}, time.Time{}, false
		}
		today := calendarDayStart(anchor)
		r, _ := utf8DecodeFirstRune(m[1])
		offset, ok := parseWeekdayOffset(r)
		if !ok {
			return time.Time{}, time.Time{}, false
		}
		day := mondayOfWeek(today).AddDate(0, 0, offset)
		if day.After(today) {
			day = day.AddDate(0, 0, -7)
		}
		if m[2] != "" {
			return applyDayPart(day, m[2])
		}
		return day, day.AddDate(0, 0, 1), true
	}
	return time.Time{}, time.Time{}, false
}

func parseRecallDay(raw string, anchor time.Time) (time.Time, time.Time, bool) {
	switch raw {
	case "今晚", "今夜", "今早", "昨晚", "昨夜", "昨早", "前晚":
		if anchor.IsZero() {
			return time.Time{}, time.Time{}, false
		}
		today := calendarDayStart(anchor)
		switch raw {
		case "今晚", "今夜":
			return applyDayPart(today, "晚上")
		case "今早":
			return applyDayPart(today, "早上")
		case "昨晚", "昨夜":
			return applyDayPart(today.AddDate(0, 0, -1), "晚上")
		case "昨早":
			return applyDayPart(today.AddDate(0, 0, -1), "早上")
		case "前晚":
			return applyDayPart(today.AddDate(0, 0, -2), "晚上")
		}
	}
	m := recallRelDayRe.FindStringSubmatch(raw)
	if m == nil {
		return time.Time{}, time.Time{}, false
	}
	if anchor.IsZero() {
		return time.Time{}, time.Time{}, false
	}
	today := calendarDayStart(anchor)
	var day time.Time
	switch m[1] {
	case "今天", "今日":
		day = today
	case "昨天", "昨日":
		day = today.AddDate(0, 0, -1)
	case "前天", "前日":
		day = today.AddDate(0, 0, -2)
	case "大前天":
		day = today.AddDate(0, 0, -3)
	default:
		return time.Time{}, time.Time{}, false
	}
	if m[2] != "" {
		return applyDayPart(day, m[2])
	}
	return day, day.AddDate(0, 0, 1), true
}

func parseRecallPeriod(raw string, anchor time.Time) (time.Time, time.Time, bool) {
	lower := strings.ToLower(raw)
	switch lower {
	case "yesterday", "today", "this week", "last week", "this month", "last month", "this year", "last year",
		"上上个月", "上上一个月", "上上月", "上个月", "上一个月", "上月", "本月", "这个月", "这一个月", "这月",
		"上个季度", "上季度", "本季度", "这个季度", "今年", "去年", "前年":
		if anchor.IsZero() {
			return time.Time{}, time.Time{}, false
		}
	default:
		return time.Time{}, time.Time{}, false
	}
	today := calendarDayStart(anchor)
	monthStart := time.Date(anchor.Year(), anchor.Month(), 1, 0, 0, 0, 0, anchor.Location())
	yearStart := time.Date(anchor.Year(), 1, 1, 0, 0, 0, 0, anchor.Location())
	switch lower {
	case "yesterday":
		return today.AddDate(0, 0, -1), today, true
	case "today":
		return today, today.AddDate(0, 0, 1), true
	case "this week":
		monday := mondayOfWeek(today)
		return monday, monday.AddDate(0, 0, 7), true
	case "last week":
		monday := mondayOfWeek(today)
		return monday.AddDate(0, 0, -7), monday, true
	case "本月", "这个月", "这一个月", "这月", "this month":
		return monthStart, monthStart.AddDate(0, 1, 0), true
	case "上个月", "上一个月", "上月", "last month":
		return monthStart.AddDate(0, -1, 0), monthStart, true
	case "上上个月", "上上一个月", "上上月":
		return monthStart.AddDate(0, -2, 0), monthStart.AddDate(0, -1, 0), true
	case "本季度", "这个季度":
		qMonth := ((int(anchor.Month()) - 1) / 3 * 3) + 1
		qStart := time.Date(anchor.Year(), time.Month(qMonth), 1, 0, 0, 0, 0, anchor.Location())
		return qStart, qStart.AddDate(0, 3, 0), true
	case "上个季度", "上季度":
		qMonth := ((int(anchor.Month()) - 1) / 3 * 3) + 1
		qStart := time.Date(anchor.Year(), time.Month(qMonth), 1, 0, 0, 0, 0, anchor.Location())
		return qStart.AddDate(0, -3, 0), qStart, true
	case "今年", "this year":
		return yearStart, yearStart.AddDate(1, 0, 0), true
	case "去年", "last year":
		return yearStart.AddDate(-1, 0, 0), yearStart, true
	case "前年":
		return yearStart.AddDate(-2, 0, 0), yearStart.AddDate(-1, 0, 0), true
	default:
		return time.Time{}, time.Time{}, false
	}
}

func parseRecallCalendar(raw string, anchor time.Time) (time.Time, time.Time, bool) {
	if m := recallCalWithPartRe.FindStringSubmatch(raw); m != nil {
		from, to, isDay, ok := parseRecallDateEndpoint(m[1], anchor)
		if !ok {
			return time.Time{}, time.Time{}, false
		}
		if m[2] != "" {
			if !isDay {
				return time.Time{}, time.Time{}, false
			}
			return applyDayPart(from, m[2])
		}
		return from, to, true
	}
	if m := recallYearOnlyRe.FindStringSubmatch(raw); m != nil {
		year, err := strconv.Atoi(m[1])
		if err != nil || year < 1900 || year > 2100 {
			return time.Time{}, time.Time{}, false
		}
		start := time.Date(year, 1, 1, 0, 0, 0, 0, anchor.Location())
		return start, start.AddDate(1, 0, 0), true
	}
	if m := recallMonthOnlyRe.FindStringSubmatch(raw); m != nil {
		if anchor.IsZero() {
			return time.Time{}, time.Time{}, false
		}
		month, err := strconv.Atoi(m[1])
		if err != nil || month < 1 || month > 12 {
			return time.Time{}, time.Time{}, false
		}
		year := anchor.Year()
		if month > int(anchor.Month()) {
			year--
		}
		start := time.Date(year, time.Month(month), 1, 0, 0, 0, 0, anchor.Location())
		return start, start.AddDate(0, 1, 0), true
	}
	from, to, _, ok := parseRecallDateEndpoint(raw, anchor)
	return from, to, ok
}

func parseRecallDateEndpoint(raw string, anchor time.Time) (time.Time, time.Time, bool, bool) {
	if raw == "" {
		return time.Time{}, time.Time{}, false, false
	}
	loc := anchor.Location()
	// ISO YYYY-MM or YYYY-MM-DD, and YYYY年M月(D日)
	if from, to, ok := parseCalendarDate(strings.TrimSuffix(strings.ReplaceAll(raw, "号", "日"), "份"), loc); ok {
		isDay := to.Equal(from.AddDate(0, 0, 1))
		return from, to, isDay, true
	}
	// Slash dates YYYY/M or YYYY/M/D
	if strings.Contains(raw, "/") {
		parts := strings.Split(raw, "/")
		if len(parts) != 2 && len(parts) != 3 {
			return time.Time{}, time.Time{}, false, false
		}
		year, err1 := strconv.Atoi(parts[0])
		month, err2 := strconv.Atoi(parts[1])
		day := 1
		var err3 error
		if len(parts) == 3 {
			day, err3 = strconv.Atoi(parts[2])
		}
		if err1 != nil || err2 != nil || err3 != nil || year == 0 {
			return time.Time{}, time.Time{}, false, false
		}
		from := time.Date(year, time.Month(month), day, 0, 0, 0, 0, loc)
		if from.Year() != year || int(from.Month()) != month || from.Day() != day {
			return time.Time{}, time.Time{}, false, false
		}
		if len(parts) == 2 {
			return from, from.AddDate(0, 1, 0), false, true
		}
		return from, from.AddDate(0, 0, 1), true, true
	}
	// Yearless Chinese month+day: M月D日 / M月D号
	if strings.Contains(raw, "月") && (strings.HasSuffix(raw, "日") || strings.HasSuffix(raw, "号")) && !strings.Contains(raw, "年") {
		if anchor.IsZero() {
			return time.Time{}, time.Time{}, false, false
		}
		trimmed := strings.TrimRight(raw, "日号")
		parts := strings.Split(trimmed, "月")
		if len(parts) != 2 {
			return time.Time{}, time.Time{}, false, false
		}
		month, err1 := strconv.Atoi(parts[0])
		day, err2 := strconv.Atoi(parts[1])
		if err1 != nil || err2 != nil || month < 1 || month > 12 || day < 1 || day > 31 {
			return time.Time{}, time.Time{}, false, false
		}
		year := anchor.Year()
		if month > int(anchor.Month()) || (month == int(anchor.Month()) && day > anchor.Day()) {
			year--
		}
		from := time.Date(year, time.Month(month), day, 0, 0, 0, 0, loc)
		if from.Year() != year || int(from.Month()) != month || from.Day() != day {
			return time.Time{}, time.Time{}, false, false
		}
		return from, from.AddDate(0, 0, 1), true, true
	}
	return time.Time{}, time.Time{}, false, false
}

func applyDayPart(day time.Time, part string) (time.Time, time.Time, bool) {
	var startHour, endHour int
	switch part {
	case "凌晨":
		startHour, endHour = 0, 6
	case "清晨", "早上", "早晨", "早间", "上午":
		startHour, endHour = 6, 12
	case "中午", "午间":
		startHour, endHour = 11, 14
	case "下午", "午后":
		startHour, endHour = 12, 18
	case "傍晚":
		startHour, endHour = 17, 20
	case "晚上", "晚间", "夜里", "夜间":
		startHour, endHour = 18, 24
	case "深夜", "半夜":
		startHour, endHour = 22, 24
	default:
		return time.Time{}, time.Time{}, false
	}
	loc := day.Location()
	start := time.Date(day.Year(), day.Month(), day.Day(), startHour, 0, 0, 0, loc)
	var end time.Time
	if endHour == 24 {
		next := day.AddDate(0, 0, 1)
		end = time.Date(next.Year(), next.Month(), next.Day(), 0, 0, 0, 0, loc)
	} else {
		end = time.Date(day.Year(), day.Month(), day.Day(), endHour, 0, 0, 0, loc)
	}
	return start, end, true
}

func calendarDayStart(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
}

func mondayOfWeek(day time.Time) time.Time {
	return day.AddDate(0, 0, -(int(day.Weekday())+6)%7)
}

func shiftMonthsClamped(d time.Time, deltaMonths int) time.Time {
	targetFirst := time.Date(d.Year(), d.Month(), 1, 0, 0, 0, 0, d.Location()).AddDate(0, deltaMonths, 0)
	lastDay := targetFirst.AddDate(0, 1, -1).Day()
	day := d.Day()
	if day > lastDay {
		day = lastDay
	}
	return time.Date(targetFirst.Year(), targetFirst.Month(), day, 0, 0, 0, 0, d.Location())
}

func parseWeekdayOffset(r rune) (int, bool) {
	switch r {
	case '一':
		return 0, true
	case '二':
		return 1, true
	case '三':
		return 2, true
	case '四':
		return 3, true
	case '五':
		return 4, true
	case '六':
		return 5, true
	case '日', '天':
		return 6, true
	default:
		return 0, false
	}
}

func parseSmallInt(raw string) (int, bool) {
	if raw == "" {
		return 0, false
	}
	if v, err := strconv.Atoi(raw); err == nil {
		return v, v > 0
	}
	digits := map[rune]int{
		'一': 1, '二': 2, '两': 2, '三': 3, '四': 4,
		'五': 5, '六': 6, '七': 7, '八': 8, '九': 9,
	}
	runes := []rune(raw)
	switch len(runes) {
	case 1:
		if runes[0] == '十' {
			return 10, true
		}
		v, ok := digits[runes[0]]
		return v, ok
	case 2:
		if runes[0] == '十' {
			v, ok := digits[runes[1]]
			if !ok || runes[1] == '两' {
				return 0, false
			}
			return 10 + v, true
		}
		if runes[1] == '十' {
			v, ok := digits[runes[0]]
			if !ok || runes[0] == '一' || runes[0] == '两' {
				return 0, false
			}
			return v * 10, true
		}
	case 3:
		if runes[1] == '十' {
			tens, ok1 := digits[runes[0]]
			ones, ok2 := digits[runes[2]]
			if !ok1 || !ok2 || runes[0] == '一' || runes[0] == '两' || runes[2] == '两' {
				return 0, false
			}
			return tens*10 + ones, true
		}
	}
	return 0, false
}

func isASCIITokenChar(r rune) bool {
	return (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
}

func isASCIITokenJoiner(r rune) bool {
	return isASCIITokenChar(r) || r == '-' || r == '_' || r == '.' || r == '/'
}

func utf8DecodeFirstRune(s string) (rune, int) {
	if s == "" {
		return 0, 0
	}
	return utf8.DecodeRuneInString(s)
}

func utf8DecodeLastRune(s string) (rune, int) {
	if s == "" {
		return 0, 0
	}
	return utf8.DecodeLastRuneInString(s)
}
