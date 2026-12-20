package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vitacore/vitacore/internal/codexcapture"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/mcp"
)

func TestRemoteCodexCapture(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("subprocess trusts the test HTTPS server via Linux SSL_CERT_FILE")
	}
	bin := buildPavoBinary(t)
	app, tenant := setupIsolatedApp(t)
	cfg := app.Cfg
	cfg.MemoryAPIKey, cfg.DefaultMode = "test-device-key", "casual_chat"
	s := mcp.NewServer(mcp.Dependencies{Config: cfg, Pool: app.Pool, Memory: app.Memory, Persona: app.Persona, DefaultTrustTier: core.TrustAssistantDerived})
	defer s.Close()
	handler := s.HTTPHandler()
	var offline, forceWork, oldServer, cancelOnWrite atomic.Bool
	var requests atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path != "/mcp" || r.Method != "POST" || r.Header.Get("Authorization") != "Bearer "+cfg.MemoryAPIKey {
			t.Errorf("unexpected remote request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if offline.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if forceWork.Load() {
			r.Header.Set("X-Pavo-Force-Work-Mode", "true")
		}
		if oldServer.Load() && r.Header.Get("Mcp-Name") == "bootstrap_session" {
			// A previous release can return a perfectly valid bootstrap, with
			// no acknowledgement of the stricter capture policy.
			data, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error(err)
			}
			r.Body.Close()
			data = bytes.ReplaceAll(data, []byte(codexcapture.CaptureMeta), []byte("io.vitacore/unknown"))
			r.Body = io.NopCloser(bytes.NewReader(data))
			r.ContentLength = int64(len(data))
		}
		if cancelOnWrite.Load() && r.Header.Get("Mcp-Name") == "commit_memory" {
			s.SyncRuntimeDefaultMode(core.ModeIncognito)
		}
		handler.ServeHTTP(w, r)
	}))
	defer srv.Close()
	tmp := t.TempDir()
	cert := filepath.Join(tmp, "ca.pem")
	if err := os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	chat := filepath.Join(tmp, "chats", "2026-11-11", "example")
	work := filepath.Join(tmp, "projects", "example")
	for _, path := range []string{chat, work} {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	conf := filepath.Join(tmp, "capture.json")
	raw, _ := json.Marshal(map[string]string{"chat_root": filepath.Join(tmp, "chats"), "project_root": filepath.Dir(work), "endpoint": srv.URL + "/mcp", "device_key": cfg.MemoryAPIKey})
	if err := os.WriteFile(conf, raw, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	hook := func(ev codexcapture.Event) string {
		t.Helper()
		args := []string{"hook", "codex", "--remote-config", conf}
		if ev.Name == "retry" || ev.Name == "check" {
			args = append(args, "--"+ev.Name)
		}
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Dir = tmp
		cmd.Env = []string{"SSL_CERT_FILE=" + cert, "HOME=" + tmp, "XDG_STATE_HOME=" + tmp, "DATABASE_URL=unavailable"}
		raw, _ := json.Marshal(ev)
		cmd.Stdin = bytes.NewReader(raw)
		out, err := cmd.CombinedOutput()
		if err != nil || bytes.Contains(out, []byte(cfg.MemoryAPIKey)) {
			t.Fatalf("hook %s failed: %v %s", ev.Name, err, out)
		}
		return string(out)
	}
	event := codexcapture.Event{Name: "UserPromptSubmit", CWD: chat, Session: "remote", Turn: "private", Prompt: "#不记录 这个问题"}
	if out := hook(event); requests.Load() != 0 || !strings.Contains(out, "本轮不记录") {
		t.Fatalf("opt-out reached network: %s", out)
	}
	if out := hook(codexcapture.Event{Name: "check"}); strings.TrimSpace(out) != `{"personal_life":true,"work":true}` {
		t.Fatal("unexpected capture policy", out)
	}
	forceWork.Store(true)
	if out := hook(codexcapture.Event{Name: "check"}); strings.TrimSpace(out) != `{"personal_life":false,"work":true}` {
		t.Fatal("work isolation did not apply", out)
	}
	forceWork.Store(false)
	oldServer.Store(true)
	event.Prompt = "测试旧服务兼容性"
	if out := hook(event); !strings.Contains(out, "不可用") {
		t.Fatal("staged a prompt without explicit policy confirmation", out)
	}
	oldServer.Store(false)
	count := func(scope string) int {
		t.Helper()
		var n int
		if err := app.Pool.QueryRow(ctx, "SELECT count(*) FROM conversation_turns WHERE tenant_id=$1 AND channel='codex' AND scope_domain=$2 AND source_trust_tier='assistant_derived'", tenant, scope).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	pair := func(turn, cwd string, afterSubmit func()) {
		t.Helper()
		event := codexcapture.Event{Name: "UserPromptSubmit", CWD: cwd, Session: "remote", Turn: turn, Prompt: "测试离线地图的离线访问。"}
		if out := hook(event); !strings.Contains(out, "已暂存") || !strings.Contains(out, "勿重复") {
			t.Fatalf("missing signal: %s", out)
		}
		if afterSubmit != nil {
			afterSubmit()
		}
		event.Name, event.Answer = "Stop", "离线访问测试完成。"
		t.Log(turn, hook(event))
	}
	pair("1", chat, nil)
	pair("1", chat, nil)
	if count("personal_life") != 2 {
		t.Fatal("chat missing or duplicated")
	}
	pair("2", chat, func() { s.SyncRuntimeDefaultMode(core.ModeIncognito) })
	if out := hook(codexcapture.Event{Name: "check"}); strings.TrimSpace(out) != `{"personal_life":false,"work":false}` {
		t.Fatal("incognito allowed capture", out)
	}
	s.SyncRuntimeDefaultMode(core.ModeCasualChat)
	pair("late", chat, func() { cancelOnWrite.Store(true) })
	cancelOnWrite.Store(false)
	s.SyncRuntimeDefaultMode(core.ModeCasualChat)
	pair("3", work, func() { offline.Store(true) })
	if count("work") != 0 {
		t.Fatal("unexpected offline delivery")
	}
	offline.Store(false)
	hook(codexcapture.Event{Name: "retry"})
	hook(codexcapture.Event{Name: "retry"})
	if count("work") != 2 || count("personal_life") != 2 {
		t.Fatal("retry missed project or resurrected private chat")
	}
	for _, ext := range []string{".queue", ".pending"} {
		files, _ := filepath.Glob(filepath.Join(tmp, "pavo", "codex", "*", "*"+ext))
		if len(files) != 0 {
			t.Fatalf("leftover %s", ext)
		}
	}
}
