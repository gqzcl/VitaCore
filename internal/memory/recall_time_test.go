package memory

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/vitacore/vitacore/internal/core"
)

func TestResolveRecallTime(t *testing.T) {
	anchor := time.Date(2026, 1, 1, 0, 30, 0, 0, time.FixedZone("UTC+8", 8*3600))
	req := core.RecallRequest{QueryTimestamp: &anchor}
	for _, test := range []struct{ input, topic, start, end string }{
		{"昨天我们聊了什么？", "", "2025-12-31", "2026-01-01"},
		{"上周三", "", "2025-12-24", "2025-12-25"},
		{"上周的部署", "部署", "2025-12-22", "2025-12-29"},
		{"上周 部署", "部署", "2025-12-22", "2025-12-29"},
		{"what happened last week?", "", "2025-12-22", "2025-12-29"},
		{"deploy yesterday", "deploy", "2025-12-31", "2026-01-01"},
		{"2024年2月", "", "2024-02-01", "2024-03-01"},
		{"2024-02-28至2024-03-01 数据库", "数据库", "2024-02-28", "2024-03-01"},
	} {
		topic, window := resolveRecallTime(test.input, req, time.Time{})
		if topic != test.topic || window == nil || window.Start.Format(time.DateOnly) != test.start ||
			window.End.Format(time.DateOnly) != test.end || window.Start.Location() != anchor.Location() {
			t.Errorf("%q: topic=%q window=%+v", test.input, topic, window)
		}
	}
	for _, input := range []string{"项目", "昨天和今天", "今天帮我改代码", "2025-02-29", "build-2025-10-01", "since yesterday", "2025-01-01至2025-02-01 2024-12-23"} {
		if topic, window := resolveRecallTime(input, req, anchor); window != nil || topic != input {
			t.Errorf("unexpected date inference for %q: %q %+v", input, topic, window)
		}
	}
	req.TimeWindow = &core.RecallWindow{Start: anchor, End: anchor.Add(time.Hour)}
	if topic, window := resolveRecallTime("昨天 部署", req, anchor); topic != "昨天 部署" || window != req.TimeWindow {
		t.Fatal("inference overrode explicit window")
	}
}

func TestMemoryDBRecallWindow(t *testing.T) {
	pool, service, tenant := integrationMemory(t)
	ctx := t.Context()
	service.embedder = &phase2Embedder{model: "bge-m3-int8"}
	start := time.Date(2024, 2, 29, 0, 0, 0, 0, time.FixedZone("UTC+8", 8*3600))
	end := start.AddDate(0, 0, 1)
	insert := func(scope, text, policy string, when time.Time) string {
		result := requireInsight(t, service, core.InsightInput{Summary: text, ScopeDomain: scope,
			MentionPolicy: policy, TrustTier: core.TrustUserExplicit})
		if _, err := pool.Exec(ctx, `UPDATE memory_episodes SET occurred_at=$3 WHERE tenant_id=$1 AND episode_id=$2`, tenant, result.EpisodeID, when); err != nil {
			t.Fatal(err)
		}
		return result.EpisodeID
	}
	first := insert("work", "Atlas deployment", "proactive_ok", start)
	last := insert("work", "Atlas release", "proactive_ok", end.Add(-time.Microsecond))
	silent := insert("work", "Atlas quiet", "implicit_only", start.Add(time.Hour))
	insert("personal_life", "Atlas private", "proactive_ok", start)
	insert("work", "Atlas after", "proactive_ok", end)
	insert("work", "Atlas before", "proactive_ok", start.Add(-time.Microsecond))
	if _, err := pool.Exec(ctx, `INSERT INTO memory_episodes (tenant_id, scope_domain, summary_text, source_session_id,
		source_turn_ids, occurred_at, thematic_scope, source_trust_tier, trust_state)
		SELECT $1, 'work', 'Atlas', 'test', '{}', $2, '', 'user_explicit', 'verified' FROM generate_series(1, 40)`, tenant, end); err != nil {
		t.Fatal(err)
	}
	req := core.RecallRequest{QueryText: "昨天发生了什么？", QueryTimestamp: &end, HasWorkTools: true,
		AllowedScopes: []string{"work", "personal_life"}, Trace: true}
	packet, err := service.Recall(ctx, req)
	if err != nil || packet.Degraded || packet.TimeWindow == nil || !packet.TimeWindow.Start.Equal(start) ||
		len(packet.ExplicitFacts) != 2 || packet.ExplicitFacts[0].ID != last || packet.ExplicitFacts[1].ID != first ||
		packet.ExplicitFacts[0].Trace == nil || packet.ExplicitFacts[0].Trace.TemporalRank != 1 ||
		!strings.Contains(packet.ExplicitFacts[1].DatedContent(), "2024-02-29T00:00:00+08:00") {
		t.Fatalf("unexpected timeline: %+v %v", packet, err)
	}
	if len(packet.SubconsciousHints) != 1 || packet.SubconsciousHints[0].ID != silent ||
		packet.SubconsciousHints[0].Trace != nil || packet.SubconsciousHints[0].OccurredAt != nil {
		t.Fatalf("silent hint exposed metadata: %+v", packet.SubconsciousHints)
	}
	req.QueryText = "昨天 Atlas"
	packet, err = service.Recall(ctx, req)
	if err != nil || packet.Degraded || len(packet.ExplicitFacts) != 2 || !hasRecallItem(packet, first) || !hasRecallItem(packet, last) {
		t.Fatalf("window before ranking: %+v %v", packet, err)
	}
	for _, item := range packet.ExplicitFacts {
		if item.Trace == nil || item.Trace.LexicalRank == 0 || item.Trace.SemanticRank == 0 || item.Trace.TemporalRank != 0 {
			t.Fatalf("incomplete windowed recall: %+v", item)
		}
	}
	req.TimeWindow = &core.RecallWindow{Start: end, End: start}
	if _, err := service.Recall(ctx, req); err == nil {
		t.Fatal("accepted reversed window")
	}
}

