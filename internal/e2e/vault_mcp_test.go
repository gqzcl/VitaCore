package e2e_test

import (
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/mcp"
	"github.com/vitacore/vitacore/internal/vault"
)

func TestVaultSharedAliasWorkflow(t *testing.T) {
	a, tenant := setupIsolatedApp(t)
	ctx := t.Context()
	cfg := a.Cfg
	cfg.MemoryAPIKey = "test-device-key"
	cfg.OAuthIssuer = "https://vault.example"
	_, err := a.Pool.Exec(ctx, `INSERT INTO vaults(tenant_id,salt,verifier,wrapped,recovery,ciphertext,aliases) VALUES($1,'','','','','synthetic',ARRAY['example'])`, tenant)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		for _, table := range []string{"vault_requests", "vault_events", "vaults"} {
			if _, err := a.Pool.Exec(ctx, "DELETE FROM "+table+" WHERE tenant_id=$1", tenant); err != nil {
				t.Error(err)
			}
		}
	}()
	s := mcp.NewServer(mcp.Dependencies{Config: cfg, Pool: a.Pool, DefaultTrustTier: core.TrustAssistantDerived})
	defer s.Close()
	srv := httptest.NewServer(s.HTTPHandler())
	defer srv.Close()
	for _, profile := range []string{"agent", "full"} {
		client := connectKBMCP(t, ctx, srv.URL+"/mcp?profile="+profile, cfg.MemoryAPIKey)
		name := "vault_request"
		args := func(params map[string]any) map[string]any {
			if profile == "agent" {
				return map[string]any{"action": "vault_request", "params": params}
			}
			return params
		}
		if profile == "agent" {
			name = "vitacore_write"
		}
		call := func(params map[string]any) vault.Response {
			return callKBTool[vault.Response](t, ctx, client, name, args(params))
		}
		labels := call(map[string]any{"operation": "list"})
		if !slices.Equal(labels.Aliases, []string{"example"}) || labels.URL != "" || labels.Ticket != "" {
			t.Fatal("expected only shared labels")
		}
		callKBToolError(t, ctx, client, name, args(map[string]any{"operation": "open", "alias": "unshared"}))
		for _, op := range []string{"add", "open", "github"} {
			params := map[string]any{"operation": op}
			if op != "add" {
				params["alias"] = "example"
			}
			r := call(params)
			if r.Ticket == "" || r.URL != cfg.OAuthIssuer+"/vault/#"+r.Ticket || r.Status != "pending" {
				t.Fatalf("%s: invalid ticket", op)
			}
			if call(map[string]any{"operation": "status", "ticket": r.Ticket}).Status != "pending" {
				t.Fatal("missing pending status")
			}
		}
	}
}
