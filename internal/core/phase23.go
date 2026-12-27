package core

import (
	"context"
	"encoding/json"
	"slices"
	"time"
)

// ReembedRequest controls batched vector backfill and model-space switching.
type ReembedRequest struct {
	TenantID    string   `json:"tenant_id,omitempty"`
	TargetModel string   `json:"target_model,omitempty"`
	SourceModel string   `json:"source_model,omitempty"`
	Tables      []string `json:"tables,omitempty"` // episodes | edges | rules | tombstones | entities | style_anchors
	BatchSize   int      `json:"batch_size,omitempty"`
	Limit       int      `json:"limit,omitempty"`
	DryRun      bool     `json:"dry_run"`
}

// ReembedTableStats tracks inspected and updated rows for a single table.
type ReembedTableStats struct {
	Table     string `json:"table"`
	Candidate int    `json:"candidate"`
	Updated   int    `json:"updated"`
	Skipped   int    `json:"skipped"`
	Failed    int    `json:"failed"`
}

// ReembedResult summarizes a reembed backfill/switch execution.
type ReembedResult struct {
	TenantID    string              `json:"tenant_id"`
	TargetModel string              `json:"target_model"`
	DryRun      bool                `json:"dry_run"`
	Tables      []ReembedTableStats `json:"tables"`
	TotalSeen   int                 `json:"total_seen"`
	TotalDone   int                 `json:"total_done"`
}

// EntityAliasInput registers a canonical alias mapping for entity disambiguation.
type EntityAliasInput struct {
	TenantID      string  `json:"tenant_id,omitempty"`
	ScopeDomain   string  `json:"scope_domain,omitempty"`
	CanonicalName string  `json:"canonical_name"`
	EntityType    string  `json:"entity_type,omitempty"`
	AliasName     string  `json:"alias_name"`
	Confidence    float32 `json:"confidence,omitempty"`
}

// GraphQueryRequest configures bounded 1-2 hop bitemporal graph exploration.
type GraphQueryRequest struct {
	TenantID      string      `json:"tenant_id,omitempty"`
	QueryText     string      `json:"query_text"`
	AllowedScopes []string    `json:"allowed_scopes,omitempty"`
	ActiveMode    PersonaMode `json:"active_mode,omitempty"`
	HasWorkTools  bool        `json:"has_work_tools,omitempty"`
	AsOfTime      *time.Time  `json:"as_of_time,omitempty"`
	MaxDepth      int         `json:"max_depth,omitempty"`
	MaxResults    int         `json:"max_results,omitempty"`
}

// GraphNode represents a resolved entity in a graph query response.
type GraphNode struct {
	EntityID     string   `json:"entity_id"`
	ScopeDomain  string   `json:"scope_domain"`
	EntityType   string   `json:"entity_type"`
	Canonical    string   `json:"canonical_name"`
	Aliases      []string `json:"aliases,omitempty"`
	MentionCount int32    `json:"mention_count,omitempty"`
}

// GraphEdgeDetail describes a bitemporal L1 edge with source provenance and evidence.
type GraphEdgeDetail struct {
	DisclosureChannel string     `json:"disclosure_channel,omitempty"`
	MentionPolicy     string     `json:"mention_policy,omitempty"`
	EdgeID            string     `json:"edge_id"`
	ScopeDomain       string     `json:"scope_domain"`
	SrcEntityID       string     `json:"src_entity_id"`
	SrcName           string     `json:"src_name"`
	Predicate         string     `json:"predicate"`
	DstEntityID       string     `json:"dst_entity_id,omitempty"`
	DstName           string     `json:"dst_name,omitempty"`
	LiteralValue      string     `json:"literal_value,omitempty"`
	FactSentence      string     `json:"fact_sentence"`
	IsExclusive       bool       `json:"is_exclusive"`
	ValidFrom         time.Time  `json:"valid_from"`
	ValidTo           *time.Time `json:"valid_to,omitempty"`
	ValidUpperInf     bool       `json:"valid_upper_inf"`
	SystemFrom        time.Time  `json:"system_from"`
	SourceSessionID   string     `json:"source_session_id"`
	SourceTurnIDs     []string   `json:"source_turn_ids,omitempty"`
	SourceQuotes      []string   `json:"source_quotes,omitempty"`
	SourceTrustTier   string     `json:"source_trust_tier"`
	TrustState        string     `json:"trust_state"`
	Confidence        float32    `json:"confidence"`
	ConflictFlag      bool       `json:"conflict_flag"`
	StanceDelta       string     `json:"stance_delta,omitempty"`
	Depth             int        `json:"depth"`
}

