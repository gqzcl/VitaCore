package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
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

			checkToolList(t, ctx, session, tier == core.TrustUserExplicit, endpoint == "/mcp")

			recall := callTool[core.RecallPacket](t, ctx, session, "recall_memory", map[string]any{
				"query": "项目", "scopes": []string{"work"}, "mode": "work_engineering",
				"has_work_tools": true, "budget_tokens": 256, "include_graveyard": true,
			})
			wantRecall := core.RecallRequest{
				TenantID: deps.Config.TenantID, QueryText: "项目", AllowedScopes: []string{"work"},
				ActiveMode: core.ModeWorkEngineering, HasWorkTools: true, BudgetTokens: 256, IncludeGraveyard: true,
				AccessTrack: "mcp", IncludeArchives: deps.KnowledgeBase != nil,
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
				"query": "override tenant", "include_archives": false, "tenant_id": "alternate-tenant",
			})
			wantTenant := deps.Config.TenantID
			if endpoint == "in-memory" {
				wantTenant = "alternate-tenant"
			}
			if in := received(t, memory.recalls); in.TenantID != wantTenant || in.IncludeArchives ||
				in.AccessTrack != "mcp" || in.RequestID == "" || in.RequestID == requestID {
				t.Errorf("unexpected second recall request: %+v", in)
			}

			from, to := testValidityWindow()
			insight := callTool[core.InsightResult](t, ctx, session, "record_insight", map[string]any{
				"summary": "A project detail", "scope_domain": "work", "thematic_scope": "planning",
				"session_id": "session-1", "disclosure_channel": "explicit", "mention_policy": "proactive_ok",
				"importance_score": 0.75, "arousal_score": 0.5, "subject_entity": "VitaCore",
				"predicate": "uses", "object_value": "PostgreSQL", "is_object_entity": true,
				"source_trust_tier": spoofed,
				"valid_from":        from.Format(time.RFC3339), "valid_to": to.Format(time.RFC3339),
			})
			wantInsight := core.InsightInput{
				TenantID: deps.Config.TenantID, Summary: "A project detail", ScopeDomain: "work",
				ThematicScope: "planning", SessionID: "session-1", DisclosureChannel: core.ChannelExplicit,
				MentionPolicy: "proactive_ok", ImportanceScore: 0.75, ArousalScore: 0.5, SubjectEntity: "VitaCore",
				Predicate: "uses", ObjectValue: "PostgreSQL", IsObjectEntity: true, TrustTier: tier,
				ValidFrom: &from, ValidTo: &to,
			}
			if in := received(t, memory.insights); !reflect.DeepEqual(in, wantInsight) || insight.EpisodeID != "episode-1" {
				t.Errorf("insight input = %+v, want %+v, result = %+v", in, wantInsight, insight)
			}

			const summary = "The CPU L0 cache notes are in persona-repo."
			const object = "persona-repo/cache.md"
			callTool[core.InsightResult](t, ctx, session, "record_insight", map[string]any{
				"summary": summary, "subject_entity": "project", "predicate": "documents", "object_value": object,
			})
			if in := received(t, memory.insights); in.Summary != summary || in.ObjectValue != object {
				t.Errorf("insight text was not preserved: %+v", in)
			}
			for _, field := range []string{"scope_domain", "thematic_scope", "session_id", "subject_entity", "predicate"} {
				expectToolError(t, ctx, session, "record_insight", map[string]any{
					"summary": "A project detail", field: "persona-repo/persona.ir.yaml",
				}, "read-only")
			}
			if len(memory.insights) != 0 {
				t.Fatal("L0 write request reached the memory service")
			}

			updated := callTool[core.MemoryUpdateResult](t, ctx, session, "update_memory", map[string]any{
				"memory_id": "episode-1", "new_content": "Updated preference: black coffee only",
				"reason": "user switched preference", "disclosure_channel": "explicit",
			})
			if in := received(t, memory.updates); in.MemoryID != "episode-1" ||
				in.NewContent != "Updated preference: black coffee only" ||
				in.Reason != "user switched preference" ||
				in.TrustTier != tier || len(in.AllowedScopes) == 0 ||
				updated.MemoryID != "episode-1" || updated.TrustState != "verified" {
				t.Errorf("update input = %+v, result = %+v", in, updated)
			}
			expectToolError(t, ctx, session, "update_memory", map[string]any{
				"memory_id": "episode-1", "new_content": "overwrite", "scope_domain": "persona-repo/rules.yaml",
			}, "read-only")
			expectToolError(t, ctx, session, "update_memory", map[string]any{
				"memory_id": "episode-1", "new_content": "secret", "mode": "incognito",
			}, "incognito")
			if len(memory.updates) != 0 {
				t.Fatal("blocked update_memory request reached the memory service")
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

			personaContext := callTool[core.BootstrapSessionResult](t, ctx, session, "bootstrap_session", map[string]any{"include_memory": false}).Persona
			if mode := received(t, persona.modes); !personaContext.ReadOnlyL0 ||
				personaContext.ActiveMode != core.ModeCasualChat || mode != core.ModeCasualChat {
				t.Errorf("persona mode = %q, result = %+v", mode, personaContext)
			}
			if endpoint == "in-memory" {
				checkExtendedTools(t, ctx, session, deps, memory, governance, dream, spoofed)
				checkKBTools(t, ctx, session, deps, kbMock, spoofed)
			}
			explorer := deps.Explorer.(*testExplorer)
			wantTenantVFS := deps.Config.TenantID
			if endpoint == "in-memory" {
				wantTenantVFS = "alternate-tenant"
			}
			lsRes := callTool[memoryFSResult](t, ctx, session, "memory_fs", map[string]any{"op": "ls", "path": "/", "tenant_id": "alternate-tenant"})
			if got := received(t, explorer.lists); got.TenantID != wantTenantVFS || got.Path != "/" || lsRes.Op != "ls" || lsRes.List == nil {
				t.Errorf("memory_fs ls mismatch: req=%+v res=%+v", got, lsRes)
			}
			readRes := callTool[memoryFSResult](t, ctx, session, "memory_fs", map[string]any{"op": "read", "path": "/INDEX.md", "start_line": 2, "limit": 5})
			if got := received(t, explorer.reads); got.Path != "/INDEX.md" || got.StartLine != 2 || got.Limit != 5 || readRes.Read == nil {
				t.Errorf("memory_fs read mismatch: req=%+v res=%+v", got, readRes)
			}
			grepRes := callTool[memoryFSResult](t, ctx, session, "memory_fs", map[string]any{"op": "grep", "pattern": "pg18", "has_work_tools": true})
			if got := received(t, explorer.greps); got.Pattern != "pg18" || !got.HasWorkTools || grepRes.Grep == nil {
				t.Errorf("memory_fs grep mismatch: req=%+v res=%+v", got, grepRes)
			}
			checkResources(t, ctx, session, tier == core.TrustUserExplicit, deps.Config.TenantID, persona, governance, dream, kbMock)
		})
	}
}

