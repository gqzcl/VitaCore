package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vitacore/vitacore/internal/config"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/mcpaudit"
)

type auditTransportContextKey struct{}
type auditPrivateContextKey struct{}

// AuditOptionsFromConfig translates runtime Config into mcpaudit.Options.
func AuditOptionsFromConfig(cfg config.Config) mcpaudit.Options {
	opts := mcpaudit.Options{
		Path:      cfg.MCPAuditPath,
		NoBackups: cfg.MCPAuditNoBackups,
	}
	if cfg.MCPAuditMaxSizeMB > 0 {
		opts.MaxBytes = int64(cfg.MCPAuditMaxSizeMB) * 1024 * 1024
	}
	if cfg.MCPAuditMaxBackups > 0 {
		opts.MaxBackups = cfg.MCPAuditMaxBackups
	}
	return opts
}

// Close releases optional server-owned resources such as an internal MCP audit logger.
func (s *Server) Close() error {
	if s != nil && s.audit != nil && s.ownsAudit {
		return s.audit.Close()
	}
	return nil
}

// AuditStats returns audit logger runtime counters (zero if auditing is disabled).
func (s *Server) AuditStats() mcpaudit.Stats {
	if s == nil || s.audit == nil {
		return mcpaudit.Stats{}
	}
	return s.audit.Stats()
}

func (s *Server) auditedToolCall(ctx context.Context, call *mcp.CallToolRequest, fn func(context.Context) (mcp.Result, error)) (mcp.Result, error) {
	if s.audit == nil || call == nil || call.Params == nil || ctx.Value(auditPrivateContextKey{}) == true ||
		s.effectivePolicyMode(s.resolveMode(ctx, "")) == core.ModeIncognito ||
		s.effectivePolicyMode(s.RuntimeDefaultMode()) == core.ModeIncognito ||
		s.effectivePolicyMode(core.PersonaMode(s.deps.Config.DefaultMode)) == core.ModeIncognito {
		return fn(ctx)
	}

	start := time.Now()
	res, err := fn(ctx)
	duration := time.Since(start)

	s.recordToolCallAudit(ctx, call, res, err, start, duration)
	return res, err
}

