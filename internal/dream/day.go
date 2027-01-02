package dream

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

// PreviousDay follows the scheduler's civil clock, including 23/25-hour days.
func PreviousDay(now time.Time) (time.Time, time.Time) {
	y, m, d := now.Date()
	end := time.Date(y, m, d, 0, 0, 0, 0, now.Location())
	return end.AddDate(0, 0, -1), end
}

func (w window) day() string {
	start, end := PreviousDay(w.To.Local())
	if !w.From.Equal(start) || !w.To.Equal(end) {
		return ""
	}
	return start.Format("2006-01-02")
}

// A model can nominate existing sources, never write prose into the briefing.
func (input dailyScopeInput) collectFocus(raw string) {
	if input.focus == nil {
		return
	}
	var response struct {
		Focus []struct{ Ref, Kind, Quote string }
	}
	if json.Unmarshal([]byte(stripCodeFence(raw)), &response) != nil {
		return
	}
	count := 0
	for _, v := range response.Focus {
		item, ok := input.byRef[v.Ref]
		if !ok || item.Kind != "episode" {
			continue
		}
		if v.Kind == "mood" && (len([]rune(strings.TrimSpace(v.Quote))) < 2 || !strings.Contains(item.Text, v.Quote)) {
			continue
		}
		switch v.Kind {
		case "progress", "follow_up", "change", "mood":
			input.focus[item.ID] = v.Kind
			count++
		}
		if count == 3 {
			break
		}
	}
}

func (d stageData) indexDay(ctx context.Context, tx pgx.Tx, run sqlcgen.DreamRun, nominations map[uuid.UUID]string) error {
	day := (window{run.WatermarkFrom.Time, run.WatermarkTo.Time}).day()
	if day == "" {
		return nil
	}
	sessions := map[string]bool{}
	for _, t := range d.turns {
		sessions[logicalSessionID(t.SessionID)] = true
	}
	focus := map[string]map[string]string{}
	// Newest first. Reserve space for each domain, even on nights without an LLM.
	counts := map[string]int{}
	for _, nominated := range []bool{true, false} {
		for i := len(d.episodes) - 1; i >= 0; i-- {
			ep := d.episodes[i]
			kind, ok := nominations[ep.EpisodeID]
			if ok != nominated || counts[ep.ScopeDomain] >= 3 || ep.LifecycleState != "active" || (ep.TrustState != "verified" && ep.TrustState != "corroborated") || ep.MentionPolicy != "proactive_ok" || ep.DisclosureChannel != "explicit" || ep.ThematicScope == "impression" {
				continue
			}
			if !ok {
				kind = "recent"
			}
			focus[ep.EpisodeID.String()] = map[string]string{"kind": kind, "digest": fmt.Sprintf("%x", sha256.Sum256([]byte(ep.SummaryText)))}
			counts[ep.ScopeDomain]++
		}
	}
	payload, err := json.Marshal(focus)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO dream_days(dream_run_id,tenant_id,day,turns,sessions,episodes,focus)
 VALUES($1,$2,$3::text::date,$4,$5,$6,$7)`, run.DreamRunID, d.tenant, day, len(d.turns), len(sessions), len(d.episodes), payload)
	return err
}
