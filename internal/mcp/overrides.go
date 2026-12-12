package mcp

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

// ServerInstructionsKey identifies the global MCP InitializeResult.Instructions override.
const ServerInstructionsKey = "__server_instructions__"

const runtimeDefaultModeSettingKey = "active_default_mode"

type overrideEntry struct {
	description string
	updatedAt   time.Time
}

// ToolDescriptorView describes one MCP tool's default, effective description, and human documentation.
type ToolDescriptorView struct {
	Name                 string     `json:"name"`
	AgentEntry           string     `json:"agent_entry,omitempty"`
	AgentInputSchema     any        `json:"agent_input_schema,omitempty"`
	TitleZH              string     `json:"title_zh,omitempty"`
	Group                string     `json:"group,omitempty"`
	AccessMode           string     `json:"access_mode,omitempty"`
	FunctionSummaryZH    string     `json:"function_summary_zh,omitempty"`
	WhenToUseZH          string     `json:"when_to_use_zh,omitempty"`
	ParamsSummaryZH      string     `json:"params_summary_zh,omitempty"`
	DefaultDescription   string     `json:"default_description"`
	EffectiveDescription string     `json:"effective_description"`
	Overridden           bool       `json:"overridden"`
	AdminOnly            bool       `json:"admin_only"`
	UpdatedAt            *time.Time `json:"updated_at,omitempty"`
}

// ToolCatalog returns the server's global instructions and all registered MCP tools.
type ToolCatalog struct {
	AgentInstructions      string               `json:"agent_instructions"`
	DefaultInstructions    string               `json:"default_instructions"`
	EffectiveInstructions  string               `json:"effective_instructions"`
	InstructionsGuideZH    string               `json:"instructions_guide_zh"`
	InstructionsOverridden bool                 `json:"instructions_overridden"`
	InstructionsUpdatedAt  *time.Time           `json:"instructions_updated_at,omitempty"`
	Tools                  []ToolDescriptorView `json:"tools"`
}

func (s *Server) tool(t *mcpTool) *mcpTool {
	s.overrideMu.Lock()
	if s.defaultDescriptions == nil {
		s.defaultDescriptions = make(map[string]string)
	}
	s.defaultDescriptions[t.Name] = t.Description
	s.overrideMu.Unlock()
	return t
}

func (s *Server) tenantID() string {
	if t := strings.TrimSpace(s.deps.Config.TenantID); t != "" {
		return t
	}
	return core.DefaultTenantID
}

func (s *Server) loadOverrides(ctx context.Context) {
	if s.deps.Pool == nil {
		return
	}
	loadCtx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
	defer cancel()
	q := sqlcgen.New(s.deps.Pool)
	rows, err := q.ListMCPToolOverrides(loadCtx, s.tenantID())
	if err == nil {
		s.overrideMu.Lock()
		if s.overrides == nil {
			s.overrides = make(map[string]overrideEntry, len(rows))
		}
		for _, r := range rows {
			ts := time.Now().UTC()
			if r.UpdatedAt.Valid {
				ts = r.UpdatedAt.Time
			}
			s.overrides[r.TargetKey] = overrideEntry{
				description: r.CustomDescription,
				updatedAt:   ts,
			}
		}
		s.overrideMu.Unlock()
	}
	if row, err := q.GetRuntimeSetting(loadCtx, sqlcgen.GetRuntimeSettingParams{
		TenantID:   s.tenantID(),
		SettingKey: runtimeDefaultModeSettingKey,
	}); err == nil {
		s.overrideMu.Lock()
		s.runtimeDefaultMode = core.PersonaMode(strings.TrimSpace(row.SettingValue))
		s.overrideMu.Unlock()
	}
}

func (s *Server) effectiveInstructions() (string, bool) {
	s.overrideMu.RLock()
	defer s.overrideMu.RUnlock()
	if ov, ok := s.overrides[ServerInstructionsKey]; ok {
		return ov.description, true
	}
	return serverInstructions, false
}

