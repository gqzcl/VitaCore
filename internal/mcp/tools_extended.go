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
	"github.com/vitacore/vitacore/internal/codexcapture"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/insight"
)

var (
	errGovernanceUnavailable = errors.New("memory governance service is unavailable: check database availability and run pavo doctor to diagnose")
	errDreamUnavailable      = errors.New("dream service is unavailable: check database availability and run pavo doctor to diagnose")
)

func (s *Server) registerExtendedTools() {
	s.registerMaskLessons()
	registerTool(s, &mcp.Tool{Name: "maintenance_status", Description: "Count pending dream runs, mask lessons, memory and archive reviews. Follow next_reads to inspect evidence. Recheck after changes.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(false)}}, s.maintenance)
	s.registerDreamTasks()
	registerTool(s, &mcp.Tool{
		Name:        "bootstrap_session",
		Description: "Call once before the first reply. Use {} for defaults. Apply persona and writeback guidance. Work and personal memory are shared.",
		InputSchema: enumSchema[bootstrapInput](map[string]enumProperty{"mode": modeProperty}),
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(false)},
	}, s.bootstrapSession)
	registerTool(s, &mcp.Tool{
		Name:        "commit_memory",
		Description: "Queue actual turns for facts, attempts and progress, including result or open next step. Skip host capture, incognito and opt-outs. Retry with the same session_id and turns.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: new(false)},
	}, s.commitMemory)
	registerTool(s, &mcp.Tool{
		Name:        "memory_briefing",
		Description: "Resume a topic or inspect habit revisions before set_practice or practice_trial. Omit dates to include current trials. Use recall_memory for a specific detail.",
		InputSchema: enumSchema[briefingInput](map[string]enumProperty{"mode": modeProperty}),
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(false)},
	}, s.memoryBriefing)
	registerTool(s, &mcp.Tool{
		Name:        "query_graph",
		Description: "Check relationships or a corrected fact by entity in query_text. Compare edge ID, value and validity. Supply as_of for a historical view. For archive links use kb_link_graph.",
		InputSchema: enumSchema[graphInput](map[string]enumProperty{"mode": modeProperty}),
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(false)},
	}, s.queryGraph)
	registerTool(s, &mcp.Tool{
		Name:        "check_dead_ends",
		Description: "Before retrying, compare the recorded failure conditions and alternatives with the current task. For broader context use recall_memory with include_graveyard.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(false)},
	}, s.checkDeadEnds)
	registerTool(s, &mcp.Tool{
		Name:        "dream_list_pending",
		Description: "List staged dream runs including empty runs. Inspect each dream_run_id before deciding.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(false)},
	}, s.dreamListPending)
	registerTool(s, &mcp.Tool{
		Name:         "dream_inspect",
		Description:  "Inspect the latest consolidation or pass a dream_run_id. A queued job_id identifies different work. Review proposals without applying them. Human diaries require administrator access.",
		Annotations:  &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(false)},
		OutputSchema: rawJSONSchema[core.DreamInspectResult](&jsonschema.Schema{}),
	}, s.dreamInspect)
	registerTool(s, &mcp.Tool{
		Name:        "propose_memory_edit",
		Description: "Stage a sensitive change for human review. Supply a target table, ID, proposed_change object and reason. Check the proposal receipt. For ordinary corrections use update_memory.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(false)},
		InputSchema: rawJSONSchema[memoryEditInput](&jsonschema.Schema{Types: []string{"object", "string"}}),
	}, s.proposeMemoryEdit)
	registerTool(s, &mcp.Tool{
		Name:        "dream_trigger",
		Description: "Queue offline consolidation only when requested. The receipt is a job_id. Inspect the run later with dream_inspect. Review staged proposals with dream_inspect.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(false)},
	}, s.dreamTrigger)
	registerTool(s, &mcp.Tool{
		Name:        "dream_decide",
		Description: "On request decide a staged run after dream_inspect. partial_accept rejects the excluded IDs and applies all others.",
		InputSchema: enumSchema[dreamDecisionInput](map[string]enumProperty{
			"action": {description: "Accept all proposals, partially accept by excluding proposal IDs, or reject the run.", values: []any{"accept", "partial_accept", "reject"}},
		}),
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(true)},
	}, s.dreamDecide)
	registerTool(s, &mcp.Tool{
		Name:        "reflect_synthesis",
		Description: "Compare evidence and counterexamples across sessions when recall alone cannot explain a discrepancy. Set read_only=true for analysis. Otherwise a proposal may be staged. Sequence alone proves no cause.",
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
	description: "Omit for server mode; override only on request.",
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
	Scopes       []string         `json:"scopes,omitempty" jsonschema:"All by default. Filter by general, work, project, knowledge, personal_life."`
	Mode         core.PersonaMode `json:"mode,omitempty"`
	HasWorkTools bool             `json:"has_work_tools,omitempty" jsonschema:"Coding/ops context hint."`
	TenantID     string           `json:"tenant_id,omitempty"`
}

type briefingInput struct {
	scopedInput
	Topic string `json:"topic,omitempty"`
}

type bootstrapInput struct {
	briefingInput
	ModelID       string `json:"model_id,omitempty" jsonschema:"Optional model for tone calibration; does not change mode."`
	Compact       bool   `json:"compact,omitempty"`
	IncludeShell  *bool  `json:"include_shell,omitempty" jsonschema:"Include L0 persona (default true)."`
	IncludeMemory *bool  `json:"include_memory,omitempty" jsonschema:"Include memory briefing and archive index (default true)."`
}

func (s *Server) bootstrapSession(ctx context.Context, req *mcp.CallToolRequest, in bootstrapInput) (*mcp.CallToolResult, core.BootstrapSessionResult, error) {
	var result core.BootstrapSessionResult
	if scope, allowed, err := s.remoteCapturePolicy(ctx, req, in.HasWorkTools); err != nil {
		return nil, result, err
	} else if scope != "" {
		r := textResult("Codex capture policy only.")
		r.Meta = mcp.Meta{codexcapture.CaptureMeta: allowed}
		result.StatelessMode = true
		return r, result, nil
	}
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
		result.RecommendedNext = "回忆用 recall_memory 查项目和功能名，追溯先后用 memory_timeline。核对原话用 memory_fs 搜 /sessions 并读命中行。查手册有编号直接用 kb_get_record，缺编号用 kb_search。证据足够即可停止。静默线索不可引用。"
		if s.compactCatalog(ctx) {
			result.RecommendedNext += " 不确定入口时用 vitacore_guide({})，传 skill 读流程，传 action 查调用示例，另加 params 只做预检。"
		}
		s.addWritebackGuidance(ctx, in, &result)
	}
	return textResult(formatBootstrapText(result, includeMemory, kbCategories)), result, nil
}

