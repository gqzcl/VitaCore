package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vitacore/vitacore/internal/core"
)

func TestAgentCatalogCoverageAndExamples(t *testing.T) {
	deps, _, _ := testDependencies(core.TrustAssistantDerived)
	s := NewServer(deps)
	ctx, session := connectStatelessMCP(t, deps)
	listing, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(listing.Tools)
	t.Logf("%d tools, %d bytes", len(listing.Tools), len(raw))
	if len(raw) > 15000 {
		t.Fatalf("compact catalog exceeds discovery budget: %d bytes", len(raw))
	}
	for _, secret := range []string{"tenant_id", "source_trust_tier", "outputSchema", "hard_delete", "include_human_diary", "active_mode"} {
		if strings.Contains(string(raw), secret) {
			t.Errorf("unexpected field %s", secret)
		}
	}
	for _, tool := range s.ListToolCatalog().Tools {
		if tool.AdminOnly {
			if tool.AgentEntry != "" || strings.Contains(string(raw), tool.Name) {
				t.Errorf("exposed %s", tool.Name)
			}
			expectToolError(t, ctx, session, guideTool, map[string]any{"action": tool.Name}, "unknown agent action")
			continue
		}
		if tool.AgentEntry == "" || tool.AgentInputSchema == nil {
			t.Errorf("missing agent route for %s", tool.Name)
		}
		if strings.HasPrefix(tool.Name, "vitacore_") {
			continue
		}
		spec, ok := agentActions[tool.Name]
		if !ok {
			t.Fatalf("unreachable action %s", tool.Name)
		}
		if spec.route == readTool && tool.AccessMode != "read" || spec.route == writeTool && tool.AccessMode != "write" {
			t.Errorf("unsafe route %s", tool.Name)
		}
		out := callTool[struct {
			Tool    string
			Checked bool
			Example json.RawMessage
		}](t, ctx, session, guideTool, map[string]any{"action": tool.Name, "params": json.RawMessage(spec.example)})
		if out.Tool != tool.AgentEntry || !out.Checked || !json.Valid(out.Example) {
			t.Errorf("wrong guide for %s: %+v", tool.Name, out)
		}
	}
	toolsByName := make(map[string]*mcp.Tool, len(listing.Tools))
	for _, tool := range listing.Tools {
		toolsByName[tool.Name] = tool
	}
	writeSchema, err := json.Marshal(toolsByName[writeTool].InputSchema)
	if err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"dream_task_claim", "dream_task_submit"} {
		if !strings.Contains(string(writeSchema), `"`+action+`"`) {
			t.Errorf("missing legacy write action %s", action)
		}
	}
	propDesc := func(toolName, propName string) string {
		data, err := json.Marshal(toolsByName[toolName].InputSchema)
		if err != nil {
			t.Fatal(err)
		}
		var schema struct {
			Properties map[string]struct {
				Description string
			}
		}
		if err := json.Unmarshal(data, &schema); err != nil {
			t.Fatal(err)
		}
		return schema.Properties[propName].Description
	}
	for _, tc := range []struct {
		tool, prop string
		wants      []string
	}{
		{"record_insight", "summary", []string{"{{owner}}", "{{agent}}"}},
		{"record_insight", "subject_entity", []string{"User", "{{owner}}"}},
		{"memory_fs", "pattern", []string{"grep"}},
		{"memory_fs", "regex", []string{"grep"}},
		{"memory_fs", "start_line", []string{"read", "line_hint"}},
		{"memory_fs", "offset", []string{"ls/grep"}},
		{"kb_get_record", "record_code", []string{"record_id"}},
		{"kb_get_record", "record_id", []string{"record_code"}},
		{"memory_forget", "memory_id", []string{"claim/session_id"}},
		{"memory_forget", "claim", []string{"memory_id/session_id"}},
		{"memory_forget", "session_id", []string{"memory_id/claim"}},
	} {
		desc := propDesc(tc.tool, tc.prop)
		for _, want := range tc.wants {
			if !strings.Contains(desc, want) {
				t.Errorf("%s.%s description %q missing %q", tc.tool, tc.prop, desc, want)
			}
		}
	}
	if desc := toolsByName["memory_fs"].Description; !strings.Contains(desc, "start_line") || !strings.Contains(desc, "line_hint") {
		t.Errorf("memory_fs description %q should bridge line_hint to start_line", desc)
	}
}

