package mcp

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vitacore/vitacore/internal/core"
)

const privateCacheControl = "private, no-store"

// HTTPHandler serves stateless /mcp and stateful /mcp/legacy.
func (s *Server) HTTPHandler() http.Handler {
	getServer := func(_ *http.Request) *mcp.Server { return s.mcpServer }
	stateless := mcp.NewStreamableHTTPHandler(getServer, &mcp.StreamableHTTPOptions{
		Stateless: true, JSONResponse: true,
	})
	legacy := mcp.NewStreamableHTTPHandler(getServer, &mcp.StreamableHTTPOptions{
		Stateless: false, JSONResponse: true, SessionTimeout: 30 * time.Minute,
	})

	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Cache-Control", privateCacheControl)
		var handler http.Handler
		switch req.URL.Path {
		case "/mcp":
			handler = stateless
		case "/mcp/legacy":
			handler = legacy
		default:
			http.NotFound(w, req)
			return
		}
		w.Header().Add("Vary", "Origin")
		origins := req.Header.Values("Origin")
		if len(origins) > 0 {
			if len(origins) != 1 || !originAllowed(origins[0], s.deps.Config.AllowedOrigins) {
				http.Error(w, "Forbidden", http.StatusForbidden)
				return
			}
			w.Header().Set("Access-Control-Allow-Origin", origins[0])
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, DELETE, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Accept, Authorization, X-Memory-Api-Key, X-Admin-Api-Key, X-Pavo-Force-Work-Mode, Mcp-Session-Id, Mcp-Protocol-Version, Mcp-Method, Mcp-Name")
			w.Header().Set("Access-Control-Expose-Headers", "Mcp-Session-Id")
			w.Header().Set("Access-Control-Max-Age", "600")
		}
		if req.Method == http.MethodOptions {
			if len(origins) == 0 {
				http.Error(w, "Forbidden", http.StatusForbidden)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		credentials := requestCredentials(req.Header)
		tier := s.deps.DefaultTrustTier
		if tier == core.TrustUserExplicit {
			// HTTP development mode never grants human approval authority implicitly.
			tier = core.TrustAssistantDerived
		}
		if s.deps.Config.AdminAPIKey != "" && credentialsMatch(credentials, s.deps.Config.AdminAPIKey) {
			tier = core.TrustUserExplicit
		} else if s.deps.Config.MemoryAPIKey != "" && credentialsMatch(credentials, s.deps.Config.MemoryAPIKey) {
			tier = core.TrustAssistantDerived
		} else if s.deps.Config.MemoryAPIKey != "" || s.deps.Config.AdminAPIKey != "" {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		ctx := context.WithValue(req.Context(), callerTierContextKey{}, tier)
		force := s.deps.Config.ForceWorkMode || strings.EqualFold(strings.TrimSpace(req.Header.Get("X-Pavo-Force-Work-Mode")), "true") ||
			strings.EqualFold(strings.TrimSpace(req.Header.Get("X-Pavo-Force-Work-Mode")), "1")
		ctx = context.WithValue(ctx, forceWorkModeContextKey{}, force)
		req = req.WithContext(ctx)
		if req.Method == http.MethodPost {
			needsSession := handler == legacy && req.Header.Get("Mcp-Session-Id") == ""
			if !checkRoutingHeaders(w, req, needsSession) {
				return
			}
		}
		handler.ServeHTTP(privateResponseWriter{w}, req)
	})
}

func originAllowed(origin string, allowedOrigins []string) bool {
	actual := parseOrigin(origin)
	if actual == nil {
		return false
	}
	for _, value := range allowedOrigins {
		allowed := parseOrigin(value)
		if allowed == nil || actual.Scheme != allowed.Scheme ||
			!strings.EqualFold(actual.Hostname(), allowed.Hostname()) {
			continue
		}
		if actual.Port() == allowed.Port() {
			return true
		}
		switch strings.ToLower(allowed.Hostname()) {
		case "localhost", "127.0.0.1", "::1":
			if allowed.Port() == "" {
				return true
			}
		}
	}
	return false
}

func parseOrigin(value string) *url.URL {
	if strings.ContainsAny(value, "*, \t\r\n") {
		return nil
	}
	u, err := url.Parse(value)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		u.User != nil || u.Path != "" || u.ForceQuery || u.RawQuery != "" ||
		strings.Contains(value, "#") || strings.HasSuffix(u.Host, ":") {
		return nil
	}
	return u
}

func requestCredentials(header http.Header) []string {
	credentials := append([]string{}, header.Values("X-Admin-Api-Key")...)
	credentials = append(credentials, header.Values("X-Memory-Api-Key")...)
	for _, value := range header.Values("Authorization") {
		scheme, token, ok := strings.Cut(value, " ")
		if ok && strings.EqualFold(scheme, "Bearer") {
			credentials = append(credentials, strings.TrimSpace(token))
		}
	}
	return credentials
}

func credentialsMatch(credentials []string, key string) bool {
	for _, credential := range credentials {
		if subtle.ConstantTimeCompare([]byte(credential), []byte(key)) == 1 {
			return true
		}
	}
	return false
}

type routingEnvelope struct {
	ID     json.RawMessage `json:"id"`
	Method *string         `json:"method"`
	Params struct {
		Name      *string                    `json:"name"`
		URI       *string                    `json:"uri"`
		Arguments map[string]json.RawMessage `json:"arguments"`
	} `json:"params"`
}

func checkRoutingHeaders(w http.ResponseWriter, req *http.Request, needsSession bool) bool {
	routing := make(http.Header)
	for name, values := range req.Header {
		name = strings.ToLower(name)
		if name == "mcp-method" || name == "mcp-name" || strings.HasPrefix(name, "mcp-param-") {
			routing[name] = append(routing[name], values...)
		}
	}
	if len(routing) == 0 && !needsSession {
		return true
	}

	body := http.MaxBytesReader(w, req.Body, mcp.DefaultMaxRequestBodyBytes)
	data, err := io.ReadAll(body)
	body.Close()
	if err != nil {
		var limit *http.MaxBytesError
		if errors.As(err, &limit) {
			http.Error(w, "Request body too large", http.StatusRequestEntityTooLarge)
		} else {
			http.Error(w, "Could not read request body", http.StatusBadRequest)
		}
		return false
	}
	req.Body = io.NopCloser(bytes.NewReader(data))

	var envelope routingEnvelope
	err = json.Unmarshal(data, &envelope)
	if len(routing) != 0 && (err != nil || !envelope.matches(routing)) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(routingError{
			JSONRPC: "2.0", ID: envelope.ID,
			Error: routingErrorDetail{Code: -32020, Message: "routing header mismatch"},
		})
		return false
	}
	// Permit discovery probes so that modern SDK clients can fall back to initialize.
	if needsSession && (err != nil || envelope.Method == nil ||
		(*envelope.Method != "initialize" && *envelope.Method != "server/discover")) {
		http.Error(w, "Mcp-Session-Id is required", http.StatusBadRequest)
		return false
	}
	return true
}

