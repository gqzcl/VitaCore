package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/vitacore/vitacore/internal/config"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/memory"
	"github.com/vitacore/vitacore/internal/store"
)

func backgroundFixture(t *testing.T) *App {
	t.Helper()
	url := os.Getenv("PAVO_MEMORY_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("requires a migrated test database")
	}
	tenant := "test_bg_" + uuid.NewString()
	a, err := New(t.Context(), config.Config{DatabaseURL: url, TenantID: tenant, PersonaRepoDir: copyPersonaFixture(t), AdminAPIKey: "fixture", DefaultMode: "casual_chat"}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		defer a.Close()
		if _, err := a.Pool.Exec(context.Background(), "DELETE FROM runtime_settings WHERE tenant_id=$1", tenant); err != nil {
			t.Error(err)
		}
		if err := store.CleanupTenantForTest(context.Background(), a.Pool, tenant); err != nil {
			t.Error(err)
		}
	})
	if _, err := a.Persona.SyncFromGit(t.Context(), a.Cfg.PersonaRepoDir); err != nil {
		t.Fatal(err)
	}
	for _, scope := range []string{"work", "project", "personal_life"} {
		_, err := a.Memory.RecordInsight(t.Context(), core.InsightInput{TenantID: tenant, SessionID: "old-" + scope, ScopeDomain: scope, ThematicScope: "Atlas", Summary: "Atlas 的旧版导出方案采用分片写入，标记 OLD-" + scope + "。", DisclosureChannel: core.ChannelExplicit, MentionPolicy: "proactive_ok", TrustTier: core.TrustAssistantDerived, ImportanceScore: 0.85})
		if err != nil {
			t.Fatal(err)
		}
	}
	return a
}

const atlasTurn = "Atlas 项目我们已经完成了导出格式迁移。今后都用增量快照替代全量导出，失败时保留旧快照，验证通过后再切换。"

func runBackgroundJobs(t *testing.T, a *App) string {
	t.Helper()
	ctx := t.Context()
	start := time.Now()
	turn := core.TurnIngestRecord{TenantID: a.Cfg.TenantID, SessionID: "new", ScopeDomain: "work", Channel: "codex", Role: "user", RawContent: atlasTurn, TrustTier: core.TrustAssistantDerived}
	if n, err := a.Memory.IngestTurnsAtomic(ctx, []core.TurnIngestRecord{turn}, "extract_turns"); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if ok, err := a.Worker.ProcessOnce(ctx); !ok || err != nil {
		t.Fatal(ok, err)
	}
	var method, kind string
	if err := a.Pool.QueryRow(ctx, "SELECT payload#>>'{routing,method}',payload#>>'{routing,kind}' FROM memory_jobs WHERE tenant_id=$1 AND status='completed'", a.Cfg.TenantID).Scan(&method, &kind); err != nil || method != "llm" || kind == "skip" {
		t.Fatal(method, kind, err)
	}
	run, err := a.Dream.RunDry(ctx, a.Cfg.TenantID, start, time.Now().Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	return run
}

func TestBackgroundWorkerAndREM(t *testing.T) {
	a := backgroundFixture(t)
	ctx := t.Context()
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Messages []struct{ Content string } }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Messages) != 2 {
			t.Error("bad request")
			return
		}
		system, user := body.Messages[0].Content, body.Messages[1].Content
		var result string
		if strings.Contains(system, "human dream review") {
			if strings.Contains(user, "Atlas") || strings.Contains(user, "vitacore_ephemeral") {
				t.Error("diary leaked source material")
			}
			result = "Review pending."
		} else {
			calls.Add(1)
			if !strings.Contains(system, "L0 人格") || strings.Contains(system, "OLD-") || !strings.Contains(user, "<vitacore_ephemeral") || !strings.Contains(user, "OLD-work") || strings.Contains(user, "OLD-project") || strings.Contains(user, "OLD-personal_life") {
				t.Errorf("missing or unsafe context: %s", user)
			}
			switch {
			case strings.Contains(system, "Dream REM"):
				result = `{"models":[{"topic_slug":"atlas","title":"Atlas 导出","points":["改为增量快照","失败保留旧快照"],"source_refs":["T1"],"evidence_quotes":["用增量快照替代全量导出","OLD-work"]},{"topic_slug":"fabricated","title":"历史重放","points":["旧记录"],"source_refs":["T1"],"evidence_quotes":["OLD-work"]}]}`
			case strings.Contains(system, "current_answer"):
				result = `{"kind":"skip"}`
			default:
				result = `{"kind":"event","summary":"Atlas 项目完成了导出格式迁移，失败保留旧快照。","one_sentence_sum":"Atlas 已完成迁移","importance":0.7,"arousal":0.1,"facts":[]}`
			}
		}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": result}}}})
	}))
	defer server.Close()
	e := a.Extractor.(*runtimeExtractor)
	if err := e.save(ctx, extractionSettings{true, server.URL, "deepseek-flash", "fixture"}); err != nil {
		t.Fatal(err)
	}
	run := runBackgroundJobs(t, a)
	if _, err := e.ReviewOutcome(ctx, memory.OutcomeInput{Tenant: a.Cfg.TenantID, Scope: "work", Request: "Atlas", Answer: "Atlas 已完成迁移。"}); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 3 {
		t.Fatalf("unexpected model requests: %d", calls.Load())
	}
	var count int
	var quotes string
	if err := a.Pool.QueryRow(ctx, "SELECT count(*),coalesce(string_agg(evidence_quotes::text,','),'') FROM dream_proposals WHERE dream_run_id=$1 AND decision='pending' AND action_type='upsert_mental_model'", run).Scan(&count, &quotes); err != nil || count != 1 || strings.Contains(quotes, "OLD-") {
		t.Fatal(count, quotes, err)
	}
	if err := a.Pool.QueryRow(ctx, "SELECT count(*) FROM memory_episodes WHERE tenant_id=$1 AND recall_count>0", a.Cfg.TenantID).Scan(&count); err != nil || count != 0 {
		t.Fatal("background reinforced episodes", count, err)
	}

	req := memory.BackgroundRequest{Tenant: a.Cfg.TenantID, Scope: "personal_life", Query: "Atlas"}
	if _, err := e.read(ctx, req); err != nil {
		t.Fatal(err)
	}
	e.cfg.ForceWorkMode = true
	if _, err := e.read(ctx, req); err == nil {
		t.Fatal("forced work mode allowed private scope")
	}
	e.cfg.ForceWorkMode = false
	other := req
	other.Tenant = "other"
	if _, err := e.read(ctx, other); err == nil {
		t.Fatal("cross-tenant read")
	}
	if err := a.MCPHTTP.SetRuntimeDefaultMode(ctx, core.ModeWorkEngineering); err != nil {
		t.Fatal(err)
	}
	if _, err := e.read(ctx, req); err == nil {
		t.Fatal("worker missed a change to work mode")
	}
	req.Scope = "work"
	if err := a.MCPHTTP.SetRuntimeDefaultMode(ctx, core.ModeIncognito); err != nil {
		t.Fatal(err)
	}
	if _, err := e.read(ctx, req); err == nil {
		t.Fatal("incognito read")
	}
}
