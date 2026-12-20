package memory

import (
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
	"strings"
	"testing"
)

func TestParticipantNarration(t *testing.T) {
	p := Participants{Owner: "猫师傅", Agent: "小薇", Revision: 1}
	for in, want := range map[string]string{
		"用户要求助手在场，由助手负责检查。随后助手还提出建议。": "猫师傅要求小薇在场，由小薇负责检查。随后小薇还提出建议。",
		"用户使用手册、助手使用说明。":              "用户使用手册、助手使用说明。",
		"用户提出需求，助手确认结果。":              "猫师傅提出需求，小薇确认结果。",
		"用户和助手一起整理文件。":                "猫师傅和小薇一起整理文件。",
		"用户管理、用户列表和助手工具。":             "用户管理、用户列表和助手工具。",
		"同事说：“用户要求退款，助手说好。”":          "同事说：“用户要求退款，助手说好。”",
		"另一位用户要求退款。小薇同学提交了报告。":        "另一位用户要求退款。小薇同学提交了报告。",
		"小林告诉用户，另一位助手提出疑问。":           "小林告诉用户，另一位助手提出疑问。",
	} {
		if got := p.render(in, "project"); got != want {
			t.Errorf("%s -> %s", in, got)
		}
	}
	for _, s := range []string{"同事说我住在杭州", "朋友说：“我住在杭州。”", "同事的原话：我住在杭州", "小林说：「昨天去了学校。我住在杭州。」", "我朋友说我住在杭州"} {
		if directStatement(s, "我住在杭州") {
			t.Errorf("false attribution: %s", s)
		}
	}
	if directStatement("去年小林搬去杭州", "去年小林搬去杭州") || directStatement("我的同事住在杭州", "我的同事住在杭州") {
		t.Fatal("third party subject")
	}
	if !directStatement("我住在杭州。", "我住在杭州") {
		t.Error("lost direct statement")
	}
}
func TestMemoryDBParticipantIdentity(t *testing.T) {
	pool, s, tenant := integrationMemory(t)
	ctx := t.Context()
	old := requireInsight(t, s, core.InsightInput{SessionID: "old", ScopeDomain: "project", Summary: "用户提出月历方案，助手完成检查。", TrustTier: core.TrustAssistantDerived})
	p, err := SaveParticipants(ctx, pool, tenant, Participants{Owner: "猫师傅", Agent: "小薇", People: []Participant{{Name: "小林", Context: "同学", Scope: "project"}, {Name: "小林", Context: "同事", Scope: "project"}}})
	if err != nil {
		t.Fatal(err)
	}
	a, b := p.People[0], p.People[1]
	if a.ID == b.ID || p.render(a.token(), "work") != "未确认人物" {
		t.Fatal("person or scope collision")
	}
	if _, err = SaveParticipants(ctx, pool, tenant, Participants{}); err != ErrMemoryChanged {
		t.Fatal("stale update", err)
	}
	in := core.InsightInput{Kind: "event", SessionID: "codex:test:roles", ScopeDomain: "project", Summary: "猫师傅和小薇一起核对月历。" + a.token() + "转述" + b.token() + "的原话：“我住在杭州。”", TrustTier: core.TrustAssistantDerived}
	ev := requireInsight(t, s, in)
	var stored string
	if err = pool.QueryRow(ctx, "select process_text from experience_events where tenant_id=$1 and event_id=$2", tenant, ev.EventID).Scan(&stored); err != nil || !strings.HasPrefix(stored, "{{owner}}和{{agent}}") {
		t.Fatal(stored, err)
	}
	p.Owner, p.Agent, p.People[0].Name = "主人甲", "伙伴乙", "林甲"
	if _, err = SaveParticipants(ctx, pool, tenant, p); err != nil {
		t.Fatal(err)
	}
	tl, err := s.Timeline(ctx, []string{"project"}, "主人甲", "", 10, true, nil)
	if err != nil || len(tl.Nodes) != 1 || tl.Nodes[0].Summary != "主人甲和伙伴乙一起核对月历。林甲（同学）转述小林（同事）的原话：“我住在杭州。”" {
		t.Fatal(tl, err)
	}
	snap, err := s.ListAdminMemories(ctx, core.AdminMemoriesFilter{})
	if err != nil || len(snap.Episodes) != 1 || snap.Episodes[0].EpisodeID != old.EpisodeID || snap.Episodes[0].SummaryText != "主人甲提出月历方案，伙伴乙完成检查。" {
		t.Fatal(snap.Episodes, err)
	}
	rec, err := s.Recall(ctx, core.RecallRequest{QueryText: "月历", ActiveMode: core.ModeCasualChat, BudgetTokens: 1400})
	if err != nil || len(rec.ExplicitFacts) != 2 || rec.ExplicitFacts[0].Kind != "episode" || rec.ExplicitFacts[1].Kind != "event" || !strings.Contains(rec.ExplicitFacts[1].Content, "林甲（同学）") {
		t.Fatal(rec, err)
	}
	other, err := ReadParticipants(ctx, sqlcgen.New(pool), tenant+"-other")
	if err != nil || other.Revision != 0 || other.render(a.token(), "project") != "未确认人物" {
		t.Fatal("tenant bleed")
	}
}

