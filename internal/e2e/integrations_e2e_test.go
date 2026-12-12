package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vitacore/vitacore/internal/app"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/store"
)

type bearerHeaderTransport struct {
	key  string
	base http.RoundTripper
}

func (tr bearerHeaderTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.Header.Set("Authorization", "Bearer "+tr.key)
	base := tr.base
	if base == nil {
		base = http.DefaultTransport
	}
	return base.RoundTrip(clone)
}

func seedIntegrationEpisodes(t *testing.T, application *app.App, tenantID string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	episodes := []struct {
		scope   string
		policy  string
		channel string
		summary string
	}{
		{
			scope:   "work",
			policy:  "proactive_ok",
			channel: "explicit",
			summary: "Project VitacoreToken uses PG18 work cluster",
		},
		{
			scope:   "personal_life",
			policy:  "proactive_ok",
			channel: "explicit",
			summary: "Personal VitacoreToken weekend dentist note",
		},
		{
			scope:   "work",
			policy:  "implicit_only",
			channel: "explicit",
			summary: "Implicit VitacoreToken silent hint",
		},
	}
	for idx, ep := range episodes {
		if _, err := application.Pool.Exec(ctx, `INSERT INTO memory_episodes (
			tenant_id, scope_domain, thematic_scope, summary_text, source_session_id, source_turn_ids,
			occurred_at, source_trust_tier, trust_state, lifecycle_state, disclosure_channel,
			mention_policy, embedding_model, embedding_dim
		) VALUES (
			$1, $2, 'integrations', $3, $4, '{}',
			now(), 'user_explicit', 'verified', 'active', $5,
			$6, 'bge-m3-int8', 1024
		)`, tenantID, ep.scope, ep.summary, "e2e-int-seed-"+string(rune('a'+idx)), ep.channel, ep.policy); err != nil {
			t.Fatalf("seed episode %d: %v", idx, err)
		}
	}
}

func TestIntegrations_ExportPersonaCLIAndMarkers(t *testing.T) {
	root := repoRoot(t)
	binPath := buildPavoBinary(t)
	personaDir := filepath.Join(root, "persona-repo")

	baseEnv := append(os.Environ(),
		"PAVO_PERSONA_REPO_DIR="+personaDir,
		"DATABASE_URL=postgres://127.0.0.1:1/unreachable?sslmode=disable",
	)

	// 1. Offline multi-target exports succeed without DB access.
	for _, tc := range []struct {
		args []string
		want string
	}{
		{
			args: []string{"export-persona", "--target", "gemini", "--mode", "work_engineering"},
			want: "bootstrap_session",
		},
		{
			args: []string{"export-persona", "--target", "gemini-skill", "--skill-name", "vitacore-test", "--mode", "casual_chat"},
			want: "name: vitacore-test",
		},
		{
			args: []string{"export-persona", "--target", "compact", "--mode", "work_analysis"},
			want: "work_analysis",
		},
	} {
		cmd := exec.Command(binPath, tc.args...)
		cmd.Env = baseEnv
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("pavo %v failed: %v\n%s", tc.args, err, string(out))
		}
		if !strings.Contains(string(out), tc.want) {
			t.Fatalf("pavo %v missing %q in output:\n%s", tc.args, tc.want, string(out))
		}
	}

	// 2. Existing host file must not be overwritten blindly without --replace-markers / --overwrite.
	rulePath := filepath.Join(t.TempDir(), "CLAUDE.md")
	original := "# Local Repo Rules\n\nKeep all tests deterministic.\n"
	if err := os.WriteFile(rulePath, []byte(original), 0o644); err != nil {
		t.Fatalf("write rule file: %v", err)
	}

	clobberCmd := exec.Command(binPath, "export-persona", "--target", "claude", "--out", rulePath)
	clobberCmd.Env = baseEnv
	if out, err := clobberCmd.CombinedOutput(); err == nil {
		t.Fatalf("expected overwrite without --replace-markers to fail, got success:\n%s", string(out))
	}
	gotBefore, _ := os.ReadFile(rulePath)
	if string(gotBefore) != original {
		t.Fatalf("existing rule file was modified on refusal: %q", string(gotBefore))
	}

	// 3. --replace-markers inserts block cleanly while preserving surrounding rules, then updates idempotently.
	for _, mode := range []string{"work_engineering", "casual_chat"} {
		mergeCmd := exec.Command(binPath, "export-persona", "--target", "claude", "--mode", mode, "--out", rulePath, "--replace-markers")
		mergeCmd.Env = baseEnv
		if out, err := mergeCmd.CombinedOutput(); err != nil {
			t.Fatalf("export-persona --replace-markers (%s) failed: %v\n%s", mode, err, string(out))
		}
	}
	mergedBytes, err := os.ReadFile(rulePath)
	if err != nil {
		t.Fatalf("read merged file: %v", err)
	}
	merged := string(mergedBytes)
	if !strings.Contains(merged, "Keep all tests deterministic.") {
		t.Fatalf("lost user text after marked block merge:\n%s", merged)
	}
	if strings.Count(merged, "<!-- VITACORE:BEGIN -->") != 1 || strings.Count(merged, "<!-- VITACORE:END -->") != 1 {
		t.Fatalf("expected single marked block, got:\n%s", merged)
	}
	if !strings.Contains(merged, "本导出的情境为 `casual_chat`") || strings.Contains(merged, "本导出的情境为 `work_engineering`") {
		t.Fatalf("expected second marker update to replace mode content cleanly:\n%s", merged)
	}
}

