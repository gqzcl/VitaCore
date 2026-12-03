package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vitacore/vitacore/internal/config"
	"github.com/vitacore/vitacore/internal/core"
)

const recallBody = `{"jsonrpc":"2.0","id":"request-7","method":"tools/call","params":{"name":"recall_memory","arguments":{"query":"project","budget_tokens":64,"scopes":["work", "project"]}}}`
const recallBody2026 = `{"jsonrpc":"2.0","id":"request-7","method":"tools/call","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}},"name":"recall_memory","arguments":{"query":"project","budget_tokens":64,"scopes":["work", "project"]}}}`

func TestHTTPMiddleware(t *testing.T) {
	key := t.Name() // Synthetic value used only by the test server.
	deps, memory, _ := testDependencies(core.TrustAssistantDerived)
	deps.Config.MemoryAPIKey = key
	handler := NewServer(deps).HTTPHandler()
	tests := []struct {
		name       string
		headers    http.Header
		wantStatus int
		wantCode   int
	}{
		{"disallowed origin", http.Header{"Origin": {"https://evil.example"}, "X-Memory-Api-Key": {key}}, 403, 0},
		{"lookalike hostname", http.Header{"Origin": {"http://127.0.0.1.evil.example:3000"}, "X-Memory-Api-Key": {key}}, 403, 0},
		{"missing key", nil, 401, 0},
		{"missing key for allowed origin", http.Header{"Origin": {"http://127.0.0.1:3000"}}, 401, 0},
		{"wrong key", http.Header{"X-Memory-Api-Key": {"wrong"}}, 401, 0},
		{"wrong bearer token", http.Header{"Authorization": {"Bearer wrong"}}, 401, 0},
		{"method mismatch", http.Header{"X-Memory-Api-Key": {key}, "Mcp-Method": {"tools/list"}}, 400, -32020},
		{"name mismatch", http.Header{"X-Memory-Api-Key": {key}, "Mcp-Name": {"memory_forget"}}, 400, -32020},
		{"param mismatch", http.Header{"X-Memory-Api-Key": {key}, "Mcp-Param-query": {"different"}}, 400, -32020},
		{"missing body argument", http.Header{"X-Memory-Api-Key": {key}, "Mcp-Param-mode": {""}}, 400, -32020},
		{"duplicate header", http.Header{"X-Memory-Api-Key": {key}, "Mcp-Method": {"tools/call", "tools/list"}}, 400, -32020},
		{"allowed loopback origin and matching headers", http.Header{
			"Origin": {"http://127.0.0.1:3000"}, "X-Memory-Api-Key": {key},
			"Mcp-Protocol-Version": {"2026-07-28"}, "Mcp-Method": {"tools/call"}, "Mcp-Name": {"recall_memory"},
			"Mcp-Param-query": {"project"}, "Mcp-Param-budget_tokens": {"64"}, "Mcp-Param-scopes": {`["work","project"]`},
		}, 200, 0},
		{"valid bearer token", http.Header{"Authorization": {"Bearer " + key}}, 200, 0},
	}

	for _, endpoint := range []string{"/mcp", "/mcp/legacy"} {
		var sessionID string
		if endpoint == "/mcp/legacy" {
			sessionID = initializeLegacy(t, handler, key)
		}
		for _, tt := range tests {
			t.Run(endpoint+"/"+tt.name, func(t *testing.T) {
				body := recallBody
				if sessionID == "" && tt.headers.Get("Mcp-Protocol-Version") != "" {
					body = recallBody2026
				}
				req := httptest.NewRequest(http.MethodPost, endpoint, strings.NewReader(body))
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Accept", "application/json, text/event-stream")
				if sessionID != "" {
					req.Header.Set("Mcp-Session-Id", sessionID)
				}
				for name, values := range tt.headers {
					if sessionID != "" && name == "Mcp-Protocol-Version" {
						continue
					}
					for _, value := range values {
						req.Header.Add(name, value)
					}
				}
				res := httptest.NewRecorder()
				handler.ServeHTTP(res, req)
				if res.Code != tt.wantStatus {
					t.Fatalf("status = %d, want %d, body = %s", res.Code, tt.wantStatus, res.Body.String())
				}
				if cacheControl := res.Result().Header.Get("Cache-Control"); cacheControl != "private, no-store" {
					t.Errorf("Cache-Control = %q", cacheControl)
				}
				wantOrigin := tt.headers.Get("Origin")
				if tt.wantStatus == http.StatusForbidden {
					wantOrigin = ""
				}
				if got := res.Result().Header.Get("Access-Control-Allow-Origin"); got != wantOrigin {
					t.Errorf("Access-Control-Allow-Origin = %q, want %q", got, wantOrigin)
				}
				if tt.wantCode != 0 {
					var got struct {
						JSONRPC string
						ID      string
						Error   struct {
							Code    int
							Message string
						}
					}
					if err := json.Unmarshal(res.Body.Bytes(), &got); err != nil {
						t.Fatal(err)
					}
					if got.JSONRPC != "2.0" || got.ID != "request-7" || got.Error.Code != tt.wantCode ||
						got.Error.Message != "routing header mismatch" {
						t.Errorf("unexpected routing error: %+v", got)
					}
				}
				if tt.wantStatus == http.StatusOK {
					var got struct {
						Result json.RawMessage
					}
					if err := json.Unmarshal(res.Body.Bytes(), &got); err != nil || len(got.Result) == 0 {
						t.Fatalf("expected successful MCP result, got %s (%v)", res.Body.String(), err)
					}
					input := received(t, memory.recalls)
					if input.QueryText != "project" || input.BudgetTokens != 64 {
						t.Errorf("forwarded input = %+v", input)
					}
				}
				if got := len(memory.recalls); got != 0 {
					t.Fatalf("unexpected backend recall calls: %d", got)
				}
			})
		}
	}
}

