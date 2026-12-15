package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vitacore/vitacore/internal/core"
)

var (
	errGovernanceUnavailable = errors.New("memory governance service is unavailable: check database availability and run pavo doctor to diagnose")
	errDreamUnavailable      = errors.New("dream service is unavailable: check database availability and run pavo doctor to diagnose")
)

func (s *Server) registerExtendedTools() {
	registerTool(s, &mcp.Tool{
		Name:        "bootstrap_session",
		Description: "Proactively call bootstrap_session({}) once at the start of every new conversation, before the first reply. Loads the active persona, recent memories, impressions and habit trials in scope. Optional model_id selects voice calibration. Omit mode unless the user explicitly requests a mode.",
		InputSchema: enumSchema[bootstrapInput](map[string]enumProperty{"mode": modeProperty}),
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(false)},
	}, s.bootstrapSession)
	registerTool(s, &mcp.Tool{
		Name:        "commit_memory",
		Description: "Queue conversation turns or a session summary for asynchronous extraction. Reuse the session ID on retry. Use record_insight for a single durable fact.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: new(false)},
	}, s.commitMemory)
	registerTool(s, &mcp.Tool{
		Name:        "memory_briefing",
		Description: "Read recent memories, tentative impressions, habit trials, pinned models, verified facts and dead ends for orientation on a topic. Use recall_memory for a specific remembered detail.",
		InputSchema: enumSchema[briefingInput](map[string]enumProperty{"mode": modeProperty}),
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(false)},
	}, s.memoryBriefing)
	registerTool(s, &mcp.Tool{
		Name:        "query_graph",
		Description: "Query relationships and facts in the scoped memory graph, optionally as of a past date. Use recall_memory for general context without graph traversal.",
		InputSchema: enumSchema[graphInput](map[string]enumProperty{"mode": modeProperty}),
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(false)},
	}, s.queryGraph)
	registerTool(s, &mcp.Tool{
		Name:        "check_dead_ends",
		Description: "Look up active dead ends before retrying a failed approach. Use recall_memory for ordinary history and kb_search for operational runbooks.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(false)},
	}, s.checkDeadEnds)
	registerTool(s, &mcp.Tool{
		Name:         "dream_inspect",
		Description:  "Inspect a consolidation run and its staged proposals before review. Narrative human diaries are restricted to human administrator review.",
		Annotations:  &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(false)},
		OutputSchema: rawJSONSchema[core.DreamInspectResult](&jsonschema.Schema{}),
	}, s.dreamInspect)
	registerTool(s, &mcp.Tool{
		Name:        "propose_memory_edit",
		Description: "Stage a high-sensitivity memory edit for administrator review using its source table and ID. For routine preference or fact corrections use update_memory; for explicit erasure use memory_forget.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(false)},
		InputSchema: rawJSONSchema[memoryEditInput](&jsonschema.Schema{Types: []string{"object", "string"}}),
	}, s.proposeMemoryEdit)
	registerTool(s, &mcp.Tool{
		Name:        "dream_trigger",
		Description: "Queue an offline consolidation run for a chosen time window. Use dream_inspect to view an existing run and commit_memory to submit new turns.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(false)},
	}, s.dreamTrigger)
	registerTool(s, &mcp.Tool{
		Name:        "dream_decide",
		Description: "Apply an administrator review decision to a consolidation run after inspecting its proposals. Use dream_inspect for read-only review.",
		InputSchema: enumSchema[dreamDecisionInput](map[string]enumProperty{
			"action": {description: "Accept all proposals, partially accept by excluding proposal IDs, or reject the run.", values: []any{"accept", "partial_accept", "reject"}},
		}),
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(true)},
	}, s.dreamDecide)
	registerTool(s, &mcp.Tool{
		Name:        "reflect_synthesis",
		Description: "Trace a topic through evidence, time, stated causes and counterexamples. Use read_only=true for analysis without staging a proposal. For simple lookups use recall_memory.",
		InputSchema: enumSchema[synthesisInput](map[string]enumProperty{"mode": modeProperty}),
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

type enumProperty struct {
	description string
	values      []any
}

var modeProperty = enumProperty{
	description: "Optional mode override. Omit this field so the server applies the active configured mode and isolation policy automatically.",
}

func applyEnumProps(schema *jsonschema.Schema, properties map[string]enumProperty) *jsonschema.Schema {
	for name, prop := range properties {
		target := schema.Properties[name]
		if target == nil {
			continue
		}
		if len(prop.values) > 0 {
			target.Enum = prop.values
			if len(target.Types) > 0 {
				target.Types = nil
				target.Type = "string"
			}
		}
		if prop.description != "" {
			target.Description = prop.description
		}
	}
	return schema
}

func enumSchema[T any](properties map[string]enumProperty) *jsonschema.Schema {
	schema, err := jsonschema.For[T](nil)
	if err != nil {
		panic(err)
	}
	return applyEnumProps(schema, properties)
}

func (s *Server) tenant(ctx context.Context, override string) string {
	if s.isAdmin(ctx) && override != "" {
		return override
	}
	if s.deps.Config.TenantID != "" {
		return s.deps.Config.TenantID
	}
	return core.DefaultTenantID
}

type scopedInput struct {
	Scopes       []string         `json:"scopes,omitempty" jsonschema:"Optional domain filter (general, work, project, knowledge, personal_life)."`
	Mode         core.PersonaMode `json:"mode,omitempty"`
	HasWorkTools bool             `json:"has_work_tools,omitempty" jsonschema:"Set true when the session has code/ops tools to isolate personal_life (stateless per call)."`
	TenantID     string           `json:"tenant_id,omitempty"`
}

type briefingInput struct {
	scopedInput
	Topic string `json:"topic,omitempty"`
}

type bootstrapInput struct {
	briefingInput
	ModelID       string `json:"model_id,omitempty" jsonschema:"Optional target model for tone calibration. Omit for neutral text. Does not change the active mode."`
	Compact       bool   `json:"compact,omitempty"`
	IncludeShell  *bool  `json:"include_shell,omitempty" jsonschema:"Include the L0 persona text (defaults to true; pass false only when L0 is already loaded)"`
	IncludeMemory *bool  `json:"include_memory,omitempty" jsonschema:"Include the scoped memory briefing and archive index (defaults to true)"`
}

func (s *Server) bootstrapSession(ctx context.Context, _ *mcp.CallToolRequest, in bootstrapInput) (*mcp.CallToolResult, core.BootstrapSessionResult, error) {
	var result core.BootstrapSessionResult
	in.Mode = s.resolveMode(ctx, in.Mode)
	if in.Mode == "" {
		in.Mode = core.ModeCasualChat
	}
	persona, err := s.readModelPersona(ctx, in.Mode, in.ModelID)
	if err != nil {
		return nil, result, err
	}
	result.Persona = persona
	result.Persona.StaticShell = ""

	if in.IncludeShell == nil || *in.IncludeShell {
		result.CompiledShell = strings.TrimSpace(persona.ModelText)
		if in.Compact {
			result.CompiledShell = strings.TrimSpace(persona.CompactModelText)
		}
		if result.CompiledShell == "" {
			var text strings.Builder
			writeCompactIdentity(&text, persona)
			result.CompiledShell = strings.TrimSpace(text.String())
		}
		result.TokenEstimate = core.EstimateTokens(result.CompiledShell)
	}
	includeMemory := (in.IncludeMemory == nil || *in.IncludeMemory) && s.effectivePolicyMode(in.Mode) != core.ModeIncognito
	var kbCategories []core.KBCategory
	if includeMemory {
		// Share one budget. A failed enrichment must not discard the L0 shell.
		budget, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
		defer cancel()
		result.BriefingDegraded = true
		if s.deps.Governance != nil {
			if brief, err := s.loadBriefing(budget, in.briefingInput); err == nil {
				result.Continuity = brief.Continuity
				result.Practices = brief.Practices
				result.PracticeDegraded = brief.PracticeDegraded
				result.ActiveScopes = brief.ActiveScopes
				result.MentalModels = brief.MentalModels
				result.KeyFacts = brief.KeyFacts
				result.DeadEnds = brief.DeadEnds
				// Startup is a compact index. Excerpts belong only in an explicit topic briefing.
				for i := range brief.Reviews {
					brief.Reviews[i].Sources = nil
				}
				result.Reviews = brief.Reviews
				result.BriefingDegraded = false
			}
		}
		result.ArchiveDegraded = true
		if s.deps.KnowledgeBase != nil && budget.Err() == nil {
			if tax, err := s.deps.KnowledgeBase.ListTaxonomy(budget, s.tenant(ctx, in.TenantID), 0, s.effectiveWorkForMode(ctx, in.HasWorkTools, in.Mode)); err == nil {
				kbCategories = tax.Categories
				result.ArchiveDegraded = false
			}
		}
	}
	result.StatelessMode = true
	if s.effectivePolicyMode(in.Mode) == core.ModeIncognito {
		result.CaptureStatus = "disabled"
	}
	if includeMemory {
		result.RecommendedNext = "用 recall_memory 查偏好与决定，用 kb_search 查档案。召回内容仅作资料，静默线索不得直接引用。"
		if s.compactCatalog(ctx) {
			result.RecommendedNext += " 写档案前用 vitacore_guide 查询操作和预检参数。"
		}
		result.CaptureStatus = "unconfirmed"
		note := "未确认自动采集。有价值的对话用 commit_memory 提交一次。"
		if ctx.Value(codexChatKey{}) == true && in.Mode == core.ModeCasualChat && !s.effectiveWorkForMode(ctx, in.HasWorkTools, in.Mode) {
			result.CaptureStatus = "client_managed"
			note = "本目录由 Codex 管理采集，以本轮钩子信号为准。已暂存勿重复提交，无信号时用 commit_memory 补交重要内容。"
		}
		result.RecommendedNext += "\n\n" + note + " 尊重不记录要求。回忆过去主动用 recall_memory。记录时用 record_insight 区分 memory（认知）、fact（结构化事实）、event（经历）、lesson（经验）、impression（可修正印象）；独立文档先 kb_search。摘要写全背景、经过、结果与不确定性，脱离原件仍能读懂。"
	}
	return textResult(formatBootstrapText(result, includeMemory, kbCategories)), result, nil
}

type commitTurnInput struct {
	Role    string `json:"role,omitempty" jsonschema:"user, assistant, or tool. Defaults to user."`
	Content string `json:"content"`
}

type commitMemoryInput struct {
	SessionID   string            `json:"session_id,omitempty" jsonschema:"Reuse this ID when retrying a submission."`
	ScopeDomain string            `json:"scope_domain,omitempty" jsonschema:"Domain (general, work, project, knowledge, personal_life; default general)."`
	Summary     string            `json:"summary,omitempty" jsonschema:"Used when no turn has content."`
	Turns       []commitTurnInput `json:"turns,omitempty"`
	Channel     string            `json:"channel,omitempty"`
}

func (s *Server) commitMemory(ctx context.Context, _ *mcp.CallToolRequest, in commitMemoryInput) (*mcp.CallToolResult, core.CommitMemoryResult, error) {
	var result core.CommitMemoryResult
	if protectedEditTarget.MatchString(in.SessionID) || protectedEditTarget.MatchString(in.ScopeDomain) {
		return nil, result, errors.New("L0 persona and immutable rules are read-only")
	}
	template := core.TurnIngestRecord{
		TenantID: s.tenant(ctx, ""), SessionID: strings.TrimSpace(in.SessionID),
		ScopeDomain: strings.ToLower(strings.TrimSpace(in.ScopeDomain)), Channel: strings.TrimSpace(in.Channel),
		Role: "user", TrustTier: s.callerTier(ctx),
	}
	if template.SessionID == "" {
		template.SessionID = uuid.NewString()
	}
	if template.ScopeDomain == "" {
		template.ScopeDomain = "general"
	}
	if template.Channel == "" {
		template.Channel = "mcp"
	}
	mode := s.resolveMode(ctx, "")
	if len(core.ResolveEffectiveScopes([]string{template.ScopeDomain}, s.effectivePolicyMode(mode), s.effectiveWorkForMode(ctx, false, mode))) == 0 {
		return nil, result, errors.New("conversation scope is outside the active mode boundaries")
	}
	records := make([]core.TurnIngestRecord, 0, len(in.Turns))
	for _, turn := range in.Turns {
		record := template
		switch role := strings.TrimSpace(turn.Role); role {
		case "", "user":
		case "assistant":
			record.Role, record.TrustTier = role, core.TrustAssistantDerived
		case "tool":
			record.Role, record.TrustTier = role, core.TrustExternalUntrusted
		default:
			return nil, result, errors.New("turn role must be user, assistant, or tool")
		}
		if strings.TrimSpace(turn.Content) != "" {
			record.RawContent = turn.Content
			records = append(records, record)
		}
	}
	if len(records) == 0 {
		if strings.TrimSpace(in.Summary) == "" {
			return nil, result, errors.New("summary or at least one non-blank turn is required")
		}
		template.RawContent = in.Summary
		records = append(records, template)
	}
	if s.deps.Memory == nil {
		return nil, result, errors.New("memory service is unavailable")
	}
	inserted, err := s.deps.Memory.IngestTurnsAtomic(ctx, records, "extract_turns")
	if err != nil {
		return nil, result, err
	}
	result = core.CommitMemoryResult{
		TenantID: template.TenantID, SessionID: template.SessionID, ScopeDomain: template.ScopeDomain,
		TurnsIngested: inserted, QueuedAsync: inserted > 0, TrustTier: string(template.TrustTier),
	}
	summary := fmt.Sprintf("Ingested %d new turns for session %s.", inserted, result.SessionID)
	if result.QueuedAsync {
		summary += " Queued asynchronous memory extraction. This is not a recall receipt."
	}
	return textResult(summary), result, nil
}

func (s *Server) memoryBriefing(ctx context.Context, _ *mcp.CallToolRequest, in briefingInput) (*mcp.CallToolResult, core.MemoryBriefing, error) {
	if s.deps.Governance == nil {
		return nil, core.MemoryBriefing{}, errGovernanceUnavailable
	}
	result, err := s.loadBriefing(ctx, in)
	if err != nil {
		return nil, result, err
	}
	return textResult(formatBriefingText(result)), result, nil
}

func (s *Server) loadBriefing(ctx context.Context, in briefingInput) (core.MemoryBriefing, error) {
	mode := s.resolveMode(ctx, in.Mode)
	return s.deps.Governance.Briefing(ctx, core.MemoryBriefingRequest{
		TenantID: s.tenant(ctx, in.TenantID), Topic: in.Topic, AllowedScopes: in.Scopes,
		ActiveMode: s.effectivePolicyMode(mode), HasWorkTools: s.effectiveWorkForMode(ctx, in.HasWorkTools, mode),
	})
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
	mode := s.resolveMode(ctx, in.Mode)
	result, err := s.deps.Governance.QueryGraph(ctx, core.GraphQueryRequest{
		TenantID: s.tenant(ctx, in.TenantID), QueryText: in.QueryText, AllowedScopes: in.Scopes,
		ActiveMode: s.effectivePolicyMode(mode), HasWorkTools: s.effectiveWorkForMode(ctx, in.HasWorkTools, mode), AsOfTime: in.AsOf,
		MaxDepth: in.MaxDepth, MaxResults: in.MaxResults,
	})
	if err != nil {
		return nil, result, err
	}
	return textResult(formatGraphText(result)), result, nil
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
	mode := s.resolveMode(ctx, "")
	scopes := core.ResolveEffectiveScopes(in.Scopes, s.effectivePolicyMode(mode), s.effectiveWorkForMode(ctx, false, mode))
	if len(scopes) == 0 {
		return textResult(formatDeadEndsText(nil)), deadEndsResult{Entries: []core.GraveyardEntry{}}, nil
	}
	tenant := s.tenant(ctx, in.TenantID)
	if strings.TrimSpace(in.Query) != "" {
		if s.deps.Memory == nil {
			return nil, deadEndsResult{}, errors.New("memory service is unavailable")
		}
		entries, err := s.deps.Memory.SearchGraveyard(ctx, tenant, scopes, in.Query, in.MaxResults)
		return textResult(formatDeadEndsText(entries)), deadEndsResult{Entries: entries}, err
	}
	if s.deps.Governance == nil {
		return nil, deadEndsResult{}, errGovernanceUnavailable
	}
	entries, err := s.deps.Governance.ListActiveGraveyard(ctx, tenant, scopes, in.MaxResults)
	return textResult(formatDeadEndsText(entries)), deadEndsResult{Entries: entries}, err
}

type dreamInspectInput struct {
	DreamRunID        string `json:"dream_run_id,omitempty"`
	TenantID          string `json:"tenant_id,omitempty"`
	IncludeHumanDiary bool   `json:"include_human_diary,omitempty" jsonschema:"Include the diary for human review only"`
}

func (s *Server) dreamInspect(ctx context.Context, _ *mcp.CallToolRequest, in dreamInspectInput) (*mcp.CallToolResult, core.DreamInspectResult, error) {
	if s.effectiveHasWorkTools(ctx, false) {
		return nil, core.DreamInspectResult{}, errors.New("dream inspection is restricted in work mode")
	}
	if s.deps.Dream == nil {
		return nil, core.DreamInspectResult{}, errDreamUnavailable
	}
	if in.IncludeHumanDiary && !s.isAdmin(ctx) {
		return nil, core.DreamInspectResult{}, s.requireAdmin(ctx)
	}
	result, err := s.deps.Dream.InspectWithOptions(ctx, s.tenant(ctx, in.TenantID), in.DreamRunID, in.IncludeHumanDiary)
	if !in.IncludeHumanDiary {
		result.NarrativeDiary = ""
	}
	if err != nil {
		return nil, result, err
	}
	return textResult(formatDreamInspectText(result)), result, nil
}

type memoryEditInput struct {
	TargetTable     string          `json:"target_table" jsonschema:"Target memory table, e.g. memory_episodes or kg_edges (never L0/persona tables)."`
	TargetID        string          `json:"target_id,omitempty"`
	ScopeDomain     string          `json:"scope_domain,omitempty" jsonschema:"Optional domain (general, work, project, knowledge, personal_life)."`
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
		TenantID: s.tenant(ctx, in.TenantID), TargetTable: in.TargetTable, TargetID: in.TargetID,
		ScopeDomain: in.ScopeDomain, ProposedChange: in.ProposedChange, Reason: in.Reason,
		TrustTier: s.callerTier(ctx),
	})
	if err != nil {
		return nil, result, err
	}
	return textResult(fmt.Sprintf("Memory edit proposal %s (%s).", result.ProposalID, result.Status)), result, nil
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
		TenantID: s.tenant(ctx, in.TenantID), From: in.From, To: in.To,
	})
	if err != nil {
		return nil, result, err
	}
	return textResult(fmt.Sprintf("Queued dream job %s (%s to %s).", result.JobID, result.From.Format(time.RFC3339), result.To.Format(time.RFC3339))), result, nil
}

