package mcp

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/insight"
)

func TestWriteGuideAndReceipts(t *testing.T) {
	deps, mem, _ := testDependencies(core.TrustAssistantDerived)
	ctx, session := connectStatelessMCP(t, deps)
	listing, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	descriptions := map[string]string{}
	for _, tool := range listing.Tools {
		descriptions[tool.Name] = tool.Description
	}
	for name, part := range map[string]string{"commit_memory": "actual turns", "record_insight": "tested lesson", "memory_forget": "Explicit erasure", "update_memory": "Recall first", writeTool: "new lesson to old", guideTool: "dry validation"} {
		if !strings.Contains(descriptions[name], part) {
			t.Error(name, descriptions[name])
		}
	}
	draft := map[string]any{"scope_domain": "project", "summary": "改好了"}
	for _, args := range []map[string]any{{}, {"action": "record_insight", "params": draft}, {"action": "link_memory"}} {
		res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: guideTool, Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		text := modelText(t, guideTool, res)
		for _, part := range []string{"commit_memory", "record_insight", "update_memory", "memory_forget", "corrects", "文件路径", "任务对象", "命令", "工单", "模块", "同名事项", "背景", "经过", "结果", "经验", "后续", "反例", "凭证"} {
			if !strings.Contains(text, part) {
				t.Error("missing", part)
			}
		}
		if args["params"] != nil && !strings.Contains(text, "草稿建议") {
			t.Error(text)
		}
	}
	if len(mem.insights) != 0 {
		t.Fatal("guide wrote a record")
	}
	low := callTool[core.InsightResult](t, ctx, session, "record_insight", draft)
	if low.EpisodeID == "" || len(low.Hints) == 0 {
		t.Fatal(low)
	}
	_ = received(t, mem.insights)
	var moments []insight.Moment
	for i, body := range []string{" vita-core前端 #417。背景：分页错位。尝试缓存下标失败。后续：待复测。", "VITA CORE前端 #417。结果：稳定 ID 测试通过。经验：排序后重定位。后续：待验窄屏。"} {
		id := []string{"first", "second"}[i]
		res := callTool[core.InsightResult](t, ctx, session, "record_insight", map[string]any{"kind": "lesson", "summary": body, "scope_domain": " Project ", "session_id": " " + id + " ", "mention_policy": "proactive_ok"})
		got := received(t, mem.insights)
		if len(res.Hints) != 0 || got.SessionID != id || got.ScopeDomain != "project" || got.ThematicScope != "lesson" || !strings.HasPrefix(got.Summary, "VitaCore前端") {
			t.Fatal(got, res)
		}
		moments = append(moments, insight.Moment{Source: insight.Source{ID: id, Session: id, Scope: got.ScopeDomain, Text: got.Summary}, At: time.Unix(100000*int64(i+1), 0), Lesson: true})
	}
	timeline := insight.Thread(moments)
	if len(timeline) != 1 || !strings.Contains(timeline[0].Summary, "待验窄屏") {
		t.Fatal(timeline)
	}
}

type candidateMemory struct{ *testMemory }

func (m candidateMemory) RecordInsight(context.Context, core.InsightInput) (core.InsightResult, error) {
	return core.InsightResult{EpisodeID: "new", CandidateIDs: []string{"prior-id"}, TrustState: "verified"}, nil
}
func TestWriteCandidateRequiresReview(t *testing.T) {
	deps, mem, _ := testDependencies(core.TrustAssistantDerived)
	deps.Memory = candidateMemory{mem}
	s := NewServer(deps)
	out, r, err := s.recordInsight(t.Context(), nil, insightInput{Kind: "lesson", ScopeDomain: "project", Summary: "VitaCore前端 #417。结果：测试通过。后续：待验窄屏。", SessionID: "s", MentionPolicy: "proactive_ok"})
	if err != nil || len(r.Hints) != 1 || !strings.Contains(r.Hints[0], "corrects") || !strings.Contains(modelText(t, "record_insight", out), "prior-id") || len(mem.updates) > 0 {
		t.Fatal(r, err)
	}
}

func TestWriteTurnsAndUpdateFeedback(t *testing.T) {
	deps, mem, _ := testDependencies(core.TrustAssistantDerived)
	turns := &testTurnIngestor{calls: make(chan turnIngestCall, 1), insertCounts: make(chan int, 1)}
	turns.insertCounts <- 1
	deps.Memory = turns
	ctx, session := connectStatelessMCP(t, deps)
	const raw = "  vita-core前端调试中  "
	result := callTool[core.CommitMemoryResult](t, ctx, session, "commit_memory", map[string]any{"scope_domain": "project", "turns": []map[string]string{{"role": "assistant", "content": raw}}})
	if len(result.Hints) == 0 || !result.QueuedAsync || received(t, turns.calls).records[0].RawContent != raw {
		t.Fatal(result)
	}
	deps.Memory = mem
	ctx, session = connectStatelessMCP(t, deps)
	update := callTool[core.MemoryUpdateResult](t, ctx, session, "update_memory", map[string]any{"memory_id": "old", "new_content": " vita-core前端 #417。结果：未完成。后续：待复测。 "})
	got := received(t, mem.updates)
	if got.MemoryID != "old" || !strings.HasPrefix(got.NewContent, "VitaCore前端") || len(update.Hints) != 1 || !strings.Contains(update.Hints[0], "reason") {
		t.Fatal(update, got)
	}
}