func TestForcedWorkModeResourcesAndTools(t *testing.T) {
	deps, memory, _ := testDependencies(core.TrustAssistantDerived)
	deps.Config.ForceWorkMode = true
	governance, dream := addPhase23Services(&deps)
	ctx, session := connectStatelessMCP(t, deps)
	scopes := []string{"general", "personal_life", "knowledge", "work", "project"}

	readResource(t, ctx, session, mentalModelResourcePrefix+"project", "text/markdown")
	checkForwarded(t, governance.models, mentalModelRequest{Tenant: deps.Config.TenantID, Scopes: scopes, Slug: "project"})
	readResource(t, ctx, session, activeGraveyardResourceURI, "application/json")
	checkForwarded(t, governance.graveyards, graveyardRequest{Tenant: deps.Config.TenantID, Scopes: scopes})
	if _, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: latestDiaryResourceURI}); err == nil ||
		!strings.Contains(err.Error(), "administrator authorization required") {
		t.Errorf("dream diary resource returned %v", err)
	}
	expectToolError(t, ctx, session, "dream_inspect", map[string]any{"include_human_diary": true}, "administrator authorization required")
	if len(dream.diaries) != 0 || len(dream.inspections) != 0 {
		t.Fatal("human diary request reached the Dream service")
	}

	const query = "database"
	callTool[deadEndsResult](t, ctx, session, "check_dead_ends", nil)
	checkForwarded(t, governance.graveyards, graveyardRequest{Tenant: deps.Config.TenantID, Scopes: scopes})
	callTool[deadEndsResult](t, ctx, session, "check_dead_ends", map[string]any{"query": query, "scopes": []string{"personal_life", "diary", "work"}})
	checkForwarded(t, memory.graveyardSearches, graveyardRequest{Tenant: deps.Config.TenantID, Query: query, Scopes: []string{"personal_life", "work"}})
	for _, text := range []string{"", query} {
		res := callTool[deadEndsResult](t, ctx, session, "check_dead_ends", map[string]any{"query": text, "scopes": []string{"diary"}})
		if res.Entries == nil || len(res.Entries) != 0 {
			t.Errorf("diary-only scopes returned %+v", res)
		}
	}
	if len(memory.graveyardSearches) != 0 || len(governance.graveyards) != 0 {
		t.Fatal("diary-only request reached a graveyard service")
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

func TestDefaultWorkMode(t *testing.T) {
	deps, memory, persona := testDependencies(core.TrustAssistantDerived)
	deps.Config.DefaultMode = " work_engineering "
	governance, _ := addPhase23Services(&deps)
	kb := newTestKB()
	deps.KnowledgeBase = kb
	ctx, session := connectStatelessMCP(t, deps)
	scopes := []string{"personal_life", "work"}

	for _, tc := range []struct {
		name string
		args map[string]any
		mode core.PersonaMode
	}{
		{"omitted", map[string]any{"query": "project", "scopes": scopes}, core.ModeWorkEngineering},
		{"casual override", map[string]any{"query": "project", "scopes": scopes, "mode": "casual_chat"}, core.ModeCasualChat},
	} {
		t.Run(tc.name, func(t *testing.T) {
			callTool[core.RecallPacket](t, ctx, session, "recall_memory", tc.args)
			req := received(t, memory.recalls)
			allowed := core.ResolveEffectiveScopes(req.AllowedScopes, req.ActiveMode, req.HasWorkTools)
			if req.ActiveMode != tc.mode || !req.HasWorkTools || !slices.Equal(allowed, scopes) {
				t.Fatalf("recall mode=%q, hasWorkTools=%t, effective scopes=%v", req.ActiveMode, req.HasWorkTools, allowed)
			}
		})
	}

	bootstrap := callTool[core.BootstrapSessionResult](t, ctx, session, "bootstrap_session", map[string]any{"scopes": scopes})
	checkForwarded(t, persona.modes, core.ModeWorkEngineering)
	if !slices.Equal(bootstrap.ActiveScopes, scopes) {
		t.Errorf("bootstrap active scopes = %v", bootstrap.ActiveScopes)
	}
	checkForwarded(t, governance.briefings, core.MemoryBriefingRequest{
		TenantID: deps.Config.TenantID, AllowedScopes: scopes, ActiveMode: core.ModeWorkEngineering, HasWorkTools: true,
	})
	if bootstrap.Persona.ActiveMode != core.ModeWorkEngineering {
		t.Errorf("persona active mode = %s", bootstrap.Persona.ActiveMode)
	}

	resourceScopes := core.ResolveEffectiveScopes(nil, core.ModeWorkEngineering, true)
	readResource(t, ctx, session, mentalModelResourcePrefix+"project", "text/markdown")
	checkForwarded(t, governance.models, mentalModelRequest{Tenant: deps.Config.TenantID, Scopes: resourceScopes, Slug: "project"})
	readResource(t, ctx, session, activeGraveyardResourceURI, "application/json")
	checkForwarded(t, governance.graveyards, graveyardRequest{Tenant: deps.Config.TenantID, Scopes: resourceScopes})
	if _, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: latestDiaryResourceURI}); err == nil ||
		!strings.Contains(err.Error(), "administrator authorization required") {
		t.Errorf("dream diary resource returned %v", err)
	}
	callTool[core.DreamInspectResult](t, ctx, session, "dream_inspect", nil)
	callTool[deadEndsResult](t, ctx, session, "check_dead_ends", map[string]any{"scopes": []string{"personal_life"}})
	checkForwarded(t, governance.graveyards, graveyardRequest{Tenant: deps.Config.TenantID, Scopes: []string{"personal_life"}})

	callTool[core.KBSearchResult](t, ctx, session, "kb_search", map[string]any{"query": "dossier"})
	if req := received(t, kb.searches); req.ActiveMode != core.ModeWorkEngineering || !req.HasWorkTools {
		t.Errorf("KB search did not forward default work mode: %+v", req)
	}
	callTool[core.KBRecordWriteResult](t, ctx, session, "kb_create_record", map[string]any{
		"category_slug": "tech", "title": "Dossier", "body_markdown": "Project notes",
	})
	if req := received(t, kb.creates); req.ActiveMode != core.ModeWorkEngineering || !req.HasWorkTools {
		t.Errorf("KB create did not forward default work mode: %+v", req)
	}
	explorer := deps.Explorer.(*testExplorer)
	callTool[memoryFSResult](t, ctx, session, "memory_fs", map[string]any{"op": "grep", "pattern": "dossier"})
	if req := received(t, explorer.greps); req.ActiveMode != core.ModeWorkEngineering || !req.HasWorkTools {
		t.Errorf("memory_fs grep did not forward default work mode: %+v", req)
	}
}