func (s *Server) recordToolCallAudit(ctx context.Context, call *mcp.CallToolRequest, res mcp.Result, callErr error, started time.Time, duration time.Duration) {
	if s.audit == nil || call == nil || call.Params == nil {
		return
	}

	if extra := call.GetExtra(); extra != nil && extra.Header != nil {
		if noAuditHeader(extra.Header.Get("X-Pavo-No-Audit")) {
			return
		}
	}

	entryTool, action, grouped, auditArgs := parseCallEntry(call)
	if action == "vault_request" {
		return
	}

	var hints struct {
		TextOnly bool `json:"text_only"`
		scopedInput
		ActiveMode core.PersonaMode `json:"active_mode"`
		Op         string           `json:"op"`
	}
	// The SDK also sends invalid calls to this hook. Retain any privacy
	// flags that decoded successfully even if another field was invalid.
	_ = json.Unmarshal(auditArgs, &hints)
	if hints.Mode == "" {
		hints.Mode = hints.ActiveMode
	}
	resolvedMode := s.resolveMode(ctx, hints.Mode)
	policyMode := s.effectivePolicyMode(resolvedMode)
	if policyMode == core.ModeIncognito || s.effectivePolicyMode(hints.ActiveMode) == core.ModeIncognito {
		return
	}

	transport, _ := ctx.Value(auditTransportContextKey{}).(string)
	principal := "agent"
	if s.isAdmin(ctx) {
		principal = "admin"
	}
	sessionID := ""
	if extra := call.GetExtra(); extra != nil && extra.Header != nil {
		if transport == "" {
			transport = "http"
		}
		_, _, httpPrincipal, ok := s.resolveHTTPAuth(extra.Header)
		if ok && httpPrincipal != "" {
			principal = httpPrincipal
		} else if !ok {
			principal = "unauthorized"
		}
		sessionID = strings.TrimSpace(extra.Header.Get("Mcp-Session-Id"))
	} else {
		if transport == "" {
			transport = "in_memory"
		}
		if call.Session != nil {
			sessionID = strings.TrimSpace(call.Session.ID())
		}
	}

	var clientName, clientVersion string
	if info := call.ClientInfo(); info != nil {
		clientName = info.Name
		clientVersion = info.Version
	}

	requestID := ""
	if call.ID.IsValid() {
		if rawID := call.ID.Raw(); rawID != nil {
			requestID = fmt.Sprint(rawID)
		}
	}

	ev := mcpaudit.Event{
		Timestamp:     started.UTC(),
		Transport:     transport,
		Principal:     principal,
		SessionID:     sessionID,
		ClientName:    clientName,
		ClientVersion: clientVersion,
		TenantID:      s.tenant(ctx, strings.TrimSpace(hints.TenantID)),
		EffectiveMode: string(policyMode),
		ForceWorkMode: s.effectiveWorkForMode(ctx, hints.HasWorkTools, resolvedMode),
		EntryTool:     entryTool,
		Action:        action,
		Grouped:       grouped,
		RequestID:     requestID,
		RawArguments:  auditArgs,
		Duration:      duration,
	}

	sensitive := action
	if entryTool == guideTool {
		var g guideInput
		_ = json.Unmarshal(auditArgs, &g)
		sensitive = strings.TrimSpace(g.Action)
	}
	if sensitive == "dream_task_claim" || sensitive == "dream_task_submit" || sensitive == "code_search" || sensitive == "code_read" || sensitive == "project_context" {
		ev.RawArguments = json.RawMessage(`{}`)
		ev.RedactOutput = true
		ev.IsError = callErr != nil
		if tr, ok := res.(*mcp.CallToolResult); ok && tr != nil {
			ev.IsError = ev.IsError || tr.IsError
		}
		s.audit.Record(ev)
		return
	}
	if callErr != nil {
		ev.IsError = true
		ev.Error = callErr.Error()
	}

	if toolRes, ok := res.(*mcp.CallToolResult); ok && toolRes != nil {
		if toolRes.IsError {
			ev.IsError = true
		}
		// Source excerpts can be present in both representations of a graph result.
		if action == "code_graph" && !ev.IsError {
			var graph struct {
				Definitions json.RawMessage `json:"definitions"`
			}
			// Only retain ordinary graph results when the SDK response is recognizable.
			raw, ok := toolRes.StructuredContent.(json.RawMessage)
			if hints.TextOnly || !ok || json.Unmarshal(raw, &graph) != nil || graph.Definitions != nil {
				ev.Content = []mcpaudit.ContentSnapshot{{Type: "text", Text: "[REDACTED_CODE_GRAPH]"}}
				s.audit.Record(ev)
				return
			}
		}
		// Index, daily and mixed-session pages can include personal lines
		// without a per-line scope. Do not enqueue either copy of the body.
		if action == "memory_fs" && strings.EqualFold(strings.TrimSpace(hints.Op), "read") && !ev.IsError {
			scopes := core.ResolveEffectiveScopes(hints.Scopes, policyMode, ev.ForceWorkMode)
			if slices.Contains(scopes, "personal_life") || slices.Contains(scopes, "diary") {
				ev.RedactOutput = true
				s.audit.Record(ev)
				return
			}
		}
		if len(toolRes.Content) > 0 {
			ev.Content = make([]mcpaudit.ContentSnapshot, 0, len(toolRes.Content))
			for _, item := range toolRes.Content {
				snap := snapshotContent(item)
				ev.Content = append(ev.Content, snap)
				if ev.IsError && ev.Error == "" && snap.Text != "" {
					ev.Error = snap.Text
				}
			}
		}
		if toolRes.StructuredContent != nil {
			if raw, marshalErr := json.Marshal(toolRes.StructuredContent); marshalErr == nil {
				ev.StructuredRawJSON = raw
			}
		}
	}

	s.audit.Record(ev)
}

func noAuditHeader(val string) bool {
	trimmed := strings.TrimSpace(val)
	return strings.EqualFold(trimmed, "true") || trimmed == "1" || strings.EqualFold(trimmed, "yes")
}

func parseCallEntry(call *mcp.CallToolRequest) (entryTool, action string, grouped bool, args json.RawMessage) {
	entryTool = call.Params.Name
	args = call.Params.Arguments
	switch entryTool {
	case readTool, writeTool, manageTool:
		grouped = true
		var envelope struct {
			Action string          `json:"action"`
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal(args, &envelope) == nil {
			action = strings.TrimSpace(envelope.Action)
			if len(envelope.Params) > 0 {
				args = envelope.Params
			}
		}
		return entryTool, action, true, args
	default:
		return entryTool, entryTool, false, args
	}
}

func snapshotContent(item mcp.Content) mcpaudit.ContentSnapshot {
	switch c := item.(type) {
	case *mcp.TextContent:
		return mcpaudit.ContentSnapshot{Type: "text", Text: c.Text}
	case *mcp.ImageContent:
		return mcpaudit.ContentSnapshot{Type: "image", MIMEType: c.MIMEType, DataBytes: len(c.Data)}
	case *mcp.AudioContent:
		return mcpaudit.ContentSnapshot{Type: "audio", MIMEType: c.MIMEType, DataBytes: len(c.Data)}
	case *mcp.ResourceLink:
		return mcpaudit.ContentSnapshot{Type: "resource_link", URI: c.URI, Name: c.Name, MIMEType: c.MIMEType}
	case *mcp.EmbeddedResource:
		snap := mcpaudit.ContentSnapshot{Type: "resource"}
		if c.Resource != nil {
			snap.URI = c.Resource.URI
			snap.MIMEType = c.Resource.MIMEType
			snap.Text = c.Resource.Text
			snap.DataBytes = len(c.Resource.Blob)
		}
		return snap
	default:
		return mcpaudit.ContentSnapshot{Type: "unknown"}
	}
}
