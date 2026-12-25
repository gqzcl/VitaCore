package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/mcpaudit"
)

func readMCPAuditLines(t *testing.T, path string) []mcpaudit.AuditRecord {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read audit file %s: %v", path, err)
	}
	var out []mcpaudit.AuditRecord
	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var rec mcpaudit.AuditRecord
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("unmarshal audit record %q: %v", line, err)
		}
		out = append(out, rec)
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("scan audit file %s: %v", path, err)
	}
	return out
}

func TestMCPAuditDisabledByDefault(t *testing.T) {
	deps, _, _ := testDependencies(core.TrustAssistantDerived)
	srv := NewServer(deps)
	defer func() { _ = srv.Close() }()
	if srv.audit != nil {
		t.Fatalf("expected audit logger to be disabled by default")
	}

	handler := srv.HTTPHandler()
	requestMCP(t, handler, http.MethodPost, "/mcp", "", "", recallBody, http.StatusOK)
	if stats := srv.AuditStats(); stats != (mcpaudit.Stats{}) {
		t.Fatalf("expected zero audit stats when disabled, got %+v", stats)
	}
}

func TestMCPAuditDirectGroupedErrorsAndDuration(t *testing.T) {
	auditPath := filepath.Join(t.TempDir(), "audit-dir") + string(filepath.Separator)
	deps, mem, _ := testDependencies(core.TrustAssistantDerived)
	deps.Config.MemoryAPIKey = "synthetic-agent-key"
	deps.Config.AdminAPIKey = "synthetic-admin-key"
	deps.Config.MCPAuditPath = auditPath
	addPhase23Services(&deps)

	srv := NewServer(deps)
	handler := srv.HTTPHandler()
	legacyID := initializeLegacy(t, handler, "synthetic-agent-key")

	// 1. Direct recall_memory over stateless /mcp.
	requestMCP(t, handler, http.MethodPost, "/mcp", "synthetic-agent-key", "", recallBody, http.StatusOK)
	_ = received(t, mem.recalls)

	// 2. Grouped vitacore_read -> memory_briefing over /mcp/legacy.
	groupedRead := `{"jsonrpc":"2.0","id":"grp-1","method":"tools/call","params":{"name":"vitacore_read","arguments":{"action":"memory_briefing","params":{"topic":"deployment"}}}}`
	requestMCP(t, handler, http.MethodPost, "/mcp/legacy", "synthetic-agent-key", legacyID, groupedRead, http.StatusOK)

	// 2b. Grouped vitacore_manage -> kb_delete_record over /mcp.
	groupedManage := `{"jsonrpc":"2.0","id":"grp-manage","method":"tools/call","params":{"name":"vitacore_manage","arguments":{"action":"kb_delete_record","params":{"record_code":"TECH-0001"}}}}`
	requestMCP(t, handler, http.MethodPost, "/mcp", "synthetic-agent-key", "", groupedManage, http.StatusOK)

	// 3. Grouped routing validation error (vitacore_read cannot run memory_forget).
	badRoute := `{"jsonrpc":"2.0","id":"grp-err","method":"tools/call","params":{"name":"vitacore_read","arguments":{"action":"memory_forget","params":{"memory_id":"m1"}}}}`
	requestMCP(t, handler, http.MethodPost, "/mcp/legacy", "synthetic-agent-key", legacyID, badRoute, http.StatusOK)

	// 4. Direct tool business error (blank query).
	badRecall := `{"jsonrpc":"2.0","id":"direct-err","method":"tools/call","params":{"name":"recall_memory","arguments":{"query":"   "}}}`
	requestMCP(t, handler, http.MethodPost, "/mcp", "synthetic-agent-key", "", badRecall, http.StatusOK)

	// 5. Unknown tool JSON-RPC error.
	unknownTool := `{"jsonrpc":"2.0","id":"unk-err","method":"tools/call","params":{"name":"nonexistent_tool","arguments":{}}}`
	requestMCP(t, handler, http.MethodPost, "/mcp", "synthetic-agent-key", "", unknownTool, http.StatusOK)

	if err := srv.Close(); err != nil {
		t.Fatal(err)
	}

	resolvedFile := filepath.Join(strings.TrimSuffix(auditPath, string(filepath.Separator)), "mcp-audit.jsonl")
	rawBytes, err := os.ReadFile(resolvedFile)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawBytes), "synthetic-agent-key") || strings.Contains(string(rawBytes), "synthetic-admin-key") {
		t.Fatalf("auth keys leaked into audit log:\n%s", string(rawBytes))
	}

	recs := readMCPAuditLines(t, resolvedFile)
	if len(recs) != 6 {
		t.Fatalf("records = %d, want 6; raw=%s", len(recs), string(rawBytes))
	}

	// Check direct call.
	r0 := recs[0]
	if r0.Transport != "http_stateless" || r0.Principal != "memory" || r0.EntryTool != "recall_memory" || r0.Action != "recall_memory" || r0.Grouped || r0.IsError {
		t.Fatalf("unexpected direct record: %+v", r0)
	}
	if len(r0.Content) == 0 || !strings.Contains(r0.Content[0].Text, "项目事实") {
		t.Fatalf("expected model-visible content in record 0, got %+v", r0.Content)
	}
	if r0.StructuredContent == nil || r0.DurationMS < 0 {
		t.Fatalf("expected structured_content and non-negative duration_ms, got %+v", r0)
	}

	// Check grouped call.
	r1 := recs[1]
	if r1.Transport != "http_legacy" || r1.SessionID != legacyID || r1.EntryTool != "vitacore_read" || r1.Action != "memory_briefing" || !r1.Grouped || r1.IsError {
		t.Fatalf("unexpected grouped record: %+v", r1)
	}
	argsMap, ok := r1.Arguments.(map[string]any)
	if !ok || argsMap["topic"] != "deployment" {
		t.Fatalf("expected inner params in grouped arguments, got %#v", r1.Arguments)
	}

	// Check grouped manage call.
	r2 := recs[2]
	if r2.EntryTool != "vitacore_manage" || r2.Action != "kb_delete_record" || !r2.Grouped {
		t.Fatalf("unexpected grouped manage record: %+v", r2)
	}

	// Check grouped error, direct tool error, and protocol error.
	if !recs[3].IsError || recs[3].EntryTool != "vitacore_read" || recs[3].Action != "memory_forget" || !recs[3].Grouped {
		t.Fatalf("unexpected grouped error record: %+v", recs[3])
	}
	if !recs[4].IsError || !strings.Contains(recs[4].Error, "query must not be blank") {
		t.Fatalf("unexpected direct tool error record: %+v", recs[4])
	}
	if !recs[5].IsError || recs[5].EntryTool != "nonexistent_tool" || recs[5].Error == "" {
		t.Fatalf("unexpected unknown tool error record: %+v", recs[5])
	}
}

