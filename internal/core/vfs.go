package core

import (
	"context"
	"errors"
	"time"
)

// Sentinel errors returned by ExplorerService operations.
var (
	ErrVFSNotFound    = errors.New("vfs path not found")
	ErrVFSInvalidPath = errors.New("invalid vfs path")
	ErrVFSIsDir       = errors.New("vfs path is a directory")
	ErrVFSNotDir      = errors.New("vfs path is not a directory")
)

// VFSListRequest configures a directory listing over the read-only virtual filesystem.
type VFSListRequest struct {
	TenantID      string      `json:"tenant_id,omitempty"`
	Path          string      `json:"path,omitempty"`
	AllowedScopes []string    `json:"allowed_scopes,omitempty"`
	ActiveMode    PersonaMode `json:"active_mode,omitempty"`
	HasWorkTools  bool        `json:"has_work_tools,omitempty"`
	Limit         int         `json:"limit,omitempty"`
	Offset        int         `json:"offset,omitempty"`
}

// VFSEntry represents a single virtual directory or Markdown document.
type VFSEntry struct {
	Path        string     `json:"path"`
	Name        string     `json:"name"`
	Kind        string     `json:"kind"` // "dir" | "file"
	ScopeDomain string     `json:"scope_domain,omitempty"`
	Summary     string     `json:"summary,omitempty"`
	ItemCount   int        `json:"item_count,omitempty"`
	UpdatedAt   *time.Time `json:"updated_at,omitempty"`
}

// VFSListResult returns paginated entries for a virtual directory.
type VFSListResult struct {
	Path         string     `json:"path"`
	ActiveScopes []string   `json:"active_scopes"`
	Entries      []VFSEntry `json:"entries"`
	TotalCount   int        `json:"total_count"`
	HasMore      bool       `json:"has_more,omitempty"`
	Offset       int        `json:"offset,omitempty"`
}

// VFSReadRequest configures a line-sliced read of a virtual Markdown document.
type VFSReadRequest struct {
	TenantID      string      `json:"tenant_id,omitempty"`
	Path          string      `json:"path"`
	AllowedScopes []string    `json:"allowed_scopes,omitempty"`
	ActiveMode    PersonaMode `json:"active_mode,omitempty"`
	HasWorkTools  bool        `json:"has_work_tools,omitempty"`
	StartLine     int         `json:"start_line,omitempty"`
	Limit         int         `json:"limit,omitempty"`
}

// VFSReadResult returns the rendered Markdown slice and line metadata.
type VFSReadResult struct {
	Path        string `json:"path"`
	Title       string `json:"title,omitempty"`
	ScopeDomain string `json:"scope_domain,omitempty"`
	Content     string `json:"content"`
	StartLine   int    `json:"start_line"`
	EndLine     int    `json:"end_line"`
	TotalLines  int    `json:"total_lines"`
	HasMore     bool   `json:"has_more,omitempty"`
	Truncated   bool   `json:"truncated,omitempty"`
}

// VFSGrepRequest configures a scoped literal or RE2 regex search across virtual files.
type VFSGrepRequest struct {
	TenantID      string      `json:"tenant_id,omitempty"`
	Path          string      `json:"path,omitempty"`
	Pattern       string      `json:"pattern"`
	Regex         bool        `json:"regex,omitempty"`
	AllowedScopes []string    `json:"allowed_scopes,omitempty"`
	ActiveMode    PersonaMode `json:"active_mode,omitempty"`
	HasWorkTools  bool        `json:"has_work_tools,omitempty"`
	Limit         int         `json:"limit,omitempty"`
	Offset        int         `json:"offset,omitempty"`
}

// VFSGrepMatch represents one matching excerpt mapped to its virtual Markdown path.
type VFSGrepMatch struct {
	Path        string     `json:"path"`
	Kind        string     `json:"kind"`
	ScopeDomain string     `json:"scope_domain"`
	RecordRef   string     `json:"record_ref,omitempty"`
	Snippet     string     `json:"snippet"`
	Timestamp   *time.Time `json:"timestamp,omitempty"`
	LineHint    int        `json:"line_hint,omitempty"`
}

// VFSGrepResult returns paginated matches from a virtual filesystem search.
type VFSGrepResult struct {
	Path         string         `json:"path"`
	Pattern      string         `json:"pattern"`
	Regex        bool           `json:"regex,omitempty"`
	ActiveScopes []string       `json:"active_scopes"`
	Matches      []VFSGrepMatch `json:"matches"`
	TotalMatches int            `json:"total_matches"`
	HasMore      bool           `json:"has_more,omitempty"`
	Offset       int            `json:"offset,omitempty"`
	Truncated    bool           `json:"truncated,omitempty"`
}

// ExplorerService exposes a strictly read-only virtual Markdown filesystem over PostgreSQL 18.
type ExplorerService interface {
	List(ctx context.Context, req VFSListRequest) (VFSListResult, error)
	Read(ctx context.Context, req VFSReadRequest) (VFSReadResult, error)
	Grep(ctx context.Context, req VFSGrepRequest) (VFSGrepResult, error)
}
