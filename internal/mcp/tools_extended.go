package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"regexp"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vitacore/vitacore/internal/core"
)

var (
	errGovernanceUnavailable = errors.New("memory governance service is unavailable")
	errDreamUnavailable      = errors.New("dream service is unavailable")
)

func (s *Server) registerExtendedTools() {
	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name: "memory_briefing", Description: "Read pinned mental models, verified facts, and active dead ends.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(false)},
	}, s.memoryBriefing)
	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name: "query_graph", Description: "Query the scoped bitemporal memory graph.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(false)},
	}, s.queryGraph)
	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name: "check_dead_ends", Description: "Search or list active dead ends.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(false)},
	}, s.checkDeadEnds)
	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name: "dream_inspect", Description: "Inspect a dream run and its staged proposals.",
		Annotations:  &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(false)},
		OutputSchema: rawJSONSchema[core.DreamInspectResult](&jsonschema.Schema{}),
	}, s.dreamInspect)
	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name: "propose_memory_edit", Description: "Stage a memory edit for review using server-assigned provenance.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(false)},
		InputSchema: rawJSONSchema[memoryEditInput](&jsonschema.Schema{Types: []string{"object", "string"}}),
	}, s.proposeMemoryEdit)
	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name: "dream_trigger", Description: "Enqueue a dream consolidation job.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(false)},
	}, s.dreamTrigger)
	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name: "dream_decide", Description: "Apply a review decision to a dream run.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(true)},
	}, s.dreamDecide)
	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name: "reflect_synthesis", Description: "Synthesize evidence on a topic and stage any resulting proposal.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(false)},
	}, s.reflectSynthesis)
}

// RawMessage encodes embedded JSON, although reflection sees a byte slice.
func rawJSONSchema[T any](raw *jsonschema.Schema) *jsonschema.Schema {
	schema, err := jsonschema.For[T](&jsonschema.ForOptions{
		TypeSchemas: map[reflect.Type]*jsonschema.Schema{reflect.TypeFor[json.RawMessage](): raw},
	})
	if err != nil {
		panic(err)
	}
	return schema
}

func (s *Server) tenant(override string) string {
	if override != "" {
		return override
	}
	if s.deps.Config.TenantID != "" {
		return s.deps.Config.TenantID
	}
	return core.DefaultTenantID
}

type scopedInput struct {
	Scopes       []string         `json:"scopes,omitempty"`
	Mode         core.PersonaMode `json:"mode,omitempty"`
	HasWorkTools bool             `json:"has_work_tools,omitempty"`
	TenantID     string           `json:"tenant_id,omitempty"`
}

type briefingInput struct {
	scopedInput
	Topic string `json:"topic,omitempty"`
}

func (s *Server) memoryBriefing(ctx context.Context, _ *mcp.CallToolRequest, in briefingInput) (*mcp.CallToolResult, core.MemoryBriefing, error) {
	if s.deps.Governance == nil {
		return nil, core.MemoryBriefing{}, errGovernanceUnavailable
	}
	result, err := s.deps.Governance.Briefing(ctx, core.MemoryBriefingRequest{
		TenantID: s.tenant(in.TenantID), Topic: in.Topic, AllowedScopes: in.Scopes,
		ActiveMode: in.Mode, HasWorkTools: in.HasWorkTools,
	})
	return nil, result, err
}

type graphInput struct {
	scopedInput
	QueryText  string     `json:"query_text"`
	AsOf       *time.Time `json:"as_of,omitempty" jsonschema:"RFC3339 point in valid time"`
	MaxDepth   int        `json:"max_depth,omitempty"`
	MaxResults int        `json:"max_results,omitempty"`
}

