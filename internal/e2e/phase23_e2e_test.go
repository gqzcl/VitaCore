package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/pgvector/pgvector-go"
	"github.com/vitacore/vitacore/internal/app"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/store"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

func startMockInt8EmbedServer(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model string `json:"model"`
			Input string `json:"input"`
		}
		if r.Method != http.MethodPost || r.URL.Path != "/v1/embeddings" || json.NewDecoder(r.Body).Decode(&req) != nil {
			http.Error(w, "bad embedding request", http.StatusBadRequest)
			return
		}
		if req.Model != "bge-m3-int8" {
			http.Error(w, "unexpected model "+req.Model, http.StatusBadRequest)
			return
		}
		vec := make([]float32, 1024)
		// Deterministic semantic direction for query/fact matching in tests.
		switch {
		case req.Input == "legacy unseen bilingual clue" || strings.Contains(req.Input, "QuantumMesh") || strings.Contains(req.Input, "星图引擎"):
			vec[0], vec[1] = 0.9, 0.4
		default:
			vec[2] = 1.0
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []any{map[string]any{"embedding": vec}},
		})
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/v1"
}

func buildPavoBinary(t *testing.T) string {
	t.Helper()
	root := repoRoot(t)
	binPath := filepath.Join(t.TempDir(), "pavo")
	cmd := exec.Command("go", "build", "-o", binPath, "./cmd/pavo")
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build pavo binary: %v\n%s", err, string(out))
	}
	return binPath
}