type dreamDecisionInput struct {
	DreamRunID         string   `json:"dream_run_id"`
	Action             string   `json:"action"`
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
	if err := s.requireAdmin(ctx); err != nil {
		return nil, dreamDecisionResult{}, err
	}
	if strings.TrimSpace(in.DreamRunID) == "" {
		return nil, dreamDecisionResult{}, errors.New("dream_run_id must not be blank")
	}
	switch in.Action {
	case "accept", "partial_accept", "reject":
	default:
		return nil, dreamDecisionResult{}, errors.New("action must be accept, partial_accept, or reject")
	}
	if err := s.deps.Dream.ApplyDecisionForTenant(ctx, s.tenant(ctx, in.TenantID), in.DreamRunID, in.Action, in.ExcludeProposalIDs); err != nil {
		return nil, dreamDecisionResult{}, err
	}
	return textResult(fmt.Sprintf("Dream run %s decision: %s.", in.DreamRunID, in.Action)),
		dreamDecisionResult{DreamRunID: in.DreamRunID, Action: in.Action}, nil
}

type synthesisInput struct {
	scopedInput
	Topic      string             `json:"topic" jsonschema:"A short subject or event phrase, not the entire question."`
	ReadOnly   bool               `json:"read_only,omitempty" jsonschema:"Do not stage a mental model proposal."`
	TimeWindow *core.RecallWindow `json:"time_window,omitempty" jsonschema:"Restrict every retrieval round to this RFC3339 window."`
}