func TestAgentGroupedCalls(t *testing.T) {
	deps, memory, _ := testDependencies(core.TrustAssistantDerived)
	deps.Config.ForceWorkMode = true
	kb := newTestKB()
	deps.KnowledgeBase = kb
	ctx, session := connectStatelessMCP(t, deps)
	for _, tc := range []struct{ tool, action, params, want string }{
		{readTool, "kb_delete_record", `{"record_code":"TECH-0001"}`, "vitacore_manage"},
		{readTool, "kb_search", `{}`, "directly"},
		{guideTool, "vault_request", `{"operation":"status"}`, "ticket"},
		{guideTool, "vault_request", `{"operation":"open"}`, "alias"},
		{guideTool, "vault_request", `{"operation":"add","alias":"entry"}`, "unexpected alias"},
		{guideTool, "vault_request", `{"operation":"list","has_work_tools":true}`, "only add"},
		{guideTool, "practice_trial", `{"operation":"start","expected_revision":0,"scope_domain":"work","occasion":"finish","method":"unknown","days":7}`, "method"},
		{guideTool, "memory_timeline", `{"anchor_id":"not-an-id"}`, "anchor_id"},
		{guideTool, "memory_timeline", `{"time_window":{"start":"2026-01-02T00:00:00Z","end":"2026-01-01T00:00:00Z"}}`, "time_window"},
		{guideTool, "propose_memory_edit", `{"target_table":"memory_episodes","proposed_change":"text","reason":"review"}`, "proposed_change"},
		{writeTool, "dream_task_claim", `{"task_id":"daily"}`, errDreamUnavailable.Error()},
		{writeTool, "dream_task_submit", agentActions["dream_task_submit"].example, errDreamUnavailable.Error()},
		{readTool, "dream_task_claim", `{"task_id":"daily"}`, "directly"},
		{writeTool, "dream_decide", `{}`, "vitacore_manage"},
		{manageTool, "kb_delete_category", `{}`, "unavailable"},
		{manageTool, "kb_delete_record", `{"record_code":"TECH-0001","hard_delete":true}`, "hard_delete"},
		{writeTool, "kb_create_record", `{"category_slug":"tech","title":"a","body_markdown":"b","source_trust_tier":"user_explicit"}`, "source_trust_tier"},
		{readTool, "dream_inspect", `{"include_human_diary":true}`, "include_human_diary"},
		{readTool, "dream_inspect", `{}`, errDreamUnavailable.Error()},
		{readTool, "dream_list_pending", `{}`, errDreamUnavailable.Error()},
		{readTool, "mask_list_lessons", `{}`, errGovernanceUnavailable.Error()},
		{manageTool, "mask_review_lesson", `{"id":"00000000-0000-0000-0000-000000000001","status":"rejected"}`, errGovernanceUnavailable.Error()},
		{manageTool, "dream_decide", `{"dream_run_id":"run-2","action":"reject"}`, errDreamUnavailable.Error()},
		{writeTool, "kb_update_record", `{"record_code":"TECH-0001","summary":"new"}`, "expected_version"},
		{writeTool, "kb_update_record", `{"record_code":"TECH-0001","expected_version":1}`, "no changes"},
		{writeTool, "kb_append_entry", `{"entry_text":"x","entry_kind":"bad"}`, "entry_kind"},
		{writeTool, "kb_create_record", `{"title":"x","body_markdown":"y"}`, "category_slug"},
		{guideTool, "record_insight", `{"summary":"x","predicate":"likes"}`, "subject_entity"},
		{guideTool, "record_insight", `{"summary":"x","mention_policy":"always"}`, "mention_policy"},
		{guideTool, "link_memory", `{"from":"00000000-0000-4000-8000-000000000001","to":"00000000-0000-4000-8000-000000000002","relation":"causes"}`, "relation"},
		{writeTool, "link_memory", `{"from":"00000000-0000-4000-8000-000000000001","to":"00000000-0000-4000-8000-000000000002","relation":"causes"}`, "relation"},
		{guideTool, "link_memory", `{"from":"not-a-uuid","to":"00000000-0000-4000-8000-000000000002","relation":"related"}`, "UUID"},
		{guideTool, "link_memory", `{"from":"00000000-0000-4000-8000-000000000001","to":"00000000-0000-4000-8000-000000000001","relation":"related"}`, "UUID"},
		{guideTool, "kb_create_record", `{"category_slug":"tech","title":"x","body_markdown":"y","status":"unknown"}`, "status"},
		{guideTool, "kb_update_record", `{"record_code":"TECH-0001","expected_version":1,"status":"unknown"}`, "status"},
		{readTool, "kb_list_proposals", `{"active_mode":"casual_chat"}`, "active_mode"},
		{guideTool, "kb_update_record", `{"record_code":"x","summary":"new"}`, "expected_version"},
		{guideTool, "memory_fs", `{"op":"ls","path":"/../secret"}`, "invalid vfs path"},
		{guideTool, "memory_fs", `{"op":"ls","path":"/INDEX.md"}`, "directory"},
		{guideTool, "memory_fs", `{"op":"read","path":"/kb/tech"}`, "file path"},
		{guideTool, "memory_fs", `{"op":"ls","pattern":"x"}`, "pattern"},
		{guideTool, "memory_fs", `{"op":"ls","start_line":2}`, "start_line"},
		{guideTool, "memory_fs", `{"op":"grep"}`, "pattern"},
		{guideTool, "memory_fs", `{"op":"grep","pattern":"a","start_line":2}`, "start_line"},
		{guideTool, "memory_fs", `{"op":"grep","pattern":"` + strings.Repeat("a", 257) + `"}`, "256"},
		{guideTool, "memory_fs", `{"op":"grep","pattern":"[bad","regex":true}`, "invalid regex"},
		{guideTool, "memory_fs", `{"op":"read","path":"/"}`, "file path"},
		{guideTool, "memory_fs", `{"op":"read","path":"/kb"}`, `op="ls"`},
		{guideTool, "memory_fs", `{"op":"read","path":"/INDEX.md","offset":1}`, "offset"},
	} {
		expectToolError(t, ctx, session, tc.tool, map[string]any{"action": tc.action, "params": json.RawMessage(tc.params)}, tc.want)
	}
	expectToolError(t, ctx, session, readTool, map[string]any{"action": "kb_list_categories", "extra": true, "params": map[string]any{}}, "expected")
	expectToolError(t, ctx, session, "commit_memory", map[string]any{"scope_domain": "diary", "summary": "reserved"}, "boundaries")
	expectToolError(t, ctx, session, "record_insight", map[string]any{"summary": "x", "predicate": "likes"}, "object_value")
	expectToolError(t, ctx, session, "memory_forget", map[string]any{"session_id": "a", "memory_id": "b"}, "exactly one")
	args := map[string]any{"action": "kb_create_record", "params": json.RawMessage(`{"category_slug":"tech","title":"A","body_markdown":"B","metadata":{"n":9007199254740993}}`)}
	callTool[map[string]any](t, ctx, session, guideTool, args)
	if len(kb.creates)+len(kb.updates)+len(kb.deletes)+len(memory.forgets)+len(memory.insights) != 0 {
		t.Fatal("invalid request or draft reached storage")
	}
	created := callTool[core.KBRecordWriteResult](t, ctx, session, writeTool, args)
	in := received(t, kb.creates)
	if !in.HasWorkTools || in.TrustTier != core.TrustAssistantDerived || in.TenantID != deps.Config.TenantID || string(in.Metadata) != `{"n":9007199254740993}` || created.Record.RecordCode != "TECH-0001" {
		t.Errorf("bad grouped write: %+v", in)
	}
	callTool[core.KBRecordHistoryResult](t, ctx, session, readTool, map[string]any{"action": "kb_record_history", "params": map[string]any{"record_code": "TECH-0001", "mode": "casual_chat"}})
	if !received(t, kb.histories).HasWorkTools {
		t.Fatal("grouped read lowered isolation")
	}
	callTool[core.KBListProposalsResult](t, ctx, session, readTool, map[string]any{"action": "kb_list_proposals", "params": map[string]any{"status": "pending", "mode": "work_analysis"}})
	if got := received(t, kb.proposals); got.ActiveMode != core.ModeWorkAnalysis || !got.HasWorkTools {
		t.Fatalf("kb_list_proposals grouped mode = %+v", got)
	}
	callTool[core.KBGraphResult](t, ctx, session, readTool, map[string]any{"action": "kb_link_graph", "params": map[string]any{"center_code": "TECH-0001", "mode": "work_analysis"}})
	if got := received(t, kb.graphs); got.ActiveMode != core.ModeWorkAnalysis || !got.HasWorkTools {
		t.Fatalf("kb_link_graph grouped mode = %+v", got)
	}
	exportRes, err := session.CallTool(ctx, &mcp.CallToolParams{Name: readTool, Arguments: map[string]any{"action": "kb_export_bundle", "params": map[string]any{"category_slug": "tech", "format": "json", "mode": "work_analysis"}}})
	if err != nil || exportRes.IsError {
		t.Fatalf("kb_export_bundle grouped call failed: err=%v res=%+v", err, exportRes)
	}
	if got := received(t, kb.exports); got.ActiveMode != core.ModeWorkAnalysis || !got.HasWorkTools {
		t.Fatalf("kb_export_bundle grouped mode = %+v", got)
	}
}