type commitTurnInput struct {
	Role    string `json:"role,omitempty" jsonschema:"user, assistant, or tool. Defaults to user."`
	Content string `json:"content" jsonschema:"Actual excerpt. Preserve project, anchor, outcome and next. No credentials."`
}

type commitMemoryInput struct {
	SessionID    string            `json:"session_id,omitempty" jsonschema:"Host ID or bootstrap fallback_session_id. Reuse on retry."`
	HasWorkTools bool              `json:"has_work_tools,omitempty"`
	ScopeDomain  string            `json:"scope_domain,omitempty" jsonschema:"Tag: general (default), work, project, knowledge, personal_life."`
	Summary      string            `json:"summary,omitempty" jsonschema:"User material only if turns are empty."`
	Turns        []commitTurnInput `json:"turns,omitempty"`
	Channel      string            `json:"channel,omitempty"`
}

func (s *Server) commitMemory(ctx context.Context, req *mcp.CallToolRequest, in commitMemoryInput) (*mcp.CallToolResult, core.CommitMemoryResult, error) {
	var result core.CommitMemoryResult
	if scope, allowed, err := s.remoteCapturePolicy(ctx, req, in.HasWorkTools); err != nil {
		return nil, result, err
	} else if scope != "" {
		if !allowed {
			r := textResult("Codex capture cancelled by policy.")
			r.Meta = mcp.Meta{codexcapture.CaptureMeta: false}
			return r, result, nil
		}
		if scope != in.ScopeDomain || in.Channel != "codex" || !strings.HasPrefix(in.SessionID, "codex:") ||
			len(in.Turns) != 2 || in.Turns[0].Role != "user" || in.Turns[1].Role != "assistant" ||
			strings.TrimSpace(in.Turns[0].Content) == "" || strings.TrimSpace(in.Turns[1].Content) == "" {
			return nil, result, errors.New("expected a complete Codex exchange in the checked scope")
		}
	}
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
	if len(core.ResolveEffectiveScopes([]string{template.ScopeDomain}, s.effectivePolicyMode(mode), s.effectiveWorkForMode(ctx, in.HasWorkTools, mode))) == 0 {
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
	if inserted > 0 {
		var excerpts []string
		for _, r := range records {
			if r.Role != "tool" {
				excerpts = append(excerpts, r.RawContent)
			}
		}
		result.Hints = insight.WriteHints(strings.Join(excerpts, "\n"), template.ScopeDomain, strings.TrimSpace(in.SessionID) == "")
	}
	return textResult(summary + hintText(result.Hints)), result, nil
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
	if s.incognito(ctx) {
		return nil, core.DreamInspectResult{}, errors.New("dream inspection is disabled in incognito")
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
	ScopeDomain     string          `json:"scope_domain,omitempty" jsonschema:"Optional context tag (general, work, project, knowledge, personal_life)."`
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
	if s.incognito(ctx) {
		return nil, core.DreamTriggerResult{}, errors.New("dream trigger disabled in incognito")
	}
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
	if s.incognito(ctx) {
		return nil, dreamDecisionResult{}, errors.New("dream decision is disabled in incognito")
	}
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
	if err := in.validateExclusions(); err != nil {
		return nil, dreamDecisionResult{}, err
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

type dreamListInput struct {
	After    string `json:"after_run_id,omitempty" jsonschema:"Copy next_after_run_id from the preceding page."`
	Limit    int    `json:"limit,omitempty" jsonschema:"Default 20, maximum 100."`
	TenantID string `json:"tenant_id,omitempty"`
}

func (s *Server) dreamListPending(ctx context.Context, _ *mcp.CallToolRequest, in dreamListInput) (*mcp.CallToolResult, core.PendingDreams, error) {
	if s.incognito(ctx) {
		return nil, core.PendingDreams{}, errors.New("dream inspection is disabled in incognito")
	}
	if s.deps.Dream == nil {
		return nil, core.PendingDreams{}, errDreamUnavailable
	}
	out, err := s.deps.Dream.ListPending(ctx, s.tenant(ctx, in.TenantID), in.After, in.Limit)
	if err != nil {
		return nil, core.PendingDreams{}, err
	}
	data, err := json.Marshal(out)
	return textResult(string(data)), out, err
}

func (in dreamDecisionInput) validateExclusions() error {
	if in.Action == "partial_accept" && len(in.ExcludeProposalIDs) == 0 {
		return errors.New("partial_accept requires exclude_proposal_ids")
	}
	if in.Action != "partial_accept" && len(in.ExcludeProposalIDs) > 0 {
		return errors.New("exclude_proposal_ids is only valid for partial_accept")
	}
	return nil
}
