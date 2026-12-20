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
	registerTool(s, &mcp.Tool{
		Name:        "vault_request",
		Description: "Request a human-operated Vault link. Use list for shared aliases, open or github with an alias, status with a ticket. Work isolation permits only add. Never pass credentials or open the URL. Deliver it privately. Pending or claimed is unfinished; disabled in incognito.",
		InputSchema: enumSchema[vault.Request](map[string]enumProperty{
			"operation":      {values: []any{"list", "add", "open", "github", "status"}, description: "Never include a credential."},
			"has_work_tools": {description: "Set true with coding/ops tools. Only add is available then."},
		}),
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(false)},
	}, s.vaultRequest)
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
