package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vitacore/vitacore/internal/config"
	"github.com/vitacore/vitacore/internal/core"
)

type mcpTool = mcp.Tool

// Dependencies supplies the services and server-owned trust tier for this transport.
type Dependencies struct {
	Config           config.Config
	Pool             *pgxpool.Pool
	Memory           core.MemoryService
	Persona          core.PersonaInspector
	DefaultTrustTier core.TrustTier
	Governance       core.GovernanceService
	Dream            core.DreamService
	KnowledgeBase    core.KnowledgeBaseService
}

// Server exposes VitaCore tools and read-only resources over HTTP or stdio.
type Server struct {
	deps                Dependencies
	mcpServer           *mcp.Server
	overrideMu          sync.RWMutex
	defaultDescriptions map[string]string
	overrides           map[string]overrideEntry
	runtimeDefaultMode  core.PersonaMode
}

type callerTierContextKey struct{}
type forceWorkModeContextKey struct{}
type clientModeContextKey struct{}

type personaModePolicy interface {
	ResolveDefaultMode() core.PersonaMode
	ModeIsolation(mode core.PersonaMode) string
}

const unauthorizedMessage = "unauthorized: supply a valid X-Memory-Api-Key or Authorization Bearer token matching PAVO_MEMORY_API_KEY / PAVO_ADMIN_API_KEY"

var adminOnlyTools = map[string]bool{
	"dream_decide": true, "kb_upsert_category": true, "kb_review_proposal": true,
	"kb_delete_category": true, "kb_import_bundle": true,
}

func (s *Server) callerTier(ctx context.Context) core.TrustTier {
	if tier, ok := ctx.Value(callerTierContextKey{}).(core.TrustTier); ok && tier != "" {
		return tier
	}
	return s.deps.DefaultTrustTier
}

func (s *Server) isAdmin(ctx context.Context) bool {
	return s.callerTier(ctx) == core.TrustUserExplicit
}

func (s *Server) requireAdmin(ctx context.Context) error {
	if !s.isAdmin(ctx) {
		return errors.New("administrator authorization required: authenticate with PAVO_ADMIN_API_KEY (or use Web /admin/ / pavo CLI, or start pavo mcp-stdio --trust admin for explicit human sessions)")
	}
	return nil
}

func forceWorkModeFromCtx(ctx context.Context) bool {
	value, _ := ctx.Value(forceWorkModeContextKey{}).(bool)
	return value
}

func clientModeFromCtx(ctx context.Context) core.PersonaMode {
	if ctx == nil {
		return ""
	}
	value, _ := ctx.Value(clientModeContextKey{}).(core.PersonaMode)
	return core.PersonaMode(strings.TrimSpace(string(value)))
}

func (s *Server) modeIsolation(mode core.PersonaMode) string {
	if policy, ok := s.deps.Persona.(personaModePolicy); ok {
		if iso := policy.ModeIsolation(mode); iso != "" {
			return iso
		}
	}
	if mode == core.ModeIncognito {
		return "incognito"
	}
	if strings.HasPrefix(string(mode), "work_") || string(mode) == "work" {
		return "work_isolated"
	}
	return "full"
}

func (s *Server) effectivePolicyMode(mode core.PersonaMode) core.PersonaMode {
	if s.modeIsolation(mode) == "incognito" {
		return core.ModeIncognito
	}
	return mode
}

func (s *Server) resolveMode(ctx context.Context, requested core.PersonaMode) core.PersonaMode {
	if trimmed := strings.TrimSpace(string(requested)); trimmed != "" {
		return core.PersonaMode(trimmed)
	}
	if bound := clientModeFromCtx(ctx); bound != "" {
		return bound
	}
	if rt := s.RuntimeDefaultMode(); rt != "" {
		return rt
	}
	if cfgDef := strings.TrimSpace(s.deps.Config.DefaultMode); cfgDef != "" {
		return core.PersonaMode(cfgDef)
	}
	if policy, ok := s.deps.Persona.(personaModePolicy); ok {
		if def := policy.ResolveDefaultMode(); def != "" {
			return def
		}
	}
	return ""
}

func (s *Server) effectiveHasWorkTools(ctx context.Context, requested bool) bool {
	if requested || s.deps.Config.ForceWorkMode || forceWorkModeFromCtx(ctx) {
		return true
	}
	return s.modeIsolation(s.resolveMode(ctx, "")) == "work_isolated"
}

