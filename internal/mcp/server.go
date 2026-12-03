package mcp

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vitacore/vitacore/internal/config"
	"github.com/vitacore/vitacore/internal/core"
)

// Dependencies supplies the services and server-owned trust tier for this transport.
type Dependencies struct {
	Config           config.Config
	Memory           core.MemoryService
	Persona          core.PersonaInspector
	DefaultTrustTier core.TrustTier
	Governance       core.GovernanceService
	Dream            core.DreamService
	KnowledgeBase    core.KnowledgeBaseService
}

// Server exposes VitaCore tools and read-only resources over HTTP or stdio.
type Server struct {
	deps      Dependencies
	mcpServer *mcp.Server
}

type callerTierContextKey struct{}
type forceWorkModeContextKey struct{}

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
		return errors.New("administrator authorization required")
	}
	return nil
}

func forceWorkModeFromCtx(ctx context.Context) bool {
	value, _ := ctx.Value(forceWorkModeContextKey{}).(bool)
	return value
}

func (s *Server) effectiveHasWorkTools(ctx context.Context, requested bool) bool {
	return requested || s.deps.Config.ForceWorkMode || forceWorkModeFromCtx(ctx)
}

func NewServer(deps Dependencies) *Server {
	s := &Server{
		deps: deps,
		mcpServer: mcp.NewServer(&mcp.Implementation{
			Name: "vitacore-pavo", Version: "0.1.0",
		}, nil),
	}
	s.mcpServer.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if req != nil {
				if extra := req.GetExtra(); extra != nil && extra.Header != nil {
					tier, forceWork, _, ok := s.resolveHTTPAuth(extra.Header)
					if !ok {
						return nil, errors.New("unauthorized")
					}
					ctx = context.WithValue(ctx, callerTierContextKey{}, tier)
					ctx = context.WithValue(ctx, forceWorkModeContextKey{}, forceWork)
				}
			}
			return next(ctx, method, req)
		}
	})
	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name: "recall_memory", Description: "Recall scoped memories.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(false)},
	}, s.recallMemory)
	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name: "record_insight", Description: "Record an insight in memory with server-assigned provenance.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(false)},
	}, s.recordInsight)
	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name: "memory_forget", Description: "Forget a memory, claim, or session lineage.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(true)},
	}, s.forgetMemory)
	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name: "get_persona_context", Description: "Inspect the read-only L0 persona for a mode.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(false)},
	}, s.getPersonaContext)
	s.registerExtendedTools()
	s.registerKBTools()
	s.registerResources()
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
	packet, err := s.deps.Memory.Recall(ctx, core.RecallRequest{
		TenantID:         tenant,
		QueryText:        in.Query,
		AllowedScopes:    in.Scopes,
		ActiveMode:       core.PersonaMode(in.Mode),
		HasWorkTools:     s.effectiveHasWorkTools(ctx, in.HasWorkTools),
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
	return textResult(summary), packet, nil
}

type insightInput struct {
	Summary           string     `json:"summary"`
	ScopeDomain       string     `json:"scope_domain,omitempty"`
	ThematicScope     string     `json:"thematic_scope,omitempty"`
	SessionID         string     `json:"session_id,omitempty"`
	DisclosureChannel string     `json:"disclosure_channel,omitempty" jsonschema:"explicit or subconscious"`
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
	if mentionsL0(in.Summary, in.ScopeDomain, in.ThematicScope, in.SessionID, in.MentionPolicy,
		in.SubjectEntity, in.Predicate, in.ObjectValue) {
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
		return textResult("A memory tombstone blocked this insight."), result, nil
	}
	return textResult("Recorded insight."), result, nil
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
	return textResult(summary), result, nil
}

type personaInput struct {
	Mode string `json:"mode,omitempty"`
}

func (s *Server) getPersonaContext(ctx context.Context, _ *mcp.CallToolRequest, in personaInput) (*mcp.CallToolResult, core.PersonaContext, error) {
	mode := core.PersonaMode(in.Mode)
	if mode == "" {
		mode = core.ModeCasualChat
	}
	result, err := s.readPersonaContext(ctx, mode)
	if err != nil {
		return nil, result, err
	}
	return textResult(fmt.Sprintf("Read-only L0 persona context for %s.", mode)), result, nil
}

func textResult(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}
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
