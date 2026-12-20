package memory

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/store"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

func TestChineseChainHashes(t *testing.T) {
	var defense Defense
	seen := make(map[string]bool)
	for _, a := range "甲乙丙丁戊己庚辛壬癸" {
		for _, b := range "春夏秋冬风雨山海云雪" {
			raw := fmt.Sprintf("甲：前缀，好像只差一点。%c%c！", a, b)
			turn, err := defense.SanitizeTurn(t.Context(), raw, "genesis", core.SanitizedTurn{Role: "user"})
			if err != nil || turn.CleanContent != raw || seen[turn.TurnChainHash] {
				t.Fatalf("unexpected sanitized turn for %q: %+v, %v", raw, turn, err)
			}
			seen[turn.TurnChainHash] = true
		}
	}
	if len(seen) != 100 {
		t.Fatalf("got %d unique hashes, want 100", len(seen))
	}
	if defense.ComputeChainHash("genesis", "user", "枫丹e\u0301") != defense.ComputeChainHash("genesis", "user", "枫丹é") {
		t.Fatal("canonically equivalent UTF-8 must produce the same hash")
	}
}

func TestDefenseRedactsSecrets(t *testing.T) {
	// Repeated characters create synthetic fixtures that cannot rely on entropy detection.
	suffix := strings.Repeat("a", 36)
	tests := []struct{ name, input string }{
		{"openai", "sk-" + suffix}, {"openai_project", "sk-proj-" + suffix},
		{"openai_svcacct", "sk-svcacct-" + suffix}, {"anthropic", "sk-ant-" + suffix},
		{"aws_access", "AKIA" + strings.Repeat("A", 16)}, {"aws_temporary", "ASIA" + strings.Repeat("A", 16)},
		{"aws_secret", "aws_secret_access_key=" + strings.Repeat("a", 40)},
		{"github_personal", "ghp_" + suffix}, {"github_oauth", "gho_" + suffix},
		{"github_server", "ghs_" + suffix}, {"github_user", "ghu_" + suffix},
		{"github_fine_grained", "github_pat_" + suffix}, {"gitlab", "glpat-" + suffix},
		{"slack_bot", "xoxb-" + suffix}, {"slack_user", "xoxp-" + suffix},
		{"stripe_secret", "sk_live_" + suffix}, {"stripe_restricted", "rk_live_" + suffix},
		{"google", "AIza" + strings.Repeat("a", 35)},
		{"jwt", "eyJaaaa.eyJbbbb.cccc"}, {"pem", "-----BEGIN RSA PRIVATE KEY-----\nmock-body\n-----END RSA PRIVATE KEY-----"},
		{"postgres", "postgresql://demo:fixture@localhost/db"}, {"mysql", "mysql://demo:fixture@localhost/db"},
		{"redis", "redis://:fixture@localhost/0"}, {"mongodb", "mongodb+srv://demo:fixture@cluster.example/db"},
		{"huggingface", "hf_" + suffix},
		{"telegram", strings.Repeat("1", 9) + ":" + suffix}, {"twilio", "SK" + strings.Repeat("a", 32)},
		{"sendgrid", "SG." + suffix + "." + suffix},
	}
	var defense Defense
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := "中文开头 " + tt.input + " 中文末尾"
			got, count := defense.RedactSecrets(input)
			if want := "中文开头 " + redactedSecret + " 中文末尾"; got != want || count != 1 {
				t.Fatalf("got %q and count %d, want %q and 1", got, count, want)
			}
		})
	}
	if got, count := defense.RedactSecrets("Bearer sk-" + suffix); got != "Bearer "+redactedSecret || count != 1 {
		t.Fatalf("bearer high-confidence secret = %q, %d", got, count)
	}
	for _, input := range []string{
		"密码轮换安排在北京的办公室，星期三上午十点开始。",
		"https://github.com/gqzcl/VitaCore-Mobile",
		"http://127.0.0.1:8080/internal/masks/context",
		"/usr/share/kata-containers/vmlinuz-5.10.0-182.0.0.95.oe2203sp3.x86_64",
		"/usr/share/edk2/ovmf/OVMF_CODE.fd",
		"/Users/gqzcl/Code/VitaCore-Mobile",
		"x9AvZ1-p7KLq2_Ft5Ha0Bm6GwR3",
		"api_key=fixture",
		"token=fixture",
		`"password": "mock value"`,
		"token: string",
		"max_token: 4096",
		"secret: 见密匣",
		"api_key=$PAVO_API_KEY",
		"Bearer token",
		"Bearer auth",
		"Authorization: Bearer <token>",
		"task-2026-12-20-deployment-check",
		"disk-virtio-blk-controller",
		"mask-personal-life-config",
		"my-sk-1234567890abcdef123456",
		"TASK0123456789abcdef0123456789abcdef",
		"arn:aws:iam::123456789012:policy_123456789012345678901234567890",
		"postgres://$(POSTGRES_USER):$(POSTGRES_PASSWORD)@127.0.0.1:5432/vitacore",
		"postgres://user:<password>@localhost/db",
	} {
		if clean, count := defense.RedactSecrets(input); clean != input || count != 0 {
			t.Fatalf("non-secret input changed: %q -> %q (count=%d)", input, clean, count)
		}
	}
	if _, count := defense.RedactSecrets("ghp_" + suffix + " AIza" + strings.Repeat("a", 35)); count != 2 {
		t.Fatalf("count for adjacent credentials = %d, want 2", count)
	}
}

