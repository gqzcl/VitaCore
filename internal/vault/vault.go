// Package vault stores only browser-encrypted documents. The MCP side can
// create short-lived requests, never authenticate to the document API.
package vault

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/time/rate"
)

//go:embed ui/*
var files embed.FS

type Service struct {
	DB                    *pgxpool.Pool
	Tenant, Issuer, Admin string
	attempts              *rate.Limiter
}

func New(db *pgxpool.Pool, tenant, issuer, admin string) *Service {
	return &Service{db, tenant, issuer, admin, rate.NewLimiter(rate.Every(5*time.Second), 12)}
}

type document struct {
	Salt       []byte   `json:"salt"`
	Wrapped    []byte   `json:"wrapped"`
	Recovery   []byte   `json:"recovery"`
	Ciphertext []byte   `json:"ciphertext"`
	Aliases    []string `json:"aliases"`
	Revision   int64    `json:"revision"`
}
type input struct {
	document
	Action string `json:"action"`
	Item   string `json:"item"`
	Ticket string `json:"ticket"`
	Result string `json:"result"`
}
type object map[string]any

var aliasPattern = regexp.MustCompile(`^[\p{L}\p{N} ._-]{1,40}$`)
var ticketPattern = regexp.MustCompile(`^[a-z2-7]{26}$`)

func validAliases(names []string) bool {
	if len(names) > 100 {
		return false
	}
	seen := map[string]bool{}
	for _, v := range names {
		if !aliasPattern.MatchString(v) || strings.TrimSpace(v) != v || seen[v] {
			return false
		}
		seen[v] = true
	}
	return true
}

type verifiedOwner struct{}

// WithVerifiedOwner is only called after the Access middleware has checked
// the signed owner session and the management origin.
func WithVerifiedOwner(r *http.Request) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), verifiedOwner{}, true))
}

func local(r *http.Request) bool {
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	host := r.Host
	if h, _, e := net.SplitHostPort(host); e == nil {
		host = h
	}
	return net.ParseIP(ip).IsLoopback() && (host == "localhost" || net.ParseIP(host).IsLoopback()) && r.Header.Get("X-Vault-Remote") == ""
}

func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "private, no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Frame-Options", "DENY")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'; style-src 'self'; script-src 'self'; connect-src 'self' https://api.github.com")
	if r.URL.RawQuery != "" || r.URL.RawPath != "" {
		http.NotFound(w, r)
		return
	}
	switch r.URL.Path {
	case "/vault/", "/vault/app.js", "/vault/crypto.js", "/vault/style.css":
		if r.Method != "GET" && r.Method != "HEAD" {
			w.WriteHeader(405)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/vault/")
		if name == "" {
			name = "index.html"
		}
		data, e := files.ReadFile("ui/" + name)
		if e != nil {
			http.NotFound(w, r)
			return
		}
		h.Set("Content-Type", map[string]string{"index.html": "text/html; charset=utf-8", "style.css": "text/css", "app.js": "text/javascript", "crypto.js": "text/javascript"}[name])
		w.Write(data)
		return
	case "/vault/api":
	default:
		http.NotFound(w, r)
		return
	}
	if s.DB == nil || s.Tenant == "" {
		http.Error(w, "密匣暂不可用", 503)
		return
	}
	origin := r.Header.Get("Origin")
	owner := r.Context().Value(verifiedOwner{}) == true
	isLocal := !owner && local(r)
	if r.Method == "POST" && (len(r.Header.Values("Origin")) != 1 || origin == "" || (!owner && !isLocal && origin != s.Issuer) || (isLocal && origin != "http://"+r.Host && origin != "https://"+r.Host) || r.Header.Get("Content-Type") != "application/json") {
		http.Error(w, "来源不符", 403)
		return
	}
	result, status, err := s.handle(r, isLocal, owner)
	if err != nil {
		http.Error(w, "操作失败，请重试", 503)
		return
	}
	if status != 200 {
		http.Error(w, fmt.Sprint(result), status)
		return
	}
	h.Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(result)
}

func device(ua string) string {
	for _, v := range []string{"Android", "iPhone", "iPad", "Windows", "Macintosh", "Linux"} {
		if strings.Contains(ua, v) {
			return v
		}
	}
	return "Web"
}
func event(ctx context.Context, tx pgx.Tx, tenant, action, client, item string) error {
	_, e := tx.Exec(ctx, `INSERT INTO vault_events(tenant_id,action,client,item) VALUES($1,$2,$3,$4)`, tenant, action, client, item)
	return e
}

