package oauth

import (
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"html/template"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
)

func (s *server) register(w http.ResponseWriter, r *http.Request) {
	if !s.registrations.Allow() {
		w.WriteHeader(429)
		return
	}
	var reg struct {
		Redirects []string `json:"redirect_uris"`
		Method    string   `json:"token_endpoint_auth_method"`
		Grants    []string `json:"grant_types"`
		Responses []string `json:"response_types"`
	}
	d := json.NewDecoder(r.Body)
	if d.Decode(&reg) != nil || d.Decode(new(any)) != io.EOF || len(reg.Redirects) == 0 || len(reg.Redirects) > 8 {
		fail(w, "invalid_client_metadata")
		return
	}
	for _, uri := range reg.Redirects {
		if !s.redirectOK(uri) {
			fail(w, "invalid_redirect_uri")
			return
		}
	}
	if reg.Method == "" {
		reg.Method = "client_secret_basic"
	}
	if !slices.Contains(methods, reg.Method) || (len(reg.Responses) > 0 && !slices.Equal(reg.Responses, []string{"code"})) {
		fail(w, "invalid_client_metadata")
		return
	}
	for _, g := range reg.Grants {
		if !slices.Contains(grants, g) {
			fail(w, "invalid_client_metadata")
			return
		}
	}
	id := "vc_" + random()
	v := object{"client_id": id, "token_endpoint_auth_method": reg.Method, "redirect_uris": reg.Redirects, "grant_types": grants, "response_types": []string{"code"}, "scope": "mcp"}
	hash := ""
	if reg.Method != "none" {
		secret := random()
		hash = digest(secret)
		v["client_secret"] = secret
		v["client_secret_expires_at"] = 0
	}
	ctx := r.Context()
	// Bound unused registrations and remove expired grant families on registration.
	_, err := s.db.Exec(ctx, `DELETE FROM oauth_grants WHERE expires_at<=now();
 DELETE FROM oauth_pins WHERE expires_at<=now();
 DELETE FROM oauth_clients c WHERE created_at<now()-interval '7 days' AND NOT EXISTS (SELECT FROM oauth_grants g WHERE g.client_id=c.client_id)`)
	if err != nil {
		unavailable(w)
		return
	}
	_, err = s.db.Exec(ctx, `INSERT INTO oauth_clients(realm,client_id,auth_method,secret_hash,redirects) VALUES ($1,$2,$3,$4,$5)`, s.realm, id, reg.Method, hash, reg.Redirects)
	if err != nil {
		unavailable(w)
		return
	}
	reply(w, 201, v)
}

func (s *server) redirectOK(uri string) bool {
	if !validURL(uri) || len(s.allowed) > 0 && !slices.Contains(s.allowed, uri) {
		return false
	}
	u, _ := url.Parse(uri)
	q, e := url.ParseQuery(u.RawQuery)
	return e == nil && !q.Has("code") && !q.Has("state") && !q.Has("error") && !q.Has("iss")
}

const cookieName = "__Host-vita-consent"

var consent = template.Must(template.New("consent").Parse(`<!doctype html><html lang="zh-CN"><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1"><title>VitaCore · 确认授权</title>
<style>body{margin:8vh auto;padding:0 24px;max-width:32rem;color:#182336;background:#f6f8fc;font:17px/1.65 system-ui}code{display:block;overflow-wrap:anywhere;padding:12px;background:white}input,button{padding:12px;font:inherit;border:1px solid #ccd3e2;border-radius:8px}input{width:100%;box-sizing:border-box}button{margin:16px 8px 0 0;cursor:pointer}button[value=yes]{background:#184e55;color:white}</style>
<main><strong>VitaCore · MCP</strong><h1>允许这个应用访问记忆？</h1>
<p>请核对回调地址。只有你刚刚主动连接的可信应用才应获得授权。</p>
<code dir="ltr">{{.Redirect}}</code>
<p>应用将获得 Agent 权限，可读取个人记忆和档案、写入、修正或遗忘记忆。不能管理人格和系统设置。授权期 90 天，可随时撤销。</p>
<form method="post" action="/oauth/authorize">
<input type="hidden" name="request" value="{{.Query}}"><input type="hidden" name="nonce" value="{{.Nonce}}">
<p><label><input type="checkbox" checked style="width:auto" name="persistent" value="yes"> 保持连接，每次刷新后续期 90 天，持续使用可长期有效。</label></p>
{{if .Login}}<label>VitaCore 账号<input name="username" autocomplete="username" maxlength="64" autocapitalize="none" spellcheck="false"></label>
<label>密码<input name="password" type="password" autocomplete="current-password" maxlength="256"></label>
<details><summary>改用一次性验证码</summary>{{end}}
<label>本机运行 pavo oauth pin 获取一次性验证码<input name="pin" type="password" autocomplete="one-time-code" maxlength="64"></label>
{{if .Login}}</details>{{end}}
<button name="decision" value="yes">确认授权</button><button name="decision" value="no">拒绝</button></form></main></html>`))

