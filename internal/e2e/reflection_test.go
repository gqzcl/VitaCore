package e2e_test

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vitacore/vitacore/internal/core"
)

func TestReflectionWorkflowMCP(t *testing.T) {
	application, tenant := setupIsolatedApp(t, "http://127.0.0.1:1")
	srv := httptest.NewServer(application.HTTPHandler())
	t.Cleanup(srv.Close)
	ctx := t.Context()
	agent := connectKBMCP(t, ctx, srv.URL+"/mcp?mode=work_engineering", "")
	for session, summary := range map[string]string{"first": "配置错误导致连接失败", "second": "网络中断导致连接失败", "third": "连接失败导致消息积压", "outside": "配置错误导致无关结果"} {
		entry, err := application.Memory.RecordInsight(ctx, core.InsightInput{SessionID: session, ScopeDomain: "work", Summary: summary, MentionPolicy: "proactive_ok"})
		if err != nil {
			t.Fatal(err)
		}
		if session != "outside" {
			if _, err := application.Pool.Exec(ctx, "UPDATE memory_episodes SET occurred_at='2024-12-01T01:00:00Z' WHERE tenant_id=$1 AND episode_id=$2", tenant, entry.EpisodeID); err != nil {
				t.Fatal(err)
			}
		}
	}
	args := map[string]any{"query": "连接失败", "scopes": []string{"work"}}
	recall := callKBTool[core.RecallPacket](t, ctx, agent, "recall_memory", args)
	if len(recall.Observations) != 1 || !recall.Observations[0].SupportedBy(recall.ExplicitFacts) {
		t.Fatalf("observations: %+v", recall)
	}
	params := map[string]any{"topic": "消息积压", "scopes": []string{"work"}, "read_only": true, "time_window": map[string]string{"start": "2024-12-01T00:00:00Z", "end": "2024-12-02T00:00:00Z"}}
	result, err := agent.CallTool(ctx, &mcp.CallToolParams{Name: "vitacore_write", Arguments: map[string]any{"action": "reflect_synthesis", "params": params}})
	if err != nil || result.IsError || len(result.Content) != 1 {
		t.Fatalf("reflection call: %+v %v", result, err)
	}
	text := result.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(text, "检索 3 轮") || !strings.Contains(text, "配置错误 → 连接失败 → 消息积压") || strings.Contains(text, "无关结果") || !strings.Contains(text, "[1]") {
		t.Fatal(text)
	}
	raw, err := json.Marshal(result.StructuredContent)
	var got core.ReflectSynthesisResult
	if err != nil || json.Unmarshal(raw, &got) != nil || got.StagedProposal != "" || len(got.Observations) != 1 || len(got.Evidence) != 3 || got.TimeWindow == nil {
		t.Fatalf("receipt: %s %v", raw, err)
	}
	var count int
	if err := application.Pool.QueryRow(ctx, "SELECT count(*) FROM memory_edit_proposals WHERE tenant_id=$1", tenant).Scan(&count); err != nil || count != 0 {
		t.Fatal(count, err)
	}
}