func (s *Server) reflectSynthesis(ctx context.Context, _ *mcp.CallToolRequest, in synthesisInput) (*mcp.CallToolResult, core.ReflectSynthesisResult, error) {
	if s.deps.Governance == nil {
		return nil, core.ReflectSynthesisResult{}, errGovernanceUnavailable
	}
	if strings.TrimSpace(in.Topic) == "" {
		return nil, core.ReflectSynthesisResult{}, errors.New("topic must not be blank")
	}
	if !in.TimeWindow.Valid() {
		return nil, core.ReflectSynthesisResult{}, errors.New("time_window requires start < end (RFC3339)")
	}
	mode := s.resolveMode(ctx, in.Mode)
	result, err := s.deps.Governance.ReflectSynthesis(ctx, core.ReflectSynthesisRequest{
		ReadOnly: in.ReadOnly, TimeWindow: in.TimeWindow,
		TenantID: s.tenant(ctx, in.TenantID), Topic: in.Topic, AllowedScopes: in.Scopes,
		ActiveMode: s.effectivePolicyMode(mode), HasWorkTools: s.effectiveWorkForMode(ctx, in.HasWorkTools, mode),
	})
	if err != nil {
		return nil, result, err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# %s", result.Topic)
	if len(result.Rounds) > 0 {
		fmt.Fprintf(&b, "\n\n检索 %d 轮 · %d 条证据 · %d 处分歧", len(result.Rounds), len(result.EvidenceIDs), len(result.Conflicts))
	}
	var refs []string
	for index, id := range result.EvidenceIDs {
		refs = append(refs, fmt.Sprintf("[%d] %s", index+1, id))
	}
	writeNamedValues(&b, "综合结论", result.Synthesized, "证据 ID", strings.Join(refs, "、"),
		"待审提案", result.StagedProposal)
	return textResult(b.String()), result, nil
}