func TestDiscoveryProfilesAndOverrides(t *testing.T) {
	deps, _, _ := testDependencies(core.TrustAssistantDerived)
	s := NewServer(deps)
	h := s.HTTPHandler()
	const list = `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`
	requestMCP(t, h, http.MethodPost, "/mcp?profile=bad", "", "", list, 400)
	for _, q := range []string{"", "?profile=full", "?profile=agent"} {
		resp := requestMCP(t, h, http.MethodPost, "/mcp"+q, "", "", list, 200)
		var out struct{ Result mcp.ListToolsResult }
		if err := json.Unmarshal(resp.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		want := 15
		if q == "?profile=full" {
			want = 44
		}
		if len(out.Result.Tools) != want {
			t.Fatalf("profile %s: %d", q, len(out.Result.Tools))
		}
	}
	const discover = `{"jsonrpc":"2.0","id":3,"method":"server/discover","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}}}`
	const init = `{"jsonrpc":"2.0","id":4,"method":"initialize","params":{"protocolVersion":"2025-11-25","clientInfo":{"name":"test","version":"1"},"capabilities":{}}}`
	for _, body := range []string{init, discover} {
		for _, custom := range []bool{false, true} {
			s.SyncOverrideMemory(ServerInstructionsKey, "custom instructions", !custom)
			want := agentInstructions
			if custom {
				want = "custom instructions"
			}
			var reply struct{ Result struct{ Instructions string } }
			req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json, text/event-stream")
			if body == discover {
				req.Header.Set("Mcp-Protocol-Version", "2026-07-28")
				req.Header.Set("Mcp-Method", "server/discover")
			}
			resp := httptest.NewRecorder()
			h.ServeHTTP(resp, req)
			if err := json.Unmarshal(resp.Body.Bytes(), &reply); err != nil || reply.Result.Instructions != want {
				t.Fatalf("instructions: %s", resp.Body.String())
			}
		}
	}
	s.SyncOverrideMemory("kb_update_record", "human change policy", false)
	resp := requestMCP(t, h, http.MethodPost, "/mcp", "", "", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"vitacore_guide","arguments":{"action":"kb_update_record"}}}`, 200)
	if !strings.Contains(resp.Body.String(), "human change policy") {
		t.Fatal("guide ignored override")
	}
}

type failedBriefing struct{ core.GovernanceService }

func (failedBriefing) Briefing(ctx context.Context, _ core.MemoryBriefingRequest) (core.MemoryBriefing, error) {
	deadline, ok := ctx.Deadline()
	if !ok || time.Until(deadline) > 200*time.Millisecond {
		panic("missing bootstrap deadline")
	}
	return core.MemoryBriefing{}, errors.New("database down")
}
func TestBootstrapDegradedChannels(t *testing.T) {
	deps, _, _ := testDependencies(core.TrustAssistantDerived)
	deps.Governance = failedBriefing{}
	deps.KnowledgeBase = newTestKB()
	ctx, session := connectStatelessMCP(t, deps)
	out, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "bootstrap_session"})
	if err != nil {
		t.Fatal(err)
	}
	text := modelText(t, "bootstrap_session", out)
	for _, part := range []string{"人格正文", "记忆简报暂不可用", "tech, TECH", "vitacore_guide"} {
		if !strings.Contains(text, part) {
			t.Fatalf("missing %s: %s", part, text)
		}
	}
	if strings.Contains(text, "暂无已确认") || strings.Contains(text, "database down") {
		t.Fatal(text)
	}
}

func TestSourceGuidanceAndPublication(t *testing.T) {
	deps, _, _ := testDependencies(core.TrustAssistantDerived)
	deps.Config.SourceProject = "Demo, VitaCore"
	s := NewServer(deps)
	ctx, session := connectStatelessMCP(t, deps)
	if !s.published(ctx, "VitaCore") || s.published(ctx, "Other") || s.published(context.WithValue(ctx, anonymousHTTP{}, true), "Demo") {
		t.Fatal("project publication boundary")
	}
	for action, term := range map[string]string{"code_search": "next_cursor", "code_read": "next_start", "project_context": "possible_move", "code_graph": "resolve"} {
		g := callTool[struct{ Usage string }](t, ctx, session, guideTool, map[string]any{"action": action})
		if !strings.Contains(g.Usage, term) {
			t.Errorf("%s lacks %s", action, term)
		}
	}
	expectToolError(t, ctx, session, readTool, map[string]any{"action": "code_read", "params": map[string]any{"project": "Other", "ranges": []map[string]any{{"path": "a.go"}}}}, "source project unavailable")
}

func TestAgentDreamReview(t *testing.T) {
	deps, _, _ := testDependencies(core.TrustAssistantDerived)
	_, dream := addPhase23Services(&deps)
	ctx, session := connectStatelessMCP(t, deps)
	for _, action := range []string{"accept", "partial_accept", "reject"} {
		args := map[string]any{"dream_run_id": "run-2", "action": action}
		if action == "partial_accept" {
			args["exclude_proposal_ids"] = []string{"p1"}
		}
		callTool[dreamDecisionResult](t, ctx, session, manageTool, map[string]any{"action": "dream_decide", "params": args})
		got := received(t, dream.decisions)
		if got.TenantID != deps.Config.TenantID || got.Action != action || (action == "partial_accept" && (len(got.ExcludeProposalIDs) != 1 || got.ExcludeProposalIDs[0] != "p1")) {
			t.Fatalf("decision %+v", got)
		}
	}
	expectToolError(t, ctx, session, manageTool, map[string]any{"action": "dream_decide", "params": map[string]any{"dream_run_id": "run-2", "action": "partial_accept"}}, "exclude_proposal_ids")
	expectToolError(t, ctx, session, manageTool, map[string]any{"action": "dream_decide", "params": map[string]any{"dream_run_id": "run-2", "action": "accept", "tenant_id": "other"}}, "tenant_id")
}

func TestCompactSourceClientInputs(t *testing.T) {
	deps, _, _ := testDependencies(core.TrustAssistantDerived)
	deps.Config.SourceProject = "VitaCore"
	s := NewServer(deps)
	ctx, session := connectStatelessMCP(t, deps)
	for _, tc := range []struct{ action, raw string }{
		{"project_context", `{"project":"VitaCore"}`},
		{"code_search", `{"query":"RejectDream"}`},
		{"code_search", `{"query":"dream_decide"}`},
		{"code_read", `{"path":"internal/dream/review.go","start":169,"end":203}`},
	} {
		out := callTool[struct{ Checked bool }](t, ctx, session, guideTool, map[string]any{"action": tc.action, "params": json.RawMessage(tc.raw)})
		if !out.Checked {
			t.Fatal(tc)
		}
		p := s.sourceParams(tc.action, json.RawMessage(tc.raw))
		if !strings.Contains(string(p), `"project":"VitaCore"`) || s.checkParams(tc.action, p) != nil {
			t.Fatal(string(p))
		}
	}
	for _, raw := range []string{`{"pattern":"x","query":"y"}`, `{"query":"x","argv":["y"]}`, `{"query":"x","extra":true}`} {
		if s.checkParams("code_search", s.sourceParams("code_search", json.RawMessage(raw))) == nil {
			t.Fatal(raw)
		}
	}
	deps.Config.SourceProject = "A,B"
	multi := NewServer(deps)
	if multi.checkParams("code_search", multi.sourceParams("code_search", json.RawMessage(`{"query":"x"}`))) == nil {
		t.Fatal("ambiguous project")
	}
	if got := string(s.sourceParams("code_search", json.RawMessage(`{"project":"Other","query":"x"}`))); !strings.Contains(got, `"Other"`) {
		t.Fatal(got)
	}
}