func TestDefenseStripsInvisibleAndEphemeral(t *testing.T) {
	var defense Defense
	raw := "前\U000E0020\u200b\u202e\u2066\ufeff<![CDATA[中]]>" +
		`<vitacore_ephemeral kind=">">hidden<vitacore_ephemeral>nested</vitacore_ephemeral>hidden</vitacore_ephemeral>` +
		"后<vitacore_\u200bephemeral>obfuscated</vitacore_ephemeral>末"
	turn, err := defense.SanitizeTurn(t.Context(), raw, "genesis", core.SanitizedTurn{
		Role: "user", ReasoningText: "ghp_" + strings.Repeat("a", 24),
	})
	if err != nil || turn.CleanContent != "前中后末" || turn.ReasoningText != redactedSecret || turn.RedactedSecrets != 1 {
		t.Fatalf("unexpected sanitized turn: %+v, %v", turn, err)
	}
	if got := defense.StripEphemeralBlocks("keep<vitacore_ephemeral data='x'>discard"); got != "keep" {
		t.Fatalf("unclosed ephemeral block leaked: %q", got)
	}
}

func TestAMACFilter(t *testing.T) {
	for _, tt := range []struct {
		text string
		want bool
	}{
		{"你好", false}, {"ok", false}, {"谢谢！收到。好的。", false}, {"Hi. Hello. Thanks.", false}, {"哈哈哈哈哈哈哈哈哈哈", false},
		{"我住在上海", true}, {"I use Go", true}, {"明天九点进行项目发布", true},
	} {
		t.Run(tt.text, func(t *testing.T) {
			if got := AMACFilter([]sqlcgen.ConversationTurn{{Role: "user", CleanContent: tt.text}}); got != tt.want {
				t.Fatalf("AMACFilter = %t, want %t", got, tt.want)
			}
		})
	}
	if AMACFilter([]sqlcgen.ConversationTurn{{Role: "user", SessionKind: "cron", CleanContent: "我住在上海"}}) {
		t.Fatal("cron turns must not enter automated extraction")
	}
}

