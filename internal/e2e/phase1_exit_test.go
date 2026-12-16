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
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vitacore/vitacore/internal/app"
	"github.com/vitacore/vitacore/internal/config"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/memory"
	"github.com/vitacore/vitacore/internal/persona"
	"github.com/vitacore/vitacore/internal/proxy"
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

func testConfig(t *testing.T, tenantID, upstreamURL string) config.Config {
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
	cfg.UpstreamOpenAIBaseURL = upstreamURL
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

func setupIsolatedApp(t *testing.T, upstreamURL string) (*app.App, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	tenantID := "test_e2e_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	cfg := testConfig(t, tenantID, upstreamURL)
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

func chatRequestJSON(model string, messages []map[string]string, stream bool) []byte {
	b, _ := json.Marshal(map[string]any{
		"model":    model,
		"messages": messages,
		"stream":   stream,
	})
	return b
}

func TestEC1_LatencyAndPGOutageDegradation(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"chatcmpl-1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"收到，一切正常。"},"finish_reason":"stop"}]}`)
	}))
	defer upstream.Close()

	application, tenantID := setupIsolatedApp(t, upstream.URL)
	proxySrv := httptest.NewServer(application.HTTPHandler())
	defer proxySrv.Close()

	// Measure 25 proxy requests and verify added overhead P95 <= 150ms.
	latencies := make([]time.Duration, 0, 25)
	for i := range 25 {
		reqBody := chatRequestJSON("gpt-5", []map[string]string{
			{"role": "user", "content": fmt.Sprintf("第 %d 轮延迟压测：检查系统状态。", i+1)},
		}, false)
		req, _ := http.NewRequest(http.MethodPost, proxySrv.URL+"/v1/chat/completions", bytes.NewReader(reqBody))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Session-Id", tenantID+"-ec1")
		req.Header.Set("X-Memory-Diagnostics", "true")

		start := time.Now()
		resp, err := http.DefaultClient.Do(req)
		elapsed := time.Since(start)
		if err != nil {
			t.Fatalf("proxy request %d failed: %v", i, err)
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
	t.Logf("EC1 Proxy P95 latency (including local mock upstream): %v", p95)
	if p95 > 150*time.Millisecond {
		t.Fatalf("EC1 failed: P95 latency %v exceeds 150ms", p95)
	}

	// Simulate PG outage (blackhole listener that accepts TCP and never responds) -> circuit breaker <= 200ms, HTTP 200.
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

	downCfg := testConfig(t, tenantID, upstream.URL)
	downCfg.DatabaseURL = fmt.Sprintf("postgres://pavo_app:invalid@%s/vitacore?sslmode=disable", blackholeLn.Addr().String())
	downPool, err := store.NewPool(context.Background(), downCfg.DatabaseURL)
	if err != nil {
		t.Fatalf("NewPool for outage test: %v", err)
	}
	defer downPool.Close()

	downRetriever := memory.NewPGTRetriever(downPool, nil, 200*time.Millisecond)
	downCompiler := persona.NewCompiler(nil, downCfg.PersonaRepoDir, tenantID)
	downHandler := proxy.NewHandler(proxy.Dependencies{
		Config:    downCfg,
		Compiler:  downCompiler,
		Retriever: downRetriever,
		Defense:   memory.Defense{},
	})
	downSrv := httptest.NewServer(downHandler.Routes())
	defer downSrv.Close()

	reqBody := chatRequestJSON("gpt-5", []map[string]string{
		{"role": "user", "content": "PG 故障时是否还能正常对话？"},
	}, false)
	req, _ := http.NewRequest(http.MethodPost, downSrv.URL+"/v1/chat/completions", bytes.NewReader(reqBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Memory-Diagnostics", "true")

	start := time.Now()
	resp, err := http.DefaultClient.Do(req)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("degraded proxy request failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected HTTP 200 during PG outage, got %d (%s)", resp.StatusCode, string(body))
	}
	if resp.Header.Get("X-VitaCore-Degraded") != "true" {
		t.Fatalf("expected X-VitaCore-Degraded=true, got %q", resp.Header.Get("X-VitaCore-Degraded"))
	}
	if !strings.Contains(string(body), "收到，一切正常") {
		t.Fatalf("expected upstream reply preserved, got %s", string(body))
	}
	t.Logf("EC1 PG-outage degraded response in %v", elapsed)
	if elapsed > 350*time.Millisecond {
		t.Fatalf("EC1 degradation took too long: %v", elapsed)
	}
}

func TestEC2_TwentyRoundMixedLanguageDedup(t *testing.T) {
	var round int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		round++
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"id":"chatcmpl-%d","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"第%d轮ACK：PostgreSQL 18 测试通过。"},"finish_reason":"stop"}]}`, round, round)
	}))
	defer upstream.Close()

	application, tenantID := setupIsolatedApp(t, upstream.URL)
	var ingestMu sync.Mutex
	var ingestCalls int
	ingestDone := make(chan struct{}, 30)
	h := proxy.NewHandler(proxy.Dependencies{
		Config:    application.Cfg,
		Compiler:  application.Persona,
		Retriever: application.Memory,
		Ingestor:  application.Memory,
		Defense:   application.Defense,
		OnIngestDone: func() {
			ingestMu.Lock()
			ingestCalls++
			ingestMu.Unlock()
			ingestDone <- struct{}{}
		},
	})
	proxySrv := httptest.NewServer(h.Routes())
	defer proxySrv.Close()

	sessionID := "ec2-bilingual-20rounds"
	history := make([]map[string]string, 0, 40)
	for i := 1; i <= 20; i++ {
		history = append(history, map[string]string{
			"role":    "user",
			"content": fmt.Sprintf("第%d轮对话：测试 VitaCore PG18 与 Go 1.26 中文去重逻辑 #%d。", i, i),
		})
		req, _ := http.NewRequest(http.MethodPost, proxySrv.URL+"/v1/chat/completions", bytes.NewReader(chatRequestJSON("deepseek-chat", history, false)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Session-Id", sessionID)
		req.Header.Set("X-Memory-Scope", "work")

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("round %d request failed: %v", i, err)
		}
		_, _ = io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("round %d status %d", i, resp.StatusCode)
		}

		select {
		case <-ingestDone:
		case <-time.After(3 * time.Second):
			t.Fatalf("round %d ingestion timed out", i)
		}

		history = append(history, map[string]string{
			"role":    "assistant",
			"content": fmt.Sprintf("第%d轮ACK：PostgreSQL 18 测试通过。", i),
		})
	}

	var turnCount int
	if err := application.Pool.QueryRow(context.Background(),
		`SELECT COUNT(*) FROM conversation_turns WHERE tenant_id = $1 AND session_id = $2 AND erased_at IS NULL`,
		tenantID, sessionID).Scan(&turnCount); err != nil {
		t.Fatalf("count turns: %v", err)
	}
	if turnCount != 40 {
		t.Fatalf("EC2 failed: expected exactly 40 deduplicated turns across 20 cumulative rounds, got %d", turnCount)
	}

	var distinctHashes int
	if err := application.Pool.QueryRow(context.Background(),
		`SELECT COUNT(DISTINCT turn_chain_hash) FROM conversation_turns WHERE tenant_id = $1 AND session_id = $2`,
		tenantID, sessionID).Scan(&distinctHashes); err != nil {
		t.Fatalf("count distinct hashes: %v", err)
	}
	if distinctHashes != 40 {
		t.Fatalf("EC2 failed: expected 40 distinct Chinese chain hashes, got %d", distinctHashes)
	}
}

