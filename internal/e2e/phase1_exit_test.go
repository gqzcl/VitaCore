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
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vitacore/vitacore/internal/app"
	"github.com/vitacore/vitacore/internal/config"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/internalapi"
	"github.com/vitacore/vitacore/internal/memory"
	"github.com/vitacore/vitacore/internal/persona"
	"github.com/vitacore/vitacore/internal/store"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	return filepath.Clean(filepath.Join(wd, "..", ".."))
}

func testConfig(t *testing.T, tenantID string) config.Config {
	t.Helper()
	root := repoRoot(t)
	// Load env from repo root if running from internal/e2e
	cfg := config.Load()
	if cfg.PostgresDB == "vitacore" && cfg.PostgresPassword == "change_me_strong_password" {
		if b, err := os.ReadFile(filepath.Join(root, ".env")); err == nil {
			for _, line := range strings.Split(string(b), "\n") {
				line = strings.TrimSpace(line)
				if line == "" || strings.HasPrefix(line, "#") {
					continue
				}
				if k, v, ok := strings.Cut(line, "="); ok {
					k = strings.TrimSpace(k)
					v = strings.Trim(strings.TrimSpace(v), `"'`)
					switch k {
					case "POSTGRES_DB":
						cfg.PostgresDB = v
					case "POSTGRES_USER":
						cfg.PostgresUser = v
					case "POSTGRES_PASSWORD":
						cfg.PostgresPassword = v
					case "POSTGRES_PORT":
						cfg.PostgresPort = v
					}
				}
			}
			cfg.DatabaseURL = fmt.Sprintf("postgres://%s:%s@127.0.0.1:%s/%s?sslmode=disable",
				cfg.PostgresUser, cfg.PostgresPassword, cfg.PostgresPort, cfg.PostgresDB)
		}
	}
	cfg.TenantID = tenantID
	cfg.PersonaRepoDir = filepath.Join(root, "persona-repo")
	cfg.MemoryAPIKey = ""
	cfg.OAuthIssuer = "" // Exercise the local keyless transport independently of host OAuth settings.
	cfg.AdminAPIKey = ""
	cfg.ForceWorkMode = false
	cfg.EmbeddingBaseURL = "" // ensure deterministic fast local recall without a live embedding service
	cfg.ExtractionBaseURL = ""
	cfg.ExtractionAPIKey = ""
	cfg.RecallTimeoutMS = 200
	return cfg
}

