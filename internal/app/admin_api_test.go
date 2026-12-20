package app

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/vitacore/vitacore/internal/config"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/mcp"
	"github.com/vitacore/vitacore/internal/persona"
)

func copyPersonaFixture(t *testing.T) string {
	t.Helper()
	dst := t.TempDir()
	src := filepath.Join("..", "..", "persona-repo")
	if err := os.MkdirAll(filepath.Join(dst, "patches"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, spec := range persona.AllowedPersonaFiles {
		raw, err := os.ReadFile(filepath.Join(src, spec.Path))
		if err != nil {
			t.Fatalf("read fixture %s: %v", spec.Path, err)
		}
		if err := os.WriteFile(filepath.Join(dst, spec.Path), raw, 0o644); err != nil {
			t.Fatalf("write fixture %s: %v", spec.Path, err)
		}
	}
	return dst
}

func TestAdminAPIAuthAndPersonaHotReload(t *testing.T) {
	repoDir := copyPersonaFixture(t)
	application, err := New(t.Context(), config.Config{
		PersonaRepoDir: repoDir,
		AdminAPIKey:    "admin-secret",
		MemoryAPIKey:   "agent-secret",
		AllowedOrigins: []string{"http://127.0.0.1:5173"},
	}, Options{SkipDB: true})
	if err != nil {
		t.Fatal(err)
	}
	defer application.Close()
	h := application.HTTPHandler()

	// Missing credentials -> 401
	req401 := httptest.NewRequest(http.MethodGet, "/admin/api/persona", nil)
	rec401 := httptest.NewRecorder()
	h.ServeHTTP(rec401, req401)
	if rec401.Code != http.StatusUnauthorized {
		t.Fatalf("missing key status = %d, want 401", rec401.Code)
	}

	// Agent memory key -> 403
	req403 := httptest.NewRequest(http.MethodGet, "/admin/api/persona", nil)
	req403.Header.Set("X-Memory-Api-Key", "agent-secret")
	rec403 := httptest.NewRecorder()
	h.ServeHTTP(rec403, req403)
	if rec403.Code != http.StatusForbidden {
		t.Fatalf("agent key status = %d, want 403", rec403.Code)
	}

	// Untrusted Origin -> 403
	reqBadOrigin := httptest.NewRequest(http.MethodGet, "/admin/api/persona", nil)
	reqBadOrigin.Header.Set("Origin", "https://evil.example")
	reqBadOrigin.Header.Set("X-Admin-Api-Key", "admin-secret")
	recBadOrigin := httptest.NewRecorder()
	h.ServeHTTP(recBadOrigin, reqBadOrigin)
	if recBadOrigin.Code != http.StatusForbidden {
		t.Fatalf("bad origin status = %d, want 403", recBadOrigin.Code)
	}

	// Admin GET succeeds
	reqGet := httptest.NewRequest(http.MethodGet, "/admin/api/persona", nil)
	reqGet.Header.Set("Origin", "http://127.0.0.1:5173")
	reqGet.Header.Set("X-Admin-Api-Key", "admin-secret")
	recGet := httptest.NewRecorder()
	h.ServeHTTP(recGet, reqGet)
	if recGet.Code != http.StatusOK {
		t.Fatalf("admin GET status = %d (%s)", recGet.Code, recGet.Body.String())
	}
	var state persona.PersonaRepoState
	if err := json.Unmarshal(recGet.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	if !state.Writable || len(state.Files) != 5 {
		t.Fatalf("unexpected state: writable=%v files=%d", state.Writable, len(state.Files))
	}

	// Invalid YAML -> 400 and does not clobber disk
	badPayload, _ := json.Marshal(persona.SavePersonaRequest{
		Files: map[string]string{"immutable_rules.yaml": "rules: []"},
	})
	reqBadPut := httptest.NewRequest(http.MethodPut, "/admin/api/persona", bytes.NewReader(badPayload))
	reqBadPut.Header.Set("X-Admin-Api-Key", "admin-secret")
	recBadPut := httptest.NewRecorder()
	h.ServeHTTP(recBadPut, reqBadPut)
	if recBadPut.Code != http.StatusBadRequest {
		t.Fatalf("invalid persona rules status = %d, want 400", recBadPut.Code)
	}

	// Valid edit to immutable_rules.yaml -> 200 and hot reloads Persona context
	var rulesYAML string
	for _, f := range state.Files {
		if f.Path == "immutable_rules.yaml" {
			rulesYAML = f.Content + "\n  - id: \"IR-099\"\n    title: \"测试新增条款\"\n    statement: \"管理页编辑应即时生效。\"\n"
		}
	}
	goodPayload, _ := json.Marshal(persona.SavePersonaRequest{
		Files: map[string]string{"immutable_rules.yaml": rulesYAML},
	})
	reqPut := httptest.NewRequest(http.MethodPut, "/admin/api/persona", bytes.NewReader(goodPayload))
	reqPut.Header.Set("X-Admin-Api-Key", "admin-secret")
	recPut := httptest.NewRecorder()
	h.ServeHTTP(recPut, reqPut)
	if recPut.Code != http.StatusOK {
		t.Fatalf("valid persona PUT status = %d (%s)", recPut.Code, recPut.Body.String())
	}

	ctxAfter, err := application.Persona.GetPersonaContext(t.Context(), core.ModeCasualChat)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(ctxAfter.ImmutableRuleIDs, ","), "IR-099") {
		t.Fatalf("hot reload did not include IR-099: %v", ctxAfter.ImmutableRuleIDs)
	}
}

func TestAdminAPIMCPToolOverridesLiveInMCP(t *testing.T) {
	repoDir := copyPersonaFixture(t)
	application, err := New(t.Context(), config.Config{
		PersonaRepoDir: repoDir,
		AdminAPIKey:    "admin-secret",
		MemoryAPIKey:   "agent-secret",
	}, Options{SkipDB: true})
	if err != nil {
		t.Fatal(err)
	}
	defer application.Close()
	h := application.HTTPHandler()

	// Update recall_memory description and global server instructions
	for _, body := range []string{
		`{"target_key":"recall_memory","description":"自定义召回描述：先回忆再回答"}`,
		`{"target_key":"` + mcp.ServerInstructionsKey + `","description":"自定义全局 MCP 触发指南"}`,
	} {
		req := httptest.NewRequest(http.MethodPut, "/admin/api/mcp-tools", strings.NewReader(body))
		req.Header.Set("X-Admin-Api-Key", "admin-secret")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("PUT /admin/api/mcp-tools = %d (%s)", rec.Code, rec.Body.String())
		}
	}

	// Verify /mcp initialize reflects custom instructions
	initReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`))
	initReq.Header.Set("Content-Type", "application/json")
	initReq.Header.Set("Accept", "application/json, text/event-stream")
	initReq.Header.Set("X-Memory-Api-Key", "agent-secret")
	initRec := httptest.NewRecorder()
	h.ServeHTTP(initRec, initReq)
	if initRec.Code != http.StatusOK || !strings.Contains(initRec.Body.String(), "自定义全局 MCP 触发指南") {
		t.Fatalf("initialize did not reflect override: %d %s", initRec.Code, initRec.Body.String())
	}

	// Verify /mcp tools/list reflects custom recall_memory description
	listReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`))
	listReq.Header.Set("Content-Type", "application/json")
	listReq.Header.Set("Accept", "application/json, text/event-stream")
	listReq.Header.Set("X-Memory-Api-Key", "agent-secret")
	listRec := httptest.NewRecorder()
	h.ServeHTTP(listRec, listReq)
	if listRec.Code != http.StatusOK || !strings.Contains(listRec.Body.String(), "自定义召回描述：先回忆再回答") {
		t.Fatalf("tools/list did not reflect override: %d %s", listRec.Code, listRec.Body.String())
	}

	// Reset recall_memory override via DELETE
	delReq := httptest.NewRequest(http.MethodDelete, "/admin/api/mcp-tools?target_key=recall_memory", nil)
	delReq.Header.Set("X-Admin-Api-Key", "admin-secret")
	delRec := httptest.NewRecorder()
	h.ServeHTTP(delRec, delReq)
	if delRec.Code != http.StatusOK {
		t.Fatalf("DELETE /admin/api/mcp-tools = %d (%s)", delRec.Code, delRec.Body.String())
	}
	listRec2 := httptest.NewRecorder()
	h.ServeHTTP(listRec2, httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":3,"method":"tools/list"}`)))
	_ = listRec2 // verify with valid headers below
	listReq3 := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":3,"method":"tools/list"}`))
	listReq3.Header.Set("Content-Type", "application/json")
	listReq3.Header.Set("Accept", "application/json, text/event-stream")
	listReq3.Header.Set("X-Memory-Api-Key", "agent-secret")
	listRec3 := httptest.NewRecorder()
	h.ServeHTTP(listRec3, listReq3)
	if strings.Contains(listRec3.Body.String(), "自定义召回描述") {
		t.Fatalf("reset override still present in tools/list: %s", listRec3.Body.String())
	}
}