func TestRuleBasedExtractor(t *testing.T) {
	turns := []sqlcgen.ConversationTurn{
		{Role: "assistant", CleanContent: "I live in an assistant example"},
		{Role: "user", CleanContent: "你好！我住在上海。我在枫丹剧院工作。我使用Go。我喜欢清晰的文档。"},
		{Role: "user", CleanContent: "I live in Denver\nI work at a theatre\nI use PostgreSQL 18\nRemember that Friday is the release date\n记住：周末演出\nghp_fixtureaaaaaaaaaaaaaaaaaaaa"},
	}
	out, err := (RuleBasedExtractor{}).Extract(t.Context(), turns)
	if err != nil || len(out.Facts) != 9 || out.OneSentenceSum != "我住在上海" || out.Importance <= 0 || out.Arousal <= 0 ||
		strings.Contains(out.Summary, "fixture") || strings.Contains(out.Summary, "你好") {
		t.Fatalf("unexpected extraction: %+v, %v", out, err)
	}
	if got := out.Facts[1]; got.Predicate != "works_at" || got.Object != "枫丹剧院" {
		t.Fatalf("incorrect workplace fact: %+v", got)
	}
	got, err := NewLLMExtractor("http://unused.invalid", "", "").Extract(t.Context(), turns)
	if err != nil || got.Summary != out.Summary || len(got.Facts) != len(out.Facts) {
		t.Fatalf("extractor without API key did not fall back: %+v, %v", got, err)
	}
}

func TestRecallCircuitBreaker(t *testing.T) {
	cfg, err := pgxpool.ParseConfig("postgres://probe@127.0.0.1:1/probe?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	for _, tt := range []struct {
		name    string
		timeout time.Duration
		cancel  bool
	}{
		{"unreachable", 200 * time.Millisecond, false}, {"cancelled", 200 * time.Millisecond, true}, {"tiny", time.Nanosecond, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tt.cancel {
				cancel()
			}
			start := time.Now()
			packet, err := NewPGTRetriever(pool, nil, tt.timeout).Recall(ctx, core.RecallRequest{QueryText: "test"})
			if err != nil || !packet.Degraded || packet.OmittedDiagnostics["degraded_timeout_or_db"] != 1 {
				t.Fatalf("expected degraded recall, got %+v, %v", packet, err)
			}
			if elapsed := time.Since(start); elapsed > 250*time.Millisecond {
				t.Fatalf("recall exceeded deadline with scheduler allowance: %v", elapsed)
			}
		})
	}
	packet, err := NewPGTRetriever(nil, nil, time.Nanosecond).Recall(t.Context(), core.RecallRequest{ActiveMode: core.ModeIncognito})
	if err != nil || packet.Degraded || packet.LatencyMS != 0 {
		t.Fatalf("incognito did not bypass recall: %+v, %v", packet, err)
	}
}

func TestRecallWaitsOnlyForDeadline(t *testing.T) {
	cfg, err := pgxpool.ParseConfig("postgres://probe@127.0.0.1:1/probe?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	cfg.BeforeConnect = func(ctx context.Context, _ *pgx.ConnConfig) error {
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-release:
			return errors.New("end of simulated stalled connection")
		}
	}
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	t.Cleanup(func() { close(release) })
	start := time.Now()
	packet, err := NewPGTRetriever(pool, nil, 0).Recall(t.Context(), core.RecallRequest{QueryText: "test"})
	elapsed := time.Since(start)
	select {
	case <-started:
	default:
		t.Fatal("connection did not enter the simulated stall")
	}
	if err != nil || !packet.Degraded || elapsed < 180*time.Millisecond || elapsed > 300*time.Millisecond {
		t.Fatalf("stalled recall returned in %v with %+v, %v", elapsed, packet, err)
	}
}