func checkToolList(t *testing.T, ctx context.Context, session *mcp.ClientSession, admin, compact bool) {
	t.Helper()
	list, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]struct{ readOnly, destructive bool }{
		"recall_memory": {true, false}, "memory_fs": {true, false}, "record_insight": {false, false},
		"update_memory":  {false, false},
		"memory_forget":  {false, true},
		"practice_trial": {false, false}, "set_practice": {false, false}, "memory_timeline": {true, false}, "link_memory": {false, false},
		"memory_briefing": {true, false}, "query_graph": {true, false}, "code_graph": {true, false}, "code_search": {true, false}, "code_read": {true, false}, "project_context": {true, false},
		"maintenance_status": {true, false}, "mask_list_lessons": {true, false}, "mask_review_lesson": {false, true},
		"check_dead_ends": {true, false}, "dream_list_pending": {true, false}, "dream_inspect": {true, false},
		"propose_memory_edit": {false, false}, "dream_trigger": {false, false},
		"dream_task_claim": {false, false}, "dream_task_submit": {false, false},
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
		"vault_request":    {false, false},
	}
	if !admin {
		for _, name := range []string{"kb_upsert_category", "kb_review_proposal", "kb_delete_category", "kb_import_bundle"} {
			delete(want, name)
		}
	}
	if compact {
		want = map[string]struct{ readOnly, destructive bool }{
			"bootstrap_session": {true, false}, "recall_memory": {true, false}, "memory_fs": {true, false}, "record_insight": {false, false}, "commit_memory": {false, false}, "update_memory": {false, false}, "memory_forget": {false, true},
			"dream_task_claim": {false, false}, "dream_task_submit": {false, false},
			"kb_search": {true, false}, "kb_get_record": {true, false}, "vitacore_guide": {true, false}, "vitacore_read": {true, false}, "vitacore_write": {false, false}, "vitacore_manage": {false, true},
		}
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
		if len(tool.Description) < 60 {
			t.Errorf("%s description is too short: %q", tool.Name, tool.Description)
		}
		checkToolEnums(t, tool)
		a := tool.Annotations
		if tool.Name == "dream_task_claim" || tool.Name == "dream_task_submit" {
			if a == nil || a.OpenWorldHint == nil || *a.OpenWorldHint || a.IdempotentHint != (tool.Name == "dream_task_submit") {
				t.Errorf("incorrect REM write annotations for %s: %+v", tool.Name, a)
			}
		}
		if a == nil || a.ReadOnlyHint != expected.readOnly ||
			a.DestructiveHint == nil || *a.DestructiveHint != expected.destructive {
			t.Errorf("annotations for %q = %+v", tool.Name, a)
		}
	}
}

