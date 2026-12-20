package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/vfs"
)

const (
	vfsResourcePrefix = "vitacore://fs/"
	vfsRootURI        = "vitacore://fs"
)

var errExplorerUnavailable = errors.New("virtual memory filesystem is unavailable: check database availability and run pavo doctor to diagnose")

type memoryFSInput struct {
	scopedInput
	Op        string `json:"op" jsonschema:"ls, read, or grep."`
	Path      string `json:"path,omitempty" jsonschema:"Dir for ls/grep (default /); .md file for read."`
	Pattern   string `json:"pattern,omitempty" jsonschema:"Required for op=grep only."`
	Regex     bool   `json:"regex,omitempty" jsonschema:"For op=grep: RE2 regex."`
	StartLine int    `json:"start_line,omitempty" jsonschema:"For op=read: 1-based line (use grep line_hint)."`
	Limit     int    `json:"limit,omitempty" jsonschema:"Max lines (read) or items (ls/grep)."`
	Offset    int    `json:"offset,omitempty" jsonschema:"For op=ls/grep: paging offset."`
}

type memoryFSResult struct {
	Op   string              `json:"op"`
	List *core.VFSListResult `json:"list,omitempty"`
	Read *core.VFSReadResult `json:"read,omitempty"`
	Grep *core.VFSGrepResult `json:"grep,omitempty"`
}

func (s *Server) registerVFS() {
	registerTool(s, &mcp.Tool{
		Name:        "memory_fs",
		Description: "Find exact words in /sessions or /kb with grep, then read from start_line (grep line_hint). Use ls to browse; recall_memory for meaning.",
		InputSchema: enumSchema[memoryFSInput](map[string]enumProperty{
			"op":   {description: "ls, read, or grep.", values: []any{"ls", "read", "grep"}},
			"mode": modeProperty,
		}),
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(false)},
	}, s.memoryFS)
}

func checkMemoryFSInput(in memoryFSInput) error {
	op := strings.ToLower(strings.TrimSpace(in.Op))
	normPath, err := vfs.NormalizePath(in.Path)
	if err != nil {
		return err
	}
	if in.StartLine < 0 || in.Limit < 0 || in.Offset < 0 {
		return errors.New("start_line, limit and offset must be nonnegative")
	}
	hasPattern := strings.TrimSpace(in.Pattern) != ""
	switch op {
	case "ls":
		if strings.HasSuffix(normPath, ".md") {
			return errors.New(`ls requires a directory (use op="read" for Markdown files)`)
		}
		if hasPattern || in.Regex || in.StartLine > 0 {
			return errors.New("ls does not accept pattern, regex or start_line")
		}
		return nil
	case "read":
		if hasPattern || in.Regex || in.Offset > 0 {
			return errors.New("read does not accept pattern, regex or offset")
		}
		if !strings.HasSuffix(normPath, ".md") {
			return errors.New(`read requires a file path such as /INDEX.md (use op="ls" for directories)`)
		}
		return nil
	case "grep":
		if in.StartLine > 0 {
			return errors.New("grep does not accept start_line")
		}
		pat := strings.TrimSpace(in.Pattern)
		if pat == "" {
			return errors.New("pattern must not be blank for grep")
		}
		if len(pat) > 256 {
			return errors.New("pattern exceeds 256 bytes")
		}
		if in.Regex {
			if _, err := regexp.Compile("(?i)" + pat); err != nil {
				return fmt.Errorf("invalid regex: %w", err)
			}
		}
		return nil
	default:
		return errors.New("op must be ls, read, or grep")
	}
}

func (s *Server) memoryFS(ctx context.Context, _ *mcp.CallToolRequest, in memoryFSInput) (*mcp.CallToolResult, memoryFSResult, error) {
	if err := checkMemoryFSInput(in); err != nil {
		return nil, memoryFSResult{}, err
	}
	if s.deps.Explorer == nil {
		return nil, memoryFSResult{}, errExplorerUnavailable
	}
	tenant := s.tenant(ctx, in.TenantID)
	mode := s.resolveMode(ctx, in.Mode)
	policyMode := s.effectivePolicyMode(mode)
	work := s.effectiveWorkForMode(ctx, in.HasWorkTools, mode)
	op := strings.ToLower(strings.TrimSpace(in.Op))

	switch op {
	case "ls":
		res, err := s.deps.Explorer.List(ctx, core.VFSListRequest{
			TenantID: tenant, Path: in.Path, AllowedScopes: in.Scopes,
			ActiveMode: policyMode, HasWorkTools: work,
			Limit: in.Limit, Offset: in.Offset,
		})
		if err != nil {
			return nil, memoryFSResult{}, err
		}
		return textResult(formatVFSListText(res)), memoryFSResult{Op: "ls", List: &res}, nil

	case "read":
		res, err := s.deps.Explorer.Read(ctx, core.VFSReadRequest{
			TenantID: tenant, Path: in.Path, AllowedScopes: in.Scopes,
			ActiveMode: policyMode, HasWorkTools: work,
			StartLine: in.StartLine, Limit: in.Limit,
		})
		if err != nil {
			return nil, memoryFSResult{}, err
		}
		in.HasWorkTools = work
		if !s.isAdmin(ctx) {
			in.TenantID = ""
		}
		return textResult(formatVFSReadText(res, in)), memoryFSResult{Op: "read", Read: &res}, nil

	case "grep":
		res, err := s.deps.Explorer.Grep(ctx, core.VFSGrepRequest{
			TenantID: tenant, Path: in.Path, Pattern: in.Pattern, Regex: in.Regex,
			AllowedScopes: in.Scopes, ActiveMode: policyMode, HasWorkTools: work,
			Limit: in.Limit, Offset: in.Offset,
		})
		if err != nil {
			return nil, memoryFSResult{}, err
		}
		return textResult(formatVFSGrepText(res)), memoryFSResult{Op: "grep", Grep: &res}, nil

	default:
		return nil, memoryFSResult{}, errors.New("op must be ls, read, or grep")
	}
}