func TestIntegrations_CLI_IngestAndEphemeralRecall(t *testing.T) {
	application, tenantID := setupIsolatedApp(t, "http://127.0.0.1:1")
	seedIntegrationEpisodes(t, application, tenantID)

	root := repoRoot(t)
	binPath := buildPavoBinary(t)
	cfg := testConfig(t, tenantID, "http://127.0.0.1:1")

	cliEnv := append(os.Environ(),
		"PAVO_TENANT_ID="+tenantID,
		"DATABASE_URL="+cfg.DatabaseURL,
		"PAVO_PERSONA_REPO_DIR="+filepath.Join(root, "persona-repo"),
		"PAVO_EMBEDDING_BASE_URL=",
		"PAVO_EXTRACTION_BASE_URL=",
	)

	payload := `{
		"session_id": "cli-int-session-1",
		"scope_domain": "work",
		"channel": "codex",
		"user_text": "<vitacore_ephemeral data_only=\"true\">stale injection</vitacore_ephemeral>\nRemember VitacoreToken work details",
		"assistant_text": "Stored VitacoreToken reference safely."
	}`

	// 1. Dry-run ingest strips ephemeral blocks without mutating PG18.
	dryCmd := exec.Command(binPath, "ingest", "--stdin", "--dry-run", "--json")
	dryCmd.Env = cliEnv
	dryCmd.Stdin = strings.NewReader(payload)
	dryOut, err := dryCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("pavo ingest --dry-run failed: %v\n%s", err, string(dryOut))
	}
	if !strings.Contains(string(dryOut), `"turns_prepared": 2`) || strings.Contains(string(dryOut), "stale injection") {
		t.Fatalf("unexpected dry-run ingest output:\n%s", string(dryOut))
	}

	// 2. Real ingest writes turns + async memory_jobs row.
	ingestCmd := exec.Command(binPath, "ingest", "--stdin", "--json")
	ingestCmd.Env = cliEnv
	ingestCmd.Stdin = strings.NewReader(payload)
	ingestOut, err := ingestCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("pavo ingest --stdin failed: %v\n%s", err, string(ingestOut))
	}
	var commitRes core.CommitMemoryResult
	if err := json.Unmarshal(ingestOut, &commitRes); err != nil {
		t.Fatalf("decode ingest output: %v\n%s", err, string(ingestOut))
	}
	if commitRes.TurnsIngested != 2 || !commitRes.QueuedAsync {
		t.Fatalf("expected 2 ingested turns queued, got %+v", commitRes)
	}

	var storedTurns, queuedJobs int
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := application.Pool.QueryRow(ctx,
		`SELECT count(*) FROM conversation_turns WHERE tenant_id = $1 AND session_id = 'cli-int-session-1'`,
		tenantID).Scan(&storedTurns); err != nil || storedTurns != 2 {
		t.Fatalf("expected 2 DB turns, got %d (err=%v)", storedTurns, err)
	}
	if err := application.Pool.QueryRow(ctx,
		`SELECT count(*) FROM memory_jobs WHERE tenant_id = $1 AND job_type = 'extract_turns'`,
		tenantID).Scan(&queuedJobs); err != nil || queuedJobs < 1 {
		t.Fatalf("expected extract_turns job in DB, got %d (err=%v)", queuedJobs, err)
	}

	// 3. Ephemeral recall enforces work_engineering MemDrift isolation and do_not_mention filtering.
	recallCmd := exec.Command(binPath, "recall", "--format", "ephemeral", "--timeout-ms", "200", "--mode", "work_engineering", "--work-tools=true", "VitacoreToken")
	recallCmd.Env = cliEnv
	recallOut, err := recallCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("pavo recall --format ephemeral failed: %v\n%s", err, string(recallOut))
	}
	ephemeral := string(recallOut)
	if !strings.Contains(ephemeral, `<vitacore_ephemeral data_only="true">`) ||
		!strings.Contains(ephemeral, "Project VitacoreToken uses PG18 work cluster") ||
		!strings.Contains(ephemeral, "<subconscious_context>") ||
		!strings.Contains(ephemeral, "Implicit VitacoreToken silent hint") {
		t.Fatalf("expected work + implicit_only subconscious episodes in ephemeral block, got:\n%s", ephemeral)
	}
	if strings.Contains(ephemeral, "Personal VitacoreToken") {
		t.Fatalf("ephemeral block leaked personal_life memory:\n%s", ephemeral)
	}

	// 4. DB failure during ephemeral recall silently exits 0 with empty stdout and stderr.
	failEnv := append(os.Environ(),
		"PAVO_TENANT_ID="+tenantID,
		"DATABASE_URL=postgres://127.0.0.1:1/unreachable?sslmode=disable",
		"PAVO_PERSONA_REPO_DIR="+filepath.Join(root, "persona-repo"),
	)
	failCmd := exec.Command(binPath, "recall", "--format", "ephemeral", "--timeout-ms", "50", "VitacoreToken")
	failCmd.Env = failEnv
	var stdoutBuf, stderrBuf bytes.Buffer
	failCmd.Stdout = &stdoutBuf
	failCmd.Stderr = &stderrBuf
	if err := failCmd.Run(); err != nil {
		t.Fatalf("expected silent exit 0 on unreachable DB, got %v (stderr=%q)", err, stderrBuf.String())
	}
	if stdoutBuf.Len() != 0 || stderrBuf.Len() != 0 {
		t.Fatalf("expected empty stdout/stderr on degraded ephemeral recall, got stdout=%q stderr=%q", stdoutBuf.String(), stderrBuf.String())
	}
}