func TestMemoryDBRankFusionHistoricalFact(t *testing.T) {
	pool, service, tenant := integrationMemory(t)
	ctx := t.Context()
	service.embedder = &phase2Embedder{model: "bge-m3-int8"}
	cutover := time.Date(2024, 2, 1, 0, 0, 0, 0, time.UTC)
	from := cutover.AddDate(0, -1, 0)
	write := func(object string, start time.Time, end *time.Time) core.InsightResult {
		return requireInsight(t, service, core.InsightInput{Summary: "Northwind uses " + object, ScopeDomain: "work",
			SubjectEntity: "Northwind", Predicate: "uses_tech", ObjectValue: object, ValidFrom: &start, ValidTo: end,
			TrustTier: core.TrustUserExplicit})
	}
	old := write("SQLite", from, &cutover)
	current := write("PostgreSQL", cutover, nil)
	if _, err := pool.Exec(ctx, `UPDATE kg_edges SET proof_count=9 WHERE tenant_id=$1 AND edge_id=$2`, tenant, old.EdgeID); err != nil {
		t.Fatal(err)
	}
	req := core.RecallRequest{QueryText: "Northwind", AllowedScopes: []string{"work"}, Trace: true,
		TimeWindow: &core.RecallWindow{Start: cutover.Add(-time.Hour), End: cutover}}
	packet, err := service.Recall(ctx, req)
	if err != nil || packet.Degraded || len(packet.ExplicitFacts) != 1 || packet.ExplicitFacts[0].ID != old.EdgeID || hasRecallItem(packet, current.EdgeID) {
		t.Fatalf("past fact: %+v %v", packet, err)
	}
	item := packet.ExplicitFacts[0]
	trace := item.Trace
	if trace == nil || trace.LexicalRank != 1 || trace.SemanticRank != 1 || trace.GraphRank != 1 ||
		math.Abs(trace.RRF-(0.20+0.20+0.25)/61) > 1e-10 || item.Score != trace.RRF*trace.Modulation ||
		item.ValidFrom == nil || !item.ValidFrom.Equal(from) || item.ValidTo == nil || !item.ValidTo.Equal(cutover) {
		t.Fatalf("signals split or lost: item=%+v trace=%+v", item, trace)
	}
	req.TimeWindow = &core.RecallWindow{Start: cutover, End: cutover.Add(time.Hour)}
	req.Trace = false
	service.embedder = nil
	packet, err = service.Recall(ctx, req)
	if err != nil || packet.Degraded || len(packet.ExplicitFacts) != 1 || packet.ExplicitFacts[0].ID != current.EdgeID ||
		packet.ExplicitFacts[0].ValidTo != nil || packet.ExplicitFacts[0].Trace != nil {
		t.Fatalf("cutover fact: %+v %v", packet, err)
	}
}
