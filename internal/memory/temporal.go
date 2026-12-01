package memory

import (
	"regexp"
	"strconv"
	"strings"
	"time"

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