func TestParticipantBinding(t *testing.T) {
	p := Participants{Owner: "猫师傅", Agent: "小薇", Revision: 1, People: []Participant{{Name: "小林", Context: "同学", Scope: "personal_life", ID: "00000000-0000-4000-8000-000000000008"}}}
	const scope = "personal_life"
	const raw = "{{agent}}和小林一起核对名单，小林说：“小林”。"
	edit := EventMention{Start: 3, End: 5, Expected: p.render(raw, scope), Person: p.People[0].ID}
	got, err := p.bindEvent(raw, scope, edit)
	if err != nil || p.render(got, scope) != "小薇和小林（同学）一起核对名单，小林说：“小林”。" {
		t.Fatal(got, err)
	}
	if _, err := p.bindEvent(raw, "project", edit); err != ErrMention {
		t.Fatal("wrong scope")
	}
	edit.Start, edit.End = len([]rune(edit.Expected))-4, len([]rune(edit.Expected))-2
	if _, err := p.bindEvent(raw, scope, edit); err != ErrMention {
		t.Fatal("quote edited", err)
	}
	edit.Start, edit.End = 0, 1
	if _, err := p.bindEvent(raw, scope, edit); err != ErrMention {
		t.Fatal("partial token")
	}
}

func TestMemoryDBForgetRenderedParticipant(t *testing.T) {
	pool, s, tenant := integrationMemory(t)
	ctx := t.Context()
	if _, err := SaveParticipants(ctx, pool, tenant, Participants{Owner: "猫师傅", Agent: "小薇"}); err != nil {
		t.Fatal(err)
	}
	in := core.InsightInput{SessionID: "calendar-first", ScopeDomain: "project", Summary: "猫师傅确认赤月任务结束。", TrustTier: core.TrustAssistantDerived}
	requireInsight(t, s, in)
	r, err := s.Forget(ctx, core.ForgetRequest{ScopeDomain: "project", Claim: in.Summary, Reason: "test"})
	if err != nil || r.EpisodesForgotten != 1 {
		t.Fatal(r, err)
	}
	in.SessionID = "calendar-second"
	in.Summary = "{{owner}}确认赤月任务结束。"
	if !requireInsight(t, s, in).BlockedByTombstone {
		t.Fatal("forgotten summary returned")
	}
}

func TestNormalizeFactSubject(t *testing.T) {
	cases := map[string]string{
		"{{owner}}":     "User",
		"  {{owner}}  ": "User",
		"{{agent}}":     "Assistant",
		"User":          "User",
		"VitaCore":      "VitaCore",
		"":              "",
	}
	for in, want := range cases {
		if got := normalizeFactSubject(in); got != want {
			t.Errorf("normalizeFactSubject(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMemoryDBNormalizeFactSubject(t *testing.T) {
	pool, s, tenant := integrationMemory(t)
	ctx := t.Context()
	if _, err := SaveParticipants(ctx, pool, tenant, Participants{Owner: "猫师傅", Agent: "小薇"}); err != nil {
		t.Fatal(err)
	}
	first := requireInsight(t, s, core.InsightInput{
		Kind:          "fact",
		SessionID:     "subj-norm-1",
		ScopeDomain:   "personal_life",
		Summary:       "{{owner}}目前住在杭州。",
		SubjectEntity: "{{owner}}",
		Predicate:     "lives_in",
		ObjectValue:   "杭州",
		TrustTier:     core.TrustAssistantDerived,
	})
	if first.EdgeID == "" {
		t.Fatal("expected created edge ID")
	}
	var srcName string
	if err := pool.QueryRow(ctx, `SELECT e.canonical_name FROM kg_edges g JOIN kg_entities e ON e.entity_id = g.src_entity_id WHERE g.tenant_id=$1 AND g.edge_id=$2`, tenant, first.EdgeID).Scan(&srcName); err != nil {
		t.Fatal(err)
	}
	if srcName != "User" {
		t.Fatalf("persisted subject entity = %q, want User", srcName)
	}
	second := requireInsight(t, s, core.InsightInput{
		Kind:          "fact",
		SessionID:     "subj-norm-2",
		ScopeDomain:   "personal_life",
		Summary:       "{{owner}}现在住在上海。",
		SubjectEntity: "User",
		Predicate:     "lives_in",
		ObjectValue:   "上海",
		TrustTier:     core.TrustAssistantDerived,
	})
	if !second.ConflictFlag {
		t.Fatalf("expected exclusive-predicate conflict when second write uses User, got %+v", second)
	}
}