func (s *Server) toolOverride(name string) (string, bool) {
	s.overrideMu.RLock()
	defer s.overrideMu.RUnlock()
	ov, ok := s.overrides[name]
	return ov.description, ok
}

// ListToolCatalog returns sorted descriptors for global instructions and all registered tools.
func (s *Server) ListToolCatalog() ToolCatalog {
	s.overrideMu.RLock()
	defer s.overrideMu.RUnlock()

	names := make([]string, 0, len(s.defaultDescriptions))
	for name := range s.defaultDescriptions {
		names = append(names, name)
	}
	sort.Strings(names)

	direct := make(map[string]any, len(s.agent.tools))
	for _, t := range s.agent.tools {
		direct[t.Name] = t.InputSchema
	}
	tools := make([]ToolDescriptorView, 0, len(names))
	for _, name := range names {
		def := s.defaultDescriptions[name]
		ov, overridden := s.overrides[name]
		eff := def
		var upd *time.Time
		if overridden {
			eff = ov.description
			t := ov.updatedAt
			upd = &t
		}
		doc := toolDocsRegistry[name]
		route := agentActions[name].route
		schema, ok := direct[name]
		if ok {
			route = name
		} else if v := s.agent.validators[name]; v != nil {
			schema = v.Schema()
		}
		tools = append(tools, ToolDescriptorView{
			Name:                 name,
			AgentEntry:           route,
			AgentInputSchema:     schema,
			TitleZH:              doc.TitleZH,
			Group:                doc.Group,
			AccessMode:           doc.AccessMode,
			FunctionSummaryZH:    doc.FunctionSummaryZH,
			WhenToUseZH:          doc.WhenToUseZH,
			ParamsSummaryZH:      doc.ParamsSummaryZH,
			DefaultDescription:   def,
			EffectiveDescription: eff,
			Overridden:           overridden,
			AdminOnly:            adminOnlyTools[name],
			UpdatedAt:            upd,
		})
	}

	effInst, agentInst := serverInstructions, agentInstructions
	var instUpd *time.Time
	ovInst, instOverridden := s.overrides[ServerInstructionsKey]
	if instOverridden {
		effInst, agentInst = ovInst.description, ovInst.description
		t := ovInst.updatedAt
		instUpd = &t
	}
	return ToolCatalog{
		AgentInstructions:      agentInst,
		DefaultInstructions:    serverInstructions,
		EffectiveInstructions:  effInst,
		InstructionsGuideZH:    serverInstructionsGuideZH,
		InstructionsOverridden: instOverridden,
		InstructionsUpdatedAt:  instUpd,
		Tools:                  tools,
	}
}

func (s *Server) validateOverrideTarget(targetKey string) (defaultText string, ok bool) {
	if targetKey == ServerInstructionsKey {
		return serverInstructions, true
	}
	s.overrideMu.RLock()
	defer s.overrideMu.RUnlock()
	def, exists := s.defaultDescriptions[targetKey]
	return def, exists
}

// SetToolOverride persists a custom description for a registered tool or global server instructions.
func (s *Server) SetToolOverride(ctx context.Context, targetKey, description string) (ToolCatalog, error) {
	targetKey = strings.TrimSpace(targetKey)
	def, ok := s.validateOverrideTarget(targetKey)
	if !ok {
		return ToolCatalog{}, fmt.Errorf("unknown MCP override target %q", targetKey)
	}
	trimmed := strings.TrimSpace(description)
	if trimmed == "" || trimmed == strings.TrimSpace(def) {
		return s.ResetToolOverride(ctx, targetKey)
	}

	now := time.Now().UTC()
	if s.deps.Pool != nil {
		row, err := sqlcgen.New(s.deps.Pool).UpsertMCPToolOverride(ctx, sqlcgen.UpsertMCPToolOverrideParams{
			TenantID:          s.tenantID(),
			TargetKey:         targetKey,
			CustomDescription: trimmed,
		})
		if err != nil {
			return ToolCatalog{}, fmt.Errorf("persist mcp override %q: %w", targetKey, err)
		}
		if row.UpdatedAt.Valid {
			now = row.UpdatedAt.Time
		}
	}

	s.overrideMu.Lock()
	if s.overrides == nil {
		s.overrides = make(map[string]overrideEntry)
	}
	s.overrides[targetKey] = overrideEntry{description: trimmed, updatedAt: now}
	s.overrideMu.Unlock()
	return s.ListToolCatalog(), nil
}