func checkToolEnums(t *testing.T, tool *mcp.Tool) {
	t.Helper()
	want := map[string][]string{}
	modeFields := map[string]bool{}
	switch tool.Name {
	case "code_graph":
		want["op"] = []string{"status", "resolve", "search", "explore", "callers", "callees", "impact"}
	case "memory_fs":
		modeFields["mode"] = true
		want["op"] = []string{"ls", "read", "grep"}
	case "memory_timeline", "recall_memory", "bootstrap_session", "memory_briefing",
		"query_graph", "reflect_synthesis", "update_memory", "kb_search", "kb_get_record", "kb_record_history":
		modeFields["mode"] = true
	case "kb_link_graph", "kb_list_proposals", "kb_export_bundle":
		modeFields["mode"] = true
		modeFields["active_mode"] = true
	case "record_insight":
		want["kind"] = []string{"memory", "fact", "event", "lesson", "impression"}
		want["mention_policy"] = []string{"proactive_ok", "implicit_only", "explicit_ask_only", "never_cross_domain"}
		want["disclosure_channel"] = []string{"explicit", "subconscious"}
	case "practice_trial":
		want["operation"] = []string{"start", "observe", "adjust", "keep", "drop"}
		want["occasion"] = []string{"resume", "decision", "finish", "correction"}
		want["method"] = []string{"check_context", "verify_result", "seek_exception", "review_impression", "find_thread"}
		want["result"] = []string{"helpful", "mixed", "unhelpful"}
	case "vault_request":
		want["operation"] = []string{"list", "add", "open", "github", "status"}
	case "set_practice":
		want["habit"] = []string{"continuity", "evidence", "curation"}
		want["intensity"] = []string{"off", "brief", "guided"}
	case "link_memory":
		want["relation"] = []string{"derived_from", "related", "corrects", "reported_cause", "continues", "supports", "challenges"}
	case "kb_append_entry":
		want["entry_kind"] = []string{"log", "note", "milestone", "incident"}
	case "kb_manage_links":
		want["action"] = []string{"add", "remove"}
	case "kb_create_record", "kb_update_record":
		want["status"] = []string{"draft", "active", "archived", "deprecated"}
	case "kb_review_proposal":
		want["action"] = []string{"approve", "reject"}
	case "mask_review_lesson":
		want["status"] = []string{"approved", "rejected"}
	case "dream_decide":
		want["action"] = []string{"accept", "partial_accept", "reject"}
	}
	if tool.Name == "kb_list_proposals" {
		want["status"] = []string{"pending", "approved", "rejected"}
	}
	if tool.Name == "kb_export_bundle" {
		want["status"] = []string{"draft", "active", "archived", "deprecated"}
		want["format"] = []string{"json", "markdown"}
	}
	if tool.Name == "update_memory" {
		want["disclosure_channel"] = []string{"explicit", "subconscious"}
	}
	if tool.Name == "kb_search" {
		want["search_mode"] = []string{"hybrid", "lexical", "semantic", "exact_code"}
		want["deleted_mode"] = []string{"active", "only_deleted", "all"}
		want["status"] = []string{"draft", "active", "archived", "deprecated"}
		want["sort_by"] = []string{"relevance", "updated_desc", "created_desc", "code_asc"}
	}
	if len(want) == 0 && len(modeFields) == 0 {
		return
	}
	data, err := json.Marshal(tool.InputSchema)
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Properties map[string]struct {
			Enum        []string
			Description string
		}
	}
	if err := json.Unmarshal(data, &schema); err != nil {
		t.Fatal(err)
	}
	for name := range modeFields {
		property := schema.Properties[name]
		if len(property.Enum) != 0 || property.Description == "" {
			t.Errorf("%s.%s schema = %+v, want freeform optional mode (no enum) and description", tool.Name, name, property)
		}
	}
	for name, values := range want {
		property := schema.Properties[name]
		if !reflect.DeepEqual(property.Enum, values) || property.Description == "" {
			t.Errorf("%s.%s schema = %+v, want enum %v and a description", tool.Name, name, property, values)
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
	text := modelText(t, name, res)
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
	if name == "kb_export_bundle" {
		var structured, fromText any
		if err := json.Unmarshal([]byte(text), &fromText); err != nil {
			t.Fatalf("%s: invalid JSON export: %v", name, err)
		}
		if err := json.Unmarshal(data, &structured); err != nil || !reflect.DeepEqual(fromText, structured) {
			t.Fatalf("%s: JSON export differs from StructuredContent (%v)", name, err)
		}
	}

	return result
}

func TestBootstrapIsOnlyPersonaTool(t *testing.T) {
	deps, _, persona := testDependencies(core.TrustAssistantDerived)
	governance, _ := addPhase23Services(&deps)
	kb := newTestKB()
	deps.KnowledgeBase = kb
	ctx, session := connectStatelessMCP(t, deps)
	list, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, tool := range list.Tools {
		if tool.Name == "get_persona_context" {
			t.Fatal("retired persona tool is still advertised")
		}
		if tool.Name == "bootstrap_session" {
			found = strings.Contains(tool.Description, "before the first reply")
		}
	}
	if !found {
		t.Fatal("missing proactive bootstrap tool guidance")
	}

	result, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "bootstrap_session", Arguments: map[string]any{"include_memory": false},
	})
	if err != nil {
		t.Fatal(err)
	}
	checkForwarded(t, persona.modes, core.ModeCasualChat)
	text := modelText(t, "bootstrap_session", result)
	if !strings.Contains(text, "人格正文 casual_chat") ||
		strings.Contains(text, "记忆简报") || strings.Contains(text, "档案索引") {
		t.Errorf("unexpected persona-only output: %s", text)
	}
	data := result.StructuredContent.(map[string]any)
	if data["compiled_shell"] != "人格正文 casual_chat" {
		t.Fatal("structured result did not carry the same focused persona text")
	}
	if len(governance.briefings) != 0 || len(kb.taxonomies) != 0 {
		t.Fatal("persona-only bootstrap queried memory or taxonomy")
	}
}

