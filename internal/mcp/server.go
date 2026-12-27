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
	"github.com/vitacore/vitacore/internal/codegraph"
	"github.com/vitacore/vitacore/internal/config"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/insight"
	"github.com/vitacore/vitacore/internal/mcpaudit"
)

type mcpTool = mcp.Tool

// Dependencies supplies the services and server-owned trust tier for this transport.
type Dependencies struct {
	Config           config.Config
	Graph            codegraph.Reader
	Pool             *pgxpool.Pool
	Memory           core.MemoryService
	Persona          core.PersonaInspector
	DefaultTrustTier core.TrustTier
	Governance       core.GovernanceService
	Dream            core.DreamService
	KnowledgeBase    core.KnowledgeBaseService
	Explorer         core.ExplorerService
	Audit            *mcpaudit.Logger
}

// Server exposes VitaCore tools and read-only resources over HTTP or stdio.
type Server struct {
	deps                Dependencies
	mcpServer           *mcp.Server
	audit               *mcpaudit.Logger
	ownsAudit           bool
	overrideMu          sync.RWMutex
	defaultDescriptions map[string]string
	agent               agentCatalog
	skillsMu            sync.RWMutex
	builtinSkills       map[string]loadedSkill
	skillsDir           string
	skillsFingerprint   string
	skillsPageSize      int
	skills              *skillCatalog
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
	"kb_upsert_category": true, "kb_review_proposal": true,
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

func (s *Server) incognito(ctx context.Context) bool {
	return s.effectivePolicyMode(s.resolveMode(ctx, "")) == core.ModeIncognito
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
	skillsTTL := skillCacheTTLMs
	if strings.TrimSpace(deps.Config.SkillsDir) != "" {
		skillsTTL = 0
	}
	auditLogger := deps.Audit
	ownsAudit := false
	if auditLogger == nil && strings.TrimSpace(deps.Config.MCPAuditPath) != "" {
		auditLogger = mcpaudit.New(AuditOptionsFromConfig(deps.Config))
		ownsAudit = auditLogger != nil
	}
	s := &Server{
		deps:      deps,
		audit:     auditLogger,
		ownsAudit: ownsAudit,
		mcpServer: mcp.NewServer(&mcp.Implementation{
			Name: "vitacore-pavo", Version: "0.1.0",
		}, &mcp.ServerOptions{
			Instructions: serverInstructions,
			Capabilities: &mcp.ServerCapabilities{
				Logging: &mcp.LoggingCapabilities{},
				Extensions: map[string]any{
					skillsExtensionID: map[string]any{
						"directoryRead": true,
					},
				},
			},
			SetCacheable: func(_ context.Context, req mcp.Request, cache *mcp.Cacheable) {
				switch r := req.(type) {
				case *mcp.ListToolsRequest, *mcp.ServerRequest[*mcp.DiscoverParams]:
					cache.CacheScope = "private"
				case *mcp.ReadResourceRequest:
					if r.Params != nil && strings.HasPrefix(r.Params.URI, vfsResourcePrefix) {
						cache.CacheScope = "private"
						cache.TTLMs = 0
					}
					if r.Params != nil && strings.HasPrefix(r.Params.URI, skillURIScheme) {
						cache.CacheScope = skillCacheScope
						cache.TTLMs = skillsTTL
					}
				}
			},
		}),
	}
	s.mcpServer.AddReceivingMiddleware(s.receive)
	registerTool(s, &mcp.Tool{
		Name:        "recall_memory",
		Description: "Recall preferences or shared work by project and feature or date. If only later discussion appears, try the feature alone. Follow codes with kb_get_record. Keep silent hints private.",
		InputSchema: enumSchema[recallInput](map[string]enumProperty{"mode": modeProperty}),
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(false)},
	}, s.recallMemory)
	registerTool(s, &mcp.Tool{
		Name:        "record_insight",
		Description: "After recall_memory save one new decision or tested lesson (conditions, outcome, limits, next). Check ID/trust/hints. Correct via update_memory.",
		InputSchema: enumSchema[insightInput](map[string]enumProperty{
			"kind":               {description: "memory: conclusion, fact: triple, event: experience, lesson: tested method, impression: tentative view.", values: []any{"memory", "fact", "event", "lesson", "impression"}},
			"disclosure_channel": {description: "explicit for mentionable material, subconscious for silent calibration.", values: []any{"explicit", "subconscious"}},
			"mention_policy":     {description: "Default explicit_ask_only. Reserve proactive_ok for safe unprompted mention.", values: []any{"proactive_ok", "implicit_only", "explicit_ask_only", "never_cross_domain"}},
		}),
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(false)},
	}, s.recordInsight)
	registerTool(s, &mcp.Tool{
		Name:        "update_memory",
		Description: "Recall first. Correct an episode in place or replace an active fact edge, never an event ID. Supply reason and any changed object_value. Recall again and check the replacement edge. Preserve one-off limits.",
		InputSchema: enumSchema[updateMemoryInput](map[string]enumProperty{
			"disclosure_channel": {description: "Optional new disclosure channel (explicit or subconscious).", values: []any{"explicit", "subconscious"}},
			"mode":               modeProperty,
		}),
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(false)},
	}, s.updateMemory)
	registerTool(s, &mcp.Tool{
		Name:        "memory_forget",
		Description: "Explicit erasure only. Choose one memory_id, claim or session_id. Session erasure cascades and blocks re-entry. Use update_memory for corrections.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(true)},
	}, s.forgetMemory)
	s.registerExtendedTools()
	s.registerTimeline()
	s.registerKBTools()
	s.registerVFS()
	if s.deps.Graph == nil && deps.Config.CodeGraphDir != "" {
		s.deps.Graph = codegraph.SQLite{Dir: deps.Config.CodeGraphDir, Tenant: s.tenantID()}
	}
	s.registerCodeGraph()
	s.registerSource()
	s.registerVault()
	s.registerAgentCatalog()
	s.registerResources()
	s.registerSkills()
	s.loadOverrides(context.Background())
	return s
}

