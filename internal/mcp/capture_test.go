package mcp

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vitacore/vitacore/internal/core"
)

func TestCaptureGuidance(t *testing.T) {
	deps, _, _ := testDependencies(core.TrustAssistantDerived)
	addPhase23Services(&deps)
	s := NewServer(deps)
	plain := context.Background()
	chat := context.WithValue(plain, codexChatKey{}, true)
	for _, tc := range []struct {
		ctx  context.Context
		mode core.PersonaMode
		want string
	}{
		{chat, core.ModeCasualChat, "client_managed"},
		{plain, core.ModeCasualChat, "unconfirmed"},
		{chat, core.ModeWorkEngineering, "unconfirmed"},
		{chat, core.ModeIncognito, "disabled"},
	} {
		in := bootstrapInput{}
		in.Mode = tc.mode
		out, b, err := s.bootstrapSession(tc.ctx, nil, in)
		if err != nil || b.CaptureStatus != tc.want {
			t.Fatalf("%s %s %v", tc.mode, b.CaptureStatus, err)
		}
		text := modelText(t, "bootstrap_session", out)
		if tc.want == "disabled" {
			if b.FallbackSessionID != "" || b.RecommendedNext != "" || strings.Contains(text, "commit_memory") {
				t.Fatal("incognito received write guidance")
			}
			continue
		}
		for _, part := range []string{"答复前", "未定案", "record_insight", "commit_memory", "暂存", "不记录", "update_memory", b.FallbackSessionID} {
			if !strings.Contains(text, part) || !strings.Contains(b.RecommendedNext, part) {
				t.Errorf("missing %s for %s", part, tc.mode)
			}
		}
		if strings.Index(text, "commit_memory") > strings.Index(text, "Project fact") {
			t.Fatal("long briefing could hide write guidance")
		}
	}
	if yes, _ := s.AllowsCodexCapture(plain); yes {
		t.Fatal("capture without db")
	}
}

func TestWritebackWithoutHostID(t *testing.T) {
	for _, instructions := range []string{agentInstructions, serverInstructions} {
		for _, word := range []string{"Before each final reply", "incognito", "never resubmit", "commit_memory", "record_insight"} {
			if !strings.Contains(instructions[:500], word) {
				t.Fatalf("missing %q in short instructions", word)
			}
		}
	}
	deps, memory, _ := testDependencies(core.TrustAssistantDerived)
	ctx, session := connectStatelessMCP(t, deps)
	var previous string
	for _, compact := range []bool{false, true} {
		r, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "bootstrap_session", Arguments: map[string]any{"compact": compact}})
		if err != nil || r.IsError {
			t.Fatalf("bootstrap failed: %v", err)
		}
		id, _ := r.StructuredContent.(map[string]any)["fallback_session_id"].(string)
		if _, err := uuid.Parse(strings.TrimPrefix(id, "mcp:")); err != nil || id == previous ||
			!strings.Contains(modelText(t, "bootstrap_session", r), id) {
			t.Fatalf("invalid or missing ID %q", id)
		}
		previous = id
	}
	preview := callTool[core.BootstrapSessionResult](t, ctx, session, "bootstrap_session", map[string]any{"include_memory": false})
	if preview.FallbackSessionID != "" || preview.RecommendedNext != "" || len(memory.insights) != 0 {
		t.Fatal("persona-only preview issued write guidance or bootstrap wrote a memory")
	}
	callTool[core.InsightResult](t, ctx, session, "record_insight", map[string]any{"session_id": previous, "summary": "已确定本周的交付范围。"})
	if got := received(t, memory.insights); got.SessionID != previous || got.TrustTier != core.TrustAssistantDerived {
		t.Fatalf("unexpected lineage: %+v", got)
	}
}

func TestWorkToolsAllowProactiveWrites(t *testing.T) {
	deps, memory, _ := testDependencies(core.TrustAssistantDerived)
	ctx, session := connectStatelessMCP(t, deps)
	args := map[string]any{"summary": "private", "scope_domain": "personal_life", "has_work_tools": true}
	callTool[core.InsightResult](t, ctx, session, "record_insight", args)
	if got := received(t, memory.insights); got.ScopeDomain != "personal_life" {
		t.Fatal(got)
	}
	ingest := &testTurnIngestor{calls: make(chan turnIngestCall, 1), insertCounts: make(chan int, 1)}
	ingest.insertCounts <- 1
	deps.Memory = ingest
	ctx2, s2 := connectStatelessMCP(t, deps)
	callTool[core.CommitMemoryResult](t, ctx2, s2, "commit_memory", args)
	if got := received(t, ingest.calls); len(got.records) != 1 || got.records[0].ScopeDomain != "personal_life" {
		t.Fatal(got)
	}
	callTool[core.MemoryUpdateResult](t, ctx, session, "update_memory", map[string]any{"memory_id": "episode-1", "new_content": "updated", "has_work_tools": true})
	if got := received(t, memory.updates); len(got.AllowedScopes) == 0 || !slices.Contains(got.AllowedScopes, "personal_life") {
		t.Fatalf("bad update scopes: %v", got.AllowedScopes)
	}
}

func TestCaptureRespectsStricterMode(t *testing.T) {
	for _, m := range []string{"incognito", "work_engineering", "work_analysis", "custom"} {
		if captureModeAllowed(m, "casual_chat") || captureModeAllowed("casual_chat", m) {
			t.Errorf("unexpected capture with %s", m)
		}
	}
	if !captureModeAllowed("casual_chat", "") || !captureModeAllowed("", "casual_chat") || captureModeAllowed("", "") {
		t.Fatal("bad mode fallback")
	}
}
