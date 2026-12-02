package mcp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/vitacore/vitacore/internal/core"
)

func initializeLegacy(t *testing.T, handler http.Handler, key string) string {
	t.Helper()
	const body = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","clientInfo":{"name":"test","version":"1"},"capabilities":{}}}`
	response := requestMCP(t, handler, http.MethodPost, "/mcp/legacy", key, "", body, http.StatusOK)
	sessionID := response.Result().Header.Get("Mcp-Session-Id")
	if sessionID == "" || !strings.Contains(response.Body.String(), `"protocolVersion":"2025-11-25"`) {
		t.Fatalf("invalid legacy initialize response: session = %q, body = %s", sessionID, response.Body.String())
	}
	requestMCP(t, handler, http.MethodPost, "/mcp/legacy", key, sessionID,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`, http.StatusAccepted)
	t.Cleanup(func() {
		// Some tests terminate their session before cleanup.
		req := httptest.NewRequest(http.MethodDelete, "/mcp/legacy", nil)
		req.Header.Set("Mcp-Session-Id", sessionID)
		req.Header.Set("X-Memory-Api-Key", key)
		handler.ServeHTTP(httptest.NewRecorder(), req)
	})
	return sessionID
}

func requestMCP(t *testing.T, handler http.Handler, method, endpoint, key, sessionID, body string, wantStatus int) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, endpoint, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if key != "" {
		req.Header.Set("X-Memory-Api-Key", key)
	}
	if sessionID != "" {
		req.Header.Set("Mcp-Session-Id", sessionID)
	}
	resp := httptest.NewRecorder()
	handler.ServeHTTP(resp, req)
	if resp.Code != wantStatus || resp.Result().Header.Get("Cache-Control") != privateCacheControl {
		t.Fatalf("%s %s: status = %d, want %d; headers = %v; body = %s",
			method, endpoint, resp.Code, wantStatus, resp.Result().Header, resp.Body.String())
	}
	return resp
}

func TestLegacySessionLifecycle(t *testing.T) {
	deps, memory, _ := testDependencies(core.TrustAssistantDerived)
	key := t.Name()
	deps.Config.MemoryAPIKey = key
	handler := NewServer(deps).HTTPHandler()

	const endpoint = "/mcp/legacy"
	const list = `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`
	sessionID := initializeLegacy(t, handler, key)
	response := requestMCP(t, handler, http.MethodPost, endpoint, key, sessionID, list, http.StatusOK)
	var listed struct {
		Result struct {
			Tools []struct{ Name string }
		}
	}
	if err := json.Unmarshal(response.Body.Bytes(), &listed); err != nil || len(listed.Result.Tools) != 32 {
		t.Fatalf("legacy tools/list response = %s (%v)", response.Body.String(), err)
	}
	response = requestMCP(t, handler, http.MethodPost, endpoint, key, sessionID, recallBody, http.StatusOK)
	if !strings.Contains(response.Body.String(), "项目事实") || received(t, memory.recalls).QueryText != "project" {
		t.Fatalf("legacy tools/call response = %s", response.Body.String())
	}

	requestMCP(t, handler, http.MethodPost, endpoint, key, "", list, http.StatusBadRequest)
	requestMCP(t, handler, http.MethodPost, endpoint, key, "unknown-session", list, http.StatusNotFound)
	requestMCP(t, handler, http.MethodDelete, endpoint, key, "", "", http.StatusBadRequest)
	requestMCP(t, handler, http.MethodDelete, endpoint, "", sessionID, "", http.StatusUnauthorized)
	requestMCP(t, handler, http.MethodDelete, endpoint, key, sessionID, "", http.StatusNoContent)
	requestMCP(t, handler, http.MethodPost, endpoint, key, sessionID, recallBody, http.StatusNotFound)
	requestMCP(t, handler, http.MethodDelete, endpoint, key, sessionID, "", http.StatusNotFound)
	if len(memory.recalls) != 0 {
		t.Fatal("a request from the closed session reached the memory service")
	}
}

func TestStatelessRequestsWithoutSession(t *testing.T) {
	deps, memory, _ := testDependencies(core.TrustAssistantDerived)
	handler := NewServer(deps).HTTPHandler()
	for _, sessionID := range []string{"", "ignored-session"} {
		resp := requestMCP(t, handler, http.MethodPost, "/mcp", "", sessionID, recallBody, http.StatusOK)
		if got := resp.Result().Header.Get("Mcp-Session-Id"); got != "" {
			t.Errorf("stateless response issued session %q", got)
		}
		if !strings.Contains(resp.Body.String(), "项目事实") || received(t, memory.recalls).QueryText != "project" {
			t.Fatalf("stateless tools/call response = %s", resp.Body.String())
		}
	}
	requestMCP(t, handler, http.MethodDelete, "/mcp", "", "ignored-session", "", http.StatusMethodNotAllowed)
}

func TestCORSPreflight(t *testing.T) {
	deps, _, _ := testDependencies(core.TrustAssistantDerived)
	deps.Config.MemoryAPIKey = t.Name()
	deps.Config.AllowedOrigins = []string{"https://console.example:8443", "*"}
	handler := NewServer(deps).HTTPHandler()
	const allowed = "https://Console.example:8443"

	for _, endpoint := range []string{"/mcp", "/mcp/legacy"} {
		for _, test := range []struct {
			name    string
			origins []string
			status  int
		}{
			{"allowed", []string{allowed}, http.StatusNoContent},
			{"unknown", []string{"https://other.example:8443"}, http.StatusForbidden},
			{"wrong port", []string{"https://console.example:9443"}, http.StatusForbidden},
			{"wrong scheme", []string{"http://console.example:8443"}, http.StatusForbidden},
			{"path", []string{allowed + "/"}, http.StatusForbidden},
			{"multiple", []string{allowed, allowed}, http.StatusForbidden},
			{"comma separated", []string{allowed + ", " + allowed}, http.StatusForbidden},
			{"wildcard", []string{"*"}, http.StatusForbidden},
			{"null", []string{"null"}, http.StatusForbidden},
			{"empty", []string{""}, http.StatusForbidden},
			{"absent", nil, http.StatusForbidden},
		} {
			t.Run(endpoint+"/"+test.name, func(t *testing.T) {
				req := httptest.NewRequest(http.MethodOptions, endpoint, nil)
				for _, origin := range test.origins {
					req.Header.Add("Origin", origin)
				}
				req.Header.Set("Access-Control-Request-Method", "POST")
				req.Header.Set("Access-Control-Request-Headers", "content-type,x-memory-api-key,mcp-method")
				res := httptest.NewRecorder()
				handler.ServeHTTP(res, req)
				headers := res.Result().Header
				if res.Code != test.status || headers.Get("Cache-Control") != privateCacheControl {
					t.Fatalf("status = %d, want %d, headers = %v", res.Code, test.status, headers)
				}
				if test.status == http.StatusForbidden {
					if headers.Get("Access-Control-Allow-Origin") != "" {
						t.Errorf("rejected origin received CORS headers: %v", headers)
					}
					return
				}
				if res.Body.Len() != 0 || headers.Get("Mcp-Session-Id") != "" {
					t.Errorf("preflight created an MCP response: headers = %v, body = %q", headers, res.Body)
				}
				for name, want := range map[string]string{
					"Vary":                          "Origin",
					"Access-Control-Allow-Origin":   allowed,
					"Access-Control-Allow-Methods":  "GET, POST, DELETE, OPTIONS",
					"Access-Control-Allow-Headers":  "Content-Type, Accept, Authorization, X-Memory-Api-Key, Mcp-Session-Id, Mcp-Protocol-Version, Mcp-Method, Mcp-Name",
					"Access-Control-Expose-Headers": "Mcp-Session-Id",
					"Access-Control-Max-Age":        "600",
				} {
					if got := headers.Values(name); len(got) != 1 || got[0] != want {
						t.Errorf("%s = %q, want %q", name, got, want)
					}
				}
			})
		}
	}
}