func TestP23_L1FactEmbeddingAndReembedCLI(t *testing.T) {
	embedURL := startMockInt8EmbedServer(t)
	root := repoRoot(t)
	binPath := buildPavoBinary(t)
	ctx := context.Background()

	tenantID := "test_p23_reembed_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	cfg := testConfig(t, tenantID, "http://127.0.0.1:1")
	cfg.EmbeddingProvider = "openai_compatible"
	cfg.EmbeddingBaseURL = embedURL
	cfg.EmbeddingModel = "bge-m3-int8"
	cfg.EmbeddingDim = 1024

	application, err := app.New(ctx, cfg, app.Options{})
	if err != nil {
		t.Fatalf("app.New: %v", err)
	}
	t.Cleanup(application.Close)
	t.Cleanup(func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = store.CleanupTenantForTest(cleanCtx, application.Pool, tenantID)
	})

	// 1. Write an L1 fact edge via RecordInsight and verify edge + entity got bge-m3-int8 1024d vectors.
	res, err := application.Memory.RecordInsight(ctx, core.InsightInput{
		TenantID:          tenantID,
		SessionID:         "p23-s1",
		ScopeDomain:       "work",
		Summary:           "星图引擎底层协议采用 QuantumMesh",
		DisclosureChannel: core.ChannelExplicit,
		TrustTier:         core.TrustUserExplicit,
		SubjectEntity:     "星图引擎",
		Predicate:         "uses_tech",
		ObjectValue:       "QuantumMesh",
	})
	if err != nil || res.EdgeID == "" {
		t.Fatalf("RecordInsight fact failed: res=%+v err=%v", res, err)
	}

	var edgeModel string
	var edgeDim int
	if err := application.Pool.QueryRow(ctx,
		`SELECT embedding_model, vector_dims(embedding) FROM kg_edges WHERE tenant_id = $1 AND edge_id = $2`,
		tenantID, res.EdgeID).Scan(&edgeModel, &edgeDim); err != nil || edgeModel != "bge-m3-int8" || edgeDim != 1024 {
		t.Fatalf("expected bge-m3-int8 1024d edge embedding, got model=%q dim=%d err=%v", edgeModel, edgeDim, err)
	}

	// 2. Insert a legacy 'bge-m3' episode in this isolated tenant that matches the same vector direction.
	legacyVec := make([]float32, 1024)
	legacyVec[0], legacyVec[1] = 0.9, 0.4
	hv := pgvector.NewHalfVector(legacyVec)
	var legacyEpID uuid.UUID
	if err := application.Pool.QueryRow(ctx, `INSERT INTO memory_episodes (
		tenant_id, scope_domain, thematic_scope, summary_text, source_session_id, source_turn_ids,
		occurred_at, source_trust_tier, trust_state, lifecycle_state, disclosure_channel,
		embedding_model, embedding_dim, embedding
	) VALUES (
		$1, 'work', 'legacy', 'legacy unseen bilingual clue', 'p23-legacy', '{}',
		now(), 'user_explicit', 'verified', 'active', 'explicit',
		'bge-m3', 1024, $2
	) RETURNING episode_id`, tenantID, hv).Scan(&legacyEpID); err != nil {
		t.Fatalf("insert legacy episode: %v", err)
	}

	// Query using semantic-only wording ("QuantumMesh" matches vec[0..1], not legacy literal text):
	// legacy 'bge-m3' row MUST NOT be recalled yet!
	pktBefore, err := application.Memory.Recall(ctx, core.RecallRequest{
		TenantID:      tenantID,
		QueryText:     "QuantumMesh",
		AllowedScopes: []string{"work"},
		ActiveMode:    core.ModeWorkEngineering,
	})
	if err != nil || pktBefore.Degraded {
		t.Fatalf("recall before reembed failed: %+v err=%v", pktBefore, err)
	}
	foundEdgeBefore, foundLegacyBefore := false, false
	for _, it := range pktBefore.ExplicitFacts {
		if it.ID == res.EdgeID {
			foundEdgeBefore = true
		}
		if it.ID == legacyEpID.String() {
			foundLegacyBefore = true
		}
	}
	if !foundEdgeBefore || foundLegacyBefore {
		t.Fatalf("expected new L1 edge recalled and legacy bge-m3 excluded before reembed; edge=%v legacy=%v pkt=%+v",
			foundEdgeBefore, foundLegacyBefore, pktBefore)
	}

	// 3. Run real CLI `pavo reembed --dry-run` (must report candidate > 0 and updated = 0).
	procEnv := append(os.Environ(),
		"PAVO_TENANT_ID="+tenantID,
		"PAVO_EMBEDDING_PROVIDER=openai_compatible",
		"PAVO_EMBEDDING_BASE_URL="+embedURL,
		"PAVO_EMBEDDING_MODEL=bge-m3-int8",
		"PAVO_EMBEDDING_DIM=1024",
		"DATABASE_URL="+cfg.DatabaseURL,
	)
	dryCmd := exec.Command(binPath, "reembed", "--tenant", tenantID, "--source-model", "bge-m3", "--tables", "episodes", "--json")
	dryCmd.Dir = root
	dryCmd.Env = procEnv
	dryOut, err := dryCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("pavo reembed --dry-run failed: %v\n%s", err, string(dryOut))
	}
	var dryRes core.ReembedResult
	if err := json.Unmarshal(dryOut, &dryRes); err != nil || !dryRes.DryRun || dryRes.TotalSeen != 1 || dryRes.TotalDone != 0 {
		t.Fatalf("unexpected dry-run result: %s (err=%v)", string(dryOut), err)
	}

	// 4. Run real CLI `pavo reembed --apply` and verify legacy row switched to bge-m3-int8 and becomes vector-recallable.
	applyCmd := exec.Command(binPath, "reembed", "--tenant", tenantID, "--source-model", "bge-m3", "--tables", "episodes", "--apply", "--json")
	applyCmd.Dir = root
	applyCmd.Env = procEnv
	applyOut, err := applyCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("pavo reembed --apply failed: %v\n%s", err, string(applyOut))
	}
	var applyRes core.ReembedResult
	if err := json.Unmarshal(applyOut, &applyRes); err != nil || applyRes.DryRun || applyRes.TotalDone != 1 {
		t.Fatalf("unexpected apply result: %s (err=%v)", string(applyOut), err)
	}

	pktAfter, err := application.Memory.Recall(ctx, core.RecallRequest{
		TenantID:      tenantID,
		QueryText:     "QuantumMesh",
		AllowedScopes: []string{"work"},
		ActiveMode:    core.ModeWorkEngineering,
	})
	if err != nil {
		t.Fatalf("recall after reembed: %v", err)
	}
	foundLegacyAfter := false
	for _, it := range pktAfter.ExplicitFacts {
		if it.ID == legacyEpID.String() {
			foundLegacyAfter = true
		}
	}
	unrelated, err := application.Memory.Recall(ctx, core.RecallRequest{TenantID: tenantID, QueryText: "unrelated ocean", AllowedScopes: []string{"work"}, ActiveMode: core.ModeWorkEngineering})
	if err != nil || unrelated.Degraded || len(unrelated.ExplicitFacts)+len(unrelated.SubconsciousHints) != 0 {
		t.Fatalf("orthogonal query: %+v %v", unrelated, err)
	}
	if !foundLegacyAfter {
		t.Fatalf("expected reembedded episode to be recalled in bge-m3-int8 space: %+v", pktAfter)
	}
}

