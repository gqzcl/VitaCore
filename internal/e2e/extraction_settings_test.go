package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/vitacore/vitacore/internal/app"
	"github.com/vitacore/vitacore/internal/core"
)

func TestExtractionSettingsAcrossProcesses(t *testing.T) {
	a, tenant := setupIsolatedApp(t, "")
	ctx := t.Context()
	cfg := a.Cfg
	cfg.AdminAPIKey = "test-administrator-credential"
	cfg.MemoryAPIKey = "test-agent"
	cfg.ExtractionAPIKey = ""
	cfg.ExtractionModel = "example-model"
	a.Cfg = cfg
	defer func() {
		if _, err := a.Pool.Exec(context.Background(), "DELETE FROM runtime_settings WHERE tenant_id=$1 AND setting_key='extraction.v1'", tenant); err != nil {
			t.Error(err)
		}
	}()
	// A second pool and worker initialized before the first configuration change.
	independent, err := app.New(ctx, cfg, app.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer independent.Close()
	var calls atomic.Int32
	var broken atomic.Bool
	const secret = "test-extraction-only"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var body struct {
			Model    string `json:"model"`
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
			Thinking struct {
				Type string `json:"type"`
			} `json:"thinking"`
		}
		if r.Header.Get("Authorization") != "Bearer "+secret || r.URL.Path != "/v1/chat/completions" || json.NewDecoder(r.Body).Decode(&body) != nil || body.Thinking.Type != "disabled" || body.Model != "deepseek-flash" || len(body.Messages) != 2 {
			t.Error("wrong extraction request")
			w.WriteHeader(400)
			return
		}
		if calls.Load() == 1 && !strings.Contains(body.Messages[1].Content, "蓝色标签") {
			t.Error("probe did not use sample")
		}
		if broken.Load() {
			fmt.Fprint(w, `{"choices":[{"message":{"content":"{}"}}]}`)
			return
		}
		fmt.Fprint(w, `{"choices":[{"message":{"content":"{\"summary\":\"模型已处理\",\"one_sentence_sum\":\"样例\",\"importance\":0.6,\"arousal\":0.2,\"facts\":[]}"}}]}`)
	}))
	defer upstream.Close()
	api := a.HTTPHandler()
	call := func(method, suffix, auth string, data any, want int) string {
		t.Helper()
		raw, _ := json.Marshal(data)
		req := httptest.NewRequest(method, "/admin/api/extraction"+suffix, bytes.NewReader(raw))
		if auth != "" {
			req.Header.Set("X-Admin-Api-Key", auth)
		}
		req.Header.Set("Content-Type", "application/json")
		res := httptest.NewRecorder()
		api.ServeHTTP(res, req)
		if res.Code != want || strings.Contains(res.Body.String(), secret) || strings.Contains(res.Body.String(), "api_key") {
			t.Fatalf("unsafe response or status %d, wanted %d", res.Code, want)
		}
		return res.Body.String()
	}
	key := cfg.AdminAPIKey
	edit := map[string]any{"base_url": upstream.URL + "/v1", "model": "deepseek-flash", "api_key": secret, "enabled": true}
	call("GET", "", cfg.MemoryAPIKey, nil, 403)
	call("PUT", "/test", cfg.MemoryAPIKey, edit, 403)
	call("PUT", "", "", edit, 401)
	call("PUT", "/test", key, edit, 200)
	if !strings.Contains(call("GET", "", key, nil, 200), `"has_key":false`) {
		t.Fatal("probe persisted the key")
	}
	call("PUT", "", key, edit, 200)
	var stored string
	if err := a.Pool.QueryRow(ctx, "SELECT setting_value FROM runtime_settings WHERE tenant_id=$1 AND setting_key='extraction.v1'", tenant).Scan(&stored); err != nil || strings.Contains(stored, secret) {
		t.Fatal("unprotected settings")
	}
	delete(edit, "api_key")
	if !strings.Contains(call("PUT", "", key, edit, 200), `"has_key":true`) {
		t.Fatal("key not preserved")
	}
	edit["base_url"] = "https://different.example/v1"
	call("PUT", "/test", key, edit, 400)
	call("PUT", "", key, edit, 400)
	edit["base_url"] = upstream.URL + "/v1"
	broken.Store(true)
	call("PUT", "/test", key, edit, 502)
	broken.Store(false)
	run := func(id string, want string) {
		t.Helper()
		_, err := a.Memory.IngestTurnsAtomic(ctx, []core.TurnIngestRecord{{TenantID: tenant, SessionID: id, Role: "user", ScopeDomain: "general", Channel: "test", RawContent: "测试读书笔记的记忆抽取" + id, TrustTier: core.TrustAssistantDerived}}, "extract_turns")
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := independent.Worker.ProcessOnce(ctx); err != nil || !ok {
			t.Fatalf("worker %v %v", ok, err)
		}
		var summary string
		if err := a.Pool.QueryRow(ctx, "SELECT summary_text FROM memory_episodes WHERE tenant_id=$1 AND source_session_id=$2", tenant, id).Scan(&summary); err != nil || !strings.Contains(summary, want) {
			t.Fatalf("unexpected summary %q, %v", summary, err)
		}
	}
	run("enabled", "模型已处理")
	broken.Store(true)
	run("fallback", "读书笔记")
	edit["enabled"] = false
	edit["clear_key"] = true
	if !strings.Contains(call("PUT", "", key, edit, 200), `"has_key":false`) {
		t.Fatal("key not cleared")
	}
	run("disabled", "读书笔记")
	if calls.Load() != 4 {
		t.Fatalf("unexpected calls %d", calls.Load())
	}
}