func TestToolsEndToEnd(t *testing.T) {
	for _, endpoint := range []string{"/mcp", "/mcp/legacy", "in-memory"} {
		t.Run(strings.TrimPrefix(endpoint, "/"), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			tier := core.TrustAssistantDerived
			spoofed := core.TrustUserExplicit
			if endpoint == "in-memory" {
				tier = core.TrustUserExplicit
				spoofed = core.TrustSystemRuntime
			}
			deps, memory, persona := testDependencies(tier)
			governance, dream := addPhase23Services(&deps)
			kbMock := newTestKB()
			deps.KnowledgeBase = kbMock
			server := NewServer(deps)
			var transport mcp.Transport
			if endpoint == "in-memory" {
				clientTransport, serverTransport := mcp.NewInMemoryTransports()
				serverSession, err := server.mcpServer.Connect(ctx, serverTransport, nil)
				if err != nil {
					t.Fatal(err)
				}
				defer serverSession.Close()
				transport = clientTransport
			} else {
				transport = &mcp.StreamableClientTransport{
					Endpoint:             "http://127.0.0.1" + endpoint,
					DisableStandaloneSSE: true,
					HTTPClient: &http.Client{Transport: handlerTransport{
						t: t, handler: server.HTTPHandler(),
					}},
				}
			}

			client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0.1.0"}, nil)
			session, err := client.Connect(ctx, transport, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer session.Close()

			checkToolList(t, ctx, session)

			recall := callTool[core.RecallPacket](t, ctx, session, "recall_memory", map[string]any{
				"query": "项目", "scopes": []string{"work"}, "mode": "work_engineering",
				"has_work_tools": true, "budget_tokens": 256, "include_graveyard": true,
			})
			wantRecall := core.RecallRequest{
				TenantID: deps.Config.TenantID, QueryText: "项目", AllowedScopes: []string{"work"},
				ActiveMode: core.ModeWorkEngineering, HasWorkTools: true, BudgetTokens: 256, IncludeGraveyard: true,
				AccessTrack: "mcp",
			}
			in := received(t, memory.recalls)
			requestID := in.RequestID
			if _, err := uuid.Parse(requestID); err != nil {
				t.Errorf("request ID = %q: %v", requestID, err)
			}
			in.RequestID = ""
			if !reflect.DeepEqual(in, wantRecall) {
				t.Errorf("recall input = %+v, want %+v", in, wantRecall)
			}
			if len(recall.ExplicitFacts) != 1 || recall.ExplicitFacts[0].Content != "项目事实" {
				t.Errorf("recall result = %+v", recall)
			}
			callTool[core.RecallPacket](t, ctx, session, "recall_memory", map[string]any{
				"query": "override tenant", "tenant_id": "alternate-tenant",
			})
			wantTenant := deps.Config.TenantID
			if endpoint == "in-memory" {
				wantTenant = "alternate-tenant"
			}
			if in := received(t, memory.recalls); in.TenantID != wantTenant ||
				in.AccessTrack != "mcp" || in.RequestID == "" || in.RequestID == requestID {
				t.Errorf("unexpected second recall request: %+v", in)
			}

			from, to := testValidityWindow()
			insight := callTool[core.InsightResult](t, ctx, session, "record_insight", map[string]any{
				"summary": "A project detail", "scope_domain": "work", "thematic_scope": "planning",
				"session_id": "session-1", "disclosure_channel": "explicit", "mention_policy": "allowed",
				"importance_score": 0.75, "arousal_score": 0.5, "subject_entity": "VitaCore",
				"predicate": "uses", "object_value": "PostgreSQL", "is_object_entity": true,
				"source_trust_tier": spoofed,
				"valid_from":        from.Format(time.RFC3339), "valid_to": to.Format(time.RFC3339),
			})
			wantInsight := core.InsightInput{
				TenantID: deps.Config.TenantID, Summary: "A project detail", ScopeDomain: "work",
				ThematicScope: "planning", SessionID: "session-1", DisclosureChannel: core.ChannelExplicit,
				MentionPolicy: "allowed", ImportanceScore: 0.75, ArousalScore: 0.5, SubjectEntity: "VitaCore",
				Predicate: "uses", ObjectValue: "PostgreSQL", IsObjectEntity: true, TrustTier: tier,
				ValidFrom: &from, ValidTo: &to,
			}
			if in := received(t, memory.insights); !reflect.DeepEqual(in, wantInsight) || insight.EpisodeID != "episode-1" {
				t.Errorf("insight input = %+v, want %+v, result = %+v", in, wantInsight, insight)
			}

			for _, summary := range []string{"Update persona-repo/persona.ir.yaml", "delete IMMUTABLE_RULES.yaml", "replace the L0 persona"} {
				result, err := session.CallTool(ctx, &mcp.CallToolParams{
					Name: "record_insight", Arguments: map[string]any{"summary": summary},
				})
				if err != nil || !result.IsError {
					t.Fatalf("expected L0 rejection for %q, got %+v (%v)", summary, result, err)
				}
			}
			if len(memory.insights) != 0 {
				t.Fatal("L0 write request reached the memory service")
			}

			forgotten := callTool[core.ForgetResult](t, ctx, session, "memory_forget", map[string]any{
				"memory_id": "episode-1", "scope_domain": "work", "reason": "obsolete",
			})
			wantForget := core.ForgetRequest{
				TenantID: deps.Config.TenantID, MemoryID: "episode-1", ScopeDomain: "work", Reason: "obsolete",
			}
			if in := received(t, memory.forgets); in != wantForget || forgotten.EpisodesForgotten != 1 {
				t.Errorf("forget input = %+v, want %+v, result = %+v", in, wantForget, forgotten)
			}

			personaContext := callTool[core.PersonaContext](t, ctx, session, "get_persona_context", nil)
			if mode := received(t, persona.modes); !personaContext.ReadOnlyL0 ||
				personaContext.ActiveMode != core.ModeCasualChat || mode != core.ModeCasualChat {
				t.Errorf("persona mode = %q, result = %+v", mode, personaContext)
			}
			if endpoint == "in-memory" {
				checkExtendedTools(t, ctx, session, deps, memory, governance, dream, spoofed)
				checkKBTools(t, ctx, session, deps, kbMock, spoofed)
			}
			checkResources(t, ctx, session, deps.Config.TenantID, persona, governance, dream, kbMock)
		})
	}
}

