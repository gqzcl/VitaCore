package mcp

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vitacore/vitacore/internal/core"
)

func initializeLegacy(t *testing.T, handler http.Handler, key string) string {
	t.Helper()
	const body = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","clientInfo":{"name":"test","version":"1"},"capabilities":{}}}`
	response := requestMCP(t, handler, http.MethodPost, "/mcp/legacy", key, "", body, http.StatusOK)
	sessionID := response.Result().Header.Get("Mcp-Session-Id")
	var initialized struct {
		Result struct {
			Instructions string
		}
	}
	if err := json.Unmarshal(response.Body.Bytes(), &initialized); err != nil || initialized.Result.Instructions != serverInstructions {
		t.Fatalf("invalid initialize instructions: %s (%v)", response.Body.String(), err)
	}
	if sessionID == "" || !strings.Contains(response.Body.String(), `"protocolVersion":"2025-11-25"`) {
		t.Fatalf("invalid legacy initialize response: session = %q, body = %s", sessionID, response.Body.String())
	}
	requestMCP(t, handler, http.MethodPost, "/mcp/legacy", key, sessionID,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`, http.StatusAccepted)
	t.Cleanup(func() {
		// Some tests terminate their session before cleanup.
		req := httptest.NewRequest(http.MethodDelete, "/mcp/legacy", nil)
		req.Header.Set("Mcp-Session-Id", sessionID)
		req.Header.Set("X-Memory-Api-Key", key)
		handler.ServeHTTP(httptest.NewRecorder(), req)
	})
	return sessionID
}

func requestMCP(t *testing.T, handler http.Handler, method, endpoint, key, sessionID, body string, wantStatus int) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, endpoint, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if key != "" {
		req.Header.Set("X-Memory-Api-Key", key)
	}
	if sessionID != "" {
		req.Header.Set("Mcp-Session-Id", sessionID)
	}
	resp := httptest.NewRecorder()
	handler.ServeHTTP(resp, req)
	if resp.Code != wantStatus || resp.Result().Header.Get("Cache-Control") != privateCacheControl {
		t.Fatalf("%s %s: status = %d, want %d; headers = %v; body = %s",
			method, endpoint, resp.Code, wantStatus, resp.Result().Header, resp.Body.String())
	}
	return resp
}

func TestLegacySessionLifecycle(t *testing.T) {
	deps, memory, _ := testDependencies(core.TrustAssistantDerived)
	key := t.Name()
	deps.Config.MemoryAPIKey = key
	handler := NewServer(deps).HTTPHandler()

	const endpoint = "/mcp/legacy"
	const list = `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`
	sessionID := initializeLegacy(t, handler, key)
	response := requestMCP(t, handler, http.MethodPost, endpoint, key, sessionID, list, http.StatusOK)
	var listed struct {
		Result struct {
			Tools []struct{ Name string }
		}
	}
	if err := json.Unmarshal(response.Body.Bytes(), &listed); err != nil || len(listed.Result.Tools) != 39 {
		t.Fatalf("legacy tools/list response = %s (%v)", response.Body.String(), err)
	}
	response = requestMCP(t, handler, http.MethodPost, endpoint, key, sessionID, recallBody, http.StatusOK)
	if !strings.Contains(response.Body.String(), "项目事实") || received(t, memory.recalls).QueryText != "project" {
		t.Fatalf("legacy tools/call response = %s", response.Body.String())
	}

	requestMCP(t, handler, http.MethodPost, endpoint, key, "", list, http.StatusBadRequest)
	requestMCP(t, handler, http.MethodPost, endpoint, key, "unknown-session", list, http.StatusNotFound)
	requestMCP(t, handler, http.MethodDelete, endpoint, key, "", "", http.StatusBadRequest)
	requestMCP(t, handler, http.MethodDelete, endpoint, "", sessionID, "", http.StatusUnauthorized)
	requestMCP(t, handler, http.MethodDelete, endpoint, key, sessionID, "", http.StatusNoContent)
	requestMCP(t, handler, http.MethodPost, endpoint, key, sessionID, recallBody, http.StatusNotFound)
	requestMCP(t, handler, http.MethodDelete, endpoint, key, sessionID, "", http.StatusNotFound)
	if len(memory.recalls) != 0 {
		t.Fatal("a request from the closed session reached the memory service")
	}
}

func TestKnowledgeWritingGuidanceInToolList(t *testing.T) {
	deps, _, _ := testDependencies(core.TrustAssistantDerived)
	handler := NewServer(deps).HTTPHandler()
	response := requestMCP(t, handler, http.MethodPost, "/mcp?profile=full", "", "",
		`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, http.StatusOK)
	var result struct {
		Result struct {
			Tools []struct {
				Name        string `json:"name"`
				Description string `json:"description"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	descriptions := make(map[string]string)
	for _, tool := range result.Result.Tools {
		descriptions[tool.Name] = tool.Description
	}
	for _, name := range []string{"kb_create_record", "kb_update_record"} {
		for _, want := range []string{"self-contained", "Search for related records", "confirmed facts", "projects", "tech", "sop", "events", "people", "notes"} {
			if !strings.Contains(descriptions[name], want) {
				t.Errorf("%s description missing %q", name, want)
			}
		}
	}
	if !strings.Contains(descriptions["kb_update_record"], "expected_version") {
		t.Error("kb_update_record description must mention optimistic locking")
	}
	if !strings.Contains(descriptions["kb_append_entry"], "verification status") {
		t.Error("kb_append_entry description must include evidence guidance")
	}
}

func TestLegacySessionPrincipalAndRequestWorkMode(t *testing.T) {
	deps, memory, _ := testDependencies(core.TrustUserExplicit)
	deps.Config.MemoryAPIKey, deps.Config.AdminAPIKey = "agent-key", "admin-key"
	_, dream := addPhase23Services(&deps)
	handler := NewServer(deps).HTTPHandler()
	const endpoint = "/mcp/legacy"
	adminID := initializeLegacy(t, handler, "admin-key")
	agentID := initializeLegacy(t, handler, "agent-key")
	const decision = `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"dream_decide","arguments":{"dream_run_id":"run-1","action":"reject"}}}`
	for _, tc := range []struct{ id, otherKey string }{{adminID, "agent-key"}, {agentID, "admin-key"}} {
		for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodDelete} {
			resp := requestMCP(t, handler, method, endpoint, tc.otherKey, tc.id, decision, http.StatusForbidden)
			if resp.Body.String() != "Forbidden\n" {
				t.Errorf("cross-principal %s response = %q", method, resp.Body.String())
			}
		}
	}
	agent := requestMCP(t, handler, http.MethodPost, endpoint, "agent-key", agentID, decision, http.StatusOK)
	if strings.Contains(agent.Body.String(), "administrator authorization required") || received(t, dream.decisions).Action != "reject" {
		t.Fatalf("agent decision failed: %s", agent.Body.String())
	}
	requestMCP(t, handler, http.MethodPost, endpoint, "admin-key", adminID, decision, http.StatusOK)
	if got := received(t, dream.decisions); got.Action != "reject" {
		t.Errorf("admin decision = %+v", got)
	}

	for _, tc := range []struct {
		header string
		want   bool
	}{{"", false}, {" TrUe ", true}, {"1", true}, {"false", false}, {"", false}} {
		req := httptest.NewRequest(http.MethodPost, endpoint, strings.NewReader(recallBody))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Authorization", "Bearer agent-key")
		req.Header.Set("Mcp-Session-Id", agentID)
		if tc.header != "" {
			req.Header.Set("X-Pavo-Force-Work-Mode", tc.header)
		}
		resp := httptest.NewRecorder()
		handler.ServeHTTP(resp, req)
		if resp.Code != http.StatusOK || !strings.Contains(resp.Body.String(), "项目事实") {
			t.Fatalf("legacy recall status = %d, body = %s", resp.Code, resp.Body.String())
		}
		if got := received(t, memory.recalls).HasWorkTools; got != tc.want {
			t.Errorf("work-mode header %q yielded HasWorkTools=%t, want %t", tc.header, got, tc.want)
		}
	}
}

func TestLegacySessionRegistryIdleAndCapacity(t *testing.T) {
	r := legacySessionRegistry{owners: make(map[string]legacySessionOwner)}
	now := time.Now()
	for i := range legacySessionLimit {
		r.bind(fmt.Sprint(i), "admin", now.Add(time.Duration(i)*time.Millisecond))
	}
	active := now.Add(time.Minute)
	if !r.allows("0", "admin", active) || r.allows("1", "memory", active) {
		t.Fatal("registry failed to distinguish the owner and another principal")
	}
	r.bind("new", "memory", active)
	if _, exists := r.owners["1"]; exists || len(r.owners) != legacySessionLimit {
		t.Fatal("registry must evict only the oldest session")
	}
	if !r.allows("0", "admin", now.Add(legacySessionTTL)) {
		t.Fatal("accepted activity must extend the idle TTL")
	}
	if r.allows("new", "memory", active.Add(legacySessionTTL)) || r.allows("new", "memory", active.Add(legacySessionTTL+time.Minute)) {
		t.Fatal("expired sessions must be forbidden")
	}
}

func TestStatelessRequestsWithoutSession(t *testing.T) {
	deps, memory, _ := testDependencies(core.TrustAssistantDerived)
	handler := NewServer(deps).HTTPHandler()
	for _, sessionID := range []string{"", "ignored-session"} {
		resp := requestMCP(t, handler, http.MethodPost, "/mcp", "", sessionID, recallBody, http.StatusOK)
		if got := resp.Result().Header.Get("Mcp-Session-Id"); got != "" {
			t.Errorf("stateless response issued session %q", got)
		}
		if !strings.Contains(resp.Body.String(), "项目事实") || received(t, memory.recalls).QueryText != "project" {
			t.Fatalf("stateless tools/call response = %s", resp.Body.String())
		}
	}
	requestMCP(t, handler, http.MethodDelete, "/mcp", "", "ignored-session", "", http.StatusMethodNotAllowed)
}

func TestCORSPreflight(t *testing.T) {
	deps, _, _ := testDependencies(core.TrustAssistantDerived)
	deps.Config.MemoryAPIKey = t.Name()
	deps.Config.AllowedOrigins = []string{"https://console.example:8443", "*"}
	handler := NewServer(deps).HTTPHandler()
	const allowed = "https://Console.example:8443"

	for _, endpoint := range []string{"/mcp", "/mcp/legacy"} {
		for _, test := range []struct {
			name    string
			origins []string
			status  int
		}{
			{"allowed", []string{allowed}, http.StatusNoContent},
			{"unknown", []string{"https://other.example:8443"}, http.StatusForbidden},
			{"wrong port", []string{"https://console.example:9443"}, http.StatusForbidden},
			{"wrong scheme", []string{"http://console.example:8443"}, http.StatusForbidden},
			{"path", []string{allowed + "/"}, http.StatusForbidden},
			{"multiple", []string{allowed, allowed}, http.StatusForbidden},
			{"comma separated", []string{allowed + ", " + allowed}, http.StatusForbidden},
			{"wildcard", []string{"*"}, http.StatusForbidden},
			{"null", []string{"null"}, http.StatusForbidden},
			{"empty", []string{""}, http.StatusForbidden},
			{"absent", nil, http.StatusForbidden},
		} {
			t.Run(endpoint+"/"+test.name, func(t *testing.T) {
				req := httptest.NewRequest(http.MethodOptions, endpoint, nil)
				for _, origin := range test.origins {
					req.Header.Add("Origin", origin)
				}
				req.Header.Set("Access-Control-Request-Method", "POST")
				req.Header.Set("Access-Control-Request-Headers", "content-type,x-memory-api-key,mcp-method")
				res := httptest.NewRecorder()
				handler.ServeHTTP(res, req)
				headers := res.Result().Header
				if res.Code != test.status || headers.Get("Cache-Control") != privateCacheControl {
					t.Fatalf("status = %d, want %d, headers = %v", res.Code, test.status, headers)
				}
				if test.status == http.StatusForbidden {
					if headers.Get("Access-Control-Allow-Origin") != "" {
						t.Errorf("rejected origin received CORS headers: %v", headers)
					}
					return
				}
				if res.Body.Len() != 0 || headers.Get("Mcp-Session-Id") != "" {
					t.Errorf("preflight created an MCP response: headers = %v, body = %q", headers, res.Body)
				}
				for name, want := range map[string]string{
					"Vary":                          "Origin",
					"Access-Control-Allow-Origin":   allowed,
					"Access-Control-Allow-Methods":  "GET, POST, DELETE, OPTIONS",
					"Access-Control-Allow-Headers":  "Content-Type, Accept, Authorization, X-Memory-Api-Key, X-Admin-Api-Key, X-Pavo-Force-Work-Mode, X-Pavo-Mode, Mcp-Session-Id, Mcp-Protocol-Version, Mcp-Method, Mcp-Name",
					"Access-Control-Expose-Headers": "Mcp-Session-Id",
					"Access-Control-Max-Age":        "600",
				} {
					if got := headers.Values(name); len(got) != 1 || got[0] != want {
						t.Errorf("%s = %q, want %q", name, got, want)
					}
				}
			})
		}
	}
}

func TestHTTPAdminVsAgentAuth(t *testing.T) {
	deps, _, _ := testDependencies(core.TrustAssistantDerived)
	deps.Config.MemoryAPIKey = "agent-key"
	deps.Config.AdminAPIKey = "admin-key"
	kb := newTestKB()
	deps.KnowledgeBase = kb
	_, dream := addPhase23Services(&deps)
	handler := NewServer(deps).HTTPHandler()

	const list = `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`
	for _, key := range []string{"agent-key", "admin-key", "agent-key"} {
		response := requestMCP(t, handler, http.MethodPost, "/mcp", key, "", list, http.StatusOK)
		var listed struct {
			Result mcp.ListToolsResult
		}
		wantCount := 13
		if key == "admin-key" {
			wantCount = 43
		}
		if err := json.Unmarshal(response.Body.Bytes(), &listed); err != nil ||
			len(listed.Result.Tools) != wantCount || listed.Result.CacheScope != "private" {
			t.Fatalf("tools/list with %s: count=%d, scope=%q, err=%v", key, len(listed.Result.Tools), listed.Result.CacheScope, err)
		}
		visible := map[string]bool{}
		for _, tool := range listed.Result.Tools {
			visible[tool.Name] = true
		}
		for _, name := range []string{"kb_upsert_category", "kb_review_proposal", "kb_delete_category", "kb_import_bundle"} {
			if visible[name] != (key == "admin-key") {
				t.Errorf("%s visibility with %s = %t", name, key, visible[name])
			}
		}
		if visible["kb_delete_record"] != (key == "admin-key") || visible["vitacore_manage"] != (key == "agent-key") {
			t.Errorf("wrong archive management tool with %s", key)
		}
	}
	unauthenticated := requestMCP(t, handler, http.MethodPost, "/mcp", "", "", list, http.StatusUnauthorized)
	if !strings.Contains(unauthenticated.Body.String(), "X-Memory-Api-Key or Authorization Bearer") {
		t.Errorf("unauthorized response = %s", unauthenticated.Body.String())
	}

	calls := []struct {
		name string
		args map[string]any
	}{
		{"kb_review_proposal", map[string]any{"proposal_id": "p1", "action": "approve"}},
		{"kb_upsert_category", map[string]any{"slug": "ops", "name": "Ops"}},
		{"kb_delete_category", map[string]any{"slug": "ops"}},
		{"kb_delete_record", map[string]any{"record_code": "OPS-1", "hard_delete": true}},
		{"kb_import_bundle", map[string]any{"items": []any{}}},
		{"dream_decide", map[string]any{"dream_run_id": "run-1", "action": "reject"}},
	}
	for _, call := range calls {
		body, err := json.Marshal(map[string]any{
			"jsonrpc": "2.0", "id": call.name, "method": "tools/call",
			"params": map[string]any{"name": call.name, "arguments": call.args},
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"agent-key", "admin-key"} {
			req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(string(body)))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json, text/event-stream")
			if key == "admin-key" {
				req.Header.Set("X-Admin-Api-Key", key)
			} else {
				req.Header.Set("X-Memory-Api-Key", key)
			}
			resp := httptest.NewRecorder()
			handler.ServeHTTP(resp, req)
			if resp.Code != http.StatusOK {
				t.Fatalf("%s with %s returned HTTP %d: %s", call.name, key, resp.Code, resp.Body.String())
			}
			if key == "agent-key" && call.name != "dream_decide" {
				if !strings.Contains(resp.Body.String(), "administrator authorization required") {
					t.Errorf("agent %s response = %s", call.name, resp.Body.String())
				}
			} else if strings.Contains(resp.Body.String(), `"isError":true`) {
				t.Errorf("admin %s was rejected: %s", call.name, resp.Body.String())
			}
		}
	}

	if got := received(t, kb.reviews).TrustTier; got != core.TrustUserExplicit {
		t.Errorf("admin review trust tier = %q", got)
	}
	if got := received(t, kb.upserts).TrustTier; got != core.TrustUserExplicit {
		t.Errorf("admin category trust tier = %q", got)
	}
	if got := received(t, kb.categoryDeletes).TrustTier; got != core.TrustUserExplicit {
		t.Errorf("admin category delete trust tier = %q", got)
	}
	if got := received(t, kb.deletes).TrustTier; got != core.TrustUserExplicit {
		t.Errorf("admin record delete trust tier = %q", got)
	}
	if got := received(t, kb.imports).TrustTier; got != core.TrustUserExplicit {
		t.Errorf("admin import trust tier = %q", got)
	}
	if got := received(t, dream.decisions); got.Action != "reject" || got.TenantID != deps.Config.TenantID {
		t.Errorf("agent dream decision = %+v", got)
	}
	if got := received(t, dream.decisions); got.Action != "reject" {
		t.Errorf("admin dream decision = %+v", got)
	}
}

func TestHTTPForceWorkModeAndTenantLock(t *testing.T) {
	deps, memory, _ := testDependencies(core.TrustAssistantDerived)
	deps.Config.MemoryAPIKey, deps.Config.AdminAPIKey = "agent-key", "admin-key"
	deps.Config.ForceWorkMode = true
	handler := NewServer(deps).HTTPHandler()
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"recall_memory","arguments":{"query":"work","tenant_id":"other-tenant","has_work_tools":false}}}`
	call := func(keyHeader, key string) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set(keyHeader, key)
		req.Header.Set("X-Pavo-Force-Work-Mode", "false")
		resp := httptest.NewRecorder()
		handler.ServeHTTP(resp, req)
		if resp.Code != http.StatusOK {
			t.Fatalf("HTTP request returned %d: %s", resp.Code, resp.Body.String())
		}
	}
	call("X-Memory-Api-Key", "agent-key")
	agent := received(t, memory.recalls)
	if agent.TenantID != deps.Config.TenantID || !agent.HasWorkTools {
		t.Errorf("agent request = %+v; tenant must be locked and work mode forced", agent)
	}
	call("X-Admin-Api-Key", "admin-key")
	admin := received(t, memory.recalls)
	if admin.TenantID != "other-tenant" || !admin.HasWorkTools {
		t.Errorf("admin request = %+v; admin override and forced work mode expected", admin)
	}

	deps.Config.ForceWorkMode = false
	forcedHandler := NewServer(deps).HTTPHandler()
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("X-Memory-Api-Key", "agent-key")
	req.Header.Set("X-Pavo-Force-Work-Mode", "TrUe")
	resp := httptest.NewRecorder()
	forcedHandler.ServeHTTP(resp, req)
	if resp.Code != http.StatusOK || !received(t, memory.recalls).HasWorkTools {
		t.Fatalf("force work mode header was not honored: status=%d body=%s", resp.Code, resp.Body.String())
	}
}

func TestOAuthChallengeOnlyForStatelessMCP(t *testing.T) {
	deps, _, _ := testDependencies(core.TrustAssistantDerived)
	deps.Config.MemoryAPIKey = "agent"
	deps.Config.OAuthIssuer = "https://vita.example"
	handler := NewServer(deps).HTTPHandler()
	for _, p := range []string{"/mcp", "/mcp/legacy"} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, p, nil))
		if w.Code != 401 || strings.Contains(w.Header().Get("WWW-Authenticate"), "https://vita.example/.well-known/oauth-protected-resource/mcp") != (p == "/mcp") {
			t.Fatalf("%s: %d %v", p, w.Code, w.Header())
		}
	}
}