func formatVFSListText(res core.VFSListResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# 目录 `%s`\n", res.Path)
	if len(res.ActiveScopes) == 0 {
		b.WriteString("\n当前模态无可读域。")
		return b.String()
	}
	fmt.Fprintf(&b, "\n生效域：%s · 共 %d 项", strings.Join(res.ActiveScopes, ", "), res.TotalCount)
	if res.Offset > 0 {
		fmt.Fprintf(&b, " · 偏移 %d", res.Offset)
	}
	b.WriteString("\n")
	if len(res.Entries) == 0 {
		b.WriteString("\n当前目录下暂无可见条目。")
		return b.String()
	}
	b.WriteString("\n")
	for _, e := range res.Entries {
		kind := "file"
		if e.Kind == "dir" {
			kind = "dir"
		}
		line := fmt.Sprintf("- [%s] `%s`", kind, e.Path)
		if e.ItemCount > 0 {
			line += fmt.Sprintf("（%d）", e.ItemCount)
		}
		if e.ScopeDomain != "" {
			line += fmt.Sprintf(" [%s]", e.ScopeDomain)
		}
		if strings.TrimSpace(e.Summary) != "" {
			line += " — " + strings.TrimSpace(e.Summary)
		}
		b.WriteString(line + "\n")
	}
	if res.HasMore {
		next := res.Offset + len(res.Entries)
		fmt.Fprintf(&b, "\n> 还有更多条目，继续浏览请传 `offset=%d`。\n", next)
	}
	return b.String()
}

// Keep the original path (including aliases) and visibility constraints. An
// alias can add a redirect note, shifting line numbers in the canonical path.
func readContinuation(in memoryFSInput, end int) string {
	in.Op, in.StartLine = "read", end+1
	args, _ := json.Marshal(in)
	return fmt.Sprintf("\n> 在同一连接保留原范围续读 `memory_fs(%s)`。\n", args)
}

func formatVFSReadText(res core.VFSReadResult, in memoryFSInput) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s", res.Path)
	if res.ScopeDomain != "" {
		fmt.Fprintf(&b, " [%s]", res.ScopeDomain)
	}
	fmt.Fprintf(&b, "（行 %d–%d / %d）\n\n", res.StartLine, res.EndLine, res.TotalLines)
	if res.Content != "" {
		lines := strings.Split(res.Content, "\n")
		for i, line := range lines {
			fmt.Fprintf(&b, "%4d | %s\n", res.StartLine+i, line)
		}
	}
	if res.HasMore {
		b.WriteString(readContinuation(in, res.EndLine))
	}
	if res.Truncated {
		b.WriteString("\n> 注：原始记录较长，已按上限截取前段内容。\n")
	}
	return b.String()
}

func formatVFSGrepText(res core.VFSGrepResult) string {
	var b strings.Builder
	mode := "字面"
	if res.Regex {
		mode = "正则"
	}
	fmt.Fprintf(&b, "# 搜索 `%s`（%s · 范围 `%s`）\n", res.Pattern, mode, res.Path)
	if len(res.ActiveScopes) == 0 {
		b.WriteString("\n当前模态无可读域。")
		return b.String()
	}
	fmt.Fprintf(&b, "\n共命中 %d 条", res.TotalMatches)
	if res.Offset > 0 {
		fmt.Fprintf(&b, " · 偏移 %d", res.Offset)
	}
	b.WriteString("\n")
	if len(res.Matches) == 0 {
		b.WriteString("\n未命中可见条目，可换关键词或扩大 `path` 至 `/` 重试。")
		return b.String()
	}
	b.WriteString("\n")
	for _, m := range res.Matches {
		line := fmt.Sprintf("- `%s` [%s · %s]", m.Path, m.Kind, m.ScopeDomain)
		if m.LineHint > 0 {
			line += fmt.Sprintf(" L%d", m.LineHint)
		}
		if m.RecordRef != "" {
			line += fmt.Sprintf(" (`%s`)", m.RecordRef)
		}
		if m.Snippet != "" {
			line += " — " + m.Snippet
		}
		b.WriteString(line + "\n")
	}
	if res.HasMore {
		next := res.Offset + len(res.Matches)
		fmt.Fprintf(&b, "\n> 还有更多命中，继续翻页请传 `offset=%d`。\n", next)
	}
	if res.Truncated {
		b.WriteString("\n> 搜索达到扫描上限或单会话 3 条命中上限，可缩小路径、细化关键词或直接阅读对应文件。\n")
	}
	return b.String()
}