func (s *Server) queryGraph(ctx context.Context, _ *mcp.CallToolRequest, in graphInput) (*mcp.CallToolResult, core.GraphQueryResult, error) {
	if s.deps.Governance == nil {
		return nil, core.GraphQueryResult{}, errGovernanceUnavailable
	}
	if strings.TrimSpace(in.QueryText) == "" {
		return nil, core.GraphQueryResult{}, errors.New("query_text must not be blank")
	}
	result, err := s.deps.Governance.QueryGraph(ctx, core.GraphQueryRequest{
		TenantID: s.tenant(in.TenantID), QueryText: in.QueryText, AllowedScopes: in.Scopes,
		ActiveMode: in.Mode, HasWorkTools: in.HasWorkTools, AsOfTime: in.AsOf,
		MaxDepth: in.MaxDepth, MaxResults: in.MaxResults,
	})
	return nil, result, err
}

type deadEndsInput struct {
	Query      string   `json:"query,omitempty"`
	Scopes     []string `json:"scopes,omitempty"`
	MaxResults int      `json:"max_results,omitempty"`
	TenantID   string   `json:"tenant_id,omitempty"`
}

type deadEndsResult struct {
	Entries []core.GraveyardEntry `json:"entries"`
}

func (s *Server) checkDeadEnds(ctx context.Context, _ *mcp.CallToolRequest, in deadEndsInput) (*mcp.CallToolResult, deadEndsResult, error) {
	tenant := s.tenant(in.TenantID)
	if strings.TrimSpace(in.Query) != "" {
		if s.deps.Memory == nil {
			return nil, deadEndsResult{}, errors.New("memory service is unavailable")
		}
		entries, err := s.deps.Memory.SearchGraveyard(ctx, tenant, in.Scopes, in.Query, in.MaxResults)
		return nil, deadEndsResult{Entries: entries}, err
	}
	if s.deps.Governance == nil {
		return nil, deadEndsResult{}, errGovernanceUnavailable
	}
	entries, err := s.deps.Governance.ListActiveGraveyard(ctx, tenant, in.Scopes, in.MaxResults)
	return nil, deadEndsResult{Entries: entries}, err
}

type dreamInspectInput struct {
	DreamRunID        string `json:"dream_run_id,omitempty"`
	TenantID          string `json:"tenant_id,omitempty"`
	IncludeHumanDiary bool   `json:"include_human_diary,omitempty" jsonschema:"Include the diary for human review only"`
}

func (s *Server) dreamInspect(ctx context.Context, _ *mcp.CallToolRequest, in dreamInspectInput) (*mcp.CallToolResult, core.DreamInspectResult, error) {
	if s.deps.Dream == nil {
		return nil, core.DreamInspectResult{}, errDreamUnavailable
	}
	result, err := s.deps.Dream.InspectWithOptions(ctx, s.tenant(in.TenantID), in.DreamRunID, in.IncludeHumanDiary)
	if !in.IncludeHumanDiary {
		result.NarrativeDiary = ""
	}
	return nil, result, err
}

type memoryEditInput struct {
	TargetTable     string          `json:"target_table"`
	TargetID        string          `json:"target_id,omitempty"`
	ScopeDomain     string          `json:"scope_domain,omitempty"`
	ProposedChange  json.RawMessage `json:"proposed_change"`
	Reason          string          `json:"reason"`
	TenantID        string          `json:"tenant_id,omitempty"`
	TrustTier       string          `json:"trust_tier,omitempty" jsonschema:"Ignored by the server"`
	SourceTrustTier string          `json:"source_trust_tier,omitempty" jsonschema:"Ignored by the server"`
}

var protectedEditTarget = regexp.MustCompile(`(?i)(^|[^a-z0-9])l0([^a-z0-9]|$)|persona_revisions|style_anchors|persona-repo|immutable_rules`)

