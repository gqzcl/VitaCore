package vault

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vitacore/vitacore/internal/config"
)

func TestRoutes(t *testing.T) {
	s := New(nil, "", "", "")
	for _, path := range []string{"", "app.js", "crypto.js", "style.css", "index.html", "admin"} {
		r := httptest.NewRequest("GET", "/vault/"+path, nil)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if (w.Code == 200) != (path != "index.html" && path != "admin") || w.Header().Get("X-Frame-Options") != "DENY" || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
			t.Fatal(path, w.Code)
		}
	}
}
func TestVaultPG(t *testing.T) {
	if os.Getenv("PAVO_TEST_VAULT_PG") != "1" {
		t.Skip("requires PG18")
	}
	ctx := t.Context()
	pc, err := pgxpool.ParseConfig(config.Load().DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	schema := "vault_test_" + strings.ToLower(rand.Text())
	pc.ConnConfig.RuntimeParams["search_path"] = schema
	db, err := pgxpool.NewWithConfig(ctx, pc)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	run := func(q string) {
		t.Helper()
		if _, err := db.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	run("CREATE SCHEMA " + schema)
	defer run("DROP SCHEMA " + schema + " CASCADE")
	b, err := os.ReadFile("../store/migrations/0019_vault.sql")
	if err != nil {
		t.Fatal(err)
	}
	up, down, _ := strings.Cut(string(b), "-- +goose Down")
	run(up)
	const issuer = "https://vault.example"
	s := New(db, "test", issuer, "admin")
	in := input{document: document{Salt: make([]byte, 32), Wrapped: make([]byte, 60), Recovery: make([]byte, 60), Ciphertext: make([]byte, 30)}}
	proof := base64.StdEncoding.EncodeToString(make([]byte, 32))
	post := func(action, origin, token string, status int) {
		t.Helper()
		in.Action = action
		body, _ := json.Marshal(in)
		r := httptest.NewRequest("POST", "http://localhost/vault/api", bytes.NewReader(body))
		r.RemoteAddr = "127.0.0.1:1234"
		if origin != "http://localhost" {
			r.Header.Set("X-Vault-Remote", "1")
		}
		r.Header.Set("Content-Type", "application/json")
		if origin == "https://console.example" {
			r = WithVerifiedOwner(r)
		}
		r.Header.Set("Origin", origin)
		r.Header.Set("X-Admin-Api-Key", "admin")
		r.Header.Set("X-Vault-Proof", token)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s: %d %s", action, w.Code, w.Body)
		}
	}
	post("initialize", issuer, proof, 403)
	post("initialize", "http://localhost", proof, 200)
	in.Revision = 1
	post("unlock", "https://other.example", proof, 403)
	post("unlock", issuer, "", 401)
	post("snapshot", issuer, "", 403)
	post("snapshot", "http://localhost", "", 200)
	post("snapshot", "https://console.example", "", 200)
	post("unlock", issuer, proof, 200)
	in.Aliases = []string{"shared", "shared"}
	post("add", issuer, proof, 400)
	in.Aliases = []string{"shared"}
	post("add", issuer, proof, 200)
	post("edit", issuer, proof, 409)
	in.Revision = 2
	ask := func(req Request) Response {
		t.Helper()
		out, e := Ask(ctx, db, "test", issuer, req)
		if e != nil {
			t.Fatal(e)
		}
		return out
	}
	if len(ask(Request{Operation: "list"}).Aliases) != 1 {
		t.Fatal("aliases")
	}
	if _, e := Ask(ctx, db, "test", issuer, Request{Operation: "open", Alias: "private"}); e == nil {
		t.Fatal("private alias")
	}
	in.Ticket = ask(Request{Operation: "open", Alias: "shared"}).Ticket
	post("inspect", issuer, proof, 200)
	post("claim", issuer, proof, 200)
	post("claim", issuer, proof, 409)
	in.Result = "completed"
	post("finish", issuer, proof, 200)
	if ask(Request{Operation: "status", Ticket: in.Ticket}).Status != "completed" {
		t.Fatal("status")
	}
	post("audit", issuer, proof, 200)
	post("restore", issuer, proof, 403)
	post("restore", "http://localhost", base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32)), 200)
	in.Revision++
	post("unlock", issuer, proof, 401)
	run("TRUNCATE vaults")
	in.Revision = 0
	post("initialize", "https://console.example", proof, 200)
	in.Revision = 1
	post("unlock", issuer, proof, 200)
	run(down)
}
