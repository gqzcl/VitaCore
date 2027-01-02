package memory

import (
	"testing"
	"time"

	"github.com/vitacore/vitacore/internal/core"
)

func TestMemoryDBContinuity(t *testing.T) {
	pool, s, tenant := integrationMemory(t)
	ctx := t.Context()
	add := func(text, kind, scope, policy string, days int) string {
		t.Helper()
		at := time.Now().Add(-time.Duration(days) * 24 * time.Hour)
		return requireInsight(t, s, core.InsightInput{Summary: text, SessionID: text, ThematicScope: kind, ScopeDomain: scope, MentionPolicy: policy, TrustTier: core.TrustAssistantDerived, OccurredAt: &at}).EpisodeID
	}
	add("过期的印象", "impression", "general", "proactive_ok", 91)
	add("个人生活", "memory", "personal_life", "proactive_ok", 1)
	add("私下的印象", "impression", "general", "explicit_ask_only", 0)
	add("隐藏的记忆", "memory", "general", "implicit_only", 0)
	add("冷门归档线索", "memory", "general", "proactive_ok", 31)
	add("旧项目小结", "memory", "general", "proactive_ok", 12)
	add("最近的事", "memory", "general", "proactive_ok", 1)
	add("最近的事", "memory", "general", "proactive_ok", 2)
	id := add("暂时的印象", "impression", "general", "proactive_ok", 3)
	brief := func() core.MemoryBriefing {
		t.Helper()
		b, err := s.Briefing(ctx, core.MemoryBriefingRequest{})
		if err != nil || b.Unavailable {
			t.Fatal(b, err)
		}
		return b
	}
	fact := requireInsight(t, s, core.InsightInput{ScopeDomain: "work", Summary: "Cedar uses Postgres.", SubjectEntity: "Cedar", Predicate: "uses_tech", ObjectValue: "Postgres", TrustTier: core.TrustUserExplicit})
	if _, err := pool.Exec(ctx, `UPDATE kg_edges SET mention_policy='explicit_ask_only' WHERE edge_id=$1`, fact.EdgeID); err != nil {
		t.Fatal(err)
	}
	b := brief()
	if len(b.KeyFacts) != 0 {
		t.Fatal(b.KeyFacts)
	}
	if len(b.Recent) != 3 || b.Recent[0].Tier != "hot" || b.Recent[0].Summary != "最近的事" || b.Recent[1].Summary != "个人生活" || b.Recent[2].Tier != "warm" || len(b.Impressions) != 1 || b.Impressions[0].ID != id {
		t.Fatal(b)
	}
	if old, err := s.Briefing(ctx, core.MemoryBriefingRequest{Topic: "昨天 蓝月"}); err != nil || len(old.Recent)+len(old.Impressions) > 0 {
		t.Fatal(old, err)
	}
	got, err := s.Recall(ctx, core.RecallRequest{QueryText: "暂时的印象", AccessTrack: "mcp", AllowedScopes: []string{"general"}})
	if err != nil || len(got.ExplicitFacts) == 0 || got.ExplicitFacts[0].Kind != "impression" {
		t.Fatal(got, err)
	}
	if _, err := s.UpdateMemory(ctx, core.MemoryUpdateInput{MemoryID: id, NewContent: "更新后的印象", Reason: "核对", AllowedScopes: []string{"general"}, TrustTier: core.TrustAssistantDerived}); err != nil {
		t.Fatal(err)
	}
	if b = brief(); len(b.Impressions) != 1 || b.Impressions[0].Summary != "更新后的印象" {
		t.Fatal(b)
	}
	if _, err := s.Forget(ctx, core.ForgetRequest{MemoryID: id, Reason: "删除"}); err != nil {
		t.Fatal(err)
	}
	if b = brief(); len(b.Impressions) != 0 {
		t.Fatal(b)
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM memory_episodes WHERE tenant_id=$1 AND summary_text='冷门归档线索' AND recall_count=0`, tenant).Scan(&count); err != nil || count != 1 {
		t.Fatal(count, err)
	}
}

func TestMemoryDBTrialLifecycle(t *testing.T) {
	pool, s, _ := integrationMemory(t)
	ctx := t.Context()
	scopes := []string{"work"}
	run := func(in TrialInput, ok bool) core.Trial {
		t.Helper()
		in.Scope = "work"
		r, err := s.Trial(ctx, scopes, in)
		if (err == nil) != ok {
			t.Fatalf("%+v %v", in, err)
		}
		return r
	}
	start := TrialInput{Operation: "start", Occasion: "resume", Method: "check_context", Days: 7}
	trial := run(start, true)
	if trial.Status != "trying" || trial.Prompt == "" {
		t.Fatal(trial)
	}
	id := trial.ID
	feedback := func(text, policy string) string {
		return requireInsight(t, s, core.InsightInput{ScopeDomain: "work", SessionID: text, Summary: text, ThematicScope: "memory", MentionPolicy: policy, TrustTier: core.TrustAssistantDerived}).EpisodeID
	}
	obs := TrialInput{ID: id, Operation: "observe", Revision: 1, Result: "helpful", Evidence: feedback("仅供明确询问的结果", "explicit_ask_only")}
	run(obs, false)
	obs.Evidence = feedback("复核条件发现环境已经改变，有帮助。", "proactive_ok")
	evidence := func() []core.MemoryEpisodeRecord {
		t.Helper()
		res, err := s.ListAdminMemories(ctx, core.AdminMemoriesFilter{View: "episodes", TrialID: id})
		if err != nil {
			t.Fatal(err)
		}
		return res.Episodes
	}
	if got := evidence(); len(got) != 1 || got[0].EpisodeID != obs.Evidence {
		t.Fatal("expected only the proactive outcome", got)
	}
	r := run(obs, true)
	if len(evidence()) != 0 {
		t.Fatal("already submitted outcome was selectable again")
	}
	if r.Helpful != 1 || len(r.Evidence) != 1 {
		t.Fatal(r)
	}
	run(obs, false)
	obs.Revision = 2
	run(obs, false)
	keep := TrialInput{ID: id, Operation: "keep", Revision: 2}
	run(keep, false)
	expire := func() {
		t.Helper()
		if _, err := pool.Exec(ctx, `UPDATE practice_trials SET ends_at=now()-interval '1 second' WHERE trial_id=$1`, id); err != nil {
			t.Fatal(err)
		}
	}
	read := func() core.Trial {
		t.Helper()
		b, err := s.Briefing(ctx, core.MemoryBriefingRequest{AllowedScopes: scopes})
		if err != nil || len(b.Trials) != 1 {
			t.Fatal(b, err)
		}
		return b.Trials[0]
	}
	expire()
	if r = read(); r.Status != "review" || r.Prompt != "" {
		t.Fatal(r)
	}
	if r = run(keep, true); r.Status != "kept" {
		t.Fatal(r)
	}
	if _, err := s.Forget(ctx, core.ForgetRequest{MemoryID: obs.Evidence, Reason: "撤回"}); err != nil {
		t.Fatal(err)
	}
	if r = read(); r.Status != "review" || r.Helpful != 0 || r.Prompt != "" {
		t.Fatal(r)
	}
	start.Operation = "adjust"
	start.Method = "seek_exception"
	start.Revision = 3
	start.ID = id
	if r = run(start, true); r.Round != 2 || r.Helpful != 0 {
		t.Fatal(r)
	}
	obs.Revision = 4
	obs.Evidence = feedback("再次核实条件，复核成功。", "proactive_ok")
	run(obs, true)
	if _, err := s.UpdateMemory(ctx, core.MemoryUpdateInput{MemoryID: obs.Evidence, NewContent: "原结果无效，尚未完成复核。", Reason: "更正", AllowedScopes: scopes, TrustTier: core.TrustAssistantDerived}); err != nil {
		t.Fatal(err)
	}
	if r = read(); r.Helpful != 0 || len(r.Evidence) > 0 {
		t.Fatal(r)
	}
	expire()
	keep.Revision = 5
	run(keep, false)
	keep.Operation = "drop"
	if r = run(keep, true); r.Status != "dropped" {
		t.Fatal(r)
	}
	if b, err := s.Briefing(ctx, core.MemoryBriefingRequest{}); err != nil || len(b.Trials) != 0 || b.Unavailable {
		t.Fatal(b, err)
	}
}

func TestDefaultSharedMemory(t *testing.T) {
	_, s, _ := integrationMemory(t)
	for _, kind := range []string{"event", "memory", "lesson", "impression"} {
		for _, policy := range []string{"", "explicit_ask_only"} {
			text := "共同经历验证 " + kind + " " + policy
			requireInsight(t, s, core.InsightInput{SessionID: text, ScopeDomain: "work", Kind: kind, ThematicScope: kind, Summary: text, TrustTier: core.TrustAssistantDerived, MentionPolicy: policy})
		}
	}
	b, err := s.Briefing(t.Context(), core.MemoryBriefingRequest{})
	if err != nil || len(b.Recent) != 3 || len(b.Impressions) != 0 {
		t.Fatal(err, b)
	}
	for _, item := range b.Recent {
		if item.Summary != "共同经历验证 "+item.Kind {
			t.Fatal(item)
		}
	}
}