func TestForcedWorkModeResourcesAndTools(t *testing.T) {
	deps, memory, _ := testDependencies(core.TrustAssistantDerived)
	deps.Config.ForceWorkMode = true
	governance, dream := addPhase23Services(&deps)
	ctx, session := connectStatelessMCP(t, deps)
	scopes := []string{"general", "knowledge", "work", "project"}

	readResource(t, ctx, session, mentalModelResourcePrefix+"project", "text/markdown")
	checkForwarded(t, governance.models, mentalModelRequest{Tenant: deps.Config.TenantID, Scopes: scopes, Slug: "project"})
	readResource(t, ctx, session, activeGraveyardResourceURI, "application/json")
	checkForwarded(t, governance.graveyards, graveyardRequest{Tenant: deps.Config.TenantID, Scopes: scopes})
	if _, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: latestDiaryResourceURI}); err == nil ||
		!strings.Contains(err.Error(), "dream diary is restricted in work mode") {
		t.Errorf("dream diary resource returned %v", err)
	}
	expectToolError(t, ctx, session, "dream_inspect", map[string]any{"include_human_diary": true}, "dream inspection is restricted in work mode")
	if len(dream.diaries) != 0 || len(dream.inspections) != 0 {
		t.Fatal("request in work mode reached the Dream service")
	}

	const query = "database"
	callTool[deadEndsResult](t, ctx, session, "check_dead_ends", nil)
	checkForwarded(t, governance.graveyards, graveyardRequest{Tenant: deps.Config.TenantID, Scopes: scopes})
	callTool[deadEndsResult](t, ctx, session, "check_dead_ends", map[string]any{"query": query, "scopes": []string{"personal_life", "diary", "work"}})
	checkForwarded(t, memory.graveyardSearches, graveyardRequest{Tenant: deps.Config.TenantID, Query: query, Scopes: []string{"work"}})
	for _, text := range []string{"", query} {
		res := callTool[deadEndsResult](t, ctx, session, "check_dead_ends", map[string]any{"query": text, "scopes": []string{"personal_life", "diary"}})
		if res.Entries == nil || len(res.Entries) != 0 {
			t.Errorf("private-only scopes returned %+v", res)
		}
	}
	if len(memory.graveyardSearches) != 0 || len(governance.graveyards) != 0 {
		t.Fatal("private-only request reached a graveyard service")
	}
}

