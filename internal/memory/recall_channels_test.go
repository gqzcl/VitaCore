package memory

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

func TestTopicPriorityAndSilentCap(t *testing.T) {
	req := core.RecallRequest{QueryText: "topic", BudgetTokens: 120}
	item := func(kind string, ch core.DisclosureChannel) core.MemoryItem {
		return core.MemoryItem{ID: uuid.NewString(), Content: "topic", Kind: kind, ScopeDomain: "general", DisclosureChannel: ch}
	}
	items := []core.MemoryItem{item("event", core.ChannelExplicit), item("episode", core.ChannelExplicit)}
	for range 9 {
		items = append(items, item("episode", core.ChannelSubconscious))
	}
	p, _ := packRecall(req, []string{"general"}, items, nil, nil, nil, nil)
	if len(p.ExplicitFacts) != 2 || p.ExplicitFacts[0].Kind != "episode" || len(p.SubconsciousHints) != 3 || p.OmittedDiagnostics["silent_limit"] != 6 {
		t.Fatal(p)
	}
}

func TestStrengthBreaksDenseTopicTies(t *testing.T) {
	var rows []sqlcgen.HybridRecallRow
	for i := 1; i <= 30; i++ {
		rows = append(rows, sqlcgen.HybridRecallRow{ItemID: uuid.New(), ItemKind: "episode", LexicalRank: int32(i), Modulation: 0.5})
	}
	rows[29].Modulation = 1.2
	if rankRecall(rows, core.RecallRequest{}, false)[0].ID != rows[29].ItemID.String() {
		t.Fatal("strength ignored")
	}
}

func TestMemoryDBOwnerAndLiteral(t *testing.T) {
	_, s, _ := integrationMemory(t)
	ctx := t.Context()
	old := requireInsight(t, s, core.InsightInput{SessionID: "local-graph", ScopeDomain: "personal_life", Summary: "我选择了海蓝色", SubjectEntity: "User", Predicate: "decided_on", ObjectValue: "海蓝色", TrustTier: core.TrustAssistantDerived})
	for _, query := range []string{"我", "海蓝色"} {
		g, err := s.QueryGraph(ctx, core.GraphQueryRequest{QueryText: query, ActiveMode: core.ModeCasualChat})
		if err != nil || len(g.Edges) != 1 || g.Edges[0].EdgeID != old.EdgeID {
			t.Fatal(query, g, err)
		}
	}
	requireInsight(t, s, core.InsightInput{SessionID: "hidden", ScopeDomain: "personal_life", Summary: "我的书桌靠窗", DisclosureChannel: core.ChannelSubconscious, TrustTier: core.TrustAssistantDerived})
	snap, err := s.ListAdminMemories(ctx, core.AdminMemoriesFilter{Channel: "subconscious"})
	if err != nil || len(snap.Episodes) != 1 || len(snap.Edges) != 0 {
		t.Fatal(err, len(snap.Episodes), len(snap.Edges))
	}
}

func TestMemoryDBMixedLanguageEventRecall(t *testing.T) {
	_, svc, _ := integrationMemory(t)
	ctx := t.Context()
	const q = "还记得我们给示例项目实现了skills over mcp吗"
	var details strings.Builder
	for i := range 100 {
		details.WriteString("file" + strconv.Itoa(i) + " ")
	}
	event := requireInsight(t, svc, core.InsightInput{Kind: "event", ScopeDomain: "work", SessionID: "project", Summary: "项目支持 Skills over MCP。" + details.String()})
	for _, v := range []struct{ scope, body string }{
		{"work", "项目支持 XSkills over MCPPlus。"},
		{"personal_life", "项目支持 Skills over MCP。"},
	} {
		requireInsight(t, svc, core.InsightInput{Kind: "event", ScopeDomain: v.scope, SessionID: v.scope, Summary: v.body + details.String()})
	}
	packet, err := svc.Recall(ctx, core.RecallRequest{QueryText: q, ActiveMode: core.ModeWorkEngineering, BudgetTokens: 1600})
	if err != nil || len(packet.ExplicitFacts) != 1 || packet.ExplicitFacts[0].ID != event.EventID {
		t.Fatal(err, packet.ExplicitFacts)
	}
	for _, s := range []string{"你还记得吗", "我们在用MCP吗", "is it ok", "想听听a b吗"} {
		if namedEventTopic(core.RecallRequest{QueryText: s}).phrase != "" {
			t.Fatal(s)
		}
	}
}

