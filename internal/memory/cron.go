package memory

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"
)

type cronField struct {
	values   uint64
	wildcard bool
}

type dreamCron struct {
	fields  [5]cronField
	trigger func(context.Context, string) error
}

func parseDreamCron(expr string) (dreamCron, error) {
	parts := strings.Fields(expr)
	var schedule dreamCron
	if len(parts) != len(schedule.fields) {
		return schedule, fmt.Errorf("dream cron requires minute, hour, day of month, month and day of week")
	}
	bounds := [][2]int{{0, 59}, {0, 23}, {1, 31}, {1, 12}, {0, 7}}
	for i, field := range parts {
		parsed, err := parseCronField(field, bounds[i][0], bounds[i][1])
		if err != nil {
			return schedule, fmt.Errorf("dream cron field %d: %w", i+1, err)
		}
		schedule.fields[i] = parsed
	}
	return schedule, nil
}

func parseCronField(field string, minimum, maximum int) (cronField, error) {
	out := cronField{wildcard: strings.HasPrefix(field, "*")}
	invalid := fmt.Errorf("invalid cron field %q (range %d–%d)", field, minimum, maximum)
	for _, entry := range strings.Split(field, ",") {
		base, stepText, stepped := strings.Cut(entry, "/")
		step := 1
		if stepped {
			n, err := strconv.Atoi(stepText)
			if err != nil || n < 1 || n > maximum-minimum+1 {
				return out, invalid
			}
			step = n
		}
		first, last := minimum, maximum
		if base != "*" {
			left, right, ranged := strings.Cut(base, "-")
			n, err := strconv.Atoi(left)
			if err != nil {
				return out, invalid
			}
			first, last = n, n
			if ranged {
				last, err = strconv.Atoi(right)
				if err != nil {
					return out, invalid
				}
			} else if stepped {
				last = maximum
			}
		}
		if first < minimum || last > maximum || first > last {
			return out, invalid
		}
		for n := first; n <= last; n += step {
			out.values |= uint64(1) << n
		}
	}
	return out, nil
}

func (f cronField) includes(n int) bool {
	return f.values&(uint64(1)<<n) != 0
}

func (s dreamCron) matches(at time.Time) bool {
	minute, hour, dom, month, dow := s.fields[0], s.fields[1], s.fields[2], s.fields[3], s.fields[4]
	if !minute.includes(at.Minute()) || !hour.includes(at.Hour()) || !month.includes(int(at.Month())) {
		return false
	}
	dayOfMonth := dom.includes(at.Day())
	dayOfWeek := dow.includes(int(at.Weekday())) || at.Weekday() == time.Sunday && dow.includes(7)
	if dom.wildcard || dow.wildcard {
		return dayOfMonth && dayOfWeek
	}
	return dayOfMonth || dayOfWeek
}

// SetDreamCron configures the local-time schedule for enqueueing dream dry runs.
// An empty expression disables the schedule.
func (w *Worker) SetDreamCron(cronExpr string, trigger func(context.Context, string) error) error {
	if strings.TrimSpace(cronExpr) == "" {
		w.dreamCron.Store(nil)
		return nil
	}
	if trigger == nil {
		return fmt.Errorf("dream cron requires a dry-run enqueue callback")
	}
	schedule, err := parseDreamCron(cronExpr)
	if err != nil {
		return err
	}
	schedule.trigger = trigger
	w.dreamCron.Store(&schedule)
	return nil
}

func (w *Worker) runDreamCron(ctx context.Context) {
	for ctx.Err() == nil {
		now := time.Now()
		w.checkDreamCron(ctx, now)
		timer := time.NewTimer(time.Until(now.Truncate(time.Minute).Add(time.Minute)))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func (w *Worker) checkDreamCron(ctx context.Context, now time.Time) {
	schedule := w.dreamCron.Load()
	if schedule == nil || !schedule.matches(now) {
		return
	}
	minute := now.Unix() / 60
	previous := w.dreamMinute.Load()
	if minute <= previous || !w.dreamMinute.CompareAndSwap(previous, minute) {
		return
	}
	triggerCtx, cancel := context.WithTimeout(ctx, pollInterval)
	defer cancel()
	if err := schedule.trigger(triggerCtx, w.service.tenant(w.tenantID)); err != nil && ctx.Err() == nil {
		slog.Warn("dream cron enqueue failed")
	}
}