func TestP23_TemporalGovernanceAndGraphCLI(t *testing.T) {
	root := repoRoot(t)
	binPath := buildPavoBinary(t)
	ctx := context.Background()

	tenantID := "test_p23_gov_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	cfg := testConfig(t, tenantID, "http://127.0.0.1:1")
	application, err := app.New(ctx, cfg, app.Options{})
	if err != nil {
		t.Fatalf("app.New: %v", err)
	}
	t.Cleanup(application.Close)
	t.Cleanup(func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = store.CleanupTenantForTest(cleanCtx, application.Pool, tenantID)
	})

	procEnv := append(os.Environ(),
		"PAVO_TENANT_ID="+tenantID,
		"PAVO_EMBEDDING_BASE_URL=",
		"DATABASE_URL="+cfg.DatabaseURL,
	)

	// 1. Register alias via real CLI `pavo facts alias`
	aliasCmd := exec.Command(binPath, "facts", "alias", "--tenant", tenantID, "--scope", "general", "--entity-type", "person", "User", "小主人")
	aliasCmd.Dir = root
	aliasCmd.Env = procEnv
	if out, err := aliasCmd.CombinedOutput(); err != nil {
		t.Fatalf("pavo facts alias failed: %v\n%s", err, string(out))
	}

	// 2. Seed initial verified lives_in = Shanghai (since 2024-01-01)
	tOld := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	if _, err := application.Memory.RecordInsight(ctx, core.InsightInput{
		TenantID: tenantID, SessionID: "gov-s0", ScopeDomain: "general",
		Summary: "2024-01-01起我住在上海", SubjectEntity: "User", Predicate: "lives_in", ObjectValue: "上海",
		TrustTier: core.TrustUserExplicit, ValidFrom: &tOld,
	}); err != nil {
		t.Fatalf("seed old edge: %v", err)
	}

	// 3. Ingest a new turn with grounded date "从2026年5月起我住在东京" and run worker to create candidate edge!
	if n, err := application.Memory.IngestTurnsAtomic(ctx, []core.TurnIngestRecord{{
		TenantID: tenantID, SessionID: "gov-s1", ScopeDomain: "general", Channel: "proxy",
		Role: "user", RawContent: "从2026年5月起我住在东京", TrustTier: core.TrustUserExplicit,
	}}, "extract"); n != 1 || err != nil {
		t.Fatalf("ingest turn: n=%d err=%v", n, err)
	}
	if processed, err := application.Worker.ProcessOnce(ctx); !processed || err != nil {
		t.Fatalf("worker ProcessOnce: processed=%v err=%v", processed, err)
	}

	// 4. Verify `pavo facts pending --json` lists the conflicted candidate edge with grounded valid_from = 2026-05-01.
	pendCmd := exec.Command(binPath, "facts", "pending", "--tenant", tenantID, "--json")
	pendCmd.Dir = root
	pendCmd.Env = procEnv
	pendOut, err := pendCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("pavo facts pending failed: %v\n%s", err, string(pendOut))
	}
	var candidates []core.CandidateFact
	if err := json.Unmarshal(pendOut, &candidates); err != nil || len(candidates) == 0 {
		t.Fatalf("expected pending candidates, got %s (err=%v)", string(pendOut), err)
	}
	cand := candidates[0]
	if !cand.ConflictFlag || cand.ValidFrom.Year() != 2026 || cand.ValidFrom.Month() != time.May {
		t.Fatalf("expected conflict=true and valid_from=2026-05, got %+v", cand)
	}

	// 5. Approve candidate via real CLI `pavo facts approve`
	appCmd := exec.Command(binPath, "facts", "approve", "--tenant", tenantID, cand.EdgeID, "--json")
	appCmd.Dir = root
	appCmd.Env = procEnv
	appOut, err := appCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("pavo facts approve failed: %v\n%s", err, string(appOut))
	}
	var rev core.FactReviewResult
	if err := json.Unmarshal(appOut, &rev); err != nil || rev.NewTrustState != "verified" || rev.SupersededCount != 1 {
		t.Fatalf("unexpected approve result: %s (err=%v)", string(appOut), err)
	}

	// 6. Query via alias "小主人" at 2025 (Shanghai) and 2026-06 (Tokyo) with `pavo facts graph`.
	gOldCmd := exec.Command(binPath, "facts", "graph", "--tenant", tenantID, "--scope", "general", "--as-of", "2025-06-01T00:00:00Z", "--json", "小主人")
	gOldCmd.Dir = root
	gOldCmd.Env = procEnv
	gOldOut, err := gOldCmd.CombinedOutput()
	var gOld core.GraphQueryResult
	if err != nil || json.Unmarshal(gOldOut, &gOld) != nil || len(gOld.Edges) != 1 || gOld.Edges[0].LiteralValue != "上海" {
		t.Fatalf("expected only Shanghai edge at 2025 via alias, got err=%v out=%s", err, string(gOldOut))
	}

	gNewCmd := exec.Command(binPath, "facts", "graph", "--tenant", tenantID, "--scope", "general", "--as-of", "2026-06-01T00:00:00Z", "--json", "小主人")
	gNewCmd.Dir = root
	gNewCmd.Env = procEnv
	gNewOut, err := gNewCmd.CombinedOutput()
	var gNew core.GraphQueryResult
	if err != nil || json.Unmarshal(gNewOut, &gNew) != nil || len(gNew.Edges) != 1 || (gNew.Edges[0].DstName != "东京" && gNew.Edges[0].LiteralValue != "东京") {
		t.Fatalf("expected only Tokyo edge at 2026-06 via alias, got err=%v out=%s", err, string(gNewOut))
	}
}