func (s *server) authorize(w http.ResponseWriter, r *http.Request) {
	raw := r.URL.RawQuery
	if r.Method == "POST" {
		if r.Header.Get("Origin") != s.issuer || raw != "" || !parsePost(r) {
			fail(w, "invalid_request")
			return
		}
		raw = r.PostForm.Get("request")
		cookie, err := r.Cookie(cookieName)
		expected := digest(r.PostForm.Get("nonce") + "|" + raw)
		if err != nil || subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(expected)) != 1 {
			fail(w, "invalid_request")
			return
		}
	}
	q, e := url.ParseQuery(raw)
	if e != nil || !unique(q) || len(raw) > 8192 || q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" || !s.validTarget(q) {
		fail(w, "invalid_request")
		return
	}
	challenge := q.Get("code_challenge")
	decoded, e := base64.RawURLEncoding.Strict().DecodeString(challenge)
	if e != nil || len(decoded) != 32 || len(challenge) != 43 {
		fail(w, "invalid_request")
		return
	}
	uri, id := q.Get("redirect_uri"), q.Get("client_id")
	var login bool
	err := s.db.QueryRow(r.Context(), `SELECT EXISTS(SELECT FROM oauth_owner WHERE realm=$1) FROM oauth_clients WHERE realm=$1 AND client_id=$2 AND $3=ANY(redirects)`, s.realm, id, uri).Scan(&login)
	if err == pgx.ErrNoRows {
		fail(w, "invalid_request")
		return
	}
	if err != nil {
		unavailable(w)
		return
	}
	if !s.redirectOK(uri) {
		fail(w, "invalid_request")
		return
	}
	cookie := &http.Cookie{Name: cookieName, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: 600}
	if r.Method == "GET" {
		// no-referrer makes browsers send Origin: null on native form POSTs.
		// Preserve the origin without disclosing the authorization query.
		w.Header().Set("Referrer-Policy", "strict-origin")
		nonce := random()
		cookie.Value = digest(nonce + "|" + raw)
		http.SetCookie(w, cookie)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		consent.Execute(w, object{"Redirect": uri, "Query": raw, "Nonce": nonce, "Login": login})
		return
	}
	to, _ := url.Parse(uri)
	out := to.Query()
	if q.Has("state") {
		out.Set("state", q.Get("state"))
	}
	out.Set("iss", s.issuer)
	if r.PostForm.Get("decision") != "yes" {
		out.Set("error", "access_denied")
	} else {
		code := random()
		pin := strings.TrimSpace(r.PostForm.Get("pin"))
		sliding := r.PostForm.Get("persistent") == "yes"
		var issued string
		if pin != "" || !login {
			// Consume the human PIN and issue the code atomically.
			err = s.db.QueryRow(r.Context(), `WITH approved AS (
 DELETE FROM oauth_pins WHERE realm=$1 AND pin_hash=$2 AND expires_at>now() RETURNING id)
 INSERT INTO oauth_grants(client_id,redirect_uri,challenge,code_hash,sliding_expiry)
 SELECT $3,$4,$5,$6,$7 FROM approved RETURNING client_id`, s.realm, digest(pin), id, uri, challenge, digest(code), sliding).Scan(&issued)
			if err == pgx.ErrNoRows {
				http.Error(w, "验证码无效或已使用，请返回重试。", 403)
				return
			}
		} else {
			var salt []byte
			salt, err = s.verifyPassword(r.Context(), r.PostForm.Get("username"), r.PostForm.Get("password"))
			if err == errBusy {
				w.Header().Set("Retry-After", "15")
				http.Error(w, "尝试过于频繁，请稍后再试。", 429)
				return
			}
			if err == nil {
				// Recheck the account version in case an administrator reset the password.
				err = s.db.QueryRow(r.Context(), `INSERT INTO oauth_grants(client_id,redirect_uri,challenge,code_hash,sliding_expiry)
 SELECT $3,$4,$5,$6,$7 FROM oauth_owner WHERE realm=$1 AND salt=$2 RETURNING client_id`, s.realm, salt, id, uri, challenge, digest(code), sliding).Scan(&issued)
			}
			if err == pgx.ErrNoRows {
				http.Error(w, "账号或密码错误，请返回重试。", 403)
				return
			}
		}
		if err != nil {
			unavailable(w)
			return
		}
		out.Set("code", code)
	}
	cookie.MaxAge = -1
	http.SetCookie(w, cookie)
	to.RawQuery = out.Encode()
	http.Redirect(w, r, to.String(), http.StatusSeeOther)
}

// A missing resource can only resolve to this issuer's single MCP resource.
func (s *server) validTarget(v url.Values) bool {
	return (!v.Has("resource") || v.Get("resource") == s.issuer+"/mcp") && (!v.Has("scope") || v.Get("scope") == "mcp")
}