func (s *Server) vfsResource(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
	if s.deps.Explorer == nil {
		return nil, errExplorerUnavailable
	}
	uri := req.Params.URI
	rawPath, err := url.PathUnescape(strings.TrimPrefix(uri, vfsResourcePrefix))
	if err != nil {
		return nil, mcp.ResourceNotFoundError(uri)
	}
	normPath, err := vfs.NormalizePath(rawPath)
	if err != nil {
		return nil, mcp.ResourceNotFoundError(uri)
	}
	mode := s.resolveMode(ctx, "")
	work := s.effectiveWorkForMode(ctx, false, mode)
	res, err := s.deps.Explorer.Read(ctx, core.VFSReadRequest{
		TenantID: s.tenant(ctx, ""), Path: normPath,
		ActiveMode: s.effectivePolicyMode(mode), HasWorkTools: work,
		StartLine: 1, Limit: 400,
	})
	if errors.Is(err, core.ErrVFSNotFound) || errors.Is(err, core.ErrVFSIsDir) || errors.Is(err, core.ErrVFSInvalidPath) {
		return nil, mcp.ResourceNotFoundError(uri)
	}
	if err != nil {
		return nil, err
	}
	out := textResource(res.Content)
	if res.HasMore || res.Truncated {
		page := map[string]any{"end_line": res.EndLine, "total_lines": res.TotalLines,
			"has_more": res.HasMore, "truncated": res.Truncated}
		out.Meta = mcp.Meta{"vitacore/vfs": page}
		if res.HasMore {
			page["next_start_line"] = res.EndLine + 1
			in := memoryFSInput{Path: normPath, Limit: 400, scopedInput: scopedInput{HasWorkTools: work}}
			out.Contents[0].Text += fmt.Sprintf("\n\n> 资源仅显示前 %d 行，共 %d 行。", res.EndLine, res.TotalLines) + readContinuation(in, res.EndLine)
		}
		if res.Truncated {
			out.Contents[0].Text += "\n\n> 原始会话已达读取上限，仅显示前段记录。\n"
		}
	}
	return out, nil
}

func (s *Server) readVFSDirectory(ctx context.Context, uri, cursor string) (*ReadResourceDirectoryResult, error) {
	if s.deps.Explorer == nil {
		return nil, errExplorerUnavailable
	}
	var rawPath string
	if uri == vfsRootURI {
		rawPath = "/"
	} else {
		rest := strings.TrimPrefix(uri, vfsResourcePrefix)
		if rest == "" || strings.HasSuffix(rest, "/") {
			return nil, invalidParamsError(fmt.Sprintf("%s must not end with a trailing slash", uri))
		}
		unescaped, err := url.PathUnescape(rest)
		if err != nil {
			return nil, invalidParamsError(fmt.Sprintf("invalid URI %s", uri))
		}
		rawPath = "/" + unescaped
	}
	normPath, err := vfs.NormalizePath(rawPath)
	if err != nil {
		return nil, invalidParamsError(fmt.Sprintf("invalid directory URI %s", uri))
	}
	offset, err := decodePageCursor(cursor, 100000)
	if err != nil {
		return nil, err
	}
	mode := s.resolveMode(ctx, "")
	listed, err := s.deps.Explorer.List(ctx, core.VFSListRequest{
		TenantID: s.tenant(ctx, ""), Path: normPath,
		ActiveMode: s.effectivePolicyMode(mode), HasWorkTools: s.effectiveWorkForMode(ctx, false, mode),
		Limit: defaultSkillPage, Offset: offset,
	})
	if errors.Is(err, core.ErrVFSNotFound) || errors.Is(err, core.ErrVFSNotDir) || errors.Is(err, core.ErrVFSInvalidPath) {
		return nil, invalidParamsError(fmt.Sprintf("%s is not a directory resource", uri))
	}
	if err != nil {
		return nil, err
	}
	items := make([]*mcp.Resource, 0, len(listed.Entries))
	for _, entry := range listed.Entries {
		mime := "text/markdown"
		if entry.Kind == "dir" {
			mime = directoryMIMEType
		}
		items = append(items, &mcp.Resource{
			URI:         vfsRootURI + entry.Path,
			Name:        entry.Name,
			Description: entry.Summary,
			MIMEType:    mime,
		})
	}
	nextCursor := ""
	if listed.HasMore {
		nextCursor = encodePageCursor(offset + len(listed.Entries))
	}
	return &ReadResourceDirectoryResult{
		ResultType: "complete",
		Resources:  items,
		NextCursor: nextCursor,
		TTLMs:      0,
		CacheScope: skillCacheScope,
	}, nil
}