func TestEC3_MemoryBypassMode(t *testing.T) {
	var mu sync.Mutex
	var upstreamBodies []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		upstreamBodies = append(upstreamBodies, string(b))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"bypass-1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
	}))
	defer upstream.Close()

	application, tenantID := setupIsolatedApp(t, upstream.URL)
	// Seed a fact to ensure bypass does NOT inject it either.
	if _, err := application.Memory.RecordInsight(context.Background(), core.InsightInput{
		TenantID: tenantID, ScopeDomain: "general", Summary: "秘密测试事实 BypassCheck", TrustTier: core.TrustUserExplicit,
	}); err != nil {
		t.Fatalf("seed insight: %v", err)
	}

	proxySrv := httptest.NewServer(application.HTTPHandler())
	defer proxySrv.Close()

	for i := range 5 {
		req, _ := http.NewRequest(http.MethodPost, proxySrv.URL+"/v1/chat/completions", bytes.NewReader(chatRequestJSON("gpt-5", []map[string]string{
			{"role": "user", "content": fmt.Sprintf("BypassCheck 无痕第 %d 轮", i+1)},
		}, false)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Memory-Bypass", "true")
		req.Header.Set("X-Session-Id", "ec3-bypass-sess")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("bypass req %d: %v", i, err)
		}
		_, _ = io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("bypass status %d", resp.StatusCode)
		}
	}

	time.Sleep(100 * time.Millisecond)

	mu.Lock()
	defer mu.Unlock()
	for idx, body := range upstreamBodies {
		if strings.Contains(body, "<vitacore_ephemeral") || strings.Contains(body, "秘密测试事实") {
			t.Fatalf("EC3 failed: bypass round %d injected ephemeral/memory content: %s", idx, body)
		}
	}

	var turns, jobs int
	_ = application.Pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM conversation_turns WHERE tenant_id = $1`, tenantID).Scan(&turns)
	_ = application.Pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM memory_jobs WHERE tenant_id = $1`, tenantID).Scan(&jobs)
	if turns != 0 || jobs != 0 {
		t.Fatalf("EC3 failed: expected 0 turns and 0 jobs in bypass mode, got turns=%d jobs=%d", turns, jobs)
	}
}