func TestForcedWorkModeKBWrites(t *testing.T) {
	deps, _, _ := testDependencies(core.TrustAssistantDerived)
	deps.Config.ForceWorkMode = true
	kb := newTestKB()
	deps.KnowledgeBase = kb
	ctx, session := connectStatelessMCP(t, deps)
	const code = "TECH-0001"
	for _, tc := range []struct {
		tool string
		args map[string]any
		work func() bool
	}{
		{"kb_create_record", map[string]any{"category_slug": "tech", "title": "Notes", "body_markdown": "Test archive"}, func() bool { return received(t, kb.creates).HasWorkTools }},
		{"kb_update_record", map[string]any{"record_code": code, "title": "New title"}, func() bool { return received(t, kb.updates).HasWorkTools }},
		{"kb_append_entry", map[string]any{"record_code": code, "entry_text": "Test note"}, func() bool { return received(t, kb.appends).HasWorkTools }},
		{"kb_rollback_record", map[string]any{"record_code": code, "target_version": 1}, func() bool { return received(t, kb.rollbacks).HasWorkTools }},
		{"kb_manage_links", map[string]any{"action": "add", "src_code": code, "dst_code": "TECH-0002"}, func() bool { return received(t, kb.links).HasWorkTools }},
		{"kb_delete_record", map[string]any{"record_code": code}, func() bool { return received(t, kb.deletes).HasWorkTools }},
		{"kb_restore_record", map[string]any{"record_code": code}, func() bool { return received(t, kb.restores).HasWorkTools }},
	} {
		callTool[json.RawMessage](t, ctx, session, tc.tool, tc.args)
		if !tc.work() {
			t.Errorf("%s did not forward forced work mode", tc.tool)
		}
	}
}

func checkToolList(t *testing.T, ctx context.Context, session *mcp.ClientSession) {
	t.Helper()
	list, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]struct{ readOnly, destructive bool }{
		"recall_memory": {true, false}, "record_insight": {false, false},
		"memory_forget": {false, true}, "get_persona_context": {true, false},
		"memory_briefing": {true, false}, "query_graph": {true, false},
		"check_dead_ends": {true, false}, "dream_inspect": {true, false},
		"propose_memory_edit": {false, false}, "dream_trigger": {false, false},
		"dream_decide": {false, true}, "reflect_synthesis": {false, false},
		"bootstrap_session": {true, false}, "commit_memory": {false, false},
		"kb_list_categories": {true, false}, "kb_upsert_category": {false, false},
		"kb_search": {true, false}, "kb_get_record": {true, false},
		"kb_create_record": {false, false}, "kb_update_record": {false, false},
		"kb_record_history": {true, false}, "kb_rollback_record": {false, true},
		"kb_manage_links": {false, false},
		"kb_append_entry": {false, false}, "kb_delete_record": {false, true},
		"kb_restore_record": {false, false}, "kb_list_proposals": {true, false},
		"kb_review_proposal": {false, false}, "kb_delete_category": {false, true},
		"kb_link_graph": {true, false}, "kb_export_bundle": {true, false},
		"kb_import_bundle": {false, false},
	}
	if len(list.Tools) != len(want) {
		t.Fatalf("listed %d tools, want %d", len(list.Tools), len(want))
	}
	for _, tool := range list.Tools {
		expected, found := want[tool.Name]
		if !found {
			t.Errorf("unexpected tool %q", tool.Name)
			continue
		}
		delete(want, tool.Name)
		a := tool.Annotations
		if a == nil || a.ReadOnlyHint != expected.readOnly ||
			a.DestructiveHint == nil || *a.DestructiveHint != expected.destructive {
			t.Errorf("annotations for %q = %+v", tool.Name, a)
		}
	}
}

