package mcp

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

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
	mode := s.resolveMode(ctx, "")
	return strings.HasPrefix(string(mode), "work_") || s.modeIsolation(mode) == "work_isolated"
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
		Description: "Retrieve scoped explicit facts, silent subconscious hints, and graveyard warnings before answering about the user, preferences, past decisions, or history. Omit mode unless switching; use kb_search for structured project documents.",
		InputSchema: enumSchema[recallInput](map[string]enumProperty{"mode": modeProperty}),
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(false)},
	}), s.recallMemory)
	mcp.AddTool(s.mcpServer, s.tool(&mcp.Tool{
		Name:        "record_insight",
		Description: "Record one durable fact or preference. Non-conflicting insights take effect immediately as verified; exclusive fact conflicts stage as candidates for update_memory or review. Use commit_memory for conversation turns.",
		InputSchema: enumSchema[insightInput](map[string]enumProperty{
			"disclosure_channel": {description: "Use explicit for facts that may be mentioned, or subconscious for silent calibration.", values: []any{"explicit", "subconscious"}},
		}),
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(false)},
	}), s.recordInsight)
	mcp.AddTool(s.mcpServer, s.tool(&mcp.Tool{
		Name:        "update_memory",
		Description: "Directly update or supersede an existing recalled memory (episode or fact edge) by memory_id when the user changes preferences, updates status, or corrects an outdated detail—without creating a blocking tombstone.",
		InputSchema: enumSchema[updateMemoryInput](map[string]enumProperty{
			"disclosure_channel": {description: "Optional new disclosure channel (explicit or subconscious).", values: []any{"explicit", "subconscious"}},
			"mode":               modeProperty,
		}),
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(false)},
	}), s.updateMemory)
	mcp.AddTool(s.mcpServer, s.tool(&mcp.Tool{
		Name:        "memory_forget",
		Description: "Erase a memory by recalled item ID, claim, or session lineage and block its re-ingestion. Use update_memory when correcting or updating a preference/fact so the new value is not blocked by a tombstone.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(true)},
	}), s.forgetMemory)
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
	return textResult(formatRecallText(packet)), packet, nil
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
	scope := strings.TrimSpace(in.ScopeDomain)
	if scope == "" {
		scope = "general"
	}
	mode := s.resolveMode(ctx, "")
	if len(core.ResolveEffectiveScopes([]string{scope}, s.effectivePolicyMode(mode), s.effectiveWorkForMode(ctx, false, mode))) == 0 {
		return nil, core.InsightResult{}, errors.New("memory scope is outside the active mode boundaries")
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
		return textResult("A memory tombstone blocked this insight. " + result.TombstoneReason), result, nil
	}
	var text strings.Builder
	text.WriteString("Recorded insight.")
	writeNamedValues(&text, "Episode ID", result.EpisodeID, "Edge ID", result.EdgeID, "Trust state", result.TrustState)
	if result.ConflictFlag {
		fmt.Fprintf(&text, "\n\n检测到与已有排他事实冲突（冲突边 ID: %s），已暂存为 candidate；若用户当前状态已变更，可直接调用 update_memory(memory_id=...) 取代旧事实。",
			strings.Join(result.ConflictingEdgeIDs, ", "))
	}
	if result.RedactedSecrets > 0 {
		fmt.Fprintf(&text, "\n\nRedacted secrets: %d", result.RedactedSecrets)
	}
	return textResult(text.String()), result, nil
}

type updateMemoryInput struct {
	MemoryID          string     `json:"memory_id"`
	NewContent        string     `json:"new_content"`
	Reason            string     `json:"reason,omitempty"`
	ScopeDomain       string     `json:"scope_domain,omitempty"`
	DisclosureChannel string     `json:"disclosure_channel,omitempty"`
	ImportanceScore   *float32   `json:"importance_score,omitempty"`
	ArousalScore      *float32   `json:"arousal_score,omitempty"`
	ObjectValue       string     `json:"object_value,omitempty"`
	IsObjectEntity    *bool      `json:"is_object_entity,omitempty"`
	ObjectEntityType  string     `json:"object_entity_type,omitempty"`
	ValidFrom         *time.Time `json:"valid_from,omitempty" jsonschema:"RFC3339 validity start for edge replacement"`
	ValidTo           *time.Time `json:"valid_to,omitempty" jsonschema:"RFC3339 validity end for edge replacement"`
	Mode              string     `json:"mode,omitempty"`
	TenantID          string     `json:"tenant_id,omitempty"`
}

