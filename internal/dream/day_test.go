package dream

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/vitacore/vitacore/internal/config"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/memory"
)

func TestNightlyExcludesDelegation(t *testing.T) {
	e := NewEngine(nil, config.Config{DreamCron: "0 3 * * *", DailyDreamTasks: true, PersonalDreamTasks: true})
	for _, id := range []string{"daily", uuid.NewString()} {
		c, err := e.ClaimTask(t.Context(), "", id)
		if err != nil || c.Status != "idle" || len(c.Items) != 0 {
			t.Fatal(c, err)
		}
	}
	if _, err := e.Delegate(t.Context(), "", nil); err == nil {
		t.Fatal("unexpected delegation")
	}
	if _, err := e.SubmitTask(t.Context(), "", TaskResult{}); err == nil {
		t.Fatal("unexpected submission")
	}
}

func TestCivilDay(t *testing.T) {
	zone, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		month      time.Month
		day, hours int
	}{{3, 9, 23}, {11, 2, 25}} {
		start, end := PreviousDay(time.Date(2026, tc.month, tc.day, 3, 0, 0, 0, zone))
		if start.Hour() != 0 || end.Hour() != 0 || end.Sub(start) != time.Duration(tc.hours)*time.Hour {
			t.Fatal(start, end)
		}
	}
}

func TestFocusRefs(t *testing.T) {
	id := uuid.New()
	sc := dailyScopeInput{focus: map[uuid.UUID]string{}, byRef: map[string]dailyInputItem{"M1": {ID: id, Kind: "episode"}, "T1": {ID: uuid.New(), Kind: "turn"}}}
	sc.collectFocus(`{"models":[],"focus":[{"ref":"T1","kind":"progress"},{"ref":"M9","kind":"change"},{"ref":"M1","kind":"follow_up"},{"ref":"M1","kind":"arbitrary"}]}`)
	if len(sc.focus) != 1 || sc.focus[id] != "follow_up" {
		t.Fatal(sc.focus)
	}
}

func TestDayBriefing(t *testing.T) {
	db := openDreamDB(t)
	from, to := PreviousDay(time.Now())
	db.now = from.Add(time.Hour)
	db.turn(t, "codex:thread:a", "interactive", "user_explicit", "第一条消息")
	db.turn(t, "codex:thread:b", "interactive", "user_explicit", "第二条消息")
	db.turn(t, "other", "interactive", "user_explicit", "另一个会话")
	ep := db.episode(t, "other", "work", "user_explicit", "下一步待验证", from, false)
	db.episode(t, "other", "work", "user_explicit", "不可主动提及", from, false)
	db.now = to.Add(time.Hour)
	db.turn(t, "tomorrow", "interactive", "user_explicit", "次日零点")
	db.exec(t, `UPDATE memory_episodes SET trust_state='verified',disclosure_channel='explicit',mention_policy='explicit_ask_only' WHERE tenant_id=$1`)
	db.exec(t, `UPDATE memory_episodes SET mention_policy='proactive_ok' WHERE tenant_id=$1 AND episode_id=$2`, ep)
	e := NewEngine(db.pool, config.Config{TenantID: db.tenant})
	id, err := e.RunDry(db.ctx, db.tenant, from, to)
	if err != nil {
		t.Fatal(err)
	}
	var good bool
	if err = db.pool.QueryRow(db.ctx, `SELECT turns=3 AND sessions=2 AND episodes=2 AND focus->$2::text->>'kind'='recent' AND (focus - $2::text) = '{}'::jsonb FROM dream_days WHERE dream_run_id=$1`, id, ep.String()).Scan(&good); err != nil || !good {
		t.Fatal(err, good)
	}
	svc := memory.NewService(db.pool, nil, db.tenant)
	read := func() []core.BriefMemory {
		b, err := svc.Briefing(db.ctx, core.MemoryBriefingRequest{})
		if err != nil || b.Unavailable {
			t.Fatal(err, b.Unavailable)
		}
		return b.Recent
	}
	if got := read(); len(got) != 1 || !got[0].Reviewed || got[0].Focus != "后续待核实" {
		t.Fatal(got)
	}
	db.exec(t, `UPDATE dream_runs SET status='rolled_back' WHERE tenant_id=$1`)
	if got := read(); len(got) != 1 || got[0].Reviewed {
		t.Fatal(got)
	}
	db.exec(t, `UPDATE dream_runs SET status='staged' WHERE tenant_id=$1`)
	db.exec(t, `UPDATE memory_episodes SET summary_text='已解决' WHERE tenant_id=$1 AND episode_id=$2`, ep)
	if got := read(); len(got) != 1 || got[0].Reviewed || got[0].Focus != "近期进展" {
		t.Fatal(got)
	}
	db.exec(t, `UPDATE memory_episodes SET mention_policy='explicit_ask_only' WHERE tenant_id=$1`)
	if got := read(); len(got) != 0 {
		t.Fatal(got)
	}
}