func modelText(t *testing.T, name string, res *mcp.CallToolResult) string {
	t.Helper()
	if res.IsError || len(res.Content) != 1 {
		t.Fatalf("%s: expected a successful result with one text block: %+v", name, res)
	}
	block, ok := res.Content[0].(*mcp.TextContent)
	if !ok || strings.TrimSpace(block.Text) == "" {
		t.Fatalf("%s: missing model text: %+v", name, res.Content[0])
	}
	if name != "kb_export_bundle" {
		for _, noise := range []string{`"git_commit_sha"`, `"canonical_hash"`, `"stateless_mode"`,
			`"recommended_next"`, `"immutable_rule_ids"`, `"read_only_l0"`, `"mental_models":null`,
			`"tenant_id"`, `"embedding_model"`, `"has_embedding"`, `[truncated:`} {
			if strings.Contains(block.Text, noise) {
				t.Errorf("%s: model text contains %s", name, noise)
			}
		}
	}
	return block.Text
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
		updates: make(chan core.MemoryUpdateInput, 8),
		forgets: make(chan core.ForgetRequest, 8), graveyardSearches: make(chan graveyardRequest, 8),
	}
	persona := &testPersona{modes: make(chan core.PersonaMode, 8)}
	explorer := &testExplorer{
		lists: make(chan core.VFSListRequest, 8),
		reads: make(chan core.VFSReadRequest, 8),
		greps: make(chan core.VFSGrepRequest, 8),
	}
	return Dependencies{
		Config: config.Config{
			TenantID: "test-tenant", AllowedOrigins: []string{"http://127.0.0.1"},
		},
		Memory: memory, Persona: persona, Explorer: explorer, DefaultTrustTier: tier,
	}, memory, persona
}