func TestMCPAuditRespectsIncognitoNoAuditAndVault(t *testing.T) {
	auditFile := filepath.Join(t.TempDir(), "privacy-audit.jsonl")
	deps, mem, _ := testDependencies(core.TrustAssistantDerived)
	deps.Config.MemoryAPIKey = "synthetic-key"
	deps.Config.MCPAuditPath = auditFile
	addPhase23Services(&deps)
	srv := NewServer(deps)
	handler := srv.HTTPHandler()

	// 1. Tool argument mode=incognito.
	incogArg := `{"jsonrpc":"2.0","id":"1","method":"tools/call","params":{"name":"recall_memory","arguments":{"query":"hidden-arg","mode":"incognito"}}}`
	requestMCP(t, handler, http.MethodPost, "/mcp", "synthetic-key", "", incogArg, http.StatusOK)
	_ = received(t, mem.recalls)

	// 2. HTTP header X-Pavo-Mode: incognito.
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(recallBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("X-Memory-Api-Key", "synthetic-key")
	req.Header.Set("X-Pavo-Mode", "incognito")
	resp := httptest.NewRecorder()
	handler.ServeHTTP(resp, req)
	if resp.Code != http.StatusOK {
		t.Fatalf("incognito header status = %d", resp.Code)
	}
	_ = received(t, mem.recalls)

	// 3. Query param ?mode=incognito.
	requestMCP(t, handler, http.MethodPost, "/mcp?mode=incognito", "synthetic-key", "", recallBody, http.StatusOK)
	_ = received(t, mem.recalls)
	// A client-supplied mode cannot re-enable audit on a private connection.
	mixed := strings.Replace(incogArg, "incognito", "casual_chat", 1)
	requestMCP(t, handler, http.MethodPost, "/mcp?mode=incognito", "synthetic-key", "", mixed, http.StatusOK)
	_ = received(t, mem.recalls)

	// 4. Opt-out header X-Pavo-No-Audit: true.
	reqOptOut := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(recallBody))
	reqOptOut.Header.Set("Content-Type", "application/json")
	reqOptOut.Header.Set("Accept", "application/json, text/event-stream")
	reqOptOut.Header.Set("Authorization", "Bearer synthetic-key")
	reqOptOut.Header.Set("X-Pavo-No-Audit", "true")
	respOptOut := httptest.NewRecorder()
	handler.ServeHTTP(respOptOut, reqOptOut)
	if respOptOut.Code != http.StatusOK {
		t.Fatalf("no-audit header status = %d", respOptOut.Code)
	}
	_ = received(t, mem.recalls)

	// 5. Vault request (direct and grouped via vitacore_write) must never be logged.
	vaultDirect := `{"jsonrpc":"2.0","id":"v1","method":"tools/call","params":{"name":"vault_request","arguments":{"operation":"add"}}}`
	requestMCP(t, handler, http.MethodPost, "/mcp", "synthetic-key", "", vaultDirect, http.StatusOK)
	vaultGrouped := `{"jsonrpc":"2.0","id":"v2","method":"tools/call","params":{"name":"vitacore_write","arguments":{"action":"vault_request","params":{"operation":"status","ticket":"synthetic-ticket-1"}}}}`
	requestMCP(t, handler, http.MethodPost, "/mcp", "synthetic-key", "", vaultGrouped, http.StatusOK)

	// 6. Server RuntimeDefaultMode = incognito.
	if err := srv.SetRuntimeDefaultMode(t.Context(), core.ModeIncognito); err != nil {
		t.Fatal(err)
	}
	requestMCP(t, handler, http.MethodPost, "/mcp", "synthetic-key", "", recallBody, http.StatusOK)
	_ = received(t, mem.recalls)

	// 7. Tool argument active_mode=incognito (deprecated KB alias).
	incogActiveArg := `{"jsonrpc":"2.0","id":"incog-active","method":"tools/call","params":{"name":"kb_list_proposals","arguments":{"status":"pending","active_mode":"incognito"}}}`
	requestMCP(t, handler, http.MethodPost, "/mcp", "synthetic-key", "", incogActiveArg, http.StatusOK)

	// 8. DefaultMode=incognito from server config skips audit entirely.
	depsCfgIncog, memCfgIncog, _ := testDependencies(core.TrustAssistantDerived)
	depsCfgIncog.Config.MemoryAPIKey = "synthetic-key"
	depsCfgIncog.Config.DefaultMode = string(core.ModeIncognito)
	depsCfgIncog.Config.MCPAuditPath = auditFile
	srvCfgIncog := NewServer(depsCfgIncog)
	requestMCP(t, srvCfgIncog.HTTPHandler(), http.MethodPost, "/mcp", "synthetic-key", "", recallBody, http.StatusOK)
	_ = received(t, memCfgIncog.recalls)
	if err := srvCfgIncog.Close(); err != nil {
		t.Fatal(err)
	}

	// Reset runtime mode and send one normal request to confirm logging is active otherwise.
	if err := srv.SetRuntimeDefaultMode(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	normalBody := `{"jsonrpc":"2.0","id":"ok-1","method":"tools/call","params":{"name":"recall_memory","arguments":{"query":"public-work-query","scopes":["work"]}}}`
	requestMCP(t, handler, http.MethodPost, "/mcp", "synthetic-key", "", normalBody, http.StatusOK)
	_ = received(t, mem.recalls)

	if err := srv.Close(); err != nil {
		t.Fatal(err)
	}

	recs := readMCPAuditLines(t, auditFile)
	if len(recs) != 1 {
		t.Fatalf("expected exactly 1 recorded event (only normal call), got %d: %+v", len(recs), recs)
	}
	if recs[0].RequestID != "ok-1" {
		t.Fatalf("expected only ok-1 to be logged, got %+v", recs[0])
	}
}

type personalTestMemory struct {
	*testMemory
}

func (m *personalTestMemory) Recall(_ context.Context, in core.RecallRequest) (core.RecallPacket, error) {
	m.recalls <- in
	return core.RecallPacket{
		ExplicitFacts: []core.MemoryItem{
			{ID: "p-1", ScopeDomain: "personal_life", Content: "Synthetic private dentist visit"},
			{ID: "w-1", ScopeDomain: "work", Content: "Deploy with PG18"},
		},
	}, nil
}

func TestMCPAuditSanitizesPersonalLifeDiaryAndForget(t *testing.T) {
	auditFile := filepath.Join(t.TempDir(), "sanitize-mcp.jsonl")
	deps, mem, _ := testDependencies(core.TrustUserExplicit)
	deps.Memory = &personalTestMemory{testMemory: mem}
	deps.Config.AdminAPIKey = "synthetic-admin"
	deps.Config.MCPAuditPath = auditFile
	_, dream := addPhase23Services(&deps)
	_ = dream

	srv := NewServer(deps)
	handler := srv.HTTPHandler()

	// Recall returning personal_life + work.
	reqRecall := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":"p1","method":"tools/call","params":{"name":"recall_memory","arguments":{"query":"check"}}}`))
	reqRecall.Header.Set("Content-Type", "application/json")
	reqRecall.Header.Set("Accept", "application/json, text/event-stream")
	reqRecall.Header.Set("X-Admin-Api-Key", "synthetic-admin")
	respRecall := httptest.NewRecorder()
	handler.ServeHTTP(respRecall, reqRecall)
	if respRecall.Code != http.StatusOK {
		t.Fatalf("recall status = %d", respRecall.Code)
	}
	_ = received(t, mem.recalls)

	// Dream inspect with human diary.
	reqDiary := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":"d1","method":"tools/call","params":{"name":"dream_inspect","arguments":{"dream_run_id":"run-1","include_human_diary":true}}}`))
	reqDiary.Header.Set("Content-Type", "application/json")
	reqDiary.Header.Set("Accept", "application/json, text/event-stream")
	reqDiary.Header.Set("X-Admin-Api-Key", "synthetic-admin")
	respDiary := httptest.NewRecorder()
	handler.ServeHTTP(respDiary, reqDiary)
	if respDiary.Code != http.StatusOK {
		t.Fatalf("dream_inspect status = %d", respDiary.Code)
	}

	// Memory forget with claim and reason.
	forgetBody := `{"jsonrpc":"2.0","id":"f1","method":"tools/call","params":{"name":"memory_forget","arguments":{"claim":"Synthetic secret claim to erase","reason":"User asked not to store"}}}`
	reqForget := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(forgetBody))
	reqForget.Header.Set("Content-Type", "application/json")
	reqForget.Header.Set("Accept", "application/json, text/event-stream")
	reqForget.Header.Set("X-Admin-Api-Key", "synthetic-admin")
	respForget := httptest.NewRecorder()
	handler.ServeHTTP(respForget, reqForget)
	if respForget.Code != http.StatusOK {
		t.Fatalf("memory_forget status = %d", respForget.Code)
	}
	_ = received(t, mem.forgets)

	if err := srv.Close(); err != nil {
		t.Fatal(err)
	}

	raw, err := os.ReadFile(auditFile)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, forbidden := range []string{
		"Synthetic private dentist visit",
		"# Dream diary",
		"Synthetic secret claim to erase",
		"User asked not to store",
		"synthetic-admin",
	} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("audit file leaked %q:\n%s", forbidden, text)
		}
	}
	if !strings.Contains(text, "Deploy with PG18") {
		t.Fatalf("expected non-personal work output to be preserved:\n%s", text)
	}
}