// GraphQueryResult returns seed-resolved nodes, bitemporal edges, and co-occurring entities.
type GraphQueryResult struct {
	SeedEntities []GraphNode       `json:"seed_entities"`
	Edges        []GraphEdgeDetail `json:"edges"`
	Cooccurring  []string          `json:"cooccurring,omitempty"`
}

// CandidateFact surfaces an unverified or conflicted L1 edge for human review.
type CandidateFact struct {
	GraphEdgeDetail
	ConflictingEdges []GraphEdgeDetail `json:"conflicting_edges,omitempty"`
}

// FactReviewRequest approves or rejects a candidate/quarantined L1 edge.
type FactReviewRequest struct {
	TenantID             string `json:"tenant_id,omitempty"`
	EdgeID               string `json:"edge_id"`
	Action               string `json:"action"` // "approve" | "reject"
	Reason               string `json:"reason,omitempty"`
	AllowUntrustedBypass bool   `json:"allow_untrusted_bypass,omitempty"`
}

// FactReviewResult summarizes the outcome of a candidate L1 review decision.
type FactReviewResult struct {
	EdgeID          string `json:"edge_id"`
	NewTrustState   string `json:"new_trust_state"`
	SupersededCount int    `json:"superseded_count,omitempty"`
	TombstoneID     string `json:"tombstone_id,omitempty"`
}

// MemoryBriefingRequest queries pinned mental models, key facts, and active graveyard warnings.
type MemoryBriefingRequest struct {
	TenantID      string      `json:"tenant_id,omitempty"`
	Topic         string      `json:"topic,omitempty"`
	AllowedScopes []string    `json:"allowed_scopes,omitempty"`
	ActiveMode    PersonaMode `json:"active_mode,omitempty"`
	HasWorkTools  bool        `json:"has_work_tools,omitempty"`
}