func (s *Server) updateMemory(ctx context.Context, _ *mcp.CallToolRequest, in updateMemoryInput) (*mcp.CallToolResult, core.MemoryUpdateResult, error) {
	if strings.TrimSpace(in.MemoryID) == "" || strings.TrimSpace(in.NewContent) == "" {
		return nil, core.MemoryUpdateResult{}, errors.New("memory_id and new_content must not be blank")
	}
	if mentionsL0(in.MemoryID, in.ScopeDomain, in.ObjectValue) {
		return nil, core.MemoryUpdateResult{}, errors.New("L0 persona and immutable rules are read-only")
	}
	channel := core.DisclosureChannel(in.DisclosureChannel)
	switch channel {
	case "", core.ChannelExplicit, core.ChannelSubconscious:
	default:
		return nil, core.MemoryUpdateResult{}, errors.New("disclosure_channel must be explicit or subconscious")
	}
	mode := s.resolveMode(ctx, core.PersonaMode(in.Mode))
	allowedScopes := core.ResolveEffectiveScopes(nil, s.effectivePolicyMode(mode), s.effectiveWorkForMode(ctx, false, mode))
	if len(allowedScopes) == 0 {
		return nil, core.MemoryUpdateResult{}, errors.New("memory updates are disabled in incognito mode")
	}
	result, err := s.deps.Memory.UpdateMemory(ctx, core.MemoryUpdateInput{
		TenantID:          s.tenant(ctx, in.TenantID),
		MemoryID:          in.MemoryID,
		NewContent:        in.NewContent,
		Reason:            in.Reason,
		ScopeDomain:       in.ScopeDomain,
		DisclosureChannel: channel,
		ImportanceScore:   in.ImportanceScore,
		ArousalScore:      in.ArousalScore,
		ObjectValue:       in.ObjectValue,
		IsObjectEntity:    in.IsObjectEntity,
		ObjectEntityType:  in.ObjectEntityType,
		ValidFrom:         in.ValidFrom,
		ValidTo:           in.ValidTo,
		AllowedScopes:     allowedScopes,
		TrustTier:         s.callerTier(ctx),
	})
	if err != nil {
		return nil, result, err
	}
	if result.BlockedByTombstone {
		return textResult("更新内容命中了遗忘墓碑而被拦截：" + result.TombstoneReason), result, nil
	}
	var text strings.Builder
	text.WriteString("已更新记忆。")
	writeNamedValues(&text, "Memory ID", result.MemoryID, "Previous ID", result.PreviousID, "Kind", result.Kind, "Trust state", result.TrustState)
	if result.SupersededCount > 0 {
		fmt.Fprintf(&text, "\n\nSuperseded edges: %d", result.SupersededCount)
	}
	if result.RedactedSecrets > 0 {
		fmt.Fprintf(&text, "\n\nRedacted secrets: %d", result.RedactedSecrets)
	}
	return textResult(text.String()), result, nil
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
	if result.SessionForgotten {
		summary += fmt.Sprintf("\n\nErased %d turns and cancelled %d jobs for the forgotten session.", result.TurnsErased, result.JobsCancelled)
	}
	if result.ModelsDeleted > 0 || result.DreamProposalsRedacted > 0 {
		summary += fmt.Sprintf("\n\nDeleted %d models and redacted %d dream proposals.", result.ModelsDeleted, result.DreamProposalsRedacted)
	}
	if result.TombstoneID != "" {
		summary += "\n\nTombstone ID: " + result.TombstoneID
	}
	return textResult(summary), result, nil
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