func TestIntegrations_HTTPInternalAndMCPBootstrap(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	tenantID := "test_e2e_int_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	cfg := testConfig(t, tenantID, "http://127.0.0.1:1")
	cfg.MemoryAPIKey = "e2e-internal-secret"
	cfg.AllowedOrigins = []string{"http://localhost:5173"}

	application, err := app.New(ctx, cfg, app.Options{})
	if err != nil {
		t.Fatalf("app.New: %v", err)
	}
	t.Cleanup(application.Close)
	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanCancel()
		if err := store.CleanupTenantForTest(cleanCtx, application.Pool, tenantID); err != nil {
			t.Errorf("CleanupTenantForTest(%s): %v", tenantID, err)
		}
	})
	if _, err := application.Persona.SyncFromGit(ctx, cfg.PersonaRepoDir); err != nil {
		t.Fatalf("SyncFromGit: %v", err)
	}
	seedIntegrationEpisodes(t, application, tenantID)

	srv := httptest.NewServer(application.HTTPHandler())
	defer srv.Close()

	// 1. Strict allowlist CORS preflight & auth enforcement on /internal/* and /mcp.
	for _, endpoint := range []string{"/internal/recall", "/mcp"} {
		allowReq, _ := http.NewRequest(http.MethodOptions, srv.URL+endpoint, nil)
		allowReq.Header.Set("Origin", "http://localhost:5173")
		allowReq.Header.Set("Access-Control-Request-Method", http.MethodPost)
		allowResp, err := http.DefaultClient.Do(allowReq)
		if err != nil {
			t.Fatalf("OPTIONS %s: %v", endpoint, err)
		}
		allowResp.Body.Close()
		if allowResp.StatusCode != http.StatusNoContent {
			t.Fatalf("OPTIONS %s allowed origin status=%d", endpoint, allowResp.StatusCode)
		}
		if acao := allowResp.Header.Get("Access-Control-Allow-Origin"); acao != "http://localhost:5173" {
			t.Fatalf("OPTIONS %s Access-Control-Allow-Origin=%q, want allowlisted origin (never *)", endpoint, acao)
		}

		denyReq, _ := http.NewRequest(http.MethodOptions, srv.URL+endpoint, nil)
		denyReq.Header.Set("Origin", "https://evil.example")
		denyResp, err := http.DefaultClient.Do(denyReq)
		if err != nil {
			t.Fatalf("OPTIONS %s evil origin: %v", endpoint, err)
		}
		denyResp.Body.Close()
		if denyResp.StatusCode != http.StatusForbidden {
			t.Fatalf("OPTIONS %s evil origin status=%d, want 403", endpoint, denyResp.StatusCode)
		}
	}

	unauthResp, err := http.Post(srv.URL+"/internal/recall", "application/json", strings.NewReader(`{"query":"VitacoreToken"}`))
	if err != nil {
		t.Fatalf("unauthenticated POST /internal/recall: %v", err)
	}
	unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", unauthResp.StatusCode)
	}

	// 2. Authenticated POST /internal/ingest strips ephemeral tags & queues DB job.
	authedClient := &http.Client{Transport: bearerHeaderTransport{key: cfg.MemoryAPIKey}}
	ingestResp, err := authedClient.Post(srv.URL+"/internal/ingest", "application/json", strings.NewReader(`{
		"session_id": "http-int-s1",
		"scope_domain": "work",
		"channel": "antigravity",
		"user_text": "<vitacore_ephemeral>stale note</vitacore_ephemeral>\nDeploy schema change carefully",
		"assistant_text": "Checked schema migration safely."
	}`))
	if err != nil {
		t.Fatalf("POST /internal/ingest: %v", err)
	}
	defer ingestResp.Body.Close()
	ingestBody, _ := io.ReadAll(ingestResp.Body)
	if ingestResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /internal/ingest status=%d body=%s", ingestResp.StatusCode, string(ingestBody))
	}
	var httpCommit core.CommitMemoryResult
	if err := json.Unmarshal(ingestBody, &httpCommit); err != nil {
		t.Fatalf("decode /internal/ingest: %v", err)
	}
	if httpCommit.TurnsIngested != 2 || !httpCommit.QueuedAsync {
		t.Fatalf("unexpected /internal/ingest result: %+v", httpCommit)
	}

	// 3. Authenticated POST /internal/recall enforces isolation + compact persona.
	recallResp, err := authedClient.Post(srv.URL+"/internal/recall", "application/json", strings.NewReader(`{
		"query": "VitacoreToken",
		"mode": "work_engineering",
		"has_work_tools": true,
		"include_compact_persona": true
	}`))
	if err != nil {
		t.Fatalf("POST /internal/recall: %v", err)
	}
	defer recallResp.Body.Close()
	recallBody, _ := io.ReadAll(recallResp.Body)
	if recallResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /internal/recall status=%d body=%s", recallResp.StatusCode, string(recallBody))
	}
	var internalRecall struct {
		Packet         core.RecallPacket `json:"packet"`
		EphemeralText  string            `json:"ephemeral_text"`
		CompactPersona string            `json:"compact_persona"`
	}
	if err := json.Unmarshal(recallBody, &internalRecall); err != nil {
		t.Fatalf("decode /internal/recall: %v", err)
	}
	if !strings.Contains(internalRecall.EphemeralText, "Project VitacoreToken uses PG18 work cluster") ||
		!strings.Contains(internalRecall.EphemeralText, "Implicit VitacoreToken silent hint") ||
		strings.Contains(internalRecall.EphemeralText, "Personal VitacoreToken") {
		t.Fatalf("unexpected /internal/recall ephemeral output:\n%s", internalRecall.EphemeralText)
	}
	if !strings.Contains(internalRecall.CompactPersona, "bootstrap_session") {
		t.Fatalf("expected compact persona in /internal/recall, got %q", internalRecall.CompactPersona)
	}

	// 4. Stateless /mcp exposes bootstrap_session & commit_memory (never switch_persona_mode).
	mcpClient := mcp.NewClient(&mcp.Implementation{Name: "e2e-int-client", Version: "1.0.0"}, nil)
	session, err := mcpClient.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:             srv.URL + "/mcp",
		HTTPClient:           authedClient,
		DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		t.Fatalf("connect /mcp: %v", err)
	}
	defer session.Close()

	tools, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	for _, tool := range tools.Tools {
		if tool.Name == "switch_persona_mode" {
			t.Fatalf("forbidden stateful tool switch_persona_mode exposed")
		}
	}

	bootRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "bootstrap_session",
		Arguments: map[string]any{"mode": "work_engineering", "compact": true},
	})
	if err != nil || bootRes.IsError {
		t.Fatalf("bootstrap_session failed: err=%v res=%+v", err, bootRes)
	}
	bootRaw, _ := json.Marshal(bootRes.StructuredContent)
	if !strings.Contains(string(bootRaw), `"stateless_mode":true`) || !strings.Contains(string(bootRaw), `"read_only_l0":true`) {
		t.Fatalf("unexpected bootstrap_session payload: %s", string(bootRaw))
	}

	l0Reject, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "commit_memory",
		Arguments: map[string]any{"session_id": "persona-repo-override", "scope_domain": "work", "summary": "attempt L0 session"},
	})
	if err == nil && (l0Reject == nil || !l0Reject.IsError) {
		t.Fatalf("expected commit_memory targeting L0 field to fail")
	}

	l0Discussion, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "commit_memory",
		Arguments: map[string]any{
			"session_id":   "mcp-cache-discussion",
			"scope_domain": "work",
			"summary":      "Discuss CPU L0 cache tuning and persona-repo layout.",
		},
	})
	if err != nil || l0Discussion.IsError {
		t.Fatalf("expected ordinary L0 reference in summary to succeed: err=%v res=%+v", err, l0Discussion)
	}

	commitRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "commit_memory",
		Arguments: map[string]any{
			"session_id":   "mcp-commit-s1",
			"scope_domain": "work",
			"channel":      "claude_mcp",
			"turns": []map[string]string{
				{"role": "user", "content": "<vitacore_ephemeral>stale</vitacore_ephemeral>\nRemember MCP stateless bootstrap."},
			},
		},
	})
	if err != nil || commitRes.IsError {
		t.Fatalf("commit_memory failed: err=%v res=%+v", err, commitRes)
	}
	commitRaw, _ := json.Marshal(commitRes.StructuredContent)
	if !strings.Contains(string(commitRaw), `"turns_ingested":1`) || !strings.Contains(string(commitRaw), `"queued_async":true`) {
		t.Fatalf("unexpected commit_memory payload: %s", string(commitRaw))
	}
}