// MentalModelPage represents a synthesized L1 Markdown mental model page.
type MentalModelPage struct {
	ModelPageID     string    `json:"model_page_id"`
	ScopeDomain     string    `json:"scope_domain"`
	TopicSlug       string    `json:"topic_slug"`
	Title           string    `json:"title"`
	MarkdownContent string    `json:"markdown_content"`
	EvidenceCount   int32     `json:"evidence_count"`
	VersionNo       int32     `json:"version_no"`
	Pinned          bool      `json:"is_pinned_briefing"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// ArchiveSource separates when an event happened from when it was recorded.
type ArchiveSource struct {
	ID              string    `json:"id"`
	Kind            string    `json:"kind"`
	OccurredAt      time.Time `json:"occurred_at"`
	RecordedAt      time.Time `json:"recorded_at"`
	TimeBasis       string    `json:"time_basis,omitempty"`
	PredatesVersion bool      `json:"predates_version"`
	Excerpt         string    `json:"excerpt"`
}

// ArchiveReview is a suggestion to reconcile new sources, never a finding of fact.
type ArchiveReview struct {
	Sources     []ArchiveSource `json:"sources,omitempty"`
	SampleID    string          `json:"sample_id"`
	RecordCode  string          `json:"record_code"`
	ScopeDomain string          `json:"scope_domain"`
	Version     int32           `json:"version"`
	Sessions    int32           `json:"sessions"`
	HasLesson   bool            `json:"has_lesson"`
}

// Practice is a versioned selection from the fixed method catalog.
type Practice struct {
	Habit     string `json:"habit"`
	Intensity string `json:"intensity"`
	Revision  int    `json:"revision"`
	Prompt    string `json:"prompt,omitempty"`
}

// MemoryBriefing summarizes current context and optional review suggestions.
type MemoryBriefing struct {
	Continuity
	Practices        []Practice        `json:"practices,omitempty"`
	PracticeDegraded bool              `json:"practice_degraded,omitempty"`
	ReviewDegraded   bool              `json:"review_degraded,omitempty"`
	Reviews          []ArchiveReview   `json:"archive_reviews,omitempty"`
	TenantID         string            `json:"tenant_id"`
	ActiveScopes     []string          `json:"active_scopes"`
	MentalModels     []MentalModelPage `json:"mental_models"`
	KeyFacts         []MemoryItem      `json:"key_facts"`
	DeadEnds         []GraveyardEntry  `json:"dead_ends"`
}

// MemoryEditProposalInput stages a controlled memory revision proposal for human review.
type MemoryEditProposalInput struct {
	TenantID       string          `json:"tenant_id,omitempty"`
	ScopeDomain    string          `json:"scope_domain,omitempty"`
	TargetTable    string          `json:"target_table"`
	TargetID       string          `json:"target_id,omitempty"`
	ProposedChange json.RawMessage `json:"proposed_change"`
	Reason         string          `json:"reason"`
	TrustTier      TrustTier       `json:"trust_tier"`
}

// MemoryEditProposalResult returns the staged edit proposal metadata.
type MemoryEditProposalResult struct {
	ProposalID string    `json:"proposal_id"`
	Status     string    `json:"status"`
	CreatedAt  time.Time `json:"created_at"`
}

// ReflectSynthesisRequest triggers a low-quota explicit slow reflection synthesis.
type ReflectSynthesisRequest struct {
	ReadOnly      bool          `json:"read_only,omitempty"`
	TimeWindow    *RecallWindow `json:"time_window,omitempty"`
	TenantID      string        `json:"tenant_id,omitempty"`
	Topic         string        `json:"topic"`
	AllowedScopes []string      `json:"allowed_scopes,omitempty"`
	ActiveMode    PersonaMode   `json:"active_mode,omitempty"`
	HasWorkTools  bool          `json:"has_work_tools,omitempty"`
}

// ReflectSynthesisResult summarizes synthesized insights and staged candidate proposals.
type ReflectSynthesisResult struct {
	Rounds         []ReflectionRound    `json:"rounds,omitempty"`
	Evidence       []ReflectionEvidence `json:"evidence,omitempty"`
	Observations   []Observation        `json:"observations,omitempty"`
	Relations      []EvidenceRelation   `json:"relations,omitempty"`
	Conflicts      []EvidenceRelation   `json:"conflicts,omitempty"`
	TimeWindow     *RecallWindow        `json:"time_window,omitempty"`
	Topic          string               `json:"topic"`
	Synthesized    string               `json:"synthesized"`
	EvidenceIDs    []string             `json:"evidence_ids,omitempty"`
	StagedProposal string               `json:"staged_proposal_id,omitempty"`
}

type ReflectionRound struct {
	Strategy string `json:"strategy"`
	Added    int    `json:"added"`
}

type ReflectionEvidence struct {
	ID         string     `json:"id"`
	Kind       string     `json:"kind"`
	Scope      string     `json:"scope_domain"`
	Content    string     `json:"content"`
	Source     string     `json:"source_trust_tier"`
	OccurredAt *time.Time `json:"occurred_at,omitempty"`
	ValidFrom  *time.Time `json:"valid_from,omitempty"`
	ValidTo    *time.Time `json:"valid_to,omitempty"`
}

type TimelineStep struct {
	Date       string `json:"date"`
	Label      string `json:"label"`
	Text       string `json:"text"`
	EvidenceID string `json:"evidence_id"`
}

type Observation struct {
	Topic       string         `json:"topic,omitempty"`
	Basis       string         `json:"basis,omitempty"`
	Confidence  int            `json:"confidence,omitempty"`
	Steps       []TimelineStep `json:"steps,omitempty"`
	Scope       string         `json:"scope_domain"`
	Summary     string         `json:"summary"`
	EvidenceIDs []string       `json:"evidence_ids"`
}

func (observation Observation) SupportedBy(items []MemoryItem) bool {
	seen := make(map[string]bool)
	for _, item := range items {
		if (item.Kind == "episode" || item.Kind == "event") && !item.HasCorrection && item.ScopeDomain == observation.Scope && item.ID != "" {
			seen[item.ID] = true
		}
	}
	for _, step := range observation.Steps {
		if !seen[step.EvidenceID] || !slices.Contains(observation.EvidenceIDs, step.EvidenceID) {
			return false
		}
	}
	for _, id := range observation.EvidenceIDs {
		if !seen[id] {
			return false
		}
		delete(seen, id)
	}
	return len(observation.EvidenceIDs) >= 2
}

type EvidenceRelation struct {
	Via         string   `json:"via,omitempty"`
	Kind        string   `json:"kind"`
	Scope       string   `json:"scope_domain"`
	From        string   `json:"from"`
	To          string   `json:"to"`
	EvidenceIDs []string `json:"evidence_ids"`
}

// GovernanceService exposes Phase 2 vector maintenance, L1 governance, and briefing operations.
type GovernanceService interface {
	Reembed(ctx context.Context, req ReembedRequest) (ReembedResult, error)
	RegisterAlias(ctx context.Context, in EntityAliasInput) (string, error)
	QueryGraph(ctx context.Context, req GraphQueryRequest) (GraphQueryResult, error)
	ListCandidateFacts(ctx context.Context, tenantID string, scopes []string, includeQuarantined bool, limit int) ([]CandidateFact, error)
	ReviewCandidateFact(ctx context.Context, req FactReviewRequest) (FactReviewResult, error)
	Briefing(ctx context.Context, req MemoryBriefingRequest) (MemoryBriefing, error)
	GetMentalModel(ctx context.Context, tenantID string, scopes []string, slug string) (MentalModelPage, error)
	ListActiveGraveyard(ctx context.Context, tenantID string, scopes []string, limit int) ([]GraveyardEntry, error)
	ProposeMemoryEdit(ctx context.Context, in MemoryEditProposalInput) (MemoryEditProposalResult, error)
	ReflectSynthesis(ctx context.Context, req ReflectSynthesisRequest) (ReflectSynthesisResult, error)
}

// CompileOptions extends PersonaCompiler inputs with compaction state, dynamic query, and 6-bucket accounting.
type CompileOptions struct {
	ModelID          string
	Mode             PersonaMode
	TurnCount        int
	SwitchedModel    bool
	Compacted        bool
	QueryText        string
	Packet           RecallPacket
	ToolsTokens      int
	HistoryTokens    int
	MaxContextTokens int
	MinOutputTokens  int
}

// BucketBudgetReport records token allocation across the 6 Split-Prefix + Ephemeral-Tail buckets.
type BucketBudgetReport struct {
	Bucket1ToolsTokens   int  `json:"bucket1_tools_tokens"`
	Bucket2ShellTokens   int  `json:"bucket2_shell_tokens"`
	Bucket3AnchorsTokens int  `json:"bucket3_anchors_tokens"`
	Bucket4HistoryTokens int  `json:"bucket4_history_tokens"`
	Bucket5TailTokens    int  `json:"bucket5_tail_tokens"`
	Bucket6OutputReserve int  `json:"bucket6_output_reserve"`
	TailCapTokens        int  `json:"tail_cap_tokens"`
	TailTruncated        bool `json:"tail_truncated"`
	ReanchoredByCompact  bool `json:"reanchored_by_compaction"`
	DynamicFewShotCount  int  `json:"dynamic_few_shot_count"`
}

// CompiledPromptEx pairs CompiledPrompt with 6-bucket token accounting.
type CompiledPromptEx struct {
	CompiledPrompt
	Budget BucketBudgetReport `json:"budget"`
}

// PersonaCompilerEx adds compaction-aware compilation and 6-bucket accounting.
type PersonaCompilerEx interface {
	PersonaInspector
	CompileWithOptions(ctx context.Context, opts CompileOptions) (CompiledPromptEx, error)
}

// DreamProposalView exposes a staged dream proposal with human-readable diff context and quotes.
type DreamProposalView struct {
	SourceMasks    []string        `json:"source_masks,omitempty"`
	ProposalID     string          `json:"proposal_id"`
	Phase          string          `json:"phase"`
	ActionType     string          `json:"action_type"`
	RiskLevel      string          `json:"risk_level"`
	TargetTable    string          `json:"target_table"`
	TargetID       string          `json:"target_id,omitempty"`
	BeforeState    json.RawMessage `json:"before_state,omitempty"`
	AfterState     json.RawMessage `json:"after_state"`
	EvidenceQuotes []string        `json:"evidence_quotes"`
	Decision       string          `json:"decision"`
}

// DreamRunSummary summarizes a dream run execution.
type DreamRunSummary struct {
	DreamRunID    string     `json:"dream_run_id"`
	TenantID      string     `json:"tenant_id"`
	WatermarkFrom time.Time  `json:"watermark_from"`
	WatermarkTo   time.Time  `json:"watermark_to"`
	Status        string     `json:"status"`
	StartedAt     time.Time  `json:"started_at"`
	DecidedAt     *time.Time `json:"decided_at,omitempty"`
}

// DreamInspectResult returns full details of a dream run, diary, diff, and proposals.
type DreamInspectResult struct {
	Run            DreamRunSummary     `json:"run"`
	NarrativeDiary string              `json:"narrative_diary"`
	UnifiedDiffMD  string              `json:"unified_diff_md"`
	Proposals      []DreamProposalView `json:"proposals"`
}

// DreamTriggerRequest enqueues an asynchronous dream consolidation job.
type DreamTriggerRequest struct {
	TenantID string     `json:"tenant_id,omitempty"`
	From     *time.Time `json:"from,omitempty"`
	To       *time.Time `json:"to,omitempty"`
}

// DreamTriggerResult returns the queued dream job identifier.
type DreamTriggerResult struct {
	JobID          string    `json:"job_id"`
	IdempotencyKey string    `json:"idempotency_key"`
	From           time.Time `json:"from"`
	To             time.Time `json:"to"`
}

// VectorEmbedder supplies vectors in the configured embedding space.
type VectorEmbedder interface {
	Embed(ctx context.Context, text string) ([]float32, error)
	EmbeddingSpace() string
}

// DreamService extends DreamEngine with inspection, diary lookup, tenant-aware review, and async job integration.
type DreamService interface {
	ListPending(ctx context.Context, tenantID, after string, limit int) (PendingDreams, error)
	DreamEngine
	Inspect(ctx context.Context, tenantID string, dreamRunID string) (DreamInspectResult, error)
	InspectWithOptions(ctx context.Context, tenantID string, dreamRunID string, includeHumanDiary bool) (DreamInspectResult, error)
	LatestDiary(ctx context.Context, tenantID string) (DreamInspectResult, error)
	ApplyDecisionForTenant(ctx context.Context, tenantID string, dreamRunID string, action string, excludeProposalIDs []string) error
	RollbackForTenant(ctx context.Context, tenantID string, dreamRunID string) error
	TriggerAsync(ctx context.Context, req DreamTriggerRequest) (DreamTriggerResult, error)
	RunDreamJob(ctx context.Context, tenantID string, payload json.RawMessage) error
}

// PersonaExportRequest configures multi-target read-only L0 persona export for external clients.
type PersonaExportRequest struct {
	Target             string      `json:"target"` // "gemini" | "claude" | "openai" | "deepseek" | "qwen" | "gemini-skill" | "compact"
	Mode               PersonaMode `json:"mode,omitempty"`
	Format             string      `json:"format,omitempty"` // "full" | "compact"
	IncludeMCPProtocol bool        `json:"include_mcp_protocol"`
	SkillName          string      `json:"skill_name,omitempty"`
}

// PersonaExportResult returns the rendered static or compact persona payload.
type PersonaExportResult struct {
	Target        string      `json:"target"`
	Format        string      `json:"format"`
	Mode          PersonaMode `json:"mode"`
	PersonaID     string      `json:"persona_id"`
	GitCommitSHA  string      `json:"git_commit_sha"`
	CanonicalHash string      `json:"canonical_hash"`
	Content       string      `json:"content"`
	TokenEstimate int         `json:"token_estimate"`
	ReadOnlyL0    bool        `json:"read_only_l0"`
}

// PersonaExporter compiles read-only L0 snapshots into target client rule/instruction formats.
type PersonaExporter interface {
	ExportPersona(ctx context.Context, req PersonaExportRequest) (PersonaExportResult, error)
}

// BootstrapSessionResult returns a single-shot session opening payload combining L0 persona anchors and scoped memory context.
type BootstrapSessionResult struct {
	Continuity
	Practices         []Practice        `json:"practices,omitempty"`
	PracticeDegraded  bool              `json:"practice_degraded,omitempty"`
	Reviews           []ArchiveReview   `json:"archive_reviews,omitempty"`
	CaptureStatus     string            `json:"capture_status,omitempty"`
	FallbackSessionID string            `json:"fallback_session_id,omitempty"`
	Persona           PersonaContext    `json:"persona"`
	CompiledShell     string            `json:"compiled_shell"` // Persona text scoped to the active mode.
	ActiveScopes      []string          `json:"active_scopes"`
	MentalModels      []MentalModelPage `json:"mental_models"`
	KeyFacts          []MemoryItem      `json:"key_facts"`
	DeadEnds          []GraveyardEntry  `json:"dead_ends"`
	TokenEstimate     int               `json:"token_estimate"`
	StatelessMode     bool              `json:"stateless_mode"`
	BriefingDegraded  bool              `json:"briefing_degraded,omitempty"`
	ArchiveDegraded   bool              `json:"archive_degraded,omitempty"`
	RecommendedNext   string            `json:"recommended_next,omitempty"`
}

// CommitMemoryResult summarizes asynchronous turn ingestion triggered via MCP commit_memory or internal ingest.
type CommitMemoryResult struct {
	Hints         []string `json:"hints,omitempty"`
	TenantID      string   `json:"tenant_id"`
	SessionID     string   `json:"session_id"`
	ScopeDomain   string   `json:"scope_domain"`
	TurnsIngested int      `json:"turns_ingested"`
	QueuedAsync   bool     `json:"queued_async"`
	TrustTier     string   `json:"trust_tier"`
}

// MemoryEpisodeRecord exposes an L2 episode row for the admin memory ledger and review queue.
type MemoryEpisodeRecord struct {
	EpisodeID         string    `json:"episode_id"`
	ScopeDomain       string    `json:"scope_domain"`
	ThematicScope     string    `json:"thematic_scope"`
	SummaryText       string    `json:"summary_text"`
	SummaryTemplate   string    `json:"summary_template,omitempty"`
	SourceSessionID   string    `json:"source_session_id"`
	OccurredAt        time.Time `json:"occurred_at"`
	SourceTrustTier   string    `json:"source_trust_tier"`
	TrustState        string    `json:"trust_state"`
	LifecycleState    string    `json:"lifecycle_state"`
	DisclosureChannel string    `json:"disclosure_channel"`
	MentionPolicy     string    `json:"mention_policy"`
	ImportanceScore   float32   `json:"importance_score"`
	ArousalScore      float32   `json:"arousal_score"`
	RecallCount       int32     `json:"recall_count"`
	ContradictionCnt  int32     `json:"contradiction_cnt"`
	IsPinned          bool      `json:"is_pinned"`
	CreatedAt         time.Time `json:"created_at"`
}

// MemoryEditProposalRecord exposes a staged memory edit proposal for admin review.
type MemoryEditProposalRecord struct {
	ProposalID      string          `json:"proposal_id"`
	ScopeDomain     string          `json:"scope_domain"`
	TargetTable     string          `json:"target_table"`
	TargetID        string          `json:"target_id,omitempty"`
	ProposedChange  json.RawMessage `json:"proposed_change"`
	Reason          string          `json:"reason"`
	SourceTrustTier string          `json:"source_trust_tier"`
	Status          string          `json:"status"`
	CreatedAt       time.Time       `json:"created_at"`
	DecidedAt       *time.Time      `json:"decided_at,omitempty"`
}

// AdminMemoryCounts summarizes live totals across the admin memory ledger and review queues.
type AdminMemoryCounts struct {
	EpisodesTotal    int `json:"episodes_total"`
	EdgesTotal       int `json:"edges_total"`
	PendingEdges     int `json:"pending_edges"`
	PendingEpisodes  int `json:"pending_episodes"`
	PendingProposals int `json:"pending_proposals"`
	QuarantinedTotal int `json:"quarantined_total"`
}

type RoutingDecision struct {
	JobID     string    `json:"job_id"`
	CreatedAt time.Time `json:"created_at"`
	Scope     string    `json:"scope_domain"`
	Kind      string    `json:"kind"`
	Reason    string    `json:"reason"`
	Method    string    `json:"method"`
	EpisodeID string    `json:"episode_id,omitempty"`
	Preview   string    `json:"preview,omitempty"`
}

// AdminMemoriesSnapshot aggregates recent episodes, edges, and pending review queues for the Web console.
type AdminMemoriesSnapshot struct {
	Routing           []RoutingDecision          `json:"routing,omitempty"`
	TenantID          string                     `json:"tenant_id"`
	Counts            AdminMemoryCounts          `json:"counts"`
	Episodes          []MemoryEpisodeRecord      `json:"episodes"`
	Edges             []GraphEdgeDetail          `json:"edges"`
	CandidateFacts    []CandidateFact            `json:"candidate_facts"`
	CandidateEpisodes []MemoryEpisodeRecord      `json:"candidate_episodes"`
	EditProposals     []MemoryEditProposalRecord `json:"edit_proposals"`
}

// AdminMemoriesFilter configures filtering for ListAdminMemories.
type AdminMemoriesFilter struct {
	Channel            string
	TenantID           string
	Scope              string
	TrustState         string
	Query              string
	Limit              int
	IncludeQuarantined bool
}

// AdminEpisodeUpdateRequest applies an admin edit, approval, or rejection to an L2 episode.
type AdminEpisodeUpdateRequest struct {
	TenantID          string   `json:"tenant_id,omitempty"`
	EpisodeID         string   `json:"episode_id"`
	Action            string   `json:"action,omitempty"` // "update" | "approve" | "reject"
	SummaryText       string   `json:"summary_text,omitempty"`
	ScopeDomain       string   `json:"scope_domain,omitempty"`
	DisclosureChannel string   `json:"disclosure_channel,omitempty"`
	ImportanceScore   *float32 `json:"importance_score,omitempty"`
	ArousalScore      *float32 `json:"arousal_score,omitempty"`
	IsPinned          *bool    `json:"is_pinned,omitempty"`
	Reason            string   `json:"reason,omitempty"`
	CreateTombstone   bool     `json:"create_tombstone,omitempty"`
}

type PendingDream struct {
	DreamRunID   string    `json:"dream_run_id"`
	StartedAt    time.Time `json:"started_at"`
	PendingCount int       `json:"pending_count"`
}
type PendingDreams struct {
	Runs []PendingDream `json:"runs"`
	Next string         `json:"next_after_run_id,omitempty"`
}

// WriteMomentHint is shared by bootstrap and both Hook transports.
const WriteMomentHint = "阶段收口、定位根因或交接待办时留结果和后续。已采集勿重交。推翻旧经验先查再修正，保留两版用 corrects（新→旧）。"