func integrationMemory(t *testing.T) (*pgxpool.Pool, *Service, string) {
	t.Helper()
	// Supply a migrated, dedicated PG18 test database. The worker claims from its database-wide queue.
	url := os.Getenv("PAVO_MEMORY_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("PAVO_MEMORY_TEST_DATABASE_URL is unset (requires a migrated, dedicated PG18 test database)")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	pool, err := store.NewPool(ctx, url)
	if err != nil {
		t.Fatal("cannot create PG18 test pool")
	}
	t.Cleanup(pool.Close)
	if err := pool.Ping(ctx); err != nil {
		t.Fatalf("cannot connect to PG18 test database: %v", err)
	}
	tenant := "test_mem_" + uuid.NewString()
	service := NewService(pool, nil, tenant)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		// Wait for active best-effort audit writes before removing the tenant.
		for range cap(service.audit) {
			select {
			case service.audit <- struct{}{}:
			case <-ctx.Done():
				t.Error("retrieval audit did not drain")
				return
			}
		}
		if err := store.CleanupTenantForTest(ctx, pool, tenant); err != nil {
			t.Errorf("cleanup test tenant: %v", err)
		}
	})
	return pool, service, tenant
}

func requireInsight(t *testing.T, svc *Service, in core.InsightInput) core.InsightResult {
	t.Helper()
	got, err := svc.RecordInsight(t.Context(), in)
	if err != nil {
		t.Fatalf("RecordInsight: %v", err)
	}
	return got
}

func TestMemoryDBMemDriftAndTrust(t *testing.T) {
	pool, svc, tenant := integrationMemory(t)
	ctx := t.Context()
	work := requireInsight(t, svc, core.InsightInput{ScopeDomain: "work", Summary: "发布计划：工作相关", TrustTier: core.TrustUserExplicit})
	personal := requireInsight(t, svc, core.InsightInput{ScopeDomain: "personal_life", Summary: "发布计划：私人日记", TrustTier: core.TrustUserExplicit})
	untrusted := requireInsight(t, svc, core.InsightInput{ScopeDomain: "work", Summary: "发布计划：外部工具", TrustTier: core.TrustExternalUntrusted})
	var state string
	if err := pool.QueryRow(ctx, "SELECT trust_state::text FROM memory_episodes WHERE tenant_id = $1 AND episode_id = $2", tenant, untrusted.EpisodeID).Scan(&state); err != nil ||
		state != "quarantined" || untrusted.TrustState != "quarantined" {
		t.Fatalf("unexpected trust state %q, result %+v, error %v", state, untrusted, err)
	}
	packet, err := svc.Recall(ctx, core.RecallRequest{QueryText: "发布计划", AllowedScopes: []string{"personal_life", "work"}, ActiveMode: core.ModeWorkEngineering})
	if err != nil || packet.Degraded {
		t.Fatalf("recall failed: %+v, %v", packet, err)
	}
	foundWork := false
	for _, bucket := range [][]core.MemoryItem{packet.ExplicitFacts, packet.SubconsciousHints, packet.GraveyardWarnings} {
		for _, item := range bucket {
			if item.ScopeDomain == "personal_life" || item.ID == personal.EpisodeID || item.ID == untrusted.EpisodeID {
				t.Fatalf("recall leaked %v", item)
			}
			foundWork = foundWork || item.ID == work.EpisodeID
		}
	}
	if !foundWork {
		t.Fatalf("work episode missing: %+v", packet)
	}
}