func TestNamedEventWithCompetingMemories(t *testing.T) {
	req := core.RecallRequest{QueryText: "还记得我们给蓝月实现了skills over mcp吗", BudgetTokens: 120}
	event := core.MemoryItem{ID: uuid.NewString(), Kind: "event", Content: "蓝月实现了 Skills over MCP，已在本机验证。", ScopeDomain: "project", MentionPolicy: "explicit_ask_only", DisclosureChannel: core.ChannelExplicit}
	related := core.MemoryItem{ID: uuid.NewString(), Kind: "episode", Content: strings.Repeat("蓝月测试。", 12), ScopeDomain: "project", DisclosureChannel: core.ChannelExplicit}
	p, _ := packRecall(req, []string{"project"}, []core.MemoryItem{related, event}, nil, nil, nil, nil)
	if len(p.ExplicitFacts) == 0 || p.ExplicitFacts[0].ID != event.ID {
		t.Fatal(p.ExplicitFacts)
	}
}

func TestMemoryDBNamedProjectBeforeEventLimit(t *testing.T) {
	_, svc, _ := integrationMemory(t)
	now := time.Now()
	add := func(minutes int, scope, text string) string {
		at := now.Add(-time.Duration(minutes) * time.Minute)
		return requireInsight(t, svc, core.InsightInput{Kind: "event", ScopeDomain: scope,
			OccurredAt: &at, SessionID: "topic-" + strconv.Itoa(minutes), Summary: text}).EventID
	}
	original := add(30, "project", "为 CloudAtlas 首次实现 Tool Sync Protocol，已联调。")
	for i := 2; i <= 12; i++ {
		add(i, "work", "其他项目跟进 Tool Sync Protocol，第"+strconv.Itoa(i)+"次。")
	}
	recent := add(1, "work", "CloudAtlasPlus 讨论 Tool Sync Protocol，提供 cloudatlas://fs 和 cloudatlas_guide。")
	add(0, "personal_life", "CloudAtlas 支持 Tool Sync Protocol。")
	window := &core.RecallWindow{Start: now.Add(-time.Hour), End: now.Add(time.Minute)}
	for _, tc := range []struct {
		query  string
		window *core.RecallWindow
		want   string
	}{
		{"还记得我们给cloudatlas实现了tool sync protocol吗", nil, original},
		{"CloudAtlas Tool Sync Protocol", nil, original},
		{"还记得 tool sync protocol 吗", nil, recent},
		{"还记得我们给cloudatlas实现了tool sync protocol吗", window, recent},
	} {
		p, err := svc.Recall(t.Context(), core.RecallRequest{QueryText: tc.query, AllowedScopes: []string{"work", "project"}, ActiveMode: core.ModeWorkEngineering, TimeWindow: tc.window, BudgetTokens: 160})
		if err != nil || len(p.ExplicitFacts) == 0 || p.ExplicitFacts[0].ID != tc.want {
			t.Errorf("query %q window %v: %v, expected %s, got %+v", tc.query, tc.window, err, tc.want, p.ExplicitFacts)
		}
	}
	if namedEventTopic(core.RecallRequest{Automatic: true, QueryText: "CloudAtlas Tool Sync Protocol"}).phrase != "" {
		t.Error("automatic recall expanded an identifier query")
	}
}

func TestProjectProgressWithAdjacentHan(t *testing.T) {
	req := core.RecallRequest{QueryText: "上次VitaCore做到哪一步了", BudgetTokens: 120}
	item := func(kind, text string) core.MemoryItem {
		return core.MemoryItem{ID: uuid.NewString(), Kind: kind, Content: text, ScopeDomain: "project", DisclosureChannel: core.ChannelExplicit, MentionPolicy: "explicit_ask_only"}
	}
	event := item("event", "VitaCore修复了授权提示，已验证。")
	for _, bad := range []string{"VitaCorePlus", "VitaCore-Mobile", "vitacore://fs", "vitacore_hook"} {
		if queryMentionsItem(req.QueryText, bad) {
			t.Fatal(bad)
		}
	}
	for _, auto := range []bool{true, false} {
		req.Automatic = auto
		packet, _ := packRecall(req, []string{"project"}, []core.MemoryItem{item("episode", "VitaCore 的长期约定"), item("event", "VitaCore-Mobile 已发布"), event}, nil, nil, nil, nil)
		if len(packet.ExplicitFacts) == 0 || packet.ExplicitFacts[0].ID != event.ID {
			t.Fatal(packet)
		}
	}
}

func TestBriefSummaryPreservesOutcome(t *testing.T) {
	text := "因构建失败，" + strings.Repeat("排查日志。", 100) + "仍未解决，等待复测。"
	got := briefSummary(text)
	if !strings.HasPrefix(got, "因构建失败") || !strings.Contains(got, "〔中略〕") || !strings.HasSuffix(got, "仍未解决，等待复测。") || len([]rune(got)) > 360 {
		t.Fatal(got)
	}
}
