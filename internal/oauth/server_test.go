package oauth

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vitacore/vitacore/internal/config"
	"github.com/vitacore/vitacore/internal/httpauth"
)

const issuer = "https://vita.example"
const callback = "https://client.example/callback"

func testConfig() config.Config {
	return config.Config{TenantID: "test", OAuthIssuer: issuer, OAuthRedirects: callback, MemoryAPIKey: "agent", AdminAPIKey: "owner"}
}
func testMux(c config.Config, db *pgxpool.Pool) *http.ServeMux {
	mux := http.NewServeMux()
	mux.Handle("/mcp", Mount(mux, c, db, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer agent" {
			w.WriteHeader(401)
			return
		}
		w.Header().Set("X-Test-Client", httpauth.OAuthClientID(r.Context()))
		w.WriteHeader(204)
	})))
	return mux
}
func TestMetadata(t *testing.T) {
	c := testConfig()
	for _, bad := range []string{"http://vita.example", issuer + "/sub", issuer + "?x=1", "https://user@vita.example"} {
		c.OAuthIssuer = bad
		if Validate(c) == nil {
			t.Fatal(bad)
		}
	}
	c = testConfig()
	for _, p := range []string{"/.well-known/oauth-protected-resource", "/.well-known/oauth-protected-resource/mcp", "/.well-known/oauth-authorization-server"} {
		w := httptest.NewRecorder()
		testMux(c, nil).ServeHTTP(w, httptest.NewRequest("GET", p, nil))
		if w.Code != 200 || !strings.Contains(w.Body.String(), issuer) {
			t.Fatal(p)
		}
	}
	c.OAuthIssuer = ""
	w := httptest.NewRecorder()
	testMux(c, nil).ServeHTTP(w, httptest.NewRequest("GET", "/.well-known/oauth-authorization-server", nil))
	if w.Code != 404 {
		t.Fatal("disabled discovery")
	}
}

