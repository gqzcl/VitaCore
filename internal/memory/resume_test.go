package memory

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

func TestProjectQuestionVariants(t *testing.T) {
	for _, query := range []string{"上次VitaCore做到哪", "vitacore前端怎么改的", "VITACORE前端进度", "上回Pavo前端如何改", "Vita Core前端怎么改的", "上次vita-core做到哪", "上次pavo（VitaCore）前端怎么改"} {
		event := func(s string) core.MemoryItem {
			return core.MemoryItem{ID: uuid.NewString(), Kind: "event", ScopeDomain: "project", Content: s, DisclosureChannel: core.ChannelExplicit, MentionPolicy: "explicit_ask_only"}
		}
		want := event("VitaCore前端完成布局")
		items := []core.MemoryItem{event("VitaCore-Mobile前端已发布"), want}
		if strings.Contains(query, "前端") {
			items = append([]core.MemoryItem{event("VitaCore签名已更新")}, items...)
		}
		got, _ := packRecall(core.RecallRequest{QueryText: query}, []string{"project"}, items, nil, nil, nil, nil)
		if len(got.ExplicitFacts) == 0 || got.ExplicitFacts[0].ID != want.ID {
			t.Errorf("%s: %+v", query, got.ExplicitFacts)
		}
	}
}
func TestRecentThreadDiversity(t *testing.T) {
	c := []recentCandidate{}
	for i, session := range []string{"one", "one", "one", "two", "three"} {
		text := "VitaCore前端分页遇到问题。" + strings.Repeat("测试日志", 120) + "结论仍需复测。"
		if i > 2 {
			text = "VitaCore前端调整了分页。下一步部署。"
		}
		c = append(c, recentCandidate{BriefMemory: core.BriefMemory{ID: uuid.NewString(), Scope: "project", Tier: "hot", Occurred: time.Unix(int64(i), 0), Summary: string(rune('甲'+i)) + " " + text}, session: session})
	}
	got := selectContinuity(c, map[string]bool{})
	if len(got.Recent) != 3 || got.Recent[1].ID != c[3].ID || got.Recent[2].ID != c[4].ID || !strings.HasSuffix(got.Recent[0].Summary, "结论仍需复测。") || len(got.Timeline) != 1 {
		t.Fatal(got)
	}
}
func TestCurrentLessonTerminals(t *testing.T) {
	type row = sqlcgen.HybridRecallRow
	lesson := func(text string, old bool) row {
		return row{ItemID: uuid.New(), ItemKind: "episode", IsLesson: true, HasCorrection: old, DisclosureChannel: "explicit", MentionPolicy: "proactive_ok", Content: text, ScopeDomain: "work", LexicalRank: 1, Modulation: 1}
	}
	a, b, c := lesson("A", true), lesson("B", true), lesson("C", false)
	latest := []correctionEdge{{a.ItemID, a.ItemID, b}, {a.ItemID, b.ItemID, c}, {b.ItemID, b.ItemID, c}}
	for _, input := range [][]row{{a}, {a, b}, {a, b, c}, {c, b, a}} {
		for _, auto := range []bool{true, false} {
			req := core.RecallRequest{QueryText: "A", AccessTrack: "mcp", Automatic: auto}
			rows := replaceCorrected(input, latest, map[string]bool{})
			packet, _ := packRecall(req, []string{"work"}, rankRecall(rows, req, false), nil, nil, nil, nil)
			if len(packet.ExplicitFacts) != 1 || packet.ExplicitFacts[0].Content != "C" {
				t.Fatal(packet)
			}
		}
	}
	if len(replaceCorrected([]row{a, b}, []correctionEdge{{a.ItemID, a.ItemID, b}, {a.ItemID, b.ItemID, a}}, map[string]bool{})) != 0 {
		t.Fatal("no terminal")
	}
}

func TestResumeDeduplicatesBeforeQuota(t *testing.T) {
	var candidates []recentCandidate
	for i, s := range []string{"事实", "重复", "重复", "新内容", "剩余"} {
		candidates = append(candidates, recentCandidate{BriefMemory: core.BriefMemory{ID: string(rune('a' + i)), Scope: "work", Tier: "hot", Summary: s}})
	}
	got := selectContinuity(candidates, map[string]bool{"work\x00事实": true})
	if len(got.Recent) != 3 || got.Recent[2].Summary != "剩余" {
		t.Fatal(got)
	}
}