func TestP23_AnthropicProxyCompactionAndBudget(t *testing.T) {
	var mu sync.Mutex
	var captured []map[string]any
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		captured = append(captured, body)
		mu.Unlock()

		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"role\":\"assistant\"}}\n\n")
		_, _ = io.WriteString(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"收到，Anthropic 代理已就绪。\"}}\n\n")
		_, _ = io.WriteString(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
	}))
	defer upstream.Close()

	tenantID := "test_p23_anth_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	cfg := testConfig(t, tenantID, "http://127.0.0.1:1")
	cfg.UpstreamAnthropicBaseURL = upstream.URL
	application, err := app.New(context.Background(), cfg, app.Options{})
	if err != nil {
		t.Fatalf("app.New: %v", err)
	}
	t.Cleanup(application.Close)
	t.Cleanup(func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = store.CleanupTenantForTest(cleanCtx, application.Pool, tenantID)
	})
	if _, err := application.Persona.SyncFromGit(context.Background(), cfg.PersonaRepoDir); err != nil {
		t.Fatalf("SyncFromGit: %v", err)
	}

	proxySrv := httptest.NewServer(application.HTTPHandler())
	defer proxySrv.Close()

	reqBody, _ := json.Marshal(map[string]any{
		"model":      "claude-sonnet-4-5",
		"stream":     true,
		"max_tokens": 512,
		"system":     "用户额外指令",
		"messages": []map[string]any{
			{"role": "user", "content": "继续排查 Go 服务的内存问题"},
		},
	})
	req, _ := http.NewRequest(http.MethodPost, proxySrv.URL+"/anthropic/v1/messages", bytes.NewReader(reqBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", "sk-ant-secret-key-do-not-persist")
	req.Header.Set("X-Session-Id", "anth-sess-1")
	req.Header.Set("X-Persona-Mode", "casual_chat")
	req.Header.Set("X-Context-Compacted", "true")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("anthropic proxy request: %v", err)
	}
	rawResp, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(rawResp), "Anthropic 代理已就绪") {
		t.Fatalf("unexpected anthropic response: status=%d body=%s", resp.StatusCode, string(rawResp))
	}

	// Wait briefly for async ingestion.
	deadline := time.Now().Add(2 * time.Second)
	var turns int
	for time.Now().Before(deadline) {
		_ = application.Pool.QueryRow(context.Background(),
			`SELECT COUNT(*) FROM conversation_turns WHERE tenant_id = $1 AND session_id = 'anth-sess-1'`, tenantID).Scan(&turns)
		if turns >= 2 {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if turns != 2 {
		t.Fatalf("expected 2 ingested anthropic turns, got %d", turns)
	}

	var secretLeaked int
	_ = application.Pool.QueryRow(context.Background(),
		`SELECT COUNT(*) FROM conversation_turns WHERE tenant_id = $1 AND clean_content LIKE '%sk-ant-secret%'`, tenantID).Scan(&secretLeaked)
	if secretLeaked != 0 {
		t.Fatalf("anthropic x-api-key leaked to DB!")
	}

	mu.Lock()
	defer mu.Unlock()
	if len(captured) != 1 {
		t.Fatalf("expected 1 upstream call, got %d", len(captured))
	}
	up := captured[0]
	if maxTok, _ := up["max_tokens"].(float64); maxTok < 4096 {
		t.Fatalf("expected Bucket 6 max_tokens >= 4096, got %v", up["max_tokens"])
	}
	sysJSON, _ := json.Marshal(up["system"])
	if !strings.Contains(string(sysJSON), `"cache_control":{"type":"ephemeral"}`) {
		t.Fatalf("expected Anthropic ephemeral cache_control prefix, got %s", string(sysJSON))
	}
	msgText := fmt.Sprintf("%v", up["messages"])
	if !strings.Contains(msgText, "a_anchor") || !strings.Contains(msgText, "anchor-a-casual") {
		t.Fatalf("expected compaction re-anchor <a_anchor> in user tail, got %s", msgText)
	}
}

func TestP23_MCPFullToolsResourcesAndStatefulLegacy(t *testing.T) {
	application, tenantID := setupIsolatedApp(t, "http://127.0.0.1:1")
	ctx := context.Background()

	// Seed a pinned mental model & an active graveyard rule in this isolated tenant.
	q := sqlcgen.New(application.Pool)
	if _, err := q.UpsertMentalModel(ctx, sqlcgen.UpsertMentalModelParams{
		TenantID: tenantID, ScopeDomain: "work", TopicSlug: "pg18-architecture",
		Title: "PG18 Architecture", MarkdownContent: "# PG18\n- Use NULL upper bound\n",
		SourceEdgeIds: []uuid.UUID{}, EvidenceCount: 3, WatermarkTs: pgtype.Timestamptz{Time: time.Now(), Valid: true},
		IsPinnedBriefing: true,
	}); err != nil {
		t.Fatalf("UpsertMentalModel: %v", err)
	}
	if _, err := q.InsertExperienceRule(ctx, sqlcgen.InsertExperienceRuleParams{
		TenantID: tenantID, ScopeDomain: "work", RuleKind: "graveyard",
		Title: "Avoid infinity in tstzrange", TriggerCondition: "bitemporal SQL",
		GuidanceBody: "Never use infinity", ActionBoundary: []byte(`{}`),
		AbandonedApproach:  pgtype.Text{String: "tstzrange(now(), 'infinity')", Valid: true},
		FailureReason:      pgtype.Text{String: "upper_inf returns false", Valid: true},
		EffortBurned:       pgtype.Int2{Int16: 4, Valid: true},
		WorkingAlternative: pgtype.Text{String: "tstzrange(now(), NULL, '[)')", Valid: true},
		RecurrenceSessions: 3, TrustState: sqlcgen.TrustStateEnumVerified,
		EvidenceSessionIds: []string{"s1", "s2", "s3"}, EvidenceTurnIds: []uuid.UUID{},
		EmbeddingModel: "bge-m3-int8", EmbeddingDim: 1024,
	}); err != nil {
		t.Fatalf("InsertExperienceRule: %v", err)
	}

	httpSrv := httptest.NewServer(application.HTTPHandler())
	defer httpSrv.Close()

	// 1. Stateful /mcp/legacy: initialize -> Mcp-Session-Id -> tools/list + ReadResource -> DELETE
	initPayload := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"legacy-test","version":"1.0"}}}`
	initReq, _ := http.NewRequest(http.MethodPost, httpSrv.URL+"/mcp/legacy", strings.NewReader(initPayload))
	initReq.Header.Set("Content-Type", "application/json")
	initReq.Header.Set("Accept", "application/json, text/event-stream")
	initResp, err := http.DefaultClient.Do(initReq)
	if err != nil {
		t.Fatalf("legacy initialize: %v", err)
	}
	initResp.Body.Close()
	sessionID := initResp.Header.Get("Mcp-Session-Id")
	if initResp.StatusCode != http.StatusOK || sessionID == "" {
		t.Fatalf("expected Mcp-Session-Id on /mcp/legacy, got status=%d sid=%q", initResp.StatusCode, sessionID)
	}
	if cc := initResp.Header.Get("Cache-Control"); !strings.Contains(cc, "private") {
		t.Fatalf("expected Cache-Control private, got %q", cc)
	}

	// Follow-up notification + tools/call using Mcp-Session-Id on /mcp/legacy
	briefReq, _ := http.NewRequest(http.MethodPost, httpSrv.URL+"/mcp/legacy",
		strings.NewReader(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"memory_briefing","arguments":{"mode":"work_engineering"}}}`))
	briefReq.Header.Set("Content-Type", "application/json")
	briefReq.Header.Set("Accept", "application/json, text/event-stream")
	briefReq.Header.Set("Mcp-Session-Id", sessionID)
	briefResp, err := http.DefaultClient.Do(briefReq)
	if err != nil {
		t.Fatalf("legacy tools/call: %v", err)
	}
	briefBody, _ := io.ReadAll(briefResp.Body)
	briefResp.Body.Close()
	if briefResp.StatusCode != http.StatusOK || !strings.Contains(string(briefBody), "PG18 Architecture") {
		t.Fatalf("expected briefing result from /mcp/legacy, status=%d body=%s", briefResp.StatusCode, string(briefBody))
	}

	// DELETE closes the legacy session.
	delReq, _ := http.NewRequest(http.MethodDelete, httpSrv.URL+"/mcp/legacy", nil)
	delReq.Header.Set("Mcp-Session-Id", sessionID)
	delResp, err := http.DefaultClient.Do(delReq)
	if err != nil {
		t.Fatalf("legacy delete: %v", err)
	}
	delResp.Body.Close()
	if delResp.StatusCode >= 300 {
		t.Fatalf("expected legacy delete success, got %d", delResp.StatusCode)
	}

	// 2. Stateless /mcp via official StreamableClientTransport: verify compact discovery and resources.
	client := mcp.NewClient(&mcp.Implementation{Name: "p23-mcp-client", Version: "1.0"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: httpSrv.URL + "/mcp"}, nil)
	if err != nil {
		t.Fatalf("connect /mcp: %v", err)
	}
	defer session.Close()

	toolsRes, err := session.ListTools(ctx, nil)
	if err != nil || len(toolsRes.Tools) != 12 {
		t.Fatalf("expected 12 non-admin MCP tools on /mcp without admin key, got %d (err=%v)", len(toolsRes.Tools), err)
	}

	// Read 3 ready resources (persona://l0/work_engineering, memory://mental-models/pg18-architecture, memory://graveyard/active)
	for _, uri := range []string{
		"persona://l0/work_engineering",
		"memory://mental-models/pg18-architecture",
		"memory://graveyard/active",
	} {
		rr, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: uri})
		if err != nil || len(rr.Contents) == 0 || rr.Contents[0].Text == "" {
			t.Fatalf("ReadResource(%s) failed: err=%v res=%+v", uri, err, rr)
		}
	}

	// Call propose_memory_edit (valid) and verify L0 rejection.
	propRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "propose_memory_edit",
		Arguments: map[string]any{
			"target_table":    "memory_episodes",
			"scope_domain":    "work",
			"proposed_change": map[string]any{"importance_score": 0.9},
			"reason":          "verified key milestone",
		},
	})
	if err != nil || propRes.IsError {
		t.Fatalf("propose_memory_edit failed: err=%v res=%+v", err, propRes)
	}
	l0Res, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "propose_memory_edit",
		Arguments: map[string]any{
			"target_table":    "persona_revisions",
			"proposed_change": map[string]any{"name": "override"},
			"reason":          "attempt l0 edit",
		},
	})
	if err == nil && (l0Res == nil || !l0Res.IsError) {
		t.Fatalf("expected L0 propose_memory_edit to fail")
	}
}