func (s *Service) handle(r *http.Request, isLocal, owner bool) (any, int, error) {
	ctx := r.Context()
	if r.Method == "GET" {
		var salt []byte
		var rev int64
		err := s.DB.QueryRow(ctx, "SELECT salt,revision FROM vaults WHERE tenant_id=$1", s.Tenant).Scan(&salt, &rev)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, 0, err
		}
		return object{"owner": owner, "local": isLocal, "salt": salt, "revision": rev}, 200, nil
	}
	if r.Method != "POST" {
		return "需要 POST", 405, nil
	}
	var in input
	dec := json.NewDecoder(io.LimitReader(r.Body, 4<<20))
	dec.DisallowUnknownFields()
	if dec.Decode(&in) != nil || dec.Decode(new(any)) != io.EOF {
		return "格式错误或密匣超过大小限制", 400, nil
	}
	if in.Item != "" {
		if _, e := uuid.Parse(in.Item); e != nil || len(in.Item) != 36 {
			return "条目编号错误", 400, nil
		}
	}
	setup := in.Action == "initialize" || in.Action == "restore"
	if (setup || in.Action == "snapshot") && ((!isLocal && !owner) || s.Admin == "" || subtle.ConstantTimeCompare([]byte(s.Admin), []byte(r.Header.Get("X-Admin-Api-Key"))) != 1) {
		return "请在已验证身份的管理台操作", 403, nil
	}
	proof, err := base64.StdEncoding.DecodeString(r.Header.Get("X-Vault-Proof"))
	if in.Action != "snapshot" && (err != nil || len(proof) != 32) {
		return "请解锁密匣", 401, nil
	}
	verifier := sha256.Sum256(proof)
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return nil, 0, err
	}
	defer tx.Rollback(ctx)
	var rev int64
	var stored []byte
	err = tx.QueryRow(ctx, "SELECT verifier,revision FROM vaults WHERE tenant_id=$1 FOR UPDATE", s.Tenant).Scan(&stored, &rev)
	if err != nil && err != pgx.ErrNoRows {
		return nil, 0, err
	}
	if !setup && in.Action != "snapshot" && subtle.ConstantTimeCompare(stored, verifier[:]) != 1 {
		if !s.attempts.Allow() {
			return "尝试频繁，请稍后再试", 429, nil
		}
		return "主密码不正确或密匣已重置", 401, nil
	}
	if in.Revision != rev || in.Action == "initialize" && rev != 0 {
		return "密匣已变更，请重新解锁后再操作", 409, nil
	}
	result := object{}
	switch in.Action {
	case "initialize", "restore", "add", "edit", "delete":
		if !validAliases(in.Aliases) || len(in.Ciphertext) < 30 || len(in.Ciphertext) > 2<<20 {
			return "别名无效、重复或密匣过大", 400, nil
		}
		if in.Aliases == nil {
			in.Aliases = []string{}
		}
		if setup {
			if len(in.Salt) != 32 || len(in.Wrapped) != 60 || len(in.Recovery) != 60 {
				return "密钥格式错误", 400, nil
			}
			// An absent row cannot be locked: never overwrite concurrent initialization.
			tag, e := tx.Exec(ctx, `INSERT INTO vaults(tenant_id,salt,verifier,wrapped,recovery,ciphertext,aliases)
 VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT(tenant_id) DO UPDATE SET salt=$2,verifier=$3,wrapped=$4,recovery=$5,ciphertext=$6,aliases=$7,revision=vaults.revision+1 WHERE vaults.revision=$8`, s.Tenant, in.Salt, verifier[:], in.Wrapped, in.Recovery, in.Ciphertext, in.Aliases, rev)
			if e != nil {
				return nil, 0, e
			}
			if tag.RowsAffected() != 1 {
				return "请重新载入", 409, nil
			}
			_, err = tx.Exec(ctx, "DELETE FROM vault_requests WHERE tenant_id=$1", s.Tenant)
		} else {
			_, err = tx.Exec(ctx, "UPDATE vaults SET ciphertext=$2,aliases=$3,revision=revision+1 WHERE tenant_id=$1", s.Tenant, in.Ciphertext, in.Aliases)
		}
		rev++
	case "unlock", "snapshot":
		var doc document
		err = tx.QueryRow(ctx, "SELECT salt,wrapped,recovery,ciphertext,aliases,revision FROM vaults WHERE tenant_id=$1", s.Tenant).Scan(&doc.Salt, &doc.Wrapped, &doc.Recovery, &doc.Ciphertext, &doc.Aliases, &doc.Revision)
		result["document"] = doc
	case "audit":
		rows, e := tx.Query(ctx, "SELECT action,client,item,occurred_at FROM vault_events WHERE tenant_id=$1 ORDER BY id DESC LIMIT 100", s.Tenant)
		if e != nil {
			return nil, 0, e
		}
		result["events"], err = pgx.CollectRows(rows, pgx.RowToMap)
	case "reveal", "copy", "export", "github":
	case "inspect", "claim", "finish", "deny":
		if !ticketPattern.MatchString(in.Ticket) {
			return "请求格式错误", 400, nil
		}
		var purpose, alias, state string
		err = tx.QueryRow(ctx, `SELECT purpose,alias,status FROM vault_requests WHERE tenant_id=$1 AND ticket=$2 AND expires_at>now() FOR UPDATE`, s.Tenant, in.Ticket).Scan(&purpose, &alias, &state)
		if err == pgx.ErrNoRows {
			return "请求已失效", 410, nil
		}
		if err != nil {
			return nil, 0, err
		}
		result["purpose"], result["alias"] = purpose, alias
		next := ""
		switch in.Action {
		case "finish":
			if state != "claimed" || !slices.Contains([]string{"completed", "failed"}, in.Result) {
				return "无可完成的请求", 409, nil
			}
			next = in.Result
		default:
			if state != "pending" {
				return "请求已处理", 409, nil
			}
			if in.Action == "claim" {
				next = "claimed"
			} else if in.Action == "deny" {
				next = "denied"
			}
		}
		if next != "" {
			_, err = tx.Exec(ctx, "UPDATE vault_requests SET status=$1 WHERE ticket=$2", next, in.Ticket)
		}
		in.Action += ":" + purpose
	default:
		return "未知操作", 400, nil
	}
	if err != nil {
		return nil, 0, err
	}
	if err = event(ctx, tx, s.Tenant, in.Action, device(r.UserAgent()), in.Item); err != nil {
		return nil, 0, err
	}
	result["revision"] = rev
	return result, 200, tx.Commit(ctx)
}