type testExplorer struct {
	lists chan core.VFSListRequest
	reads chan core.VFSReadRequest
	greps chan core.VFSGrepRequest
}

func (e *testExplorer) List(_ context.Context, req core.VFSListRequest) (core.VFSListResult, error) {
	e.lists <- req
	p := req.Path
	if p == "" {
		p = "/"
	}
	if p == "/missing" {
		return core.VFSListResult{}, core.ErrVFSNotFound
	}
	return core.VFSListResult{
		Path:         p,
		ActiveScopes: core.ResolveEffectiveScopes(req.AllowedScopes, req.ActiveMode, req.HasWorkTools),
		Entries: []core.VFSEntry{
			{Path: "/INDEX.md", Name: "INDEX.md", Kind: "file", Summary: "Index"},
			{Path: "/kb", Name: "kb", Kind: "dir", ItemCount: 1, Summary: "KB"},
		},
		TotalCount: 2,
	}, nil
}

func (e *testExplorer) Read(_ context.Context, req core.VFSReadRequest) (core.VFSReadResult, error) {
	e.reads <- req
	if req.Path == "/missing.md" {
		return core.VFSReadResult{}, core.ErrVFSNotFound
	}
	return core.VFSReadResult{
		Path: req.Path, Title: "Index", Content: "# VitaCore Index\nline 2", StartLine: 1, EndLine: 2, TotalLines: 2,
	}, nil
}