type recallInput struct {
	IncludeArchives  *bool              `json:"include_archives,omitempty" jsonschema:"Suggest dossier titles for undated topics (default true)."`
	Query            string             `json:"query"`
	TimeWindow       *core.RecallWindow `json:"time_window,omitempty" jsonschema:"Filter by occurrence/validity; overrides date inference."`
	QueryTimestamp   *time.Time         `json:"query_timestamp,omitempty" jsonschema:"RFC3339 reference for relative dates with tz offset."`
	Trace            bool               `json:"trace,omitempty" jsonschema:"Explain ranks of returned explicit items."`
	Scopes           []string           `json:"scopes,omitempty" jsonschema:"All by default. Filter by general, work, project, knowledge, personal_life."`
	Mode             string             `json:"mode,omitempty"`
	HasWorkTools     bool               `json:"has_work_tools,omitempty" jsonschema:"Coding/ops context hint."`
	BudgetTokens     int                `json:"budget_tokens,omitempty" jsonschema:"Default 1500, maximum 1800."`
	IncludeGraveyard bool               `json:"include_graveyard,omitempty" jsonschema:"Include failed approaches before retrying."`
	TenantID         string             `json:"tenant_id,omitempty"`
}

func (s *Server) recallMemory(ctx context.Context, _ *mcp.CallToolRequest, in recallInput) (*mcp.CallToolResult, core.RecallPacket, error) {
	if strings.TrimSpace(in.Query) == "" {
		return nil, core.RecallPacket{}, errors.New("query must not be blank")
	}
	if !in.TimeWindow.Valid() {
		return nil, core.RecallPacket{}, errors.New("time_window requires start < end (RFC3339)")
	}
	tenant := s.tenant(ctx, in.TenantID)
	mode := s.resolveMode(ctx, core.PersonaMode(in.Mode))
	packet, err := s.deps.Memory.Recall(ctx, core.RecallRequest{
		IncludeArchives:  s.deps.KnowledgeBase != nil && (in.IncludeArchives == nil || *in.IncludeArchives),
		TenantID:         tenant,
		QueryText:        in.Query,
		TimeWindow:       in.TimeWindow,
		QueryTimestamp:   in.QueryTimestamp,
		Trace:            in.Trace,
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
	HasWorkTools      bool       `json:"has_work_tools,omitempty"`
	Kind              string     `json:"kind,omitempty" jsonschema:"memory for a standalone conclusion; fact for a grounded triple; event for a shared experience; lesson for a reusable method; impression for a tentative view of the owner. For documents use kb_search and KB tools."`
	OccurredAt        *time.Time `json:"occurred_at,omitempty" jsonschema:"RFC3339 time of an event or lesson, only when known. Omit for recording time."`
	Summary           string     `json:"summary" jsonschema:"Self-contained account; use {{owner}}/{{agent}} for current pair. Project + feature + ticket/path, context, attempts, outcome, limits and next."`
	ScopeDomain       string     `json:"scope_domain,omitempty" jsonschema:"Tag: general (default), work, project, knowledge, personal_life."`
	ThematicScope     string     `json:"thematic_scope,omitempty" jsonschema:"Optional sub-topic (auto-set for memory, impression, event or lesson)."`
	SessionID         string     `json:"session_id,omitempty" jsonschema:"Host ID or bootstrap fallback_session_id."`
	DisclosureChannel string     `json:"disclosure_channel,omitempty"`
	MentionPolicy     string     `json:"mention_policy,omitempty"`
	ImportanceScore   float32    `json:"importance_score,omitempty" jsonschema:"0.0-1.0 importance."`
	ArousalScore      float32    `json:"arousal_score,omitempty" jsonschema:"0.0-1.0 emotional salience."`
	SubjectEntity     string     `json:"subject_entity,omitempty" jsonschema:"For kind=fact: subject entity (literal User for owner, not {{owner}})."`
	Predicate         string     `json:"predicate,omitempty" jsonschema:"Registered fact predicate, e.g. uses_tech or decided_on."`
	ObjectValue       string     `json:"object_value,omitempty" jsonschema:"For kind=fact: object value or entity."`
	IsObjectEntity    bool       `json:"is_object_entity,omitempty" jsonschema:"For kind=fact: true if object_value is an entity node."`
	ValidFrom         *time.Time `json:"valid_from,omitempty" jsonschema:"RFC3339 validity start"`
	ValidTo           *time.Time `json:"valid_to,omitempty" jsonschema:"RFC3339 validity end"`
	SourceTrustTier   string     `json:"source_trust_tier,omitempty" jsonschema:"Ignored by the server"`
}

func (in *insightInput) normalizeKind() error {
	if in.OccurredAt != nil && (in.OccurredAt.IsZero() || in.OccurredAt.After(time.Now().Add(time.Minute))) {
		return errors.New("occurred_at must be a past event")
	}
	switch in.Kind {
	case "":
	case "fact":
		if strings.TrimSpace(in.SubjectEntity) == "" || strings.TrimSpace(in.Predicate) == "" || strings.TrimSpace(in.ObjectValue) == "" {
			return errors.New("kind=fact requires subject_entity, predicate and object_value")
		}
	case "memory", "event", "lesson", "impression":
		if in.SubjectEntity != "" || in.Predicate != "" || in.ObjectValue != "" || in.ValidFrom != nil || in.ValidTo != nil {
			return errors.New("memory/event/lesson/impression uses occurred_at, not fact fields")
		}
		if in.Kind == "memory" || in.Kind == "impression" {
			in.ThematicScope = in.Kind
		} else if in.Kind == "event" {
			in.ThematicScope = "shared_experience"
		} else {
			in.ThematicScope = "lesson"
		}
		if in.MentionPolicy == "" {
			in.MentionPolicy = "explicit_ask_only"
		}
	default:
		return errors.New("use memory, fact, event, impression or lesson; for an archive start with kb_search")
	}
	if in.OccurredAt != nil && in.Predicate != "" {
		return errors.New("use valid_from and valid_to for facts")
	}
	return nil
}

func (s *Server) recordInsight(ctx context.Context, _ *mcp.CallToolRequest, in insightInput) (*mcp.CallToolResult, core.InsightResult, error) {
	in.ScopeDomain = strings.ToLower(strings.TrimSpace(in.ScopeDomain))
	in.SessionID = strings.TrimSpace(in.SessionID)
	in.ThematicScope = strings.TrimSpace(in.ThematicScope)
	in.Summary = insight.NormalizeSummary(in.Summary)
	if in.Summary == "" {
		return nil, core.InsightResult{}, errors.New("summary must not be blank")
	}
	// Reject protected targets on the write path. L0 inspection uses a separate tool.
	if mentionsL0(in.ScopeDomain, in.ThematicScope, in.SessionID, in.MentionPolicy, in.SubjectEntity, in.Predicate) {
		return nil, core.InsightResult{}, errors.New("L0 persona and immutable rules are read-only")
	}
	if err := in.normalizeKind(); err != nil {
		return nil, core.InsightResult{}, err
	}
	if err := checkFact(in.SubjectEntity, in.Predicate, in.ObjectValue, in.IsObjectEntity, in.ValidFrom, in.ValidTo); err != nil {
		return nil, core.InsightResult{}, err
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
	if len(core.ResolveEffectiveScopes([]string{scope}, s.effectivePolicyMode(mode), s.effectiveWorkForMode(ctx, in.HasWorkTools, mode))) == 0 {
		return nil, core.InsightResult{}, errors.New("memory scope is outside the active mode boundaries")
	}
	result, err := s.deps.Memory.RecordInsight(ctx, core.InsightInput{
		TenantID: s.deps.Config.TenantID,
		Summary:  in.Summary,
		Kind:     in.Kind, OccurredAt: in.OccurredAt,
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
	writeNamedValues(&text, "Event ID", result.EventID, "Episode ID", result.EpisodeID, "Edge ID", result.EdgeID, "Trust state", result.TrustState)
	result.Hints = insight.WriteHints(in.Summary, scope, in.SessionID == "")
	if len(result.CandidateIDs) > 0 {
		result.Hints = append(result.Hints, "相近经验 "+strings.Join(result.CandidateIDs, ", ")+"。先 recall_memory 核对条件，仅确认推翻旧经验时用 link_memory(corrects，新→旧)，再召回复核。")
	}
	if result.ConflictFlag {
		result.Hints = append(result.Hints, "先用 query_graph 核对 conflicting_edge_ids，再用 update_memory 修正当前事实值，勿重复新建。")
		fmt.Fprintf(&text, "\n\n检测到与已有排他事实冲突（冲突边 ID: %s），已暂存为 candidate；请核实当前值。",
			strings.Join(result.ConflictingEdgeIDs, ", "))
	}
	if result.RedactedSecrets > 0 {
		fmt.Fprintf(&text, "\n\nRedacted secrets: %d", result.RedactedSecrets)
	}
	return textResult(text.String() + hintText(result.Hints)), result, nil
}

type updateMemoryInput struct {
	HasWorkTools      bool       `json:"has_work_tools,omitempty"`
	MemoryID          string     `json:"memory_id" jsonschema:"Episode or active edge ID from recall_memory/query_graph."`
	NewContent        string     `json:"new_content" jsonschema:"Complete replacement including conditions, corrected result and next."`
	Reason            string     `json:"reason,omitempty" jsonschema:"Why the memory changed or was corrected."`
	ScopeDomain       string     `json:"scope_domain,omitempty" jsonschema:"New tag: general, work, project, knowledge, personal_life."`
	DisclosureChannel string     `json:"disclosure_channel,omitempty"`
	ImportanceScore   *float32   `json:"importance_score,omitempty" jsonschema:"0.0-1.0 importance."`
	ArousalScore      *float32   `json:"arousal_score,omitempty" jsonschema:"0.0-1.0 emotional salience."`
	ObjectValue       string     `json:"object_value,omitempty" jsonschema:"Required if a fact edge value changed."`
	IsObjectEntity    *bool      `json:"is_object_entity,omitempty"`
	ObjectEntityType  string     `json:"object_entity_type,omitempty"`
	ValidFrom         *time.Time `json:"valid_from,omitempty" jsonschema:"RFC3339 validity start."`
	ValidTo           *time.Time `json:"valid_to,omitempty" jsonschema:"RFC3339 validity end."`
	Mode              string     `json:"mode,omitempty"`
	TenantID          string     `json:"tenant_id,omitempty"`
}

func (s *Server) updateMemory(ctx context.Context, _ *mcp.CallToolRequest, in updateMemoryInput) (*mcp.CallToolResult, core.MemoryUpdateResult, error) {
	in.MemoryID = strings.TrimSpace(in.MemoryID)
	in.ScopeDomain = strings.ToLower(strings.TrimSpace(in.ScopeDomain))
	in.NewContent = insight.NormalizeSummary(in.NewContent)
	if strings.TrimSpace(in.MemoryID) == "" || strings.TrimSpace(in.NewContent) == "" {
		return nil, core.MemoryUpdateResult{}, errors.New("memory_id and new_content must not be blank")
	}
	if err := checkInterval(in.ValidFrom, in.ValidTo); err != nil {
		return nil, core.MemoryUpdateResult{}, err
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
	allowedScopes := core.ResolveEffectiveScopes(nil, s.effectivePolicyMode(mode), s.effectiveWorkForMode(ctx, in.HasWorkTools, mode))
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
	text.WriteString("已更新记忆。请再用 recall_memory 按主题核对新内容和旧事实是否仍生效。")
	if result.Kind == "fact" && strings.TrimSpace(in.ObjectValue) == "" {
		text.WriteString(" 本次沿用旧图谱值。若决定、偏好或状态的值已变化，请用新 ID 同步修正 object_value。")
	}
	writeNamedValues(&text, "Memory ID", result.MemoryID, "Previous ID", result.PreviousID, "Kind", result.Kind, "Trust state", result.TrustState)
	if result.SupersededCount > 0 {
		fmt.Fprintf(&text, "\n\nSuperseded edges: %d", result.SupersededCount)
	}
	if result.RedactedSecrets > 0 {
		fmt.Fprintf(&text, "\n\nRedacted secrets: %d", result.RedactedSecrets)
	}
	result.Hints = insight.WriteHints(in.NewContent, in.ScopeDomain, false)
	if strings.TrimSpace(in.Reason) == "" {
		result.Hints = append(result.Hints, "修正时附 reason，说明变化依据与适用边界。")
	}
	return textResult(text.String() + hintText(result.Hints)), result, nil
}

type forgetInput struct {
	MemoryID    string `json:"memory_id,omitempty" jsonschema:"Target ID (exclusive with claim/session_id)."`
	Claim       string `json:"claim,omitempty" jsonschema:"Claim text (exclusive with memory_id/session_id)."`
	SessionID   string `json:"session_id,omitempty" jsonschema:"Session ID; cascades (exclusive with memory_id/claim)."`
	ScopeDomain string `json:"scope_domain,omitempty" jsonschema:"Tag filter: general, work, project, knowledge, personal_life."`
	Reason      string `json:"reason,omitempty"`
}

func (s *Server) forgetMemory(ctx context.Context, _ *mcp.CallToolRequest, in forgetInput) (*mcp.CallToolResult, core.ForgetResult, error) {
	in.MemoryID, in.Claim, in.SessionID = strings.TrimSpace(in.MemoryID), strings.TrimSpace(in.Claim), strings.TrimSpace(in.SessionID)
	if err := checkForgetTarget(in.MemoryID, in.Claim, in.SessionID); err != nil {
		return nil, core.ForgetResult{}, err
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
