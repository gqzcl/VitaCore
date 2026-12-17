package mcp

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/vault"
)

func (s *Server) registerVault() {
	registerTool(s, &mcp.Tool{Name: "vault_request", Description: "Request a secure external vault page. Never pass passwords, usernames, API keys or tokens. Only opt-in labels and completion status are visible. Show the exact link for the human to open independently. Never open, inspect or fill the vault for them.", Annotations: &mcp.ToolAnnotations{DestructiveHint: new(false)}}, s.vaultRequest)
}
func (s *Server) vaultRequest(ctx context.Context, _ *mcp.CallToolRequest, in vault.Request) (*mcp.CallToolResult, vault.Response, error) {
	mode := s.resolveMode(ctx, "")
	if s.effectivePolicyMode(mode) == core.ModeIncognito || s.effectiveWorkForMode(ctx, in.HasWorkTools, mode) && in.Operation != "add" {
		return nil, vault.Response{}, errors.New("vault unavailable in this mode")
	}
	result, err := vault.Ask(ctx, s.deps.Pool, s.tenant(ctx, ""), s.deps.Config.OAuthIssuer, in)
	if err != nil {
		return nil, vault.Response{}, err
	}
	b, _ := json.Marshal(result)
	return textResult(string(b)), result, nil
}