func TestIntegrations_StdioAgentIsolationAndDoctor(t *testing.T) {
	root := repoRoot(t)
	binPath := buildPavoBinary(t)
	application, tenantID := setupIsolatedApp(t, "http://127.0.0.1:1")
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	// Seed both personal_life and work explicit facts.
	if _, err := application.Memory.RecordInsight(ctx, core.InsightInput{
		TenantID: tenantID, ScopeDomain: "personal_life",
		Summary: "PrivateWeekendSecret dentist appointment", TrustTier: core.TrustUserExplicit,
		DisclosureChannel: core.ChannelExplicit,
	}); err != nil {
		t.Fatalf("seed personal_life: %v", err)
	}
	if _, err := application.Memory.RecordInsight(ctx, core.InsightInput{
		TenantID: tenantID, ScopeDomain: "work",
		Summary: "WorkClusterSecret uses PG18 partitioning", TrustTier: core.TrustUserExplicit,
		DisclosureChannel: core.ChannelExplicit,
	}); err != nil {
		t.Fatalf("seed work: %v", err)
	}

	env := append(os.Environ(),
		"DATABASE_URL="+application.Cfg.DatabaseURL,
		"PAVO_TENANT_ID="+tenantID,
		"PAVO_PERSONA_REPO_DIR="+filepath.Join(root, "persona-repo"),
		"PAVO_EMBEDDING_BASE_URL=",
	)

	// 1. Run `pavo doctor --json` from an external working directory.
	extDir := t.TempDir()
	docCmd := exec.Command(binPath, "doctor", "--json")
	docCmd.Dir = extDir
	docCmd.Env = env
	docOut, err := docCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("pavo doctor --json failed: %v\n%s", err, string(docOut))
	}
	var checks []struct {
		Name   string `json:"name"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal(docOut, &checks); err != nil || len(checks) == 0 {
		t.Fatalf("invalid doctor json: %v\n%s", err, string(docOut))
	}
	checkMap := map[string]string{}
	for _, c := range checks {
		checkMap[c.Name] = c.Status
	}
	if checkMap["postgres"] != "ok" || checkMap["persona_repo"] != "ok" {
		t.Fatalf("expected postgres & persona_repo ok, got %+v", checkMap)
	}

	// 2. Connect to `pavo mcp-stdio --mode work_engineering --force-work-mode` (default agent trust).
	stdioCmd := exec.Command(binPath, "mcp-stdio", "--mode", "work_engineering", "--force-work-mode")
	stdioCmd.Dir = extDir
	stdioCmd.Env = env
	client := mcp.NewClient(&mcp.Implementation{Name: "e2e-dx-client", Version: "1.0"}, nil)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: stdioCmd}, nil)
	if err != nil {
		t.Fatalf("connect mcp-stdio: %v", err)
	}
	defer session.Close()

	tools, err := session.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 27 {
		t.Fatalf("expected 27 agent tools on default mcp-stdio, got %d (err=%v)", len(tools.Tools), err)
	}

	// Recall without passing mode/has_work_tools: server must enforce work_engineering & return clean Markdown in Content[0].
	recallRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "recall_memory",
		Arguments: map[string]any{"query": "WorkClusterSecret PrivateWeekendSecret"},
	})
	if err != nil || recallRes.IsError || len(recallRes.Content) != 1 {
		t.Fatalf("recall_memory failed: err=%v res=%+v", err, recallRes)
	}
	textMD, ok := recallRes.Content[0].(*mcp.TextContent)
	if !ok || !strings.Contains(textMD.Text, "WorkClusterSecret") || strings.Contains(textMD.Text, "PrivateWeekendSecret") {
		t.Fatalf("unexpected Content[0] recall payload: %+v", recallRes.Content)
	}
}