func TestMemoryDBIngestWorkerAndForget(t *testing.T) {
	pool, svc, tenant := integrationMemory(t)
	ctx := t.Context()
	workers := NewWorkerForTenant(pool, RuleBasedExtractor{}, nil, tenant)
	batch := []core.TurnIngestRecord{{SessionID: "session1", ScopeDomain: "work", Role: "user", RawContent: "我使用PostgreSQL 18", TrustTier: core.TrustUserExplicit}}
	if n, err := svc.IngestTurnsAtomic(ctx, batch, "extract"); n != 1 || err != nil {
		t.Fatalf("first ingest = %d, %v", n, err)
	}
	if n, err := svc.IngestTurnsAtomic(ctx, batch, "extract"); n != 0 || err != nil {
		t.Fatalf("retried ingest = %d, %v", n, err)
	}
	if processed, err := workers.ProcessOnce(ctx); !processed || err != nil {
		t.Fatalf("worker result = %t, %v", processed, err)
	}
	var summary, turnSummary, edgeState string
	if err := pool.QueryRow(ctx, `SELECT e.summary_text, t.one_sentence_sum, g.trust_state::text
		FROM memory_episodes e JOIN conversation_turns t ON t.turn_id = ANY(e.source_turn_ids)
		JOIN kg_edges g ON g.tenant_id = e.tenant_id AND g.source_turn_ids = e.source_turn_ids
		WHERE e.tenant_id = $1`, tenant).Scan(&summary, &turnSummary, &edgeState); err != nil ||
		summary != batch[0].RawContent || turnSummary != summary || edgeState != "verified" {
		t.Fatalf("worker output = %q, %q, %q, %v", summary, turnSummary, edgeState, err)
	}
	forgot, err := svc.Forget(ctx, core.ForgetRequest{ScopeDomain: "work", Claim: "PostgreSQL 18"})
	if err != nil || forgot.EpisodesForgotten != 1 || forgot.EdgesRejected != 1 || forgot.TombstoneID == "" {
		t.Fatalf("forget claim = %+v, %v", forgot, err)
	}
	if got := requireInsight(t, svc, core.InsightInput{ScopeDomain: "work", Summary: "我使用PostgreSQL 18"}); !got.BlockedByTombstone || got.EpisodeID != "" {
		t.Fatalf("claim resurfaced through RecordInsight: %+v", got)
	}
	newSession := []core.TurnIngestRecord{{SessionID: "replay", ScopeDomain: "work", Role: "user", RawContent: batch[0].RawContent}}
	if n, err := svc.IngestTurnsAtomic(ctx, newSession, "extract"); n != 1 || err != nil {
		t.Fatalf("new session ingest = %d, %v", n, err)
	}
	if processed, err := workers.ProcessOnce(ctx); !processed || err != nil {
		t.Fatalf("worker replay = %t, %v", processed, err)
	}
	var active int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM memory_episodes WHERE tenant_id = $1 AND lifecycle_state = 'active'", tenant).Scan(&active); err != nil || active != 0 {
		t.Fatalf("claim resurfaced through worker: count %d, %v", active, err)
	}
	requireInsight(t, svc, core.InsightInput{SessionID: "session1", ScopeDomain: "work", Summary: "我住在上海",
		SubjectEntity: "User", Predicate: "lives_in", ObjectValue: "上海"})
	pending := []core.TurnIngestRecord{{SessionID: "session1", ScopeDomain: "work", Role: "user", RawContent: "我喜欢清晰的文档"}}
	if n, err := svc.IngestTurnsAtomic(ctx, pending, "extract"); n != 1 || err != nil {
		t.Fatalf("pending ingest = %d, %v", n, err)
	}
	forgot, err = svc.Forget(ctx, core.ForgetRequest{SessionID: "session1"})
	if err != nil || !forgot.SessionForgotten || forgot.TurnsErased != 2 || forgot.JobsCancelled != 1 || forgot.EpisodesForgotten != 1 || forgot.EdgesRejected != 1 {
		t.Fatalf("session forget = %+v, %v", forgot, err)
	}
	if n, err := svc.IngestTurnsAtomic(ctx, pending, "extract"); n != 0 || err != nil {
		t.Fatalf("forgotten session ingest = %d, %v", n, err)
	}
	var erased string
	err = pool.QueryRow(ctx, "SELECT clean_content FROM conversation_turns WHERE tenant_id = $1 AND session_id = 'session1' AND erased_at IS NULL", tenant).Scan(&erased)
	if !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("session still has unerased turns: %q, %v", erased, err)
	}
}
