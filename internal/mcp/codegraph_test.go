package mcp

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/vitacore/vitacore/internal/codegraph"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/httpauth"
)

type graphFixture struct{ calls int }

func (g *graphFixture) Query(_ context.Context, q codegraph.Query) (codegraph.Result, error) {
	g.calls++
	return codegraph.Result{State: "unchecked", Snapshot: codegraph.Snapshot{Project: q.Project}}, nil
}

func TestCodeGraphAccess(t *testing.T) {
	deps, _, _ := testDependencies(core.TrustAssistantDerived)
	params := map[string]any{"op": "status", "project": "example"}
	args := map[string]any{"action": "code_graph", "params": params}
	ctx, client := connectStatelessMCP(t, deps)
	expectToolError(t, ctx, client, readTool, args, "disabled")
	graph := new(graphFixture)
	deps.Graph = graph
	deps.Config.ForceWorkMode = false
	ctx, client = connectStatelessMCP(t, deps)
	expectToolError(t, ctx, client, readTool, args, "work-mode")
	expectToolError(t, ctx, client, "code_graph", params, "work-mode")
	deps.Config.ForceWorkMode = true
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
	deps.Config.ForceWorkMode = false
	deps.Config.MemoryAPIKey = "test"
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
		body := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"vitacore_read","arguments":{"action":"code_graph","params":{"project":"` + tc.project + `","ref":"` + tc.ref + `","op":"status"}}}}`
		w := requestMCP(t, h, http.MethodPost, "/mcp", "test", "", body, http.StatusOK)
		if (graph.calls > before) != tc.allow || strings.Contains(w.Body.String(), "work-mode") == tc.allow {
			t.Fatalf("%+v: %s", tc, w.Body.String())
		}
	}
}
