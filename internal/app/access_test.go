package app

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/vitacore/vitacore/internal/config"
)

func TestAccessConsole(t *testing.T) {
	const issuer = "https://team.cloudflareaccess.com"
	c := config.Config{AdminAPIKey: "only-on-server", AccessOrigin: "https://console.example"}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, nil)
	if err != nil {
		t.Fatal(err)
	}
	v := oidc.NewVerifier(issuer, &oidc.StaticKeySet{PublicKeys: []crypto.PublicKey{&key.PublicKey}}, &oidc.Config{ClientID: "console"})
	sign := func(aud, kind string, ttl time.Duration) string {
		token, err := jwt.Signed(signer).Claims(map[string]any{"iss": issuer, "sub": "human", "type": kind, "email": "test@example.org", "aud": []string{aud}, "exp": time.Now().Add(ttl).Unix()}).Serialize()
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	valid := sign("console", "app", time.Hour)
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(accessHeader) != "" || r.Header.Get("X-Admin-Api-Key") != c.AdminAPIKey || r.Header.Get("X-Memory-Api-Key") != "" {
			t.Fatal("bad credential boundary")
		}
		w.WriteHeader(204)
	})
	h := accessConsole(next, c, v)
	test := func(path, token, origin, site string, want int) {
		t.Helper()
		req := httptest.NewRequest("POST", path, nil)
		req.RemoteAddr = "127.0.0.1:3000"
		req.Header.Set("Sec-Fetch-Site", site)
		req.Header.Set("X-Memory-Api-Key", "ignored")
		req.Header.Set(accessHeader, token)
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s got %d want %d", path, w.Code, want)
		}
	}
	for _, p := range []string{"/vault/api", "/mcp", "/mcp/legacy", "/admin/api/persona"} {
		test(p, valid, c.AccessOrigin, "same-origin", 204)
	}
	for _, p := range []string{"/admin/api/oauth-owner", "/internal/recall", "/v1/responses"} {
		test(p, valid, c.AccessOrigin, "same-origin", 403)
	}
	for _, bad := range []string{valid + "bad", sign("other", "app", time.Hour), sign("console", "app", -time.Hour), sign("console", "org", time.Hour)} {
		test("/mcp", bad, c.AccessOrigin, "same-origin", 403)
	}
	test("/vault/api", valid, "", "same-origin", 403)
	test("/vault/api", valid, "https://other.example", "same-origin", 403)
	test("/vault/api", valid, c.AccessOrigin, "same-site", 403)
}