func TestAdminRuntimeModeAndPersonaOverview(t *testing.T) {
	repoDir := copyPersonaFixture(t)
	cfg := config.Config{
		TenantID:       "test-tenant",
		PersonaRepoDir: repoDir,
		MemoryAPIKey:   "agent-secret",
		AdminAPIKey:    "admin-secret",
		AllowedOrigins: []string{"http://127.0.0.1:5173"},
	}
	application, err := New(t.Context(), cfg, Options{AllowDegradedDB: true})
	if err != nil {
		t.Fatalf("New app: %v", err)
	}
	defer application.Close()
	h := application.HTTPHandler()

	// Memory key can read /admin/api/persona/overview, but cannot PUT /admin/api/runtime-mode.
	ovReq := httptest.NewRequest(http.MethodGet, "/admin/api/persona/overview", nil)
	ovReq.Header.Set("X-Memory-Api-Key", "agent-secret")
	ovRec := httptest.NewRecorder()
	h.ServeHTTP(ovRec, ovReq)
	if ovRec.Code != http.StatusOK || !strings.Contains(ovRec.Body.String(), `"sections"`) {
		t.Fatalf("GET /admin/api/persona/overview = %d (%s)", ovRec.Code, ovRec.Body.String())
	}

	denyPut := httptest.NewRequest(http.MethodPut, "/admin/api/runtime-mode", strings.NewReader(`{"mode":"work_engineering"}`))
	denyPut.Header.Set("Content-Type", "application/json")
	denyPut.Header.Set("X-Memory-Api-Key", "agent-secret")
	denyRec := httptest.NewRecorder()
	h.ServeHTTP(denyRec, denyPut)
	if denyRec.Code != http.StatusForbidden {
		t.Fatalf("agent key PUT /admin/api/runtime-mode = %d, want 403", denyRec.Code)
	}

	// Admin sets server default mode -> work_engineering.
	putReq := httptest.NewRequest(http.MethodPut, "/admin/api/runtime-mode", strings.NewReader(`{"mode":"work_engineering"}`))
	putReq.Header.Set("Content-Type", "application/json")
	putReq.Header.Set("X-Admin-Api-Key", "admin-secret")
	putRec := httptest.NewRecorder()
	h.ServeHTTP(putRec, putReq)
	if putRec.Code != http.StatusOK || !strings.Contains(putRec.Body.String(), `"effective_mode":"work_engineering"`) {
		t.Fatalf("admin PUT /admin/api/runtime-mode = %d (%s)", putRec.Code, putRec.Body.String())
	}

	// Model calls bootstrap_session with NO mode -> receives server default work_engineering.
	callReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"bootstrap_session","arguments":{"include_memory":false}}}`))
	callReq.Header.Set("Content-Type", "application/json")
	callReq.Header.Set("Accept", "application/json, text/event-stream")
	callReq.Header.Set("X-Memory-Api-Key", "agent-secret")
	callRec := httptest.NewRecorder()
	h.ServeHTTP(callRec, callReq)
	if callRec.Code != http.StatusOK || !strings.Contains(callRec.Body.String(), `"active_mode":"work_engineering"`) {
		t.Fatalf("bootstrap_session without mode = %d (%s)", callRec.Code, callRec.Body.String())
	}

	// Client explicitly pins mode via X-Pavo-Mode header -> overrides server default for that connection.
	pinReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"bootstrap_session","arguments":{"include_memory":false}}}`))
	pinReq.Header.Set("Content-Type", "application/json")
	pinReq.Header.Set("Accept", "application/json, text/event-stream")
	pinReq.Header.Set("X-Memory-Api-Key", "agent-secret")
	pinReq.Header.Set("X-Pavo-Mode", "work_analysis")
	pinRec := httptest.NewRecorder()
	h.ServeHTTP(pinRec, pinReq)
	if pinRec.Code != http.StatusOK || !strings.Contains(pinRec.Body.String(), `"active_mode":"work_analysis"`) {
		t.Fatalf("bootstrap_session with X-Pavo-Mode = %d (%s)", pinRec.Code, pinRec.Body.String())
	}
}

