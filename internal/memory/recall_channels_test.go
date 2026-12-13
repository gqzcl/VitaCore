package memory

import (
	"github.com/google/uuid"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
	"testing"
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