func TestEC4_MemDriftWorkModeIsolation(t *testing.T) {
	application, tenantID := setupIsolatedApp(t, "http://127.0.0.1:1")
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
	cfg := testConfig(t, "bootstrap", "http://127.0.0.1:1")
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

	// Mock upstream capturing injected prompt payloads.
	var mu sync.Mutex
	var captured []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		captured = append(captured, string(b))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"ec5-1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"已记下你的架构偏好。"},"finish_reason":"stop"}]}`)
	}))
	defer upstream.Close()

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
		"PAVO_UPSTREAM_OPENAI_BASE_URL="+upstream.URL,
		"PAVO_MEMORY_API_KEY=",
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

	// 3. Connect to real `pavo mcp-stdio --trust admin` subprocess via official MCP SDK client
	// to verify explicit user-approved insight sharing with `pavo serve` proxy.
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

	// 3b. Read Fact A through `pavo serve` OpenAI proxy!
	reqProxy1, _ := http.NewRequest(http.MethodPost, "http://"+listenAddr+"/v1/chat/completions", bytes.NewReader(chatRequestJSON("gpt-5", []map[string]string{
		{"role": "user", "content": "查询 Nebula-PG18 项目的代号信息"},
	}, false)))
	reqProxy1.Header.Set("Content-Type", "application/json")
	reqProxy1.Header.Set("X-Session-Id", "ec5-proxy-sess-1")
	reqProxy1.Header.Set("X-Memory-Scope", "work")
	reqProxy1.Header.Set("X-Persona-Mode", "work_engineering")
	resp1, err := http.DefaultClient.Do(reqProxy1)
	if err != nil {
		t.Fatalf("proxy read Fact A failed: %v", err)
	}
	_, _ = io.ReadAll(resp1.Body)
	resp1.Body.Close()

	mu.Lock()
	firstCaptured := ""
	if len(captured) > 0 {
		firstCaptured = captured[0]
	}
	mu.Unlock()
	if !strings.Contains(firstCaptured, "项目核心代号是 Nebula-PG18") {
		t.Fatalf("EC5 failed: Fact A written by mcp-stdio was not injected by pavo serve proxy. captured=%s", firstCaptured)
	}

	// 3c. Write Fact B via `pavo serve` OpenAI proxy, let `pavo worker` extract it, then read via `pavo mcp-stdio`!
	reqProxy2, _ := http.NewRequest(http.MethodPost, "http://"+listenAddr+"/v1/chat/completions", bytes.NewReader(chatRequestJSON("gpt-5", []map[string]string{
		{"role": "user", "content": "请记住：我们生产库选型是 AuroraVector18"},
	}, false)))
	reqProxy2.Header.Set("Content-Type", "application/json")
	reqProxy2.Header.Set("X-Session-Id", "ec5-proxy-sess-2")
	reqProxy2.Header.Set("X-Memory-Scope", "work")
	reqProxy2.Header.Set("X-Persona-Mode", "work_engineering")
	resp2, err := http.DefaultClient.Do(reqProxy2)
	if err != nil {
		t.Fatalf("proxy write Fact B failed: %v", err)
	}
	_, _ = io.ReadAll(resp2.Body)
	resp2.Body.Close()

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
		t.Fatalf("EC5 failed: Fact B written via pavo serve and processed by pavo worker was not recalled via pavo mcp-stdio.\nworker stderr:\n%s", workerLogs.String())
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
	forgetCmd := exec.Command(binPath, "forget", "--tenant", tenantID, "--session", "ec5-proxy-sess-2", "--json")
	forgetCmd.Dir = root
	forgetCmd.Env = procEnv
	forgetOut, err := forgetCmd.CombinedOutput()
	if err != nil || !strings.Contains(string(forgetOut), `"session_forgotten": true`) {
		t.Fatalf("pavo forget CLI failed: err=%v out=%s", err, string(forgetOut))
	}
}