func TestAdminAPIPersonaDiskReloadAndHotSync(t *testing.T) {
	repoDir := copyPersonaFixture(t)
	application, err := New(t.Context(), config.Config{
		PersonaRepoDir: repoDir,
		AdminAPIKey:    "admin-secret",
		MemoryAPIKey:   "agent-secret",
	}, Options{SkipDB: true})
	if err != nil {
		t.Fatal(err)
	}
	defer application.Close()
	h := application.HTTPHandler()

	// Modify immutable_rules.yaml directly on disk.
	rulesPath := filepath.Join(repoDir, "immutable_rules.yaml")
	raw, err := os.ReadFile(rulesPath)
	if err != nil {
		t.Fatal(err)
	}
	updated := string(raw) + "\n  - id: \"IR-100\"\n    title: \"磁盘直接编辑\"\n    statement: \"重新读取磁盘后可直接热同步到 L0。\"\n"
	if err := os.WriteFile(rulesPath, []byte(updated), 0o644); err != nil {
		t.Fatal(err)
	}

	// GET /admin/api/persona reports disk_out_of_sync and disk_changed_files.
	reqGet := httptest.NewRequest(http.MethodGet, "/admin/api/persona", nil)
	reqGet.Header.Set("X-Admin-Api-Key", "admin-secret")
	recGet := httptest.NewRecorder()
	h.ServeHTTP(recGet, reqGet)
	if recGet.Code != http.StatusOK {
		t.Fatalf("GET /admin/api/persona = %d (%s)", recGet.Code, recGet.Body.String())
	}
	var state persona.PersonaRepoState
	if err := json.Unmarshal(recGet.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	if !state.DiskOutOfSync || !slices.Contains(state.DiskChangedFiles, "immutable_rules.yaml") {
		t.Fatalf("expected disk_out_of_sync with immutable_rules.yaml, got out_of_sync=%v files=%v", state.DiskOutOfSync, state.DiskChangedFiles)
	}

	// Empty files without sync_from_disk=true must still return 400.
	badReq := httptest.NewRequest(http.MethodPut, "/admin/api/persona", strings.NewReader(`{"files":{},"sync_from_disk":false}`))
	badReq.Header.Set("X-Admin-Api-Key", "admin-secret")
	badRec := httptest.NewRecorder()
	h.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("PUT empty without sync_from_disk = %d, want 400", badRec.Code)
	}

	// PUT with sync_from_disk=true hot-syncs disk edits into active L0.
	syncReq := httptest.NewRequest(http.MethodPut, "/admin/api/persona", strings.NewReader(`{"files":{},"sync_from_disk":true,"git_commit":false}`))
	syncReq.Header.Set("X-Admin-Api-Key", "admin-secret")
	syncRec := httptest.NewRecorder()
	h.ServeHTTP(syncRec, syncReq)
	if syncRec.Code != http.StatusOK {
		t.Fatalf("PUT sync_from_disk = %d (%s)", syncRec.Code, syncRec.Body.String())
	}
	var syncRes persona.SavePersonaResult
	if err := json.Unmarshal(syncRec.Body.Bytes(), &syncRes); err != nil {
		t.Fatal(err)
	}
	if !syncRes.Synced || syncRes.State.DiskOutOfSync || len(syncRes.State.DiskChangedFiles) != 0 {
		t.Fatalf("unexpected sync result: synced=%v out_of_sync=%v changed=%v", syncRes.Synced, syncRes.State.DiskOutOfSync, syncRes.State.DiskChangedFiles)
	}

	ctxAfter, err := application.Persona.GetPersonaContext(t.Context(), core.ModeCasualChat)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(ctxAfter.ImmutableRuleIDs, "IR-100") {
		t.Fatalf("expected IR-100 in active persona context, got %v", ctxAfter.ImmutableRuleIDs)
	}
}