func TestResumeEventAndLesson(t *testing.T) {
	now := time.Now()
	later := now.Add(time.Hour)
	a, b := uuid.New(), uuid.New()
	packet := core.RecallPacket{ExplicitFacts: []core.MemoryItem{
		{ID: a.String(), Kind: "event", ScopeDomain: "project", Content: "VitaCore前端分页遇到超时。排查接口。", OccurredAt: &now},
		{ID: b.String(), Kind: "episode", ScopeDomain: "project", Content: "VitaCore前端分页测试通过。后续部署。", OccurredAt: &later},
	}}
	rows := []sqlcgen.HybridRecallRow{{ItemID: b, ItemKind: "episode", SourceSessionID: "two", TimeStart: timestamp(later)}}
	observeRecall(&packet, rows, map[string]string{a.String(): "one"}, 1500)
	if len(packet.Observations) == 0 || !packet.Observations[0].SupportedBy(packet.ExplicitFacts) {
		t.Fatal(packet)
	}
	packet.ExplicitFacts[1].HasCorrection = true
	if packet.Observations[0].SupportedBy(packet.ExplicitFacts) {
		t.Fatal("stale evidence")
	}
}

// Run on an isolated migrated PG18 instance. Only the obsolete version
// contains the query term, so ordinary lexical recall cannot find C.
func TestMemoryDBResumeCorrectionChain(t *testing.T) {
	pool, s, tenant := integrationMemory(t)
	ctx := t.Context()
	scopes := []string{"project"}
	var ids []string
	for i, body := range []string{"蓝月旧导出先清理缓存。", "改用手工刷新。", "最终直接运行新客户端。"} {
		r := requireInsight(t, s, core.InsightInput{Kind: "lesson", ThematicScope: "lesson", ScopeDomain: "project", SessionID: uuid.NewString(), Summary: body, TrustTier: core.TrustAssistantDerived, MentionPolicy: "proactive_ok"})
		ids = append(ids, r.EpisodeID)
		if i > 0 {
			if err := s.LinkMemory(ctx, scopes, Link{From: ids[i], To: ids[i-1], Relation: "corrects"}); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, auto := range []bool{false, true} {
		p, err := s.Recall(ctx, core.RecallRequest{QueryText: "蓝月旧导出", AccessTrack: "mcp", AllowedScopes: scopes, Automatic: auto})
		if err != nil || len(p.ExplicitFacts) != 1 || p.ExplicitFacts[0].ID != ids[2] {
			t.Fatal(p, err)
		}
	}
	b, err := s.Briefing(ctx, core.MemoryBriefingRequest{AllowedScopes: scopes})
	if err != nil || len(b.Recent) != 1 || b.Recent[0].ID != ids[2] {
		t.Fatal(b, err)
	}

	// Only A matched. With A -> B -> C -> D, C is at the depth limit
	// but still superseded. An independent hit on B can reach D.
	d := requireInsight(t, s, core.InsightInput{Kind: "lesson", ThematicScope: "lesson", ScopeDomain: "project", SessionID: uuid.NewString(), Summary: "最新方案使用离线工具。", TrustTier: core.TrustAssistantDerived, MentionPolicy: "proactive_ok"})
	if err := s.LinkMemory(ctx, scopes, Link{From: d.EpisodeID, To: ids[2], Relation: "corrects"}); err != nil {
		t.Fatal(err)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	for i, id := range ids[:2] {
		root := sqlcgen.HybridRecallRow{ItemID: uuid.MustParse(id), IsLesson: true, HasCorrection: true, DisclosureChannel: "explicit", MentionPolicy: "proactive_ok", ScopeDomain: "project"}
		resolved := map[string]bool{}
		rows, err := resolveCorrections(ctx, tx, core.RecallRequest{TenantID: tenant}, []sqlcgen.HybridRecallRow{root}, resolved)
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 && (len(rows) != 0 || len(resolved) != 0) {
			t.Fatalf("correction beyond two hops: %v %v", rows, resolved)
		}
		if i == 1 && (len(rows) != 1 || rows[0].ItemID.String() != d.EpisodeID || !resolved[d.EpisodeID]) {
			t.Fatalf("missing two-hop terminal: %v %v", rows, resolved)
		}
	}
}

func TestMemoryDBWriteCandidates(t *testing.T) {
	_, s, _ := integrationMemory(t)
	save := func(scope, policy, body string) core.InsightResult {
		return requireInsight(t, s, core.InsightInput{Kind: "lesson", ThematicScope: "lesson", ScopeDomain: scope, SessionID: uuid.NewString(), Summary: "VitaCore前端 #417。经验：" + body, TrustTier: core.TrustAssistantDerived, MentionPolicy: policy})
	}
	a := save("project", "proactive_ok", "旧方案甲。")
	b := save("project", "proactive_ok", "方案乙。")
	if err := s.LinkMemory(t.Context(), []string{"project"}, Link{From: b.EpisodeID, To: a.EpisodeID, Relation: "corrects"}); err != nil {
		t.Fatal(err)
	}
	save("work", "proactive_ok", "其他范围。")
	private := save("project", "explicit_ask_only", "仅询问时可见。")
	c := save("project", "proactive_ok", "最终方案。")
	if len(private.CandidateIDs) != 0 || len(c.CandidateIDs) != 1 || c.CandidateIDs[0] != b.EpisodeID {
		t.Fatal(private.CandidateIDs, c.CandidateIDs)
	}
}

func TestMemoryDBProjectTermsBeforeLimit(t *testing.T) {
	_, s, _ := integrationMemory(t)
	insert := func(scope, summary string) string {
		return requireInsight(t, s, core.InsightInput{
			ScopeDomain: scope, SessionID: uuid.NewString(), Summary: summary,
			TrustTier: core.TrustAssistantDerived, MentionPolicy: "proactive_ok",
		}).EpisodeID
	}
	want := insert("work", "OrchidCore 的索引功能在第五轮复核后发布，报告结果见提交 2b8cd91。")
	insert("personal_life", "OrchidCore 2b8cd91 第五轮不应跨越指定范围。")
	for i := range 34 {
		insert("work", "OrchidCore 处理其他需求，普通项目记忆 "+string(rune('一'+i)))
	}
	for _, query := range []string{"OrchidCore 2B8CD91", "OrchidCore 第五轮", "OrchidCore 2b8cd91 部署"} {
		for _, automatic := range []bool{false, true} {
			p, err := s.Recall(t.Context(), core.RecallRequest{QueryText: query, AccessTrack: "mcp", Automatic: automatic, AllowedScopes: []string{"work"}, BudgetTokens: 210})
			if err != nil || p.Degraded || len(p.ExplicitFacts) == 0 || p.ExplicitFacts[0].ID != want {
				t.Fatalf("query %q automatic=%t missed the qualified project result: %v, %v", query, automatic, p.ExplicitFacts, err)
			}
		}
	}
}

func TestProjectQuestionTermBoundaries(t *testing.T) {
	for _, query := range []string{"OrchidCore", "OrchidCore #418", "OrchidCore .*", "OrchidCore abc", strings.Repeat("X", 257) + " 2b8cd91"} {
		if len(projectPatterns(query)) != 0 {
			t.Errorf("unexpected pattern for %q", query)
		}
	}
	type row = sqlcgen.HybridRecallRow
	mk := func(body string) row {
		return row{ItemID: uuid.New(), ScopeDomain: "work", ItemKind: "episode", Modulation: 1, LexicalRank: 1, SemanticRank: 1, Content: body, DisclosureChannel: "explicit", MentionPolicy: "proactive_ok"}
	}
	want := mk("OrchidCore 发布完成，提交 2B8Cd91。")
	want.LexicalRank, want.SemanticRank = 2, 0
	hidden := mk("OrchidCore 2b8cd91 静默校准")
	hidden.MentionPolicy = "implicit_only"
	req := core.RecallRequest{QueryText: "OrchidCore 2b8cd91"}
	input := []row{mk("OrchidCore-Mobile 2b8cd91"), mk("OrchidCore 2b8cd912"), mk("OtherOrchidCore 2b8cd91"), hidden, want}
	items := rankRecallWithPatterns(input, req, true, projectPatterns(req.QueryText))
	p, _ := packRecall(req, []string{"work"}, items, nil, nil, nil, nil)
	if len(p.ExplicitFacts) == 0 || p.ExplicitFacts[0].ID != want.ItemID.String() || len(p.SubconsciousHints) != 1 || p.SubconsciousHints[0].ID != hidden.ItemID.String() {
		t.Fatalf("project terms changed disclosure or matched a partial label: %+v", p)
	}
}
