package mcp

import (
	"context"
	"testing"

	"github.com/vitacore/vitacore/internal/codegraph"
	"github.com/vitacore/vitacore/internal/core"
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