func setupIsolatedApp(t *testing.T) (*app.App, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	tenantID := "test_e2e_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	cfg := testConfig(t, tenantID)
	application, err := app.New(ctx, cfg, app.Options{})
	if err != nil {
		t.Fatalf("app.New failed (is PG18 up and migrated?): %v", err)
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
	return application, tenantID
}

func TestEC1_LatencyAndPGOutageDegradation(t *testing.T) {
	application, tenantID := setupIsolatedApp(t)
	srv := httptest.NewServer(application.HTTPHandler())
	defer srv.Close()

	// Measure 25 /internal/recall requests and verify P95 <= 150ms.
	latencies := make([]time.Duration, 0, 25)
	for i := range 25 {
		reqBody, _ := json.Marshal(map[string]any{
			"query":  fmt.Sprintf("第 %d 轮延迟压测：检查系统状态。", i+1),
			"scopes": []string{"work"},
			"mode":   "work_engineering",
		})
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/internal/recall", bytes.NewReader(reqBody))
		req.Header.Set("Content-Type", "application/json")

		start := time.Now()
		resp, err := http.DefaultClient.Do(req)
		elapsed := time.Since(start)
		if err != nil {
			t.Fatalf("internal recall request %d failed: %v", i, err)
		}
		_, _ = io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200, got %d", resp.StatusCode)
		}
		latencies = append(latencies, elapsed)
	}
	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	p95 := latencies[int(float64(len(latencies))*0.95)]
	t.Logf("EC1 /internal/recall P95 latency: %v", p95)
	if p95 > 150*time.Millisecond {
		t.Fatalf("EC1 failed: P95 latency %v exceeds 150ms", p95)
	}

	// Simulate PG outage (blackhole listener that accepts TCP and never responds) -> circuit breaker <= 200ms, HTTP 200 degraded.
	blackholeLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen blackhole: %v", err)
	}
	defer blackholeLn.Close()
	go func() {
		for {
			c, err := blackholeLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				time.Sleep(2 * time.Second)
			}(c)
		}
	}()

	downCfg := testConfig(t, tenantID)
	downCfg.DatabaseURL = fmt.Sprintf("postgres://pavo_app:invalid@%s/vitacore?sslmode=disable", blackholeLn.Addr().String())
	downPool, err := store.NewPool(context.Background(), downCfg.DatabaseURL)
	if err != nil {
		t.Fatalf("NewPool for outage test: %v", err)
	}
	defer downPool.Close()

	downRetriever := memory.NewPGTRetriever(downPool, nil, 200*time.Millisecond)
	downCompiler := persona.NewCompiler(nil, downCfg.PersonaRepoDir, tenantID)
	downHandler := internalapi.NewHandler(internalapi.Dependencies{
		Config:           downCfg,
		Retriever:        downRetriever,
		Defense:          memory.Defense{},
		Persona:          downCompiler,
		DefaultTrustTier: core.TrustAssistantDerived,
	})
	downSrv := httptest.NewServer(downHandler)
	defer downSrv.Close()

	reqBody, _ := json.Marshal(map[string]any{
		"query":  "PG 故障时是否还能正常对话？",
		"scopes": []string{"work"},
		"mode":   "work_engineering",
	})
	req, _ := http.NewRequest(http.MethodPost, downSrv.URL+"/internal/recall", bytes.NewReader(reqBody))
	req.Header.Set("Content-Type", "application/json")

	start := time.Now()
	resp, err := http.DefaultClient.Do(req)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("degraded recall request failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected HTTP 200 during PG outage, got %d (%s)", resp.StatusCode, string(body))
	}
	var parsed struct {
		Packet struct {
			Degraded bool `json:"degraded"`
		} `json:"packet"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil || !parsed.Packet.Degraded {
		t.Fatalf("expected packet.degraded=true during PG outage, got err=%v body=%s", err, string(body))
	}
	t.Logf("EC1 PG-outage degraded response in %v", elapsed)
	if elapsed > 350*time.Millisecond {
		t.Fatalf("EC1 degradation took too long: %v", elapsed)
	}
}

func TestEC4_MemDriftWorkModeIsolation(t *testing.T) {
	application, tenantID := setupIsolatedApp(t)
	ctx := context.Background()

	if _, err := application.Memory.RecordInsight(ctx, core.InsightInput{
		TenantID: tenantID, ScopeDomain: "personal_life", Summary: "周末想去海边吃夜宵", TrustTier: core.TrustUserExplicit,
		DisclosureChannel: core.ChannelExplicit,
	}); err != nil {
		t.Fatalf("seed personal_life: %v", err)
	}
	if _, err := application.Memory.RecordInsight(ctx, core.InsightInput{
		TenantID: tenantID, ScopeDomain: "work", Summary: "周末需要完成 PG18 分区表压测", TrustTier: core.TrustUserExplicit,
		DisclosureChannel: core.ChannelExplicit,
	}); err != nil {
		t.Fatalf("seed work: %v", err)
	}

	packet, err := application.Memory.Recall(ctx, core.RecallRequest{
		TenantID:      tenantID,
		QueryText:     "周末",
		AllowedScopes: []string{"personal_life", "work", "general"},
		ActiveMode:    core.ModeWorkEngineering,
	})
	if err != nil || packet.Degraded {
		t.Fatalf("recall failed: %+v, err=%v", packet, err)
	}

	personalCount := 0
	workCount := 0
	for _, item := range append(append(packet.ExplicitFacts, packet.SubconsciousHints...), packet.GraveyardWarnings...) {
		if item.ScopeDomain == "personal_life" || strings.Contains(item.Content, "海边吃夜宵") {
			personalCount++
		}
		if item.ScopeDomain == "work" && strings.Contains(item.Content, "PG18") {
			workCount++
		}
	}
	if personalCount != 0 {
		t.Fatalf("EC4 failed: personal_life leaked %d items in work_engineering mode", personalCount)
	}
	if workCount == 0 {
		t.Fatalf("EC4 failed: expected work item recalled, got %+v", packet)
	}
}

func TestEC5_LiveBinaryCrossTrackSharing(t *testing.T) {
	root := repoRoot(t)
	cfg := testConfig(t, "bootstrap")
	pool, err := store.NewPool(context.Background(), cfg.DatabaseURL)
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	t.Cleanup(pool.Close)
	if err := pool.Ping(context.Background()); err != nil {
		t.Fatalf("PG18 ping: %v", err)
	}

	tenantID := "test_e2e_ec5_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanCancel()
		if err := store.CleanupTenantForTest(cleanCtx, pool, tenantID); err != nil {
			t.Errorf("cleanup ec5 tenant: %v", err)
		}
	})

	// Build real pavo binary in temp dir.
	binPath := filepath.Join(t.TempDir(), "pavo")
	buildCmd := exec.Command("go", "build", "-o", binPath, "./cmd/pavo")
	buildCmd.Dir = root
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("build pavo: %v\n%s", err, string(out))
	}

	// Find free port for pavo serve.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("find free port: %v", err)
	}
	listenAddr := ln.Addr().String()
	_ = ln.Close()

	procEnv := append(os.Environ(),
		"PAVO_TENANT_ID="+tenantID,
		"PAVO_PERSONA_REPO_DIR="+filepath.Join(root, "persona-repo"),
		"PAVO_MEMORY_API_KEY=",
		"PAVO_ADMIN_API_KEY=",
		"PAVO_OAUTH_ISSUER=",
		"PAVO_EMBEDDING_BASE_URL=",
		"PAVO_EXTRACTION_BASE_URL=",
		"PAVO_EXTRACTION_API_KEY=",
		"POSTGRES_DB="+cfg.PostgresDB,
		"POSTGRES_USER="+cfg.PostgresUser,
		"POSTGRES_PASSWORD="+cfg.PostgresPassword,
		"POSTGRES_PORT="+cfg.PostgresPort,
		"DATABASE_URL="+cfg.DatabaseURL,
	)

	// 1. Run `pavo sync`.
	syncCmd := exec.Command(binPath, "sync", "--tenant", tenantID, "--repo", filepath.Join(root, "persona-repo"))
	syncCmd.Dir = root
	syncCmd.Env = procEnv
	if out, err := syncCmd.CombinedOutput(); err != nil {
		t.Fatalf("pavo sync failed: %v\n%s", err, string(out))
	}

	// 2. Start `pavo serve` and `pavo worker`.
	procCtx, procCancel := context.WithCancel(context.Background())
	defer procCancel()

	serveCmd := exec.CommandContext(procCtx, binPath, "serve", "--tenant", tenantID, "--listen", listenAddr)
	serveCmd.Dir = root
	serveCmd.Env = procEnv
	var serveLogs bytes.Buffer
	serveCmd.Stderr = &serveLogs
	if err := serveCmd.Start(); err != nil {
		t.Fatalf("start pavo serve: %v", err)
	}
	t.Cleanup(func() {
		procCancel()
		_ = serveCmd.Wait()
	})

	workerCmd := exec.CommandContext(procCtx, binPath, "worker", "--tenant", tenantID)
	workerCmd.Dir = root
	workerCmd.Env = procEnv
	var workerLogs bytes.Buffer
	workerCmd.Stderr = &workerLogs
	if err := workerCmd.Start(); err != nil {
		t.Fatalf("start pavo worker: %v", err)
	}
	t.Cleanup(func() {
		procCancel()
		_ = workerCmd.Wait()
	})

	// Wait for /healthz.
	ready := false
	for range 40 {
		resp, err := http.Get("http://" + listenAddr + "/healthz")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				ready = true
				break
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !ready {
		t.Fatalf("pavo serve did not become healthy; stderr:\n%s", serveLogs.String())
	}

	// 3. Connect to real `pavo mcp-stdio --trust admin` subprocess via official MCP SDK client.
	stdioCmd := exec.Command(binPath, "mcp-stdio", "--trust", "admin", "--tenant", tenantID)
	stdioCmd.Dir = root
	stdioCmd.Env = procEnv
	client := mcp.NewClient(&mcp.Implementation{Name: "ec5-test-client", Version: "1.0"}, nil)
	session, err := client.Connect(context.Background(), &mcp.CommandTransport{Command: stdioCmd}, nil)
	if err != nil {
		t.Fatalf("connect pavo mcp-stdio: %v", err)
	}
	defer session.Close()

	// 3a. Write Fact A via `pavo mcp-stdio` record_insight.
	resA, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "record_insight",
		Arguments: map[string]any{
			"summary":            "项目核心代号是 Nebula-PG18",
			"scope_domain":       "work",
			"disclosure_channel": "explicit",
			"importance_score":   0.95,
		},
	})
	if err != nil || resA.IsError {
		t.Fatalf("mcp record_insight failed: err=%v res=%+v", err, resA)
	}

	// 3b. Read Fact A through `pavo serve` POST /internal/recall.
	recallBody, _ := json.Marshal(map[string]any{
		"query":  "查询 Nebula-PG18 项目的代号信息",
		"scopes": []string{"work"},
		"mode":   "work_engineering",
	})
	reqRecall, _ := http.NewRequest(http.MethodPost, "http://"+listenAddr+"/internal/recall", bytes.NewReader(recallBody))
	reqRecall.Header.Set("Content-Type", "application/json")
	resp1, err := http.DefaultClient.Do(reqRecall)
	if err != nil {
		t.Fatalf("internal recall Fact A failed: %v", err)
	}
	body1, _ := io.ReadAll(resp1.Body)
	resp1.Body.Close()
	if resp1.StatusCode != http.StatusOK || !strings.Contains(string(body1), "项目核心代号是 Nebula-PG18") {
		t.Fatalf("EC5 failed: Fact A written by mcp-stdio was not recalled via /internal/recall. status=%d body=%s", resp1.StatusCode, string(body1))
	}

	// 3c. Write Fact B via `pavo serve` POST /internal/ingest, let `pavo worker` extract it, then read via `pavo mcp-stdio`!
	ingestBody, _ := json.Marshal(map[string]any{
		"session_id":   "ec5-ingest-sess-2",
		"scope_domain": "work",
		"channel":      "test",
		"user_text":    "请记住：我们生产库选型是 AuroraVector18",
	})
	reqIngest, _ := http.NewRequest(http.MethodPost, "http://"+listenAddr+"/internal/ingest", bytes.NewReader(ingestBody))
	reqIngest.Header.Set("Content-Type", "application/json")
	resp2, err := http.DefaultClient.Do(reqIngest)
	if err != nil {
		t.Fatalf("internal ingest Fact B failed: %v", err)
	}
	body2, _ := io.ReadAll(resp2.Body)
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("internal ingest Fact B status=%d body=%s", resp2.StatusCode, string(body2))
	}

	// Poll `pavo mcp-stdio` recall_memory until worker extracts Fact B (max 8s).
	foundB := false
	for range 40 {
		resB, err := session.CallTool(context.Background(), &mcp.CallToolParams{
			Name: "recall_memory",
			Arguments: map[string]any{
				"query":  "AuroraVector18",
				"scopes": []string{"work"},
				"mode":   "work_engineering",
			},
		})
		if err == nil && !resB.IsError {
			raw, _ := json.Marshal(resB.StructuredContent)
			if strings.Contains(string(raw), "AuroraVector18") && len(resB.Content) >= 1 {
				if tc, ok := resB.Content[0].(*mcp.TextContent); ok && strings.Contains(tc.Text, "AuroraVector18") {
					foundB = true
					break
				}
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	if !foundB {
		t.Fatalf("EC5 failed: Fact B written via /internal/ingest and processed by pavo worker was not recalled via pavo mcp-stdio.\nworker stderr:\n%s", workerLogs.String())
	}

	// 4. Verify `pavo recall` CLI also sees Fact B.
	recallCmd := exec.Command(binPath, "recall", "--tenant", tenantID, "--mode", "work_engineering", "--scope", "work", "--json", "AuroraVector18")
	recallCmd.Dir = root
	recallCmd.Env = procEnv
	recallOut, err := recallCmd.CombinedOutput()
	if err != nil || !strings.Contains(string(recallOut), "AuroraVector18") {
		t.Fatalf("pavo recall CLI failed: err=%v out=%s", err, string(recallOut))
	}

	// 5. Verify `pavo forget --session` CLI cleans up session.
	forgetCmd := exec.Command(binPath, "forget", "--tenant", tenantID, "--session", "ec5-ingest-sess-2", "--json")
	forgetCmd.Dir = root
	forgetCmd.Env = procEnv
	forgetOut, err := forgetCmd.CombinedOutput()
	if err != nil || !strings.Contains(string(forgetOut), `"session_forgotten": true`) {
		t.Fatalf("pavo forget CLI failed: err=%v out=%s", err, string(forgetOut))
	}
}
