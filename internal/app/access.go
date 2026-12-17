package app

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/vitacore/vitacore/internal/config"
	"github.com/vitacore/vitacore/internal/vault"
)

// Only the dedicated relay sets this header. Verify it independently of the
// tunnel and never send the assertion or the local key back to the browser.
const accessHeader = "X-Pavo-Access"

func accessVerifier(c config.Config) *oidc.IDTokenVerifier {
	u, err := url.Parse(c.AccessOrigin)
	if err != nil || u.Hostname() == "" || c.AccessOrigin != "https://"+u.Host || !regexp.MustCompile("^[a-z0-9-]+$").MatchString(c.AccessTeam) || !regexp.MustCompile("^[a-f0-9]{64}$").MatchString(c.AccessAudience) || c.AdminAPIKey == "" {
		return nil
	}
	issuer := "https://" + c.AccessTeam + ".cloudflareaccess.com"
	ctx := oidc.ClientContext(context.Background(), &http.Client{Timeout: 6 * time.Second})
	return oidc.NewVerifier(issuer, oidc.NewRemoteKeySet(ctx, issuer+"/cdn-cgi/access/certs"), &oidc.Config{ClientID: c.AccessAudience, SupportedSigningAlgs: []string{oidc.RS256}})
}

func accessConsole(next http.Handler, c config.Config, v *oidc.IDTokenVerifier) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assertions := r.Header.Values(accessHeader)
		if len(assertions) == 0 {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "private, no-store")
		deny := func() { http.Error(w, "Access session required", 403) }
		p := r.URL.Path
		if !(p == "/mcp" || p == "/mcp/legacy" || p == "/vault/api" || strings.HasPrefix(p, "/admin/api/")) || p == "/admin/api/oauth-owner" || r.URL.RawPath != "" || !isLoopbackRemote(r.RemoteAddr) || v == nil || len(assertions) != 1 {
			deny()
			return
		}
		// Same-origin fetch only. A cross-site form, iframe or sibling origin must
		// never turn the browser's Access cookie into a write capability.
		origins := r.Header.Values("Origin")
		if r.Header.Get("Sec-Fetch-Site") != "same-origin" || len(origins) > 1 || (len(origins) == 1 && origins[0] != c.AccessOrigin) || (r.Method != "GET" && len(origins) != 1) {
			deny()
			return
		}
		token, err := v.Verify(r.Context(), assertions[0])
		var claims struct {
			Email string `json:"email"`
			Type  string `json:"type"`
		}
		if err != nil || token.Subject == "" || token.Claims(&claims) != nil || claims.Email == "" || claims.Type != "app" {
			deny()
			return
		}
		r.Header.Del(accessHeader)
		r.Header.Del("Authorization")
		r.Header.Del("X-Memory-Api-Key")
		r.Header.Set("X-Admin-Api-Key", c.AdminAPIKey)
		if p == "/vault/api" {
			r = vault.WithVerifiedOwner(r)
		}
		next.ServeHTTP(w, r)
	})
}