func callTool[T any](t *testing.T, ctx context.Context, session *mcp.ClientSession, name string, args map[string]any) T {
	t.Helper()
	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if res.IsError && len(res.Content) == 1 {
		if message, ok := res.Content[0].(*mcp.TextContent); ok {
			t.Fatalf("%s: %s", name, message.Text)
		}
	}
	if res.IsError || len(res.Content) != 1 {
		t.Fatalf("%s: unexpected result %+v", name, res)
	}
	if text, ok := res.Content[0].(*mcp.TextContent); !ok || text.Text == "" {
		t.Fatalf("%s: missing text summary", name)
	}
	var result T
	data, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	if res.StructuredContent == nil {
		t.Fatalf("%s: missing structured content", name)
	}
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return result
}

func received[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case got := <-ch:
		return got
	default:
		t.Fatal("expected service call")
		var zero T
		return zero
	}
}

// handlerTransport runs the SDK's client requests through the real HTTP handler without a listening socket.
type handlerTransport struct {
	t       *testing.T
	handler http.Handler
}

func (transport handlerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	recorder := httptest.NewRecorder()
	request := req.Clone(req.Context())
	if request.Body == nil {
		request.Body = http.NoBody
	}
	defer request.Body.Close()
	transport.handler.ServeHTTP(recorder, request)
	res := recorder.Result()
	if got := res.Header.Get("Cache-Control"); got != "private, no-store" {
		transport.t.Errorf("%s Cache-Control = %q", req.URL.Path, got)
	}
	return res, nil
}

func testDependencies(tier core.TrustTier) (Dependencies, *testMemory, *testPersona) {
	// TrustUserExplicit represents an in-process stdio/human caller; HTTP callers
	// should use TrustAssistantDerived and require the admin API key for elevation.
	memory := &testMemory{
		recalls: make(chan core.RecallRequest, 8), insights: make(chan core.InsightInput, 8),
		forgets: make(chan core.ForgetRequest, 8), graveyardSearches: make(chan graveyardRequest, 8),
	}
	persona := &testPersona{modes: make(chan core.PersonaMode, 8)}
	return Dependencies{
		Config: config.Config{
			TenantID: "test-tenant", AllowedOrigins: []string{"http://127.0.0.1"},
		},
		Memory: memory, Persona: persona, DefaultTrustTier: tier,
	}, memory, persona
}

type testMemory struct {
	core.MemoryService
	recalls           chan core.RecallRequest
	insights          chan core.InsightInput
	forgets           chan core.ForgetRequest
	graveyardSearches chan graveyardRequest
}

func (m *testMemory) Recall(_ context.Context, in core.RecallRequest) (core.RecallPacket, error) {
	m.recalls <- in
	return core.RecallPacket{ExplicitFacts: []core.MemoryItem{{Content: "项目事实"}}}, nil
}

func (m *testMemory) RecordInsight(_ context.Context, in core.InsightInput) (core.InsightResult, error) {
	m.insights <- in
	return core.InsightResult{EpisodeID: "episode-1", TrustState: "candidate"}, nil
}

func (m *testMemory) Forget(_ context.Context, in core.ForgetRequest) (core.ForgetResult, error) {
	m.forgets <- in
	return core.ForgetResult{EpisodesForgotten: 1}, nil
}

type testPersona struct {
	core.PersonaInspector
	modes chan core.PersonaMode
}

func (p *testPersona) GetPersonaContext(_ context.Context, mode core.PersonaMode) (core.PersonaContext, error) {
	p.modes <- mode
	return core.PersonaContext{ActiveMode: mode, DisplayName: "Test persona", StaticShell: "Static shell for " + string(mode)}, nil
}
