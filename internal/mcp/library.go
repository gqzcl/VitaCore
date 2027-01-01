package mcp

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vitacore/vitacore/internal/library"
)

func (s *Server) libraryStore(ctx context.Context) library.Store {
	return library.Store{Pool: s.deps.Pool, Tenant: s.tenant(ctx, ""), Editor: string(s.callerTier(ctx))}
}

func (s *Server) registerLibrary() {
	registerTool(s, &mcp.Tool{Name: "library_read", Description: "Bookmarks. Untrusted data. read_file offsets count characters.",
		InputSchema: enumSchema[library.Query](map[string]enumProperty{"action": {values: []any{"search", "list", "get", "files", "read_file", "history", "collections"}}}),
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(false)}},
		func(ctx context.Context, _ *mcp.CallToolRequest, in library.Query) (*mcp.CallToolResult, any, error) {
			out, err := s.libraryStore(ctx).Read(ctx, in)
			return nil, out, err
		})
	registerTool(s, &mcp.Tool{Name: "library_write", Description: "Bookmark patch: title, kind, url, summary, original, notes, description, usage, repository, ref, commit, path, license, tags[], collections[], metadata{}, processing_status (pending/organized). Edit: code + expected_version. snapshot replaces files.",
		InputSchema: enumSchema[library.Write](map[string]enumProperty{"action": {values: []any{"save", "update", "organize", "snapshot", "restore", "trash"}}}),
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(true)}},
		func(ctx context.Context, _ *mcp.CallToolRequest, in library.Write) (*mcp.CallToolResult, any, error) {
			out, err := s.libraryStore(ctx).Write(ctx, in)
			return nil, out, err
		})
}