func (e *testExplorer) Grep(_ context.Context, req core.VFSGrepRequest) (core.VFSGrepResult, error) {
	e.greps <- req
	return core.VFSGrepResult{
		Path:         "/",
		Pattern:      req.Pattern,
		ActiveScopes: core.ResolveEffectiveScopes(req.AllowedScopes, req.ActiveMode, req.HasWorkTools),
		Matches:      []core.VFSGrepMatch{{Path: "/kb/tech/TECH-0001.md", Kind: "kb", ScopeDomain: "work", Snippet: "pg18 match", LineHint: 1}},
		TotalMatches: 1,
	}, nil
}

type testMemory struct {
	core.MemoryService
	recalls           chan core.RecallRequest
	insights          chan core.InsightInput
	updates           chan core.MemoryUpdateInput
	forgets           chan core.ForgetRequest
	graveyardSearches chan graveyardRequest
}

func (m *testMemory) Recall(_ context.Context, in core.RecallRequest) (core.RecallPacket, error) {
	m.recalls <- in
	return core.RecallPacket{ExplicitFacts: []core.MemoryItem{{Content: "项目事实"}}}, nil
}

func (m *testMemory) RecordInsight(_ context.Context, in core.InsightInput) (core.InsightResult, error) {
	m.insights <- in
	return core.InsightResult{EpisodeID: "episode-1", TrustState: "verified"}, nil
}

func (m *testMemory) UpdateMemory(_ context.Context, in core.MemoryUpdateInput) (core.MemoryUpdateResult, error) {
	m.updates <- in
	return core.MemoryUpdateResult{MemoryID: in.MemoryID, Kind: "episode", TrustState: "verified"}, nil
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
	return core.PersonaContext{
		ActiveMode: mode, DisplayName: "Test persona", StaticShell: "Static shell for " + string(mode),
		ModelText: "人格正文 " + string(mode), CompactModelText: "简要人格 " + string(mode),
	}, nil
}

type policyTestPersona struct {
	*testPersona
	def       core.PersonaMode
	isolation map[core.PersonaMode]string
}

func (p *policyTestPersona) ResolveDefaultMode() core.PersonaMode { return p.def }
func (p *policyTestPersona) ModeIsolation(mode core.PersonaMode) string {
	return p.isolation[mode]
}

func TestAllToolsHaveRichDocs(t *testing.T) {
	deps, _, _ := testDependencies(core.TrustUserExplicit)
	srv := NewServer(deps)
	catalog := srv.ListToolCatalog()
	if len(catalog.Tools) != 52 {
		t.Fatalf("catalog.Tools = %d, want 52", len(catalog.Tools))
	}
	if strings.TrimSpace(catalog.InstructionsGuideZH) == "" {
		t.Fatal("missing InstructionsGuideZH")
	}
	for _, tool := range catalog.Tools {
		if tool.TitleZH == "" || tool.Group == "" || tool.AccessMode == "" ||
			tool.FunctionSummaryZH == "" || tool.WhenToUseZH == "" || tool.ParamsSummaryZH == "" {
			t.Errorf("tool %q has incomplete Chinese doc meta: %+v", tool.Name, tool)
		}
	}
}

