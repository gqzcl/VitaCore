package mcp

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vitacore/vitacore/internal/codegraph"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/httpauth"
)

type graphFixture struct {
	calls       int
	definitions []codegraph.Definition
}

func (g *graphFixture) Query(_ context.Context, q codegraph.Query) (codegraph.Result, error) {
	g.calls++
	return codegraph.Result{Definitions: g.definitions, State: "unchecked", Snapshot: codegraph.Snapshot{Project: q.Project}}, nil
}

func TestCodeGraphAccess(t *testing.T) {
	deps, _, _ := testDependencies(core.TrustAssistantDerived)
	params := map[string]any{"op": "status", "project": "example"}
	args := map[string]any{"action": "code_graph", "params": params}
	ctx, client := connectStatelessMCP(t, deps)
	expectToolError(t, ctx, client, readTool, args, "disabled")
	graph := new(graphFixture)
	deps.Graph = graph
	deps.Config.GraphFullAccess = false
	ctx, client = connectStatelessMCP(t, deps)
	expectToolError(t, ctx, client, readTool, args, "full graph access")
	expectToolError(t, ctx, client, "code_graph", params, "full graph access")
	deps.Config.GraphFullAccess = true
	ctx, client = connectStatelessMCP(t, deps)
	params["project"] = "../other"
	expectToolError(t, ctx, client, readTool, args, "invalid project")
	params["project"] = "example"
	got := callTool[codegraph.Result](t, ctx, client, readTool, args)
	if got.Snapshot.Project != "example" || graph.calls != 1 {
		t.Fatalf("calls %d result %+v", graph.calls, got)
	}
}

func TestGraphText(t *testing.T) {
	r := codegraph.Result{Snapshot: codegraph.Snapshot{Project: "demo", Ref: "refs/heads/main", Commit: strings.Repeat("a", 40), SCIPFiles: 2}, State: "matched", Truncated: true, Matches: []codegraph.Match{
		{Qualified: "Service::Call", File: "a.go", Line: 7, Depth: 1},
		{Name: "Other\nline", File: "a.go", Line: 9, Depth: 2},
	}}
	got := graphText("impact", r)
	for _, v := range []string{"matched", r.Snapshot.Commit, "truncated", `7:"Service::Call"(d1)`, `9:"Other\nline"(d2)`} {
		if !strings.Contains(got, v) {
			t.Errorf("missing %q in %q", v, got)
		}
	}
	if strings.Count(got, "a.go") != 1 || strings.Count(got, "\n") != 1 {
		t.Fatal(got)
	}
	if !strings.Contains(graphText("status", codegraph.Result{Snapshot: r.Snapshot}), "scip_go=2") {
		t.Fatal("missing SCIP coverage")
	}
}

func TestGraphOAuthScope(t *testing.T) {
	deps, _, _ := testDependencies(core.TrustAssistantDerived)
	graph := new(graphFixture)
	deps.Graph = graph
	deps.Config.GraphFullAccess = false
	deps.Config.MemoryAPIKey = "test"
	graph.definitions = []codegraph.Definition{{Body: "privateSource"}}
	deps.Config.GraphOAuthClientID = "registered"
	deps.Config.GraphOAuthProject = "demo"
	server := NewServer(deps).HTTPHandler()
	for _, tc := range []struct {
		id, project, ref string
		allow            bool
	}{
		{"", "demo", "", false}, {"other", "demo", "", false}, {"registered", "other", "", false},
		{"registered", "demo", "refs/heads/dev", false}, {"registered", "demo", "refs/heads/main", true}, {"registered", "demo", "", true},
	} {
		h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r.Header.Set("X-Pavo-Force-Work-Mode", "true")
			r.Header.Set("X-OAuth-Client-ID", "registered")
			if tc.id != "" {
				r = r.WithContext(httpauth.WithOAuthClientID(r.Context(), tc.id))
			}
			server.ServeHTTP(w, r)
		})
		before := graph.calls
		body := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"vitacore_read","arguments":{"action":"code_graph","params":{"project":"` + tc.project + `","ref":"` + tc.ref + `","op":"callers","symbol":"demo"}}}}`
		w := requestMCP(t, h, http.MethodPost, "/mcp", "test", "", body, http.StatusOK)
		if strings.Contains(w.Body.String(), "privateSource") {
			t.Fatal("source exposed on shared gateway")
		}
		if (graph.calls > before) != tc.allow || strings.Contains(w.Body.String(), "full graph access") == tc.allow {
			t.Fatalf("%+v: %s", tc, w.Body.String())
		}
	}
}

func TestGraphSourceAudit(t *testing.T) {
	deps, _, _ := testDependencies(core.TrustAssistantDerived)
	deps.Config.MemoryAPIKey = "test"
	deps.Config.GraphFullAccess = true
	deps.Config.MCPAuditPath = filepath.Join(t.TempDir(), "audit.jsonl")
	deps.Graph = &graphFixture{definitions: []codegraph.Definition{{File: "a.go", Line: 3, Signature: "func A()", Body: "{ privateSource() }", Truncated: true}}}
	s := NewServer(deps)
	h := s.HTTPHandler()
	for _, body := range []string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"vitacore_read","arguments":{"action":"code_graph","params":{"project":"demo","op":"callers","symbol":"A"}}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"code_graph","arguments":{"project":"demo","op":"callers","symbol":"A"}}}`,
	} {
		w := requestMCP(t, h, http.MethodPost, "/mcp", "test", "", body, http.StatusOK)
		if !strings.Contains(w.Body.String(), "privateSource") || !strings.Contains(w.Body.String(), "后续省略") {
			t.Fatal(w.Body.String())
		}
	}
	compact := `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"vitacore_read","arguments":{"action":"code_graph","params":{"project":"demo","op":"callers","symbol":"A","text_only":true,"depth":2,"dirs":["internal/mcp"]}}}}`
	cw := requestMCP(t, h, http.MethodPost, "/mcp", "test", "", compact, http.StatusOK)
	if strings.Count(cw.Body.String(), "privateSource") != 1 || strings.Contains(cw.Body.String(), "structuredContent") {
		t.Fatal(cw.Body.String())
	}
	summary := `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"code_graph","arguments":{"project":"demo","op":"callers","symbol":"A","no_context":true}}}`
	w := requestMCP(t, h, http.MethodPost, "/mcp", "test", "", summary, http.StatusOK)
	if strings.Contains(w.Body.String(), "privateSource") || !strings.Contains(w.Body.String(), "unchecked") {
		t.Fatalf("expected summary: %s", w.Body.String())
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(deps.Config.MCPAuditPath)
	if err != nil || !strings.Contains(string(b), "unchecked") || strings.Count(string(b), "REDACTED_CODE_GRAPH") != 3 || strings.Contains(string(b), "privateSource") {
		t.Fatalf("audit redaction failed: %v %s", err, b)
	}
}

func TestCallGraphTextDirections(t *testing.T) {
	r := codegraph.Result{Total: 4, NextOffset: 2, Truncated: true, ContextOmitted: true, Matches: []codegraph.Match{
		{Name: "Outer", File: "a.go", Line: 4, Depth: 2, Via: &codegraph.Location{Symbol: "Mid", File: "b.go", Line: 6}},
	}}
	for op, arrow := range map[string]string{"callers": "→", "callees": "←"} {
		got := graphText(op, r)
		for _, part := range []string{"total=4 next_offset=2", "context_omitted", `4:"Outer"(d2` + arrow + `"Mid"@"b.go":6)`} {
			if !strings.Contains(got, part) {
				t.Errorf("missing %s in %s", part, got)
			}
		}
	}
}