func (s *Server) effectiveWorkForMode(ctx context.Context, requested bool, resolvedMode core.PersonaMode) bool {
	return s.effectiveHasWorkTools(ctx, requested) || s.modeIsolation(resolvedMode) == "work_isolated"
}

func NewServer(deps Dependencies) *Server {
	s := &Server{
		deps: deps,
		mcpServer: mcp.NewServer(&mcp.Implementation{
			Name: "vitacore-pavo", Version: "0.1.0",
		}, &mcp.ServerOptions{
			Instructions: serverInstructions,
			SetCacheable: func(_ context.Context, req mcp.Request, cache *mcp.Cacheable) {
				if _, ok := req.(*mcp.ListToolsRequest); ok {
					cache.CacheScope = "private"
				}
			},
		}),
	}
	s.mcpServer.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if req != nil {
				if extra := req.GetExtra(); extra != nil && extra.Header != nil {
					tier, forceWork, _, ok := s.resolveHTTPAuth(extra.Header)
					if !ok {
						return nil, errors.New(unauthorizedMessage)
					}
					ctx = context.WithValue(ctx, callerTierContextKey{}, tier)
					ctx = context.WithValue(ctx, forceWorkModeContextKey{}, forceWork)
					if hdrMode := strings.TrimSpace(extra.Header.Get("X-Pavo-Mode")); hdrMode != "" {
						ctx = context.WithValue(ctx, clientModeContextKey{}, core.PersonaMode(hdrMode))
					}
				}
			}
			res, err := next(ctx, method, req)
			if err == nil && method == "initialize" {
				if initRes, ok := res.(*mcp.InitializeResult); ok && initRes != nil {
					if custom, overridden := s.effectiveInstructions(); overridden {
						cloned := *initRes
						cloned.Instructions = custom
						return &cloned, nil
					}
				}
			}
			if err == nil && method == "tools/list" {
				if list, ok := res.(*mcp.ListToolsResult); ok && list != nil {
					admin := s.isAdmin(ctx)
					filtered := *list
					filtered.Tools = make([]*mcp.Tool, 0, len(list.Tools))
					for _, tool := range list.Tools {
						if !admin && adminOnlyTools[tool.Name] {
							continue
						}
						if custom, overridden := s.toolOverride(tool.Name); overridden {
							tCopy := *tool
							tCopy.Description = custom
							filtered.Tools = append(filtered.Tools, &tCopy)
						} else {
							filtered.Tools = append(filtered.Tools, tool)
						}
					}
					return &filtered, nil
				}
			}
			return res, err
		}
	})
	mcp.AddTool(s.mcpServer, s.tool(&mcp.Tool{
		Name:        "recall_memory",
		Description: "Retrieve scoped facts, silent hints, and warnings before answering about preferences, decisions, or history. Use kb_search for project documents.",
		InputSchema: enumSchema[recallInput](map[string]enumProperty{"mode": modeProperty}),
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(false)},
	}), s.recallMemory)
	mcp.AddTool(s.mcpServer, s.tool(&mcp.Tool{
		Name:        "record_insight",
		Description: "Record one durable fact or preference with server-assigned provenance. Agent insights start as candidates. Use commit_memory for conversation turns.",
		InputSchema: enumSchema[insightInput](map[string]enumProperty{
			"disclosure_channel": {description: "Use explicit for facts that may be mentioned, or subconscious for silent calibration.", values: []any{"explicit", "subconscious"}},
		}),
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(false)},
	}), s.recordInsight)
	mcp.AddTool(s.mcpServer, s.tool(&mcp.Tool{
		Name:        "memory_forget",
		Description: "Erase a memory by recalled item ID, claim, or session lineage and block its re-ingestion. Use propose_memory_edit when the user wants a correction.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(true)},
	}), s.forgetMemory)
	mcp.AddTool(s.mcpServer, s.tool(&mcp.Tool{
		Name:        "get_persona_context",
		Description: "Read the compiled L0 persona for a mode when you need only persona context. Use bootstrap_session when you also need a scoped memory briefing.",
		InputSchema: enumSchema[personaInput](map[string]enumProperty{"mode": modeProperty}),
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(false)},
	}), s.getPersonaContext)
	s.registerExtendedTools()
	s.registerKBTools()
	s.registerResources()
	s.loadOverrides(context.Background())
	return s
}