// Exercise the migration in a fresh schema. Never use the application's tables.
func TestPGFlow(t *testing.T) {
	if os.Getenv("PAVO_TEST_OAUTH_PG") != "1" {
		t.Skip("set PAVO_TEST_OAUTH_PG=1 to test against PG18")
	}
	ctx := t.Context()
	pc, e := pgxpool.ParseConfig(config.Load().DatabaseURL)
	if e != nil {
		t.Fatal(e)
	}
	schema := "oauth_test_" + digest(random())[:12]
	schema = `"` + schema + `"`
	pc.ConnConfig.RuntimeParams["search_path"] = schema
	db, e := pgxpool.NewWithConfig(ctx, pc)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	run := func(sql string) {
		t.Helper()
		if _, e := db.Exec(ctx, sql); e != nil {
			t.Fatal(e)
		}
	}
	run("CREATE SCHEMA " + schema)
	defer run("DROP SCHEMA " + schema + " CASCADE")
	b, e := os.ReadFile("../store/migrations/0016_mcp_oauth.sql")
	if e != nil {
		t.Fatal(e)
	}
	up, down, _ := strings.Cut(string(b), "-- +goose Down")
	run(up)
	b, e = os.ReadFile("../store/migrations/0017_oauth_persistent_link.sql")
	if e != nil {
		t.Fatal(e)
	}
	up17, down17, _ := strings.Cut(string(b), "-- +goose Down")
	run(up17)
	b, e = os.ReadFile("../store/migrations/0018_oauth_owner.sql")
	if e != nil {
		t.Fatal(e)
	}
	up18, down18, _ := strings.Cut(string(b), "-- +goose Down")
	run(up18)
	c := testConfig()
	mux := testMux(c, db)
	send := func(r *http.Request, status int) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s: got %d want %d", r.URL.Path, w.Code, status)
		}
		return w
	}
	mcp := func(token string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest("POST", "/mcp", nil)
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		return send(r, status)
	}
	mcp("", 401)
	if mcp("agent", 204).Header().Get("X-Test-Client") != "" {
		t.Fatal("API key acquired OAuth identity")
	}
	post := func(path string, v url.Values) *http.Request {
		r := httptest.NewRequest("POST", path, strings.NewReader(v.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		return r
	}
	read := func(w *httptest.ResponseRecorder) object {
		var o object
		if e := json.Unmarshal(w.Body.Bytes(), &o); e != nil {
			t.Fatal(e)
		}
		return o
	}
	register := func(uri, method string, status int) *httptest.ResponseRecorder {
		data, _ := json.Marshal(object{"redirect_uris": []string{uri}, "token_endpoint_auth_method": method})
		return send(httptest.NewRequest("POST", "/oauth/register", strings.NewReader(string(data))), status)
	}
	register("https://other.example/", "none", 400)
	for _, tc := range []struct {
		method, uri string
		persistent  bool
	}{
		{"none", callback, false}, {"client_secret_post", callback, false}, {"client_secret_basic", callback, false},
		{"client_secret_post", googleURI, false}, {"client_secret_post", googleURI, true}, {"none", googleURI, false},
	} {
		method, callback := tc.method, tc.uri
		c.OAuthRedirects = callback
		mux = testMux(c, db)
		t.Run(method+"_"+callback, func(t *testing.T) {
			reg := read(register(callback, method, 201))
			id := reg["client_id"].(string)
			client := func(path string, v url.Values, status int) *httptest.ResponseRecorder {
				v.Set("client_id", id)
				if method == "client_secret_post" {
					v.Set("client_secret", reg["client_secret"].(string))
				}
				r := post(path, v)
				if method == "client_secret_basic" {
					r.SetBasicAuth(id, reg["client_secret"].(string))
				}
				return send(r, status)
			}
			verifier := random()
			q := url.Values{"client_id": {id}, "redirect_uri": {callback}, "response_type": {"code"}, "code_challenge": {digest(verifier)}, "code_challenge_method": {"S256"}, "state": {"abc"}, "resource": {issuer + "/mcp"}}
			start := func(status int) *httptest.ResponseRecorder {
				return send(httptest.NewRequest("GET", "/oauth/authorize?"+q.Encode(), nil), status)
			}
			q.Set("code_challenge_method", "plain")
			start(400)
			q.Set("code_challenge_method", "S256")
			q.Set("resource", "https://other.example")
			start(400)
			q.Set("resource", issuer+"/mcp")
			approve := func() url.Values {
				w := start(200)
				if policy := w.Header().Get("Referrer-Policy"); policy != "strict-origin" {
					t.Fatalf("consent form must preserve POST Origin without query, got %q", policy)
				}
				nonce := regexp.MustCompile(`name="nonce" value="([^"]+)"`).FindStringSubmatch(w.Body.String())[1]
				pin, e := IssuePIN(ctx, db, c)
				if e != nil {
					t.Fatal(e)
				}
				form := url.Values{"pin": {pin}, "nonce": {nonce}, "request": {q.Encode()}, "decision": {"yes"}}
				if tc.persistent {
					form.Set("persistent", "yes")
				}
				if !strings.Contains(w.Body.String(), `type="checkbox" checked`) {
					t.Fatal("unexpected consent options")
				}
				submit := func(origin string, status int) *httptest.ResponseRecorder {
					r := post("/oauth/authorize", form)
					r.AddCookie(w.Result().Cookies()[0])
					r.Header.Set("Origin", origin)
					return send(r, status)
				}
				submit("https://bad.example", 400)
				submit("null", 400)
				submit("", 400)
				loc, e := url.Parse(submit(issuer, 303).Header().Get("Location"))
				if e != nil || loc.Query().Get("state") != "abc" || loc.Query().Get("iss") != issuer {
					t.Fatal("redirect")
				}
				submit(issuer, 403)
				return url.Values{"grant_type": {"authorization_code"}, "code": {loc.Query().Get("code")}, "redirect_uri": {callback}, "code_verifier": {verifier}}
			}
			if tc.persistent {
				password := random()
				if ConfigureLogin(ctx, db, c, "owner", "short") != ErrCredentials {
					t.Fatal("weak password")
				}
				if e := ConfigureLogin(ctx, db, c, "owner", password); e != nil {
					t.Fatal(e)
				}
				w := start(200)
				if !strings.Contains(w.Body.String(), `autocomplete="current-password"`) {
					t.Fatal("login unavailable")
				}
				nonce := regexp.MustCompile(`name="nonce" value="([^"]+)"`).FindStringSubmatch(w.Body.String())[1]
				login := func(user, pw string, status int) *httptest.ResponseRecorder {
					r := post("/oauth/authorize", url.Values{"username": {user}, "password": {pw}, "nonce": {nonce}, "request": {q.Encode()}, "decision": {"yes"}, "persistent": {"yes"}})
					r.AddCookie(w.Result().Cookies()[0])
					r.Header.Set("Origin", issuer)
					return send(r, status)
				}
				login("other", password, 403)
				login("owner", "wrong", 403)
				loc, e := url.Parse(login("owner", password, 303).Header().Get("Location"))
				if e != nil || loc.Query().Get("code") == "" || strings.Contains(loc.String(), password) {
					t.Fatal("password approval")
				}
				creds := read(client("/oauth/token", url.Values{"grant_type": {"authorization_code"}, "code": {loc.Query().Get("code")}, "redirect_uri": {callback}, "code_verifier": {verifier}}, 200))
				if mcp(creds["access_token"].(string), 204).Header().Get("X-Test-Client") != id {
					t.Fatal("wrong OAuth client identity")
				}
				client("/oauth/revoke", url.Values{"token": {creds["refresh_token"].(string)}}, 200)
				if e := DisableLogin(ctx, db, c); e != nil {
					t.Fatal(e)
				}
				login("owner", password, 403)
			}
			v := approve()
			v.Set("code_verifier", random())
			client("/oauth/token", v, 400)
			v.Set("code_verifier", verifier)
			pair := read(client("/oauth/token", v, 200))
			client("/oauth/token", v, 400)
			if pair["expires_in"] != float64(7200) {
				t.Fatal("expected two hour token")
			}
			var ok bool
			if err := db.QueryRow(ctx, `SELECT expires_at>now()+interval '89 days' FROM oauth_grants WHERE client_id=$1`, id).Scan(&ok); err != nil || !ok {
				t.Fatal("expected 90 day grant", err)
			}
			at := pair["access_token"].(string)
			mcp(at, 204)
			r := httptest.NewRequest("POST", "/mcp", nil)
			r.Header.Set("Authorization", "Bearer "+at)
			r.Header.Set("X-Admin-Api-Key", "owner")
			send(r, 401)
			refresh := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {pair["refresh_token"].(string)}}
			if googleLink(method, callback) {
				if _, err := db.Exec(ctx, `UPDATE oauth_grants SET expires_at=now()+interval '1 day' WHERE client_id=$1`, id); err != nil {
					t.Fatal(err)
				}
				a := read(client("/oauth/token", refresh, 200))
				b := read(client("/oauth/token", refresh, 200))
				if a["refresh_token"] != pair["refresh_token"] || b["refresh_token"] != pair["refresh_token"] {
					t.Fatal("Google must keep its refresh token")
				}
				var extended bool
				if e := db.QueryRow(ctx, `SELECT expires_at>now()+interval '89 days' FROM oauth_grants WHERE client_id=$1`, id).Scan(&extended); e != nil || extended != tc.persistent {
					t.Fatal("expiry policy", e)
				}
				mcp(at, 204)
				mcp(a["access_token"].(string), 204)
				mcp(b["access_token"].(string), 204)
				client("/oauth/revoke", url.Values{"token": {at}}, 200)
				mcp(a["access_token"].(string), 401)
				mcp(b["access_token"].(string), 401)
				client("/oauth/token", refresh, 400)
			} else {
				rotated := read(client("/oauth/token", refresh, 200))
				mcp(at, 401)
				mcp(rotated["access_token"].(string), 204)
				client("/oauth/token", refresh, 400)
				mcp(rotated["access_token"].(string), 401)
			}
			pair = read(client("/oauth/token", approve(), 200))
			client("/oauth/revoke", url.Values{"token": {pair["refresh_token"].(string)}}, 200)
			mcp(pair["access_token"].(string), 401)
			pair = read(client("/oauth/token", approve(), 200))
			if a, e := Active(ctx, db, c); e != nil || len(a) != 1 {
				t.Fatal(a, e)
			}
			if ok, e := Revoke(ctx, db, c, id); !ok || e != nil {
				t.Fatal(e)
			}
			mcp(pair["access_token"].(string), 401)
		})
	}
	run(down18)
	run(down17)
	run(down)
}

const googleURI = "https://oauth-redirect.googleusercontent.com/r/user_bound_custom-mcp-test"

func TestGoogleLink(t *testing.T) {
	if !googleLink("client_secret_post", googleURI) || googleLink("none", googleURI) || googleLink("client_secret_post", strings.Replace(googleURI, ".com/", ".com.invalid/", 1)) {
		t.Fatal("Google link classification")
	}
}
