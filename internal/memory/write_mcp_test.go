package memory_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vitacore/vitacore/internal/config"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/mcp"
	"github.com/vitacore/vitacore/internal/memory"
)

type localTransport struct{ http.Handler }

func (l localTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	if req.Body == nil {
		req.Body = http.NoBody
	}
	defer req.Body.Close()
	l.ServeHTTP(w, req)
	return w.Result(), nil
}

func TestWriteMCPRoundTrip(t *testing.T) {
	server := mcp.NewServer(mcp.Dependencies{Memory: &memory.WriteReplay{}, DefaultTrustTier: core.TrustAssistantDerived, Config: config.Config{TenantID: "test", AllowedOrigins: []string{"http://127.0.0.1"}}})
	client := sdk.NewClient(&sdk.Implementation{Name: "write-replay", Version: "1"}, nil)
	ctx := t.Context()
	session, err := client.Connect(ctx, &sdk.StreamableClientTransport{Endpoint: "http://127.0.0.1/mcp", HTTPClient: &http.Client{Transport: localTransport{server.HTTPHandler()}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	call := func(name string, args map[string]any) *sdk.CallToolResult {
		t.Helper()
		out, err := session.CallTool(ctx, &sdk.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		if out.IsError {
			t.Fatal(name, out.Content[0].(*sdk.TextContent).Text)
		}
		return out
	}
	var prior string
	for i, text := range []string{"vita-core前端 #417。背景：分页错位。尝试缓存索引失败。", "VITA CORE前端 #417。经验：旧方案甲。", "vitacore前端 #417。经验：旧方案乙。", "VitaCore前端 #417。结果：定位测试通过。经验：按稳定 ID 定位。后续：待验窄屏。"} {
		kind := "lesson"
		if i == 0 {
			kind = "memory"
		}
		out := call("record_insight", map[string]any{"kind": kind, "summary": text, "scope_domain": "project", "session_id": []string{"start", "a", "b", "c"}[i], "mention_policy": "proactive_ok"})
		if i == 0 {
			continue
		}
		id := out.StructuredContent.(map[string]any)["episode_id"].(string)
		if prior != "" {
			call("vitacore_write", map[string]any{"action": "link_memory", "params": map[string]any{"from": id, "to": prior, "relation": "corrects"}})
		}
		prior = id
	}
	for _, q := range []string{"上次VitaCore做到哪", "vitacore前端怎么改的", "上回Pavo前端如何改"} {
		out := call("recall_memory", map[string]any{"query": q, "scopes": []string{"project"}, "budget_tokens": 1500})
		text := out.Content[0].(*sdk.TextContent).Text
		if strings.Contains(text, "旧方案") {
			t.Fatal(text)
		}
		for _, part := range []string{"相同工单", "分页错位", "稳定 ID", "定位测试通过", "待验窄屏"} {
			if !strings.Contains(text, part) {
				t.Fatal(q, text)
			}
		}
	}
}