type recallInput struct {
	Query            string   `json:"query"`
	Scopes           []string `json:"scopes,omitempty"`
	Mode             string   `json:"mode,omitempty"`
	HasWorkTools     bool     `json:"has_work_tools,omitempty"`
	BudgetTokens     int      `json:"budget_tokens,omitempty"`
	IncludeGraveyard bool     `json:"include_graveyard,omitempty"`
	TenantID         string   `json:"tenant_id,omitempty"`
}

func (s *Server) recallMemory(ctx context.Context, _ *mcp.CallToolRequest, in recallInput) (*mcp.CallToolResult, core.RecallPacket, error) {
	if strings.TrimSpace(in.Query) == "" {
		return nil, core.RecallPacket{}, errors.New("query must not be blank")
	}
	tenant := s.tenant(ctx, in.TenantID)
	mode := s.resolveMode(ctx, core.PersonaMode(in.Mode))
	packet, err := s.deps.Memory.Recall(ctx, core.RecallRequest{
		TenantID:         tenant,
		QueryText:        in.Query,
		AllowedScopes:    in.Scopes,
		ActiveMode:       s.effectivePolicyMode(mode),
		HasWorkTools:     s.effectiveWorkForMode(ctx, in.HasWorkTools, mode),
		BudgetTokens:     in.BudgetTokens,
		IncludeGraveyard: in.IncludeGraveyard,
		AccessTrack:      "mcp",
		RequestID:        uuid.NewString(),
	})
	if err != nil {
		return nil, packet, err
	}
	// The SDK's inferred schema represents this map as a JSON object.
	if packet.OmittedDiagnostics == nil {
		packet.OmittedDiagnostics = map[string]int{}
	}
	summary := fmt.Sprintf("Recalled %d explicit facts, %d subconscious hints, and %d graveyard warnings.",
		len(packet.ExplicitFacts), len(packet.SubconsciousHints), len(packet.GraveyardWarnings))
	if packet.Degraded {
		summary += " Recall returned a degraded result."
	}
	return structuredResult(summary, packet), packet, nil
}

type insightInput struct {
	Summary           string     `json:"summary"`
	ScopeDomain       string     `json:"scope_domain,omitempty"`
	ThematicScope     string     `json:"thematic_scope,omitempty"`
	SessionID         string     `json:"session_id,omitempty"`
	DisclosureChannel string     `json:"disclosure_channel,omitempty"`
	MentionPolicy     string     `json:"mention_policy,omitempty"`
	ImportanceScore   float32    `json:"importance_score,omitempty"`
	ArousalScore      float32    `json:"arousal_score,omitempty"`
	SubjectEntity     string     `json:"subject_entity,omitempty"`
	Predicate         string     `json:"predicate,omitempty"`
	ObjectValue       string     `json:"object_value,omitempty"`
	IsObjectEntity    bool       `json:"is_object_entity,omitempty"`
	ValidFrom         *time.Time `json:"valid_from,omitempty" jsonschema:"RFC3339 validity start"`
	ValidTo           *time.Time `json:"valid_to,omitempty" jsonschema:"RFC3339 validity end"`
	SourceTrustTier   string     `json:"source_trust_tier,omitempty" jsonschema:"Ignored by the server"`
}

func (s *Server) recordInsight(ctx context.Context, _ *mcp.CallToolRequest, in insightInput) (*mcp.CallToolResult, core.InsightResult, error) {
	if strings.TrimSpace(in.Summary) == "" {
		return nil, core.InsightResult{}, errors.New("summary must not be blank")
	}
	// Reject protected targets on the write path. L0 inspection uses a separate tool.
	if mentionsL0(in.ScopeDomain, in.ThematicScope, in.SessionID, in.MentionPolicy, in.SubjectEntity, in.Predicate) {
		return nil, core.InsightResult{}, errors.New("L0 persona and immutable rules are read-only")
	}
	channel := core.DisclosureChannel(in.DisclosureChannel)
	switch channel {
	case "", core.ChannelExplicit, core.ChannelSubconscious:
	default:
		return nil, core.InsightResult{}, errors.New("disclosure_channel must be explicit or subconscious")
	}
	result, err := s.deps.Memory.RecordInsight(ctx, core.InsightInput{
		TenantID:          s.deps.Config.TenantID,
		Summary:           in.Summary,
		ScopeDomain:       in.ScopeDomain,
		ThematicScope:     in.ThematicScope,
		SessionID:         in.SessionID,
		DisclosureChannel: channel,
		MentionPolicy:     in.MentionPolicy,
		ImportanceScore:   in.ImportanceScore,
		ArousalScore:      in.ArousalScore,
		TrustTier:         s.callerTier(ctx),
		SubjectEntity:     in.SubjectEntity,
		Predicate:         in.Predicate,
		ObjectValue:       in.ObjectValue,
		IsObjectEntity:    in.IsObjectEntity,
		ValidFrom:         in.ValidFrom,
		ValidTo:           in.ValidTo,
	})
	if err != nil {
		return nil, result, err
	}
	if result.BlockedByTombstone {
		return structuredResult("A memory tombstone blocked this insight.", result), result, nil
	}
	return structuredResult("Recorded insight.", result), result, nil
}