func TestAdminAPIMemoriesAuthAndDegradedDB(t *testing.T) {
	repoDir := copyPersonaFixture(t)
	application, err := New(t.Context(), config.Config{
		PersonaRepoDir: repoDir,
		AdminAPIKey:    "admin-secret",
		MemoryAPIKey:   "agent-secret",
		AllowedOrigins: []string{"http://127.0.0.1:5173"},
	}, Options{SkipDB: true})
	if err != nil {
		t.Fatal(err)
	}
	defer application.Close()
	h := application.HTTPHandler()

	// 1. Missing key -> 401
	req401 := httptest.NewRequest(http.MethodGet, "/admin/api/memories", nil)
	rec401 := httptest.NewRecorder()
	h.ServeHTTP(rec401, req401)
	if rec401.Code != http.StatusUnauthorized {
		t.Fatalf("missing key status = %d, want 401", rec401.Code)
	}

	// 2. Agent key -> 403
	req403 := httptest.NewRequest(http.MethodGet, "/admin/api/memories", nil)
	req403.Header.Set("X-Memory-Api-Key", "agent-secret")
	rec403 := httptest.NewRecorder()
	h.ServeHTTP(rec403, req403)
	if rec403.Code != http.StatusForbidden {
		t.Fatalf("agent key status = %d, want 403", rec403.Code)
	}

	// 3. Untrusted origin -> 403
	reqBadOrigin := httptest.NewRequest(http.MethodGet, "/admin/api/memories", nil)
	reqBadOrigin.Header.Set("Origin", "https://evil.example")
	reqBadOrigin.Header.Set("X-Admin-Api-Key", "admin-secret")
	recBadOrigin := httptest.NewRecorder()
	h.ServeHTTP(recBadOrigin, reqBadOrigin)
	if recBadOrigin.Code != http.StatusForbidden {
		t.Fatalf("bad origin status = %d, want 403", recBadOrigin.Code)
	}

	// 4. Admin key with SkipDB/DegradedDB -> 503 across all memories endpoints
	for _, tc := range []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/admin/api/memories", ""},
		{http.MethodPut, "/admin/api/memories/episode", `{"episode_id":"00000000-0000-0000-0000-000000000001"}`},
		{http.MethodDelete, "/admin/api/memories/episode?episode_id=00000000-0000-0000-0000-000000000001", ""},
		{http.MethodPut, "/admin/api/memories/edge", `{"edge_id":"00000000-0000-0000-0000-000000000001","action":"approve"}`},
		{http.MethodPut, "/admin/api/memories/proposal", `{"proposal_id":"00000000-0000-0000-0000-000000000001","action":"approve"}`},
	} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		req.Header.Set("Origin", "http://127.0.0.1:5173")
		req.Header.Set("X-Admin-Api-Key", "admin-secret")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s %s status = %d (%s), want 503", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
}

