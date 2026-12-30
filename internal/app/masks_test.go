package app

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/vitacore/vitacore/internal/config"
	"github.com/vitacore/vitacore/internal/core"
)

func TestLessonFilter(t *testing.T) {
	page, ok := parseLessonFilter(url.Values{})
	if !ok || page.Limit != 100 || page.Offset != 0 || page.Status != "" {
		t.Fatal("default lesson view must retain pending and approved items")
	}
	query, _ := url.ParseQuery("status=pending&mask=dafeiyu&limit=10&offset=20&q=%20星海%20")
	page, ok = parseLessonFilter(query)
	if !ok || page.Limit != 10 || page.Offset != 20 || page.Status != "pending" || page.Mask != "dafeiyu" || page.Query != "星海" {
		t.Fatal("wrong lesson filter", page)
	}
	for _, raw := range []string{"limit=0", "limit=101", "offset=-1", "offset=x", "status=rejected", "mask=%25", "q=%00", "q=" + strings.Repeat("a", 513)} {
		query, _ := url.ParseQuery(raw)
		if _, ok := parseLessonFilter(query); ok {
			t.Fatal("accepted invalid lesson filter", raw)
		}
	}
}

func TestMaskValidation(t *testing.T) {
	for _, change := range []func(*maskConfig){
		func(cfg *maskConfig) { cfg.Masks[0].ID = "other" },
		func(cfg *maskConfig) { cfg.Masks = append(cfg.Masks, cfg.Masks[0]) },
		func(cfg *maskConfig) { cfg.Bindings["aurabot"] = "missing" },
		func(cfg *maskConfig) { cfg.Masks[0].Style = " " },
	} {
		cfg := defaultMasks()
		change(&cfg)
		if cfg.valid(defaultMasks()) {
			t.Fatal("accepted invalid mask edit")
		}
	}
}