type forgetInput struct {
	MemoryID    string `json:"memory_id,omitempty"`
	Claim       string `json:"claim,omitempty"`
	SessionID   string `json:"session_id,omitempty"`
	ScopeDomain string `json:"scope_domain,omitempty"`
	Reason      string `json:"reason,omitempty"`
}

func (s *Server) forgetMemory(ctx context.Context, _ *mcp.CallToolRequest, in forgetInput) (*mcp.CallToolResult, core.ForgetResult, error) {
	if strings.TrimSpace(in.MemoryID) == "" && strings.TrimSpace(in.Claim) == "" && strings.TrimSpace(in.SessionID) == "" {
		return nil, core.ForgetResult{}, errors.New("memory_id, claim, or session_id is required")
	}
	if mentionsL0(in.MemoryID, in.Claim, in.SessionID, in.ScopeDomain) {
		return nil, core.ForgetResult{}, errors.New("L0 persona and immutable rules are read-only")
	}
	result, err := s.deps.Memory.Forget(ctx, core.ForgetRequest{
		TenantID:    s.deps.Config.TenantID,
		MemoryID:    in.MemoryID,
		Claim:       in.Claim,
		SessionID:   in.SessionID,
		ScopeDomain: in.ScopeDomain,
		Reason:      in.Reason,
	})
	if err != nil {
		return nil, result, err
	}
	summary := fmt.Sprintf("Forgot %d episodes, rejected %d edges, and quarantined %d rules.",
		result.EpisodesForgotten, result.EdgesRejected, result.RulesQuarantined)
	return structuredResult(summary, result), result, nil
}

type personaInput struct {
	Mode string `json:"mode,omitempty"`
}

func (s *Server) getPersonaContext(ctx context.Context, _ *mcp.CallToolRequest, in personaInput) (*mcp.CallToolResult, core.PersonaContext, error) {
	mode := s.resolveMode(ctx, core.PersonaMode(in.Mode))
	if mode == "" {
		mode = core.ModeCasualChat
	}
	result, err := s.readPersonaContext(ctx, mode)
	if err != nil {
		return nil, result, err
	}
	return structuredResult(fmt.Sprintf("Read-only L0 persona context for %s.", mode), result), result, nil
}

func structuredResult(summary string, payload any) *mcp.CallToolResult {
	const budget = 32768
	data, err := json.Marshal(payload)
	if err != nil {
		// The SDK reports the output encoding error when it marshals StructuredContent.
		data = []byte("null")
	}
	if len(data) > budget {
		envelope := map[string]any{
			"truncated":      true,
			"original_bytes": len(data),
			"hint":           "Text content exceeded 32KB; narrow query/filters/limit or inspect structuredContent.",
		}
		for limit := 28000; ; limit /= 2 {
			envelope["preview"] = utf8ValidPrefix(data, limit)
			encoded, _ := json.Marshal(envelope)
			// Escaping the preview as a string can expand it past the budget.
			if len(encoded) <= budget {
				data = encoded
				break
			}
		}
	}
	return &mcp.CallToolResult{Content: []mcp.Content{
		&mcp.TextContent{Text: summary},
		&mcp.TextContent{Text: string(data)},
	}}
}

// data is valid UTF-8 from json.Marshal.
func utf8ValidPrefix(data []byte, limit int) string {
	if len(data) <= limit {
		return string(data)
	}
	for !utf8.RuneStart(data[limit]) {
		limit--
	}
	return string(data[:limit])
}

var l0Reference = regexp.MustCompile(`(?i)\bl0\b|persona-repo|immutable_rules`)

func mentionsL0(fields ...string) bool {
	for _, field := range fields {
		if l0Reference.MatchString(field) {
			return true
		}
	}
	return false
}