func TestP23_DreamLifecycleCLIEndToEnd(t *testing.T) {
	root := repoRoot(t)
	binPath := buildPavoBinary(t)
	ctx := context.Background()

	tenantID := "test_p23_dream_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	cfg := testConfig(t, tenantID, "http://127.0.0.1:1")
	cfg.AdminAPIKey = "test-dream-admin"
	cfg.MemoryAPIKey = "test-dream-agent"
	application, err := app.New(ctx, cfg, app.Options{})
	if err != nil {
		t.Fatalf("app.New: %v", err)
	}
	t.Cleanup(application.Close)
	t.Cleanup(func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = store.CleanupTenantForTest(cleanCtx, application.Pool, tenantID)
	})

	// Seed 3 interactive sessions with repeated graveyard lesson + quotes, plus 1 cron turn + 1 stale episode.
	now := time.Now().UTC()
	var turnIDs []uuid.UUID
	for idx, sess := range []string{"d-s1", "d-s2", "d-s3"} {
		quote := "使用 tstzrange(now(), 'infinity') 会导致 upper_inf 返回 false，改用 tstzrange(now(), NULL, '[)') 即可。"
		var tid uuid.UUID
		if err := application.Pool.QueryRow(ctx, `INSERT INTO conversation_turns (
			tenant_id, session_id, session_kind, scope_domain, channel, role, clean_content, source_trust_tier, turn_chain_hash, created_at
		) VALUES ($1, $2, 'interactive', 'work', 'proxy', 'user', $3, 'user_explicit', $4, $5) RETURNING turn_id`,
			tenantID, sess, quote, fmt.Sprintf("hash-%d-%s", idx, sess), now.Add(-time.Duration(idx+1)*time.Hour)).Scan(&tid); err != nil {
			t.Fatalf("insert turn %s: %v", sess, err)
		}
		turnIDs = append(turnIDs, tid)
		if _, err := application.Pool.Exec(ctx, `INSERT INTO memory_episodes (
			tenant_id, scope_domain, thematic_scope, summary_text, source_session_id, source_turn_ids,
			occurred_at, source_trust_tier, trust_state, lifecycle_state, disclosure_channel,
			importance_score, arousal_score, recall_count, unique_query_count, last_accessed_at
		) VALUES ($1, 'work', 'pg18_bitemporal', $2, $3, $4, $5, 'user_explicit', 'verified', 'active', 'explicit', 0.9, 0.2, 4, 3, $5)`,
			tenantID, quote, sess, []uuid.UUID{tid}, now.Add(-time.Duration(idx+1)*time.Hour)); err != nil {
			t.Fatalf("insert episode %s: %v", sess, err)
		}
	}

	// Non-interactive cron turn must be excluded by Light phase.
	if _, err := application.Pool.Exec(ctx, `INSERT INTO conversation_turns (
		tenant_id, session_id, session_kind, scope_domain, channel, role, clean_content, source_trust_tier, turn_chain_hash, created_at
	) VALUES ($1, 'cron-sess', 'cron', 'work', 'cron', 'user', 'CRON_SECRET_HEARTBEAT_DO_NOT_DREAM', 'system_runtime', 'cron-hash-1', $2)`,
		tenantID, now.Add(-30*time.Minute)); err != nil {
		t.Fatalf("insert cron turn: %v", err)
	}

	// Stale episode (last_accessed_at 120 days ago) should trigger Deep Ebbinghaus demotion proposal.
	var staleID uuid.UUID
	if err := application.Pool.QueryRow(ctx, `INSERT INTO memory_episodes (
		tenant_id, scope_domain, thematic_scope, summary_text, source_session_id, source_turn_ids,
		occurred_at, source_trust_tier, trust_state, lifecycle_state, disclosure_channel,
		importance_score, arousal_score, recall_count, last_accessed_at
	) VALUES ($1, 'work', 'old_topic', '三个月前的临时调试记录', 'old-sess', $2, $3, 'user_explicit', 'verified', 'active', 'explicit', 0.2, 0.0, 0, $3)
	RETURNING episode_id`, tenantID, []uuid.UUID{turnIDs[0]}, now.Add(-120*24*time.Hour)).Scan(&staleID); err != nil {
		t.Fatalf("insert stale episode: %v", err)
	}

	procEnv := append(os.Environ(),
		"PAVO_TENANT_ID="+tenantID,
		"PAVO_EMBEDDING_BASE_URL=",
		"DATABASE_URL="+cfg.DatabaseURL,
	)

	// 1. Run `pavo dream --json` (stages Light -> REM -> Deep proposals without mutating main tables).
	fromStr := now.Add(-6 * time.Hour).Format(time.RFC3339)
	toStr := now.Add(time.Minute).Format(time.RFC3339)
	stageCmd := exec.Command(binPath, "dream", "--tenant", tenantID, "--from", fromStr, "--to", toStr, "--json")
	stageCmd.Dir = root
	stageCmd.Env = procEnv
	stageOut, err := stageCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("pavo dream stage failed: %v\n%s", err, string(stageOut))
	}
	var inspected core.DreamInspectResult
	if err := json.Unmarshal(stageOut, &inspected); err != nil {
		t.Fatalf("decode dream inspect: %v\n%s", err, string(stageOut))
	}
	if inspected.Run.Status != "staged" || len(inspected.Proposals) == 0 {
		t.Fatalf("expected staged dream run with proposals, got %+v", inspected)
	}
	if strings.Contains(inspected.NarrativeDiary, "CRON_SECRET_HEARTBEAT_DO_NOT_DREAM") {
		t.Fatalf("cron turn leaked into dream diary!")
	}

	// Verify `pavo dream diary` works.
	diaryCmd := exec.Command(binPath, "dream", "diary", "--tenant", tenantID)
	diaryCmd.Dir = root
	diaryCmd.Env = procEnv
	diaryOut, err := diaryCmd.CombinedOutput()
	if err != nil || !strings.Contains(string(diaryOut), "DREAMS.md") {
		t.Fatalf("pavo dream diary failed: err=%v out=%s", err, string(diaryOut))
	}

	// Verify MCP `memory://dreams/latest-diary` resource also serves the diary!
	mcpSrv := httptest.NewServer(application.HTTPHandler())
	defer mcpSrv.Close()
	agent := connectKBMCP(t, ctx, mcpSrv.URL+"/mcp", cfg.MemoryAPIKey)
	if _, err := agent.ReadResource(ctx, &mcp.ReadResourceParams{URI: "memory://dreams/latest-diary"}); err == nil || !strings.Contains(err.Error(), "administrator authorization required") {
		t.Fatalf("expected agent diary denial: %v", err)
	}
	session := connectKBMCP(t, ctx, mcpSrv.URL+"/mcp", cfg.AdminAPIKey)
	diaryRes, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: "memory://dreams/latest-diary"})
	if err != nil || len(diaryRes.Contents) == 0 || diaryRes.Contents[0].Text == "" {
		t.Fatalf("ReadResource(latest-diary) failed: err=%v res=%+v", err, diaryRes)
	}

	// 2. Partial-accept (exclude one proposal if >= 2 proposals, else accept all) via real CLI.
	var excludeArgs []string
	if len(inspected.Proposals) >= 2 {
		excludeArgs = []string{"--exclude", inspected.Proposals[0].ProposalID}
	}
	applyArgs := append([]string{"dream", "partial-accept", "--tenant", tenantID, inspected.Run.DreamRunID}, excludeArgs...)
	applyCmd := exec.Command(binPath, applyArgs...)
	applyCmd.Dir = root
	applyCmd.Env = procEnv
	if out, err := applyCmd.CombinedOutput(); err != nil {
		t.Fatalf("pavo dream partial-accept failed: %v\n%s", err, string(out))
	}

	// 3. Rollback via real CLI and verify stale episode is restored back to 'active' and status is 'rolled_back'.
	rbCmd := exec.Command(binPath, "dream", "rollback", "--tenant", tenantID, inspected.Run.DreamRunID)
	rbCmd.Dir = root
	rbCmd.Env = procEnv
	if out, err := rbCmd.CombinedOutput(); err != nil {
		t.Fatalf("pavo dream rollback failed: %v\n%s", err, string(out))
	}

	var staleLifecycle string
	if err := application.Pool.QueryRow(ctx,
		`SELECT lifecycle_state::text FROM memory_episodes WHERE tenant_id = $1 AND episode_id = $2`,
		tenantID, staleID).Scan(&staleLifecycle); err != nil || staleLifecycle != "active" {
		t.Fatalf("expected stale episode restored to active after rollback, got %q (err=%v)", staleLifecycle, err)
	}
	var runStatus string
	if err := application.Pool.QueryRow(ctx,
		`SELECT status FROM dream_runs WHERE tenant_id = $1 AND dream_run_id = $2`,
		tenantID, inspected.Run.DreamRunID).Scan(&runStatus); err != nil || runStatus != "rolled_back" {
		t.Fatalf("expected dream_run status rolled_back, got %q (err=%v)", runStatus, err)
	}

	// Also verify `pavo serve` starts cleanly and serves `/anthropic/v1/messages` + `/mcp/legacy`.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("free port: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	serveCtx, serveCancel := context.WithCancel(context.Background())
	defer serveCancel()
	serveCmd := exec.CommandContext(serveCtx, binPath, "serve", "--tenant", tenantID, "--listen", addr)
	serveCmd.Dir = root
	serveCmd.Env = procEnv
	if err := serveCmd.Start(); err != nil {
		t.Fatalf("start pavo serve: %v", err)
	}
	t.Cleanup(func() {
		serveCancel()
		_ = serveCmd.Wait()
	})
	healthy := false
	for range 30 {
		resp, err := http.Get("http://" + addr + "/healthz")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				healthy = true
				break
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !healthy {
		t.Fatalf("pavo serve healthz failed on %s", addr)
	}
}