func (e routingEnvelope) matches(headers http.Header) bool {
	for name, values := range headers {
		if len(values) != 1 {
			return false
		}
		var expected *string
		switch name {
		case "mcp-method":
			expected = e.Method
		case "mcp-name":
			expected = e.Params.Name
			if e.Method != nil && *e.Method == "resources/read" {
				expected = e.Params.URI
			}
		default:
			expected = e.argumentHeader(strings.TrimPrefix(name, "mcp-param-"))
		}
		value := values[0]
		if name != "mcp-method" {
			if encoded, ok := strings.CutPrefix(value, "=?base64?"); ok {
				if encoded, ok = strings.CutSuffix(encoded, "?="); ok {
					decoded, err := base64.StdEncoding.DecodeString(encoded)
					if err != nil {
						return false
					}
					value = string(decoded)
				}
			}
		}
		if expected == nil || value != *expected {
			return false
		}
	}
	return true
}

func (e routingEnvelope) argumentHeader(name string) *string {
	// Header names are case-insensitive. Reject ambiguous argument names.
	var arg json.RawMessage
	for key, value := range e.Params.Arguments {
		if strings.EqualFold(key, name) {
			if arg != nil {
				return nil
			}
			arg = value
		}
	}
	if arg == nil {
		return nil
	}
	var plain string
	if arg[0] == '"' && json.Unmarshal(arg, &plain) == nil {
		return &plain
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, arg); err != nil {
		return nil
	}
	return new(compact.String())
}

type routingError struct {
	JSONRPC string             `json:"jsonrpc"`
	ID      json.RawMessage    `json:"id"`
	Error   routingErrorDetail `json:"error"`
}

type routingErrorDetail struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// The SDK can set its own SSE cache policy. Restore ours at response commit.
type privateResponseWriter struct {
	http.ResponseWriter
}

func (w privateResponseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (w privateResponseWriter) WriteHeader(status int) {
	w.Header().Set("Cache-Control", privateCacheControl)
	w.ResponseWriter.WriteHeader(status)
}

func (w privateResponseWriter) Write(body []byte) (int, error) {
	w.Header().Set("Cache-Control", privateCacheControl)
	return w.ResponseWriter.Write(body)
}

func (w privateResponseWriter) FlushError() error {
	w.Header().Set("Cache-Control", privateCacheControl)
	return http.NewResponseController(w.ResponseWriter).Flush()
}