func TestServerModeBindingAndCustomIsolation(t *testing.T) {
	deps, mem, basePersona := testDependencies(core.TrustAssistantDerived)
	deps.Persona = &policyTestPersona{
		testPersona: basePersona,
		def:         "assistant",
		isolation: map[core.PersonaMode]string{
			"assistant": "full",
			"focus":     "work_isolated",
			"vault":     "incognito",
		},
	}
	srv := NewServer(deps)

	// 1. Default mode from persona policy ("assistant") when model passes no mode.
	ctx := t.Context()
	if _, _, err := srv.recallMemory(ctx, nil, recallInput{Query: "deploy"}); err != nil {
		t.Fatal(err)
	}
	req := <-mem.recalls
	if req.ActiveMode != "assistant" || req.HasWorkTools {
		t.Fatalf("default recall req = %+v, want mode assistant & HasWorkTools=false", req)
	}

	// 2. Server runtime default switched to "focus" -> work_isolated applies automatically.
	if err := srv.SetRuntimeDefaultMode(ctx, "focus"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := srv.recallMemory(ctx, nil, recallInput{Query: "deploy"}); err != nil {
		t.Fatal(err)
	}
	req = <-mem.recalls
	if req.ActiveMode != "focus" || !req.HasWorkTools {
		t.Fatalf("runtime-mode focus recall = %+v, want ActiveMode=focus & HasWorkTools=true", req)
	}

	// 3. Client connection binding via query/header ("vault") overrides server default & maps to incognito.
	boundCtx := context.WithValue(ctx, clientModeContextKey{}, core.PersonaMode("vault"))
	if _, _, err := srv.recallMemory(boundCtx, nil, recallInput{Query: "secret"}); err != nil {
		t.Fatal(err)
	}
	req = <-mem.recalls
	if req.ActiveMode != core.ModeIncognito {
		t.Fatalf("bound vault recall = %+v, want ActiveMode=incognito", req)
	}
}

func TestCleanMarkdownFormatting(t *testing.T) {
	recallText := formatRecallText(core.RecallPacket{
		ExplicitFacts: []core.MemoryItem{
			{ID: "exp-1", ScopeDomain: "work", Content: "Uses PG18"},
		},
		SubconsciousHints: []core.MemoryItem{
			{ID: "sub-secret-id", ScopeDomain: "personal_life", Content: "Prefers concise replies"},
		},
		GraveyardWarnings: []core.MemoryItem{
			{ID: "grv-1", ScopeDomain: "work", Content: "Do not use infinity in tstzrange"},
		},
		PinnedMentalModels: []string{"VitaCore architecture"},
	})
	if !strings.Contains(recallText, "[id:exp-1 | work] 〔记忆〕Uses PG18") ||
		!strings.Contains(recallText, "- Prefers concise replies") ||
		!strings.Contains(recallText, "[id:grv-1 | work] Do not use infinity in tstzrange") ||
		!strings.Contains(recallText, "- VitaCore architecture") {
		t.Fatalf("unexpected recall markdown:\n%s", recallText)
	}
	if strings.Contains(recallText, "sub-secret-id") {
		t.Fatalf("subconscious hint ID leaked in markdown:\n%s", recallText)
	}

	bootText := formatBootstrapText(core.BootstrapSessionResult{
		Persona: core.PersonaContext{
			DisplayName: "薇塔",
			ActiveMode:  core.ModeCasualChat,
			ModeLabel:   "日常闲聊",
		},
		CompiledShell: "## L0 人格\n你好。",
	}, true, []core.KBCategory{
		{Slug: "empty", Name: "空分类", CodePrefix: "EMP", RecordCount: 0},
		{Slug: "tech", Name: "技术资料", CodePrefix: "TECH", RecordCount: 3},
	})
	if !strings.Contains(bootText, "## L0 人格") || !strings.Contains(bootText, "技术资料(tech, TECH, 3条)") {
		t.Fatalf("unexpected bootstrap markdown:\n%s", bootText)
	}
	if strings.Contains(bootText, "空分类") {
		t.Fatalf("empty KB category should be omitted:\n%s", bootText)
	}

	emptyBoot := formatBootstrapText(core.BootstrapSessionResult{
		Persona: core.PersonaContext{
			DisplayName:      "薇塔",
			PlayfulShortName: "小薇",
			PlayfulAllowed:   true,
			ActiveMode:       core.ModeCasualChat,
			StyleDirective:   "轻盈游走",
		},
	}, true, []core.KBCategory{{Slug: "empty", Name: "空分类", CodePrefix: "EMP", RecordCount: 0}})
	if !strings.Contains(emptyBoot, "角色：薇塔（小薇）") ||
		!strings.Contains(emptyBoot, "风格指令：轻盈游走") ||
		!strings.Contains(emptyBoot, "本次简报没有置顶心智模型或重点事实。经历与经验请按主题或时间查询。") ||
		strings.Contains(emptyBoot, "知识档案索引") {
		t.Fatalf("unexpected shell-omitted bootstrap markdown:\n%s", emptyBoot)
	}
}
