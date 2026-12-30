package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"io"
	"maps"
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
	cfg.MemoryAPIKey = "test-device-key"
	s := mcp.NewServer(mcp.Dependencies{Config: cfg, Pool: app.Pool, Memory: app.Memory, Persona: app.Persona, DefaultTrustTier: core.TrustAssistantDerived})
	defer s.Close()
	handler := s.HTTPHandler()
	var offline, oldServer atomic.Bool
	var requests atomic.Int32
	// Probes must not carry the question or reply, including during --check.
	const marker = "离线地图采集验收"
	const answer = "离线访问测试完成。"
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
		if r.Header.Get("Mcp-Name") == "bootstrap_session" {
			data, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error(err)
			}
			r.Body.Close()
			if bytes.Contains(data, []byte(marker)) || bytes.Contains(data, []byte(answer)) {
				t.Error("capture policy probe included conversation text")
			}
			if oldServer.Load() {
				// Simulate a valid bootstrap without capture policy acknowledgement.
				data = bytes.ReplaceAll(data, []byte(codexcapture.CaptureMeta), []byte("io.vitacore/unknown"))
			}
			r.Body = io.NopCloser(bytes.NewReader(data))
			r.ContentLength = int64(len(data))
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
	sandbox := filepath.Join(tmp, "projects", "qq-cat-sandbox")
	for _, path := range []string{chat, work, sandbox} {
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
	event := codexcapture.Event{Name: "UserPromptSubmit", CWD: chat, Session: "remote", Turn: "probe", Prompt: marker}
	outside, private, plan, child := event, event, event, event
	outside.CWD = tmp
	private.CWD = sandbox
	plan.Mode = "plan"
	child.CWD, child.Agent = work, "child"
	for _, skipped := range []codexcapture.Event{outside, private, plan, child} {
		if out := hook(skipped); requests.Load() != 0 || strings.Contains(out, "已暂存") {
			t.Fatalf("ineligible turn reached network or spool: %s", out)
		}
	}
	var policy map[string]bool
	if out := hook(codexcapture.Event{Name: "check"}); json.Unmarshal([]byte(out), &policy) != nil || !maps.Equal(policy, map[string]bool{"personal_life": true, "work": true}) {
		t.Fatal("unexpected capture policy", out)
	}
	oldServer.Store(true)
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
	pair := func(turn, cwd, prompt string, afterSubmit func()) {
		t.Helper()
		event := codexcapture.Event{Name: "UserPromptSubmit", CWD: cwd, Session: "remote", Turn: turn, Prompt: prompt}
		if out := hook(event); !strings.Contains(out, "已暂存") || !strings.Contains(out, "勿重复") {
			t.Fatalf("missing signal: %s", out)
		}
		if afterSubmit != nil {
			afterSubmit()
		}
		event.Name, event.Answer = "Stop", answer
		if out := hook(event); strings.Contains(out, "排队") != offline.Load() {
			t.Fatalf("unexpected Stop result for %s: %s", turn, out)
		}
	}
	// Legacy markers are ordinary text. Only the capture root selects the tag.
	const personal = "#不记录 " + marker + "，周末想带一份地图。"
	pair("1", chat, personal, nil)
	pair("1", chat, personal, nil)
	if count("personal_life") != 2 {
		t.Fatal("chat missing or duplicated")
	}
	const project = "#private " + marker + "，补充项目的下载测试。"
	pair("2", work, project, func() { offline.Store(true) })
	if count("work") != 0 {
		t.Fatal("unexpected offline delivery")
	}
	offline.Store(false)
	hook(codexcapture.Event{Name: "retry"})
	hook(codexcapture.Event{Name: "retry"})
	if count("work") != 2 || count("personal_life") != 2 {
		t.Fatal("retry lost or duplicated a turn")
	}
	// Both sources are readable together by default. An explicit tag must
	// narrow the results, including after retries and repeated submissions.
	for _, tc := range []struct {
		scopes []string
		want   map[string]string
	}{
		{nil, map[string]string{"personal_life": personal, "work": project}},
		{[]string{"personal_life"}, map[string]string{"personal_life": personal}},
		{[]string{"work"}, map[string]string{"work": project}},
	} {
		result, err := app.VFS.Grep(ctx, core.VFSGrepRequest{TenantID: tenant, Path: "/sessions", Pattern: marker, AllowedScopes: tc.scopes})
		if err != nil || len(result.Matches) != len(tc.want) {
			t.Fatalf("unexpected matches for %v: %d, %v", tc.scopes, len(result.Matches), err)
		}
		got := make(map[string]string)
		for _, hit := range result.Matches {
			got[hit.ScopeDomain] = strings.TrimPrefix(hit.Snippet, "[user] ")
		}
		if !maps.Equal(got, tc.want) {
			t.Fatalf("unexpected captured text for %v: %v", tc.scopes, got)
		}
	}
	for _, ext := range []string{".queue", ".pending"} {
		files, _ := filepath.Glob(filepath.Join(tmp, "pavo", "codex", "*", "*"+ext))
		if len(files) != 0 {
			t.Fatalf("leftover %s", ext)
		}
	}
}
