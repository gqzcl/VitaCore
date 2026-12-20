package e2e_test

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vitacore/vitacore/internal/core"
)

// Exercise a tools-only client. No transcript hooks and no native session ID.
func TestMCPWritebackWithoutCapture(t *testing.T) {
	application, _ := setupIsolatedApp(t)
	server := httptest.NewServer(application.HTTPHandler())
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "tools-only", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: server.URL + "/mcp", DisableStandaloneSSE: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	call := func(tool string, args map[string]any) *mcp.CallToolResult {
		t.Helper()
		reply, err := session.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
		if err != nil || reply.IsError {
			t.Fatalf("%s: %v, %+v", tool, err, reply)
		}
		return reply
	}
	boot := call("bootstrap_session", map[string]any{"compact": true})
	fields := boot.StructuredContent.(map[string]any)
	id, _ := fields["fallback_session_id"].(string)
	text := boot.Content[0].(*mcp.TextContent).Text
	if fields["capture_status"] != "unconfirmed" || id == "" || !strings.Contains(text, id) || !strings.Contains(text, "commit_memory") {
		t.Fatal("missing fallback guidance")
	}

	args := map[string]any{"session_id": id, "scope_domain": "project", "turns": []map[string]string{
		{"role": "user", "content": "我使用ArborCache做离线地图缓存。淘汰策略还没定。"},
		{"role": "assistant", "content": "可以用相同的离线轨迹比较命中率。"},
	}}
	for _, count := range []int{2, 0} {
		r := call("commit_memory", args)
		raw, _ := json.Marshal(r.StructuredContent)
		var receipt core.CommitMemoryResult
		if json.Unmarshal(raw, &receipt) != nil || receipt.SessionID != id || receipt.TurnsIngested != count || receipt.QueuedAsync != (count > 0) {
			t.Fatalf("bad commit or replay: %s", raw)
		}
	}
	grep := call("memory_fs", map[string]any{"op": "grep", "path": "/sessions", "pattern": "淘汰策略还没定"})
	if got := grep.Content[0].(*mcp.TextContent).Text; !strings.Contains(got, id) || !strings.Contains(got, "淘汰策略还没定") {
		t.Fatalf("missing source before extraction: %s", got)
	}
	for _, want := range []bool{true, false} {
		if worked, err := application.Worker.ProcessOnce(ctx); worked != want || err != nil {
			t.Fatalf("worker processed=%v want=%v err=%v", worked, want, err)
		}
	}
	got := call("recall_memory", map[string]any{"query": "ArborCache", "scopes": []string{"project"}})
	if !strings.Contains(got.Content[0].(*mcp.TextContent).Text, "ArborCache") {
		t.Fatalf("missing extracted fact: %+v", got.StructuredContent)
	}
}
