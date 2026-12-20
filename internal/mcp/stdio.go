package mcp

import (
	"context"
	"errors"
	"os"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vitacore/vitacore/internal/codexcapture"
)

type codexChatKey struct{}

// RunStdio serves MCP on standard input and output.
func (s *Server) RunStdio(ctx context.Context) error {
	return s.RunStdioProfile(ctx, "agent")
}

// RunStdioProfile selects discovery only. Trust still comes from the server.
func (s *Server) RunStdioProfile(ctx context.Context, profile string) error {
	switch profile {
	case "full":
		ctx = context.WithValue(ctx, fullCatalogKey{}, true)
	case "agent":
	default:
		return errors.New("profile must be agent or full")
	}
	ctx = context.WithValue(ctx, auditTransportContextKey{}, "stdio")
	if cwd, err := os.Getwd(); err == nil && codexcapture.Matches(os.Getenv("PAVO_CODEX_CHAT_ROOT"), cwd) {
		ctx = context.WithValue(ctx, codexChatKey{}, true)
	}
	return s.mcpServer.Run(ctx, &mcp.StdioTransport{})
}
