package e2e_test

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vitacore/vitacore/internal/core"
)

func TestRecallWindowMCP(t *testing.T) {
	application, tenant := setupIsolatedApp(t, "http://127.0.0.1:1")
	srv := httptest.NewServer(application.HTTPHandler())
	t.Cleanup(srv.Close)
	ctx := t.Context()
	client := connectKBMCP(t, ctx, srv.URL+"/mcp?mode=work_engineering", "")
	for _, scope := range []string{"work", "personal_life"} {
		entry, err := application.Memory.RecordInsight(ctx, core.InsightInput{ScopeDomain: scope, Summary: "部署 " + scope,
			TrustTier: core.TrustUserExplicit, MentionPolicy: "proactive_ok"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := application.Pool.Exec(ctx, `UPDATE memory_episodes SET occurred_at='2024-03-01T17:15:00Z'
			WHERE tenant_id=$1 AND episode_id=$2`, tenant, entry.EpisodeID); err != nil {
			t.Fatal(err)
		}
	}
	result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "recall_memory", Arguments: map[string]any{
		"query": "昨天 部署", "query_timestamp": "2024-03-03T00:10:00+08:00", "trace": true,
		"scopes": []string{"work", "personal_life"},
	}})
	if err != nil || result.IsError || len(result.Content) != 1 {
		t.Fatalf("recall: %+v %v", result, err)
	}
	text := result.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(text, "2024-03-02T01:15:00+08:00") || !strings.Contains(text, "词法 #1") || strings.Contains(text, "personal_life") {
		t.Fatal(text)
	}
	raw, err := json.Marshal(result.StructuredContent)
	var packet core.RecallPacket
	if err != nil || json.Unmarshal(raw, &packet) != nil || packet.TimeWindow == nil || len(packet.ExplicitFacts) != 1 ||
		packet.ExplicitFacts[0].Trace == nil || packet.ExplicitFacts[0].Trace.LexicalRank != 1 || packet.TimeWindow.Start.Day() != 2 {
		t.Fatalf("structured content: %s %v", raw, err)
	}
	start := packet.TimeWindow.Start
	window := core.RecallWindow{Start: start, End: start.Add(time.Minute)}
	empty := callKBTool[core.RecallPacket](t, ctx, client, "recall_memory", map[string]any{"query": "timeline", "time_window": window})
	if empty.Degraded || empty.TimeWindow == nil || len(empty.ExplicitFacts)+len(empty.SubconsciousHints) != 0 {
		t.Fatalf("empty window broadened: %+v", empty)
	}
	window.End = start
	invalid := map[string]any{"query": "部署", "time_window": window}
	callKBToolError(t, ctx, client, "recall_memory", invalid)
	callKBToolError(t, ctx, client, "vitacore_guide", map[string]any{"action": "recall_memory", "params": invalid})
}