// ResetToolOverride removes a custom override so the compiled default applies again.
func (s *Server) ResetToolOverride(ctx context.Context, targetKey string) (ToolCatalog, error) {
	targetKey = strings.TrimSpace(targetKey)
	if _, ok := s.validateOverrideTarget(targetKey); !ok {
		return ToolCatalog{}, fmt.Errorf("unknown MCP override target %q", targetKey)
	}
	if s.deps.Pool != nil {
		if err := sqlcgen.New(s.deps.Pool).DeleteMCPToolOverride(ctx, sqlcgen.DeleteMCPToolOverrideParams{
			TenantID:  s.tenantID(),
			TargetKey: targetKey,
		}); err != nil {
			return ToolCatalog{}, fmt.Errorf("delete mcp override %q: %w", targetKey, err)
		}
	}
	s.overrideMu.Lock()
	delete(s.overrides, targetKey)
	s.overrideMu.Unlock()
	return s.ListToolCatalog(), nil
}

// SyncOverrideMemory mirrors an in-memory override change onto a peer server instance (such as mcpStdio).
func (s *Server) SyncOverrideMemory(targetKey, description string, reset bool) {
	if s == nil {
		return
	}
	s.overrideMu.Lock()
	defer s.overrideMu.Unlock()
	if s.overrides == nil {
		s.overrides = make(map[string]overrideEntry)
	}
	if reset {
		delete(s.overrides, targetKey)
		return
	}
	s.overrides[targetKey] = overrideEntry{description: description, updatedAt: time.Now().UTC()}
}

// RuntimeDefaultMode returns the DB/runtime persisted default mode override, if any.
func (s *Server) RuntimeDefaultMode() core.PersonaMode {
	if s == nil {
		return ""
	}
	s.overrideMu.RLock()
	defer s.overrideMu.RUnlock()
	return s.runtimeDefaultMode
}

// SetRuntimeDefaultMode persists (or clears when empty) the server's active default mode in runtime_settings.
func (s *Server) SetRuntimeDefaultMode(ctx context.Context, mode core.PersonaMode) error {
	trimmed := strings.TrimSpace(string(mode))
	if s.deps.Pool != nil {
		q := sqlcgen.New(s.deps.Pool)
		if trimmed == "" {
			if err := q.DeleteRuntimeSetting(ctx, sqlcgen.DeleteRuntimeSettingParams{
				TenantID:   s.tenantID(),
				SettingKey: runtimeDefaultModeSettingKey,
			}); err != nil {
				return fmt.Errorf("clear active default mode: %w", err)
			}
		} else {
			if _, err := q.UpsertRuntimeSetting(ctx, sqlcgen.UpsertRuntimeSettingParams{
				TenantID:     s.tenantID(),
				SettingKey:   runtimeDefaultModeSettingKey,
				SettingValue: trimmed,
			}); err != nil {
				return fmt.Errorf("persist active default mode: %w", err)
			}
		}
	}
	s.SyncRuntimeDefaultMode(core.PersonaMode(trimmed))
	return nil
}

// SyncRuntimeDefaultMode updates only the in-memory runtime default mode (used to keep mcpStdio in sync).
func (s *Server) SyncRuntimeDefaultMode(mode core.PersonaMode) {
	if s == nil {
		return
	}
	s.overrideMu.Lock()
	s.runtimeDefaultMode = core.PersonaMode(strings.TrimSpace(string(mode)))
	s.overrideMu.Unlock()
}
