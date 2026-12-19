//go:build !embedweb

package app

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vitacore/vitacore/internal/config"
)

func TestAdminDiskHosting(t *testing.T) {
	dist := t.TempDir()
	t.Setenv("PAVO_WEB_DIST_DIR", dist)
	const index = "<!doctype html><script type=\"module\" src=\"/admin/assets/main.js\"></script>"
	const script = "export const ready = true;"
	if err := os.Mkdir(filepath.Join(dist, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"index.html": index, "assets/main.js": script} {
		if err := os.WriteFile(filepath.Join(dist, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	application, err := New(t.Context(), config.Config{}, Options{SkipDB: true})
	if err != nil {
		t.Fatal(err)
	}
	defer application.Close()
	handler := application.HTTPHandler()

	redirect := httptest.NewRecorder()
	handler.ServeHTTP(redirect, httptest.NewRequest(http.MethodGet, "/admin?tab=dream", nil))
	if (redirect.Code != http.StatusMovedPermanently && redirect.Code != http.StatusTemporaryRedirect) ||
		redirect.Header().Get("Location") != "/admin/?tab=dream" {
		t.Errorf("admin redirect = %d %q", redirect.Code, redirect.Header().Get("Location"))
	}

	for _, test := range []struct {
		path   string
		method string
		status int
		body   string
		cache  string
	}{
		{"/admin/", http.MethodGet, http.StatusOK, index, "no-store"},
		{"/admin/index.html", http.MethodGet, http.StatusOK, index, "no-store"},
		{"/admin/dream/review", http.MethodGet, http.StatusOK, index, "no-store"},
		{"/admin/dream/review", http.MethodHead, http.StatusOK, "", "no-store"},
		{"/admin/assets/main.js", http.MethodGet, http.StatusOK, script, ""},
		{"/admin/assets/missing.js", http.MethodGet, http.StatusNotFound, "404 page not found\n", ""},
		{"/admin/", http.MethodPost, http.StatusMethodNotAllowed, "method not allowed\n", ""},
	} {
		t.Run(test.method+" "+test.path, func(t *testing.T) {
			result := httptest.NewRecorder()
			handler.ServeHTTP(result, httptest.NewRequest(test.method, test.path, nil))
			if result.Code != test.status || result.Body.String() != test.body {
				t.Errorf("response = %d %q, want %d %q", result.Code, result.Body.String(), test.status, test.body)
			}
			for name, value := range map[string]string{
				"X-Content-Type-Options":  "nosniff",
				"X-Frame-Options":         "DENY",
				"Referrer-Policy":         "no-referrer",
				"Content-Security-Policy": "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; connect-src 'self'; img-src 'self' data:; object-src 'none'; base-uri 'self'; frame-ancestors 'none'",
				"Cache-Control":           test.cache,
			} {
				if got := result.Header().Get(name); got != value {
					t.Errorf("%s = %q, want %q", name, got, value)
				}
			}
			if test.cache == "no-store" && !strings.HasPrefix(result.Header().Get("Content-Type"), "text/html") {
				t.Errorf("index content type = %q", result.Header().Get("Content-Type"))
			}
		})
	}

	for _, route := range []string{"/healthz", "/mcp", "/mcp/legacy"} {
		result := httptest.NewRecorder()
		handler.ServeHTTP(result, httptest.NewRequest(http.MethodGet, route, nil))
		if result.Header().Get("Content-Security-Policy") != "" || strings.Contains(result.Body.String(), index) {
			t.Errorf("%s reached admin handler", route)
		}
		if route == "/healthz" && (result.Code != http.StatusOK || result.Body.String() != `{"status":"ok"}`) {
			t.Errorf("GET /healthz = %d %q, want 200 {\"status\":\"ok\"}", result.Code, result.Body.String())
		}
	}
}

func TestAdminMissingDistribution(t *testing.T) {
	t.Setenv("PAVO_WEB_DIST_DIR", t.TempDir())
	application, err := New(t.Context(), config.Config{}, Options{SkipDB: true})
	if err != nil {
		t.Fatal(err)
	}
	defer application.Close()
	result := httptest.NewRecorder()
	application.HTTPHandler().ServeHTTP(result, httptest.NewRequest(http.MethodGet, "/admin/", nil))
	if result.Code != http.StatusNotFound || !strings.Contains(result.Body.String(), "make build-web") {
		t.Errorf("missing distribution response = %d %q", result.Code, result.Body.String())
	}
}

func TestDegradedAppDisablesDream(t *testing.T) {
	application, err := New(t.Context(), config.Config{
		DatabaseURL: "invalid database connection string", DreamCron: "invalid cron expression",
	}, Options{AllowDegradedDB: true})
	if err != nil {
		t.Fatal(err)
	}
	defer application.Close()
	if application.Pool != nil || application.Dream != nil {
		t.Fatal("degraded app should have no pool or Dream engine")
	}
	handler := application.HTTPHandler()
	for _, body := range []string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"dream_inspect","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"dream_trigger","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"resources/read","params":{"uri":"memory://dreams/latest-diary"}}`,
	} {
		req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		resp := httptest.NewRecorder()
		handler.ServeHTTP(resp, req)
		if resp.Code != http.StatusOK || !strings.Contains(resp.Body.String(), "dream service is unavailable") {
			t.Errorf("degraded Dream request %s returned %d %s", body, resp.Code, resp.Body.String())
		}
	}
}

func TestAppRejectsUnsupportedEmbeddingDim(t *testing.T) {
	if _, err := New(t.Context(), config.Config{EmbeddingDim: 768}, Options{SkipDB: true}); err == nil {
		t.Fatal("expected error for unsupported non-1024 PAVO_EMBEDDING_DIM")
	}
}