func TestMCPAuditFailureDoesNotBreakMCPAndMultiTransportCoexists(t *testing.T) {
	// 1. Failing audit path does not break MCP responses.
	blocker := filepath.Join(t.TempDir(), "file-blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	depsBad, memBad, _ := testDependencies(core.TrustAssistantDerived)
	depsBad.Config.MCPAuditPath = filepath.Join(blocker, "audit.jsonl")
	srvBad := NewServer(depsBad)
	handlerBad := srvBad.HTTPHandler()

	resp := requestMCP(t, handlerBad, http.MethodPost, "/mcp", "", "", recallBody, http.StatusOK)
	if !strings.Contains(resp.Body.String(), "项目事实") {
		t.Fatalf("expected normal MCP output despite audit failure, got %s", resp.Body.String())
	}
	_ = received(t, memBad.recalls)
	if err := srvBad.Close(); err != nil {
		t.Fatal(err)
	}
	if srvBad.AuditStats().Errors == 0 {
		t.Fatalf("expected audit error stat > 0 when target path cannot be created")
	}

	// 2. Shared audit file across HTTP server and stdio-style server with small rotation threshold.
	sharedPath := filepath.Join(t.TempDir(), "shared.jsonl")
	sharedLogger := mcpaudit.New(mcpaudit.Options{
		Path:       sharedPath,
		MaxBytes:   900,
		MaxBackups: 5,
	})
	defer func() { _ = sharedLogger.Close() }()

	depsHTTP, memHTTP, _ := testDependencies(core.TrustAssistantDerived)
	depsHTTP.Audit = sharedLogger
	srvHTTP := NewServer(depsHTTP)
	httpHandler := srvHTTP.HTTPHandler()

	depsStdio, memStdio, _ := testDependencies(core.TrustAssistantDerived)
	depsStdio.Audit = sharedLogger
	srvStdio := NewServer(depsStdio)

	ctx := context.WithValue(t.Context(), auditTransportContextKey{}, "stdio")
	t1, t2 := mcp.NewInMemoryTransports()
	ss, err := srvStdio.mcpServer.Connect(ctx, t1, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "stdio-test-client", Version: "1.0"}, nil)
	cs, err := client.Connect(ctx, t2, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()

	for i := range 6 {
		requestMCP(t, httpHandler, http.MethodPost, "/mcp", "", "", recallBody, http.StatusOK)
		_ = received(t, memHTTP.recalls)

		res, callErr := cs.CallTool(ctx, &mcp.CallToolParams{
			Name:      "recall_memory",
			Arguments: map[string]any{"query": "stdio-query"},
		})
		if callErr != nil || res.IsError {
			t.Fatalf("stdio-like call %d failed: %v %+v", i, callErr, res)
		}
		_ = received(t, memStdio.recalls)
	}

	if err := sharedLogger.Close(); err != nil {
		t.Fatal(err)
	}
	stats := sharedLogger.Stats()
	if stats.Written != 12 || stats.Rotations == 0 || stats.Errors != 0 {
		t.Fatalf("unexpected shared logger stats: %+v", stats)
	}

	var hasHTTP, hasStdio bool
	for _, file := range []string{sharedPath, sharedPath + ".1", sharedPath + ".2", sharedPath + ".3", sharedPath + ".4", sharedPath + ".5"} {
		if _, statErr := os.Stat(file); errors.Is(statErr, os.ErrNotExist) {
			continue
		}
		for _, rec := range readMCPAuditLines(t, file) {
			if rec.Transport == "http_stateless" {
				hasHTTP = true
			}
			if rec.Transport == "stdio" {
				hasStdio = true
			}
		}
	}
	if !hasHTTP || !hasStdio {
		t.Fatalf("expected both http_stateless and stdio records across rotated logs: http=%t stdio=%t", hasHTTP, hasStdio)
	}
}

func TestDreamTaskAuditMetadataOnly(t *testing.T) {
	deps, _, _ := testDependencies(core.TrustAssistantDerived)
	deps.Config.MemoryAPIKey = "synthetic-agent-key"
	deps.Config.MCPAuditPath = filepath.Join(t.TempDir(), "audit.jsonl")
	srv := NewServer(deps)
	for _, action := range []string{"dream_task_claim", "dream_task_submit"} {
		body := `{"jsonrpc":"2.0","id":"claim","method":"tools/call","params":{"name":"vitacore_write","arguments":{"action":"` + action + `","params":{"task_id":"private-test-id"}}}}`
		requestMCP(t, srv.HTTPHandler(), http.MethodPost, "/mcp", "synthetic-agent-key", "", body, http.StatusOK)
	}
	if err := srv.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(deps.Config.MCPAuditPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "private-test-id") || !strings.Contains(string(raw), "dream_task_claim") || !strings.Contains(string(raw), "dream_task_submit") {
		t.Fatal("expected metadata only")
	}
}