func TestAdminMemoryFilterValidation(t *testing.T) {
	a := &App{Cfg: config.Config{AdminAPIKey: "human", MemoryAPIKey: "agent"}}
	h := a.adminAPIHandler()
	for _, q := range []string{"limit=0", "limit=201", "limit=x", "include_quarantined=maybe", "trust_state=typo"} {
		req := httptest.NewRequest("GET", "/admin/api/memories?"+q, nil)
		for key, want := range map[string]int{"agent": 403, "human": 400} {
			req.Header.Set("X-Admin-Api-Key", key)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			if w.Code != want {
				t.Fatalf("%s: got %d want %d", q, w.Code, want)
			}
		}
	}
}

func TestRuntimeModeReportsRecallFuseTelemetry(t *testing.T) {
	repoDir := copyPersonaFixture(t)
	cfg := config.Config{
		TenantID:        "default",
		PersonaRepoDir:  repoDir,
		AdminAPIKey:     "admin-secret",
		MemoryAPIKey:    "agent-secret",
		RecallTimeoutMS: 200,
		AllowedOrigins:  []string{"http://127.0.0.1"},
	}
	application, err := New(t.Context(), cfg, Options{SkipDB: true})
	if err != nil {
		t.Fatalf("New app: %v", err)
	}
	defer application.Close()
	h := application.HTTPHandler()

	readFuse := func(apiKey, query string) *core.RecallTelemetry {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/admin/api/runtime-mode"+query, nil)
		req.Header.Set("X-Admin-Api-Key", apiKey)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /admin/api/runtime-mode%s = %d (%s)", query, rec.Code, rec.Body.String())
		}
		var out runtimeModeResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode runtime-mode: %v", err)
		}
		return out.RecallFuse
	}

	// Before any recall has happened, limit is reported and last_latency_ms is absent.
	before := readFuse("admin-secret", "")
	if before == nil || before.LimitMS != 200 || before.LatencyMS != nil || before.Degraded {
		t.Fatalf("unexpected initial recall_fuse: %+v", before)
	}

	// Trigger a degraded recall (DB skipped) and verify server-side recall_fuse records it.
	packet, err := application.Memory.Recall(t.Context(), core.RecallRequest{
		TenantID:      "default",
		QueryText:     "PostgreSQL",
		AllowedScopes: []string{"work"},
		AccessTrack:   "mcp",
	})
	if err != nil || !packet.Degraded {
		t.Fatalf("expected degraded recall with SkipDB, got packet=%+v err=%v", packet, err)
	}

	after := readFuse("admin-secret", "")
	if after == nil || after.LatencyMS == nil || !after.Degraded || after.AccessTrack != "mcp" || after.ObservedAt == nil {
		t.Fatalf("unexpected recall_fuse after degraded recall: %+v", after)
	}

	// Querying another tenant as admin should not leak the default tenant's observation.
	other := readFuse("admin-secret", "?tenant_id=other")
	if other == nil || other.LatencyMS != nil || other.Degraded {
		t.Fatalf("other tenant should have no observation yet: %+v", other)
	}
}