func (s *Server) proposeMemoryEdit(ctx context.Context, _ *mcp.CallToolRequest, in memoryEditInput) (*mcp.CallToolResult, core.MemoryEditProposalResult, error) {
	if s.deps.Governance == nil {
		return nil, core.MemoryEditProposalResult{}, errGovernanceUnavailable
	}
	if strings.TrimSpace(in.TargetTable) == "" || strings.TrimSpace(in.Reason) == "" {
		return nil, core.MemoryEditProposalResult{}, errors.New("target_table and reason must not be blank")
	}
	if protectedEditTarget.MatchString(in.TargetTable) || protectedEditTarget.MatchString(in.TargetID) ||
		protectedEditTarget.MatchString(in.ScopeDomain) {
		return nil, core.MemoryEditProposalResult{}, errors.New("L0 persona and immutable rules are read-only")
	}
	result, err := s.deps.Governance.ProposeMemoryEdit(ctx, core.MemoryEditProposalInput{
		TenantID: s.tenant(in.TenantID), TargetTable: in.TargetTable, TargetID: in.TargetID,
		ScopeDomain: in.ScopeDomain, ProposedChange: in.ProposedChange, Reason: in.Reason,
		TrustTier: s.deps.DefaultTrustTier,
	})
	return nil, result, err
}

type dreamTriggerInput struct {
	From     *time.Time `json:"from,omitempty" jsonschema:"RFC3339 window start"`
	To       *time.Time `json:"to,omitempty" jsonschema:"RFC3339 window end"`
	TenantID string     `json:"tenant_id,omitempty"`
}

func (s *Server) dreamTrigger(ctx context.Context, _ *mcp.CallToolRequest, in dreamTriggerInput) (*mcp.CallToolResult, core.DreamTriggerResult, error) {
	if s.deps.Dream == nil {
		return nil, core.DreamTriggerResult{}, errDreamUnavailable
	}
	result, err := s.deps.Dream.TriggerAsync(ctx, core.DreamTriggerRequest{
		TenantID: s.tenant(in.TenantID), From: in.From, To: in.To,
	})
	return nil, result, err
}

type dreamDecisionInput struct {
	DreamRunID         string   `json:"dream_run_id"`
	Action             string   `json:"action" jsonschema:"accept, partial_accept, or reject"`
	ExcludeProposalIDs []string `json:"exclude_proposal_ids,omitempty"`
	TenantID           string   `json:"tenant_id,omitempty"`
}

type dreamDecisionResult struct {
	DreamRunID string `json:"dream_run_id"`
	Action     string `json:"action"`
}

func (s *Server) dreamDecide(ctx context.Context, _ *mcp.CallToolRequest, in dreamDecisionInput) (*mcp.CallToolResult, dreamDecisionResult, error) {
	if s.deps.Dream == nil {
		return nil, dreamDecisionResult{}, errDreamUnavailable
	}
	if strings.TrimSpace(in.DreamRunID) == "" {
		return nil, dreamDecisionResult{}, errors.New("dream_run_id must not be blank")
	}
	switch in.Action {
	case "accept", "partial_accept", "reject":
	default:
		return nil, dreamDecisionResult{}, errors.New("action must be accept, partial_accept, or reject")
	}
	err := s.deps.Dream.ApplyDecisionForTenant(ctx, s.tenant(in.TenantID), in.DreamRunID, in.Action, in.ExcludeProposalIDs)
	return nil, dreamDecisionResult{DreamRunID: in.DreamRunID, Action: in.Action}, err
}

type synthesisInput struct {
	scopedInput
	Topic string `json:"topic"`
}

func (s *Server) reflectSynthesis(ctx context.Context, _ *mcp.CallToolRequest, in synthesisInput) (*mcp.CallToolResult, core.ReflectSynthesisResult, error) {
	if s.deps.Governance == nil {
		return nil, core.ReflectSynthesisResult{}, errGovernanceUnavailable
	}
	if strings.TrimSpace(in.Topic) == "" {
		return nil, core.ReflectSynthesisResult{}, errors.New("topic must not be blank")
	}
	result, err := s.deps.Governance.ReflectSynthesis(ctx, core.ReflectSynthesisRequest{
		TenantID: s.tenant(in.TenantID), Topic: in.Topic, AllowedScopes: in.Scopes,
		ActiveMode: in.Mode, HasWorkTools: in.HasWorkTools,
	})
	return nil, result, err
}
