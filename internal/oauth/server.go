// Package oauth implements single-owner OAuth authorization for stateless MCP.
package oauth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vitacore/vitacore/internal/config"
	"github.com/vitacore/vitacore/internal/httpauth"
	"golang.org/x/time/rate"
)

type server struct {
	db                              *pgxpool.Pool
	issuer, realm, agentKey         string
	allowed                         []string
	registrations, passwordAttempts *rate.Limiter
}

func digest(v string) string {
	d := sha256.Sum256([]byte(v))
	return base64.RawURLEncoding.EncodeToString(d[:])
}
func random() string {
	var b [32]byte
	rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}
func realm(c config.Config) string { return digest(c.TenantID + "|" + c.OAuthIssuer) }
func validURL(v string) bool {
	u, e := url.Parse(v)
	return e == nil && len(v) <= 1024 && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && !strings.ContainsAny(v, "#\\ \t\n\r") && u.String() == v
}
func Validate(c config.Config) error {
	if c.OAuthIssuer == "" {
		return nil
	}
	u, e := url.Parse(c.OAuthIssuer)
	if e != nil || !validURL(c.OAuthIssuer) || u.Path != "" || u.RawQuery != "" || u.ForceQuery || c.MemoryAPIKey == "" || c.MemoryAPIKey == c.AdminAPIKey {
		return errors.New("OAuth requires an HTTPS origin and a distinct agent API key")
	}
	if c.OAuthRedirects != "" {
		for _, s := range strings.Split(c.OAuthRedirects, ",") {
			if !validURL(strings.TrimSpace(s)) {
				return errors.New("invalid OAuth redirect allowlist")
			}
		}
	}
	return nil
}

type object map[string]any

func reply(w http.ResponseWriter, status int, v object) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}
func fail(w http.ResponseWriter, code string) { reply(w, 400, object{"error": code}) }
func unavailable(w http.ResponseWriter)       { reply(w, 503, object{"error": "temporarily_unavailable"}) }

var methods = []string{"none", "client_secret_basic", "client_secret_post"}
var grants = []string{"authorization_code", "refresh_token"}

func Mount(mux *http.ServeMux, c config.Config, db *pgxpool.Pool, next http.Handler) http.Handler {
	if c.OAuthIssuer == "" {
		return next
	}
	if Validate(c) != nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { unavailable(w) })
	}
	s := &server{db: db, issuer: c.OAuthIssuer, realm: realm(c), agentKey: c.MemoryAPIKey, passwordAttempts: rate.NewLimiter(rate.Every(15*time.Second), 6), registrations: rate.NewLimiter(rate.Every(5*time.Second), 20)}
	if c.OAuthRedirects != "" {
		for _, u := range strings.Split(c.OAuthRedirects, ",") {
			s.allowed = append(s.allowed, strings.TrimSpace(u))
		}
	}
	for _, p := range []string{"/.well-known/oauth-protected-resource", "/.well-known/oauth-protected-resource/mcp", "/.well-known/oauth-authorization-server", "/oauth/authorize", "/oauth/register", "/oauth/token", "/oauth/revoke"} {
		mux.HandleFunc(p, s.endpoint)
	}
	return s.protect(next)
}

func (s *server) endpoint(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; frame-ancestors 'none'")
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if strings.HasPrefix(r.URL.Path, "/.well-known/") {
		if r.Method != "GET" && r.Method != "HEAD" {
			w.WriteHeader(405)
			return
		}
		h.Set("Access-Control-Allow-Origin", "*")
		i := s.issuer
		if r.URL.Path == "/.well-known/oauth-authorization-server" {
			reply(w, 200, object{
				"issuer":                                         i,
				"authorization_endpoint":                         i + "/oauth/authorize",
				"token_endpoint":                                 i + "/oauth/token",
				"registration_endpoint":                          i + "/oauth/register",
				"revocation_endpoint":                            i + "/oauth/revoke",
				"response_types_supported":                       []string{"code"},
				"grant_types_supported":                          grants,
				"token_endpoint_auth_methods_supported":          methods,
				"revocation_endpoint_auth_methods_supported":     methods,
				"code_challenge_methods_supported":               []string{"S256"},
				"scopes_supported":                               []string{"mcp"},
				"authorization_response_iss_parameter_supported": true,
			})
		} else {
			reply(w, 200, object{"resource": i + "/mcp", "authorization_servers": []string{i}, "bearer_methods_supported": []string{"header"}, "scopes_supported": []string{"mcp"}})
		}
		return
	}
	if s.db == nil {
		unavailable(w)
		return
	}
	if r.Method == "POST" && r.URL.Path == "/oauth/register" {
		s.register(w, r)
		return
	}
	if r.URL.Path == "/oauth/authorize" && (r.Method == "GET" || r.Method == "POST") {
		s.authorize(w, r)
		return
	}
	if r.Method != "POST" {
		w.WriteHeader(405)
		return
	}
	if !parsePost(r) || r.URL.RawQuery != "" {
		fail(w, "invalid_request")
		return
	}
	s.exchange(w, r)
}

func unique(v url.Values) bool {
	for _, a := range v {
		if len(a) != 1 {
			return false
		}
	}
	return true
}
func parsePost(r *http.Request) bool {
	ct, _, _ := strings.Cut(r.Header.Get("Content-Type"), ";")
	return strings.EqualFold(ct, "application/x-www-form-urlencoded") && r.ParseForm() == nil && unique(r.PostForm)
}

// OAuth credentials never enter the legacy transport, proxy, or admin router.
func (s *server) protect(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := r.Header
		scheme, token, _ := strings.Cut(h.Get("Authorization"), " ")
		challenge := fmt.Sprintf(`Bearer resource_metadata="%s/.well-known/oauth-protected-resource/mcp", scope="mcp"`, s.issuer)
		if strings.HasPrefix(token, "vc_at_") && strings.EqualFold(scheme, "Bearer") {
			w.Header().Set("Cache-Control", "no-store")
			if s.db == nil {
				unavailable(w)
				return
			}
			var clientID string
			err := s.db.QueryRow(r.Context(), `SELECT COALESCE((SELECT c.client_id FROM oauth_grants g JOIN oauth_clients c USING(client_id)
 WHERE c.realm=$1 AND g.expires_at>now() AND ((g.access_hash=$2 AND g.access_until>now())
 OR EXISTS(SELECT FROM oauth_overlap_access a WHERE a.grant_id=g.id AND a.access_hash=$2 AND a.access_until>now()))), '')`, s.realm, digest(token)).Scan(&clientID)
			if err != nil {
				unavailable(w)
				return
			}
			if clientID == "" || len(h.Values("Authorization")) != 1 || h.Get("X-Admin-Api-Key") != "" || h.Get("X-Memory-Api-Key") != "" {
				w.Header().Set("WWW-Authenticate", challenge+`, error="invalid_token"`)
				reply(w, 401, object{"error": "invalid_token"})
				return
			}
			r = r.Clone(httpauth.WithOAuthClientID(r.Context(), clientID))
			r.Header.Del("X-Admin-Api-Key")
			r.Header.Del("X-Memory-Api-Key")
			r.Header.Set("Authorization", "Bearer "+s.agentKey)
		}
		next.ServeHTTP(w, r)
	})
}