func TestAdminTimelineAuthValidationAndIsolation(t *testing.T) {
	repoDir := copyPersonaFixture(t)
	application, err := New(t.Context(), config.Config{
		PersonaRepoDir: repoDir,
		AdminAPIKey:    "admin-secret",
		MemoryAPIKey:   "agent-secret",
		AllowedOrigins: []string{"http://127.0.0.1:5173"},
	}, Options{SkipDB: true})
	if err != nil {
		t.Fatal(err)
	}
	defer application.Close()
	h := application.HTTPHandler()

	// Missing key -> 401
	req401 := httptest.NewRequest(http.MethodGet, "/admin/api/timeline", nil)
	rec401 := httptest.NewRecorder()
	h.ServeHTTP(rec401, req401)
	if rec401.Code != http.StatusUnauthorized {
		t.Fatalf("missing key status = %d, want 401", rec401.Code)
	}

	// Agent key -> 403
	req403 := httptest.NewRequest(http.MethodGet, "/admin/api/timeline", nil)
	req403.Header.Set("X-Memory-Api-Key", "agent-secret")
	rec403 := httptest.NewRecorder()
	h.ServeHTTP(rec403, req403)
	if rec403.Code != http.StatusForbidden {
		t.Fatalf("agent key status = %d, want 403", rec403.Code)
	}

	// Bad Origin -> 403
	reqBadOrigin := httptest.NewRequest(http.MethodGet, "/admin/api/timeline", nil)
	reqBadOrigin.Header.Set("Origin", "https://evil.example")
	reqBadOrigin.Header.Set("X-Admin-Api-Key", "admin-secret")
	recBadOrigin := httptest.NewRecorder()
	h.ServeHTTP(recBadOrigin, reqBadOrigin)
	if recBadOrigin.Code != http.StatusForbidden {
		t.Fatalf("bad origin status = %d, want 403", recBadOrigin.Code)
	}

	// Non-GET -> 405
	reqPost := httptest.NewRequest(http.MethodPost, "/admin/api/timeline", nil)
	reqPost.Header.Set("X-Admin-Api-Key", "admin-secret")
	recPost := httptest.NewRecorder()
	h.ServeHTTP(recPost, reqPost)
	if recPost.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status = %d, want 405", recPost.Code)
	}

	// Validation errors -> 400
	for _, q := range []string{
		"limit=0",
		"limit=51",
		"limit=abc",
		"order=newest",
		"kind=unknown",
		"anchor_id=not-a-uuid",
		"cursor_at=2026-12-20T00:00:00Z",
		"cursor_id=00000000-0000-0000-0000-000000000001",
		"cursor_at=bad-time&cursor_id=00000000-0000-0000-0000-000000000001",
		"cursor_at=2026-12-20T00:00:00Z&cursor_id=bad-id",
	} {
		req := httptest.NewRequest(http.MethodGet, "/admin/api/timeline?"+q, nil)
		req.Header.Set("X-Admin-Api-Key", "admin-secret")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("GET /admin/api/timeline?%s status = %d (%s), want 400", q, rec.Code, rec.Body.String())
		}
	}

	// Valid request with SkipDB -> 503
	req503 := httptest.NewRequest(http.MethodGet, "/admin/api/timeline?order=desc&limit=15", nil)
	req503.Header.Set("X-Admin-Api-Key", "admin-secret")
	rec503 := httptest.NewRecorder()
	h.ServeHTTP(rec503, req503)
	if rec503.Code != http.StatusServiceUnavailable {
		t.Fatalf("SkipDB status = %d (%s), want 503", rec503.Code, rec503.Body.String())
	}

	// Scope isolation checks
	plainReq := httptest.NewRequest(http.MethodGet, "/admin/api/timeline", nil)
	if got := application.resolveAdminTimelineScopes(plainReq, "incognito"); len(got) != 0 {
		t.Fatalf("incognito scopes = %v, want empty", got)
	}
	for _, s := range application.resolveAdminTimelineScopes(plainReq, "work_engineering") {
		if s == "personal_life" || s == "diary" {
			t.Fatalf("work_engineering leaked private scope: %q", s)
		}
	}
	forceReq := httptest.NewRequest(http.MethodGet, "/admin/api/timeline", nil)
	forceReq.Header.Set("X-Pavo-Force-Work-Mode", "true")
	for _, s := range application.resolveAdminTimelineScopes(forceReq, "casual_chat") {
		if s == "personal_life" || s == "diary" {
			t.Fatalf("X-Pavo-Force-Work-Mode leaked private scope: %q", s)
		}
	}
	application.Cfg.ForceWorkMode = true
	for _, s := range application.resolveAdminTimelineScopes(plainReq, "casual_chat") {
		if s == "personal_life" || s == "diary" {
			t.Fatalf("ForceWorkMode leaked private scope: %q", s)
		}
	}
}