func TestMaskDelivery(t *testing.T) {
	dbURL := os.Getenv("PAVO_MASK_TEST_DB")
	if dbURL == "" {
		t.Skip("requires migrated disposable PAVO_MASK_TEST_DB")
	}
	ctx := t.Context()
	tenant := uuid.NewString()
	app, err := New(ctx, config.Config{DatabaseURL: dbURL, TenantID: tenant, PersonaRepoDir: copyPersonaFixture(t), AdminAPIKey: "admin", MemoryAPIKey: "agent"}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	// UserConfigDir uses HOME on macOS and XDG_CONFIG_HOME on Linux.
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("AppData", home)
	configDir, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(configDir, "vitacore-masks")
	if err = os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	input := maskInput{Account: "123456", Peer: "654321", Query: "月光样本校验"}
	if err = os.WriteFile(filepath.Join(dir, "owner.binding"), []byte(maskDigest("vita.qq.owner.v1", input.Peer)), 0600); err != nil {
		t.Fatal(err)
	}
	fish, cat := uuid.NewString(), uuid.NewString()
	for client, token := range map[string]string{"aurabot": fish, "hakimipara": cat} {
		if err = os.WriteFile(filepath.Join(dir, client+".binding"), []byte(maskDigest(client, token, input.Account, input.Peer)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	handler := app.HTTPHandler()
	do := func(method, path, key string, body any, status int, dest any) string {
		t.Helper()
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(method, path, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.RemoteAddr = "127.0.0.1:12345"
		req.Header.Set("Authorization", "Bearer "+key)
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if res.Code != status {
			t.Fatalf("%s: want %d got %d: %s", path, status, res.Code, res.Body.String())
		}
		if dest != nil {
			if err := json.Unmarshal(res.Body.Bytes(), dest); err != nil {
				t.Fatal(err)
			}
		}
		return res.Body.String()
	}
	const admin = "/admin/api/masks"
	const contextURL = "/internal/masks/context"
	const ingest = "/internal/masks/ingest"
	const lessons = "/admin/api/mask-lessons"
	do("GET", admin, "agent", nil, 403, nil)
	do("POST", contextURL, "admin", input, 403, nil)
	var cfg maskConfig
	do("GET", admin, "admin", nil, 200, &cfg)
	for _, profile := range cfg.Masks {
		if profile.Capture || profile.Dream {
			t.Fatal("default mask should be identity only")
		}
	}
	disabled := input
	disabled.MaskID, disabled.Revision = "dafeiyu", cfg.Revision
	do("POST", ingest, fish, disabled, 409, nil)
	cfg.Masks[1].Capture = true
	cfg.Masks[1].Dream = true
	do("PUT", admin, "admin", cfg, 200, &cfg)
	do("PUT", admin, "admin", defaultMasks(), 409, nil)
	wrong := input
	wrong.Peer = "123123"
	other := uuid.NewString()
	if err = os.WriteFile(filepath.Join(dir, "hakimipara.binding"), []byte(maskDigest("hakimipara", other, input.Account, wrong.Peer)), 0600); err != nil {
		t.Fatal(err)
	}
	do("POST", contextURL, other, wrong, 403, nil)
	if err = os.WriteFile(filepath.Join(dir, "hakimipara.binding"), []byte(maskDigest("hakimipara", cat, input.Account, input.Peer)), 0600); err != nil {
		t.Fatal(err)
	}
	do("POST", contextURL, fish, wrong, 403, nil)
	if !strings.Contains(do("POST", contextURL, fish, input, 200, nil), "大肥鱼") {
		t.Fatal("no mask")
	}
	input.EventID = "sent-001"
	input.MaskID = "dafeiyu"
	input.User = "我在月光样本校验时发现输入过程重复，请记住下一次必须先校验来源。"
	input.Answer = "收到，先核对来源。"
	do("POST", ingest, fish, input, 409, nil)
	input.Revision = cfg.Revision
	do("POST", ingest, cat, input, 409, nil)
	for _, want := range []string{`"turns_ingested":2`, `"turns_ingested":0`} {
		if got := do("POST", ingest, fish, input, 200, nil); !strings.Contains(got, want) {
			t.Fatal(got)
		}
	}
	if processed, err := app.Worker.ProcessOnce(ctx); !processed || err != nil {
		t.Fatalf("worker %t: %v", processed, err)
	}
	owner := maskDigest(tenant, "qq", input.Peer)
	space := "mask:" + maskDigest(owner, "dafeiyu")
	var session string
	if err = app.Pool.QueryRow(ctx, "SELECT session_id FROM conversation_turns WHERE tenant_id=$1 AND channel='qq_aurabot' LIMIT 1", tenant).Scan(&session); err != nil || !strings.HasPrefix(session, "qq:dafeiyu:aurabot:"+space+":") {
		t.Fatal("missing shared provenance", err)
	}
	result, err := app.Memory.RecordInsight(ctx, core.InsightInput{TenantID: tenant, SessionID: session, Kind: "event", Summary: "月光样本校验遇到重复消息后，先核对来源编号再执行交付。", ScopeDomain: "personal_life", TrustTier: core.TrustAssistantDerived})
	if err != nil {
		t.Fatal(err)
	}
	run, err := app.Dream.RunDry(ctx, tenant, time.Now().Add(-time.Hour), time.Now().Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if err = app.Dream.ApplyDecision(ctx, run, "accept", nil); err != nil {
		t.Fatal(err)
	}
	var list struct {
		Items []maskLesson `json:"items"`
	}
	do("GET", lessons, "admin", nil, 200, &list)
	var candidate maskLesson
	for _, entry := range list.Items {
		if strings.Contains(entry.Summary, "重复消息后") {
			candidate = entry
		}
	}
	if candidate.ID == "" {
		t.Fatalf("missing event %v: %+v", result, list)
	}
	if !strings.Contains(do("POST", contextURL, fish, input, 200, nil), "月光样本") {
		t.Fatal("private memory missing from own mask")
	}
	cross := do("POST", contextURL, cat, input, 200, nil)
	if !strings.Contains(cross, "月光样本") || !strings.Contains(cross, "dafeiyu / aurabot") {
		t.Fatal("second mask did not recall shared event")
	}
	candidate.Status = "approved"
	candidate.Lesson = candidate.Summary
	do("PUT", lessons, "admin", candidate, 409, nil)
	candidate.Lesson = "交付前以稳定编号去重，避免重复执行。"
	call := func(name, action string, params any, wantError bool) string {
		t.Helper()
		var response struct {
			Result struct {
				IsError bool `json:"isError"`
			} `json:"result"`
			Error any `json:"error"`
		}
		body := do("POST", "/mcp", "agent", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": name, "arguments": map[string]any{"action": action, "params": params}}}, 200, &response)
		if response.Error != nil || response.Result.IsError != wantError {
			t.Fatalf("unexpected response %s", body)
		}
		return body
	}
	pending := func() string { return call("vitacore_read", "mask_list_lessons", map[string]any{}, false) }
	if !strings.Contains(pending(), candidate.ID) {
		t.Fatal("missing agent candidate")
	}
	review := map[string]any{"id": candidate.ID, "status": "approved", "lesson": candidate.Summary}
	call("vitacore_manage", "mask_review_lesson", review, true)
	review["lesson"] = candidate.Lesson
	call("vitacore_manage", "mask_review_lesson", review, false)
	if strings.Contains(pending(), candidate.ID) {
		t.Fatal("reviewed item still pending")
	}
	query := lessons + "?status=approved&mask=dafeiyu&limit=1&q=" + url.QueryEscape("稳定编号")
	if !strings.Contains(do("GET", query, "admin", nil, 200, nil), candidate.ID) ||
		strings.Contains(do("GET", query+"&offset=1", "admin", nil, 200, nil), candidate.ID) {
		t.Fatal("expected filtered approved lesson only on the first page")
	}
	call("vitacore_manage", "mask_review_lesson", map[string]any{"id": candidate.ID, "status": "rejected"}, true)
	got := do("POST", contextURL, cat, input, 200, nil)
	if !strings.Contains(got, candidate.Lesson) || !strings.Contains(got, "月光样本") {
		t.Fatal("missing shared event or reviewed lesson", got)
	}
	candidate.Status = "rejected"
	do("PUT", lessons, "admin", candidate, 200, nil)
	if strings.Contains(do("POST", contextURL, cat, input, 200, nil), candidate.Lesson) {
		t.Fatal("lesson not withdrawn")
	}
}
