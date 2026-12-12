package core

import (
	"context"
	"encoding/json"
	"time"
)

const (
	KBStatusDraft      = "draft"
	KBStatusActive     = "active"
	KBStatusArchived   = "archived"
	KBStatusDeprecated = "deprecated"

	KBSearchHybrid    = "hybrid"
	KBSearchLexical   = "lexical"
	KBSearchSemantic  = "semantic"
	KBSearchExactCode = "exact_code"

	KBRelRelated    = "related"
	KBRelReferences = "references"
	KBRelDependsOn  = "depends_on"
	KBRelSupersedes = "supersedes"
	KBRelPartOf     = "part_of"

	KBEntryLog       = "log"
	KBEntryNote      = "note"
	KBEntryMilestone = "milestone"
	KBEntryIncident  = "incident"

	KBPolicyDirect        = "direct"
	KBPolicyPendingReview = "pending_review"

	KBDeletedModeActive      = "active"
	KBDeletedModeOnlyDeleted = "only_deleted"
	KBDeletedModeAll         = "all"
)

// KBFieldSchema defines a category-specific dynamic metadata field template.
type KBFieldSchema struct {
	Key         string   `json:"key"`
	Label       string   `json:"label"`
	Type        string   `json:"type"` // "text" | "enum" | "url" | "date" | "number"
	Options     []string `json:"options,omitempty"`
	Required    bool     `json:"required,omitempty"`
	Placeholder string   `json:"placeholder,omitempty"`
}

// KBCategory defines an archive classification, sequential code prefix, dynamic schema, and write policy.
type KBCategory struct {
	CategoryID       string          `json:"category_id"`
	Slug             string          `json:"slug"`
	CodePrefix       string          `json:"code_prefix"`
	Name             string          `json:"name"`
	Description      string          `json:"description"`
	FieldSchema      []KBFieldSchema `json:"field_schema"`
	AgentWritePolicy string          `json:"agent_write_policy"` // "direct" | "pending_review"
	NextSeq          int32           `json:"next_seq"`
	RecordCount      int32           `json:"record_count"`
	CreatedAt        time.Time       `json:"created_at"`
	UpdatedAt        time.Time       `json:"updated_at"`
}

// KBTagCount summarizes tag usage frequency across active/draft knowledge records.
type KBTagCount struct {
	Tag   string `json:"tag"`
	Count int32  `json:"count"`
}

// KBTaxonomyResult lists categories and frequent tags for a tenant.
type KBTaxonomyResult struct {
	TenantID   string       `json:"tenant_id"`
	Categories []KBCategory `json:"categories"`
	TopTags    []KBTagCount `json:"top_tags"`
}

// KBCategoryUpsertInput creates or updates a knowledge base category.
type KBCategoryUpsertInput struct {
	TenantID         string          `json:"tenant_id,omitempty"`
	Slug             string          `json:"slug"`
	CodePrefix       string          `json:"code_prefix,omitempty"`
	Name             string          `json:"name"`
	Description      string          `json:"description,omitempty"`
	FieldSchema      []KBFieldSchema `json:"field_schema,omitempty"`
	AgentWritePolicy string          `json:"agent_write_policy,omitempty"`
	TrustTier        TrustTier       `json:"-"`
}

// KBDeleteCategoryInput deletes an empty category or merges/migrates its records into another category.
type KBDeleteCategoryInput struct {
	TenantID   string    `json:"tenant_id,omitempty"`
	Slug       string    `json:"slug"`
	TargetSlug string    `json:"target_slug,omitempty"`
	Renumber   bool      `json:"renumber,omitempty"`
	TrustTier  TrustTier `json:"-"`
}

// KBDeleteCategoryResult summarizes a category deletion/migration operation.
type KBDeleteCategoryResult struct {
	DeletedSlug     string `json:"deleted_slug"`
	TargetSlug      string `json:"target_slug,omitempty"`
	MigratedRecords int    `json:"migrated_records"`
	AliasesCreated  int    `json:"aliases_created"`
}

// KBRecord represents a hybrid structured + Markdown knowledge archive card.
type KBRecord struct {
	RecordID        string          `json:"record_id"`
	TenantID        string          `json:"tenant_id"`
	RecordCode      string          `json:"record_code"`
	CategorySlug    string          `json:"category_slug"`
	Title           string          `json:"title"`
	Summary         string          `json:"summary"`
	BodyMarkdown    string          `json:"body_markdown,omitempty"`
	Tags            []string        `json:"tags"`
	Status          string          `json:"status"`
	ScopeDomain     string          `json:"scope_domain"`
	SourceActor     string          `json:"source_actor"`
	SourceTrustTier string          `json:"source_trust_tier"`
	CurrentVersion  int32           `json:"current_version"`
	Metadata        json.RawMessage `json:"metadata"`
	EmbeddingModel  string          `json:"embedding_model"`
	HasEmbedding    bool            `json:"has_embedding"`
	CreatedAt       time.Time       `json:"created_at"`
	UpdatedAt       time.Time       `json:"updated_at"`
	DeletedAt       *time.Time      `json:"deleted_at,omitempty"`
}

// KBRecordEntry represents a timestamped append-only timeline log entry on a KBRecord.
type KBRecordEntry struct {
	EntryID         string    `json:"entry_id"`
	RecordID        string    `json:"record_id"`
	EntryKind       string    `json:"entry_kind"` // "log" | "note" | "milestone" | "incident"
	EntryText       string    `json:"entry_text"`
	AuthorActor     string    `json:"author_actor"`
	SourceTrustTier string    `json:"source_trust_tier"`
	CreatedAt       time.Time `json:"created_at"`
}

// KBRecordLink represents a directed link between two knowledge archive records.
type KBRecordLink struct {
	LinkID           string    `json:"link_id"`
	Direction        string    `json:"direction"` // "outgoing" | "incoming"
	RelationType     string    `json:"relation_type"`
	Note             string    `json:"note"`
	PeerRecordID     string    `json:"peer_record_id"`
	PeerRecordCode   string    `json:"peer_record_code"`
	PeerTitle        string    `json:"peer_title"`
	PeerCategorySlug string    `json:"peer_category_slug"`
	PeerStatus       string    `json:"peer_status"`
	CreatedAt        time.Time `json:"created_at"`
}

// KBRecordVersion captures an immutable revision snapshot of a KBRecord.
type KBRecordVersion struct {
	VersionID             string          `json:"version_id"`
	RecordID              string          `json:"record_id"`
	VersionNo             int32           `json:"version_no"`
	CategorySlug          string          `json:"category_slug"`
	Title                 string          `json:"title"`
	Summary               string          `json:"summary"`
	BodyMarkdown          string          `json:"body_markdown"`
	Tags                  []string        `json:"tags"`
	Status                string          `json:"status"`
	ScopeDomain           string          `json:"scope_domain"`
	Metadata              json.RawMessage `json:"metadata"`
	ChangeNote            string          `json:"change_note"`
	EditorActor           string          `json:"editor_actor"`
	SourceTrustTier       string          `json:"source_trust_tier"`
	RolledBackFromVersion *int32          `json:"rolled_back_from_version,omitempty"`
	CreatedAt             time.Time       `json:"created_at"`
}

// KBGetRecordRequest fetches a full record detail card with mode/scope enforcement.
type KBGetRecordRequest struct {
	TenantID        string      `json:"tenant_id,omitempty"`
	Ref             string      `json:"ref"`
	IncludeLinks    bool        `json:"include_links,omitempty"`
	IncludeVersions bool        `json:"include_versions,omitempty"`
	ActiveMode      PersonaMode `json:"active_mode,omitempty"`
	HasWorkTools    bool        `json:"has_work_tools,omitempty"`
}

// KBRecordDetail bundles a KBRecord with its bidirectional links, timeline entries, aliases, and versions.
type KBRecordDetail struct {
	Record         KBRecord          `json:"record"`
	OutgoingLinks  []KBRecordLink    `json:"outgoing_links"`
	IncomingLinks  []KBRecordLink    `json:"incoming_links"`
	Entries        []KBRecordEntry   `json:"entries"`
	Versions       []KBRecordVersion `json:"versions,omitempty"`
	CodeAliases    []string          `json:"code_aliases,omitempty"`
	RedirectedFrom string            `json:"redirected_from,omitempty"`
}

// KBSearchRequest configures multi-modal search and filtering over knowledge records.
type KBSearchRequest struct {
	TenantID        string            `json:"tenant_id,omitempty"`
	Query           string            `json:"query,omitempty"`
	SearchMode      string            `json:"search_mode,omitempty"` // "hybrid" | "lexical" | "semantic" | "exact_code"
	CategorySlug    string            `json:"category_slug,omitempty"`
	Tags            []string          `json:"tags,omitempty"`
	Status          string            `json:"status,omitempty"`
	ScopeDomain     string            `json:"scope_domain,omitempty"`
	MetadataFilters map[string]string `json:"metadata_filters,omitempty"`
	DeletedMode     string            `json:"deleted_mode,omitempty"` // "active" | "only_deleted" | "all"
	IncludeBody     bool              `json:"include_body,omitempty"`
	ActiveMode      PersonaMode       `json:"active_mode,omitempty"`
	HasWorkTools    bool              `json:"has_work_tools,omitempty"`
	UpdatedAfter    *time.Time        `json:"updated_after,omitempty"`
	UpdatedBefore   *time.Time        `json:"updated_before,omitempty"`
	SortBy          string            `json:"sort_by,omitempty"` // "relevance" | "updated_desc" | "created_desc" | "code_asc"
	Limit           int               `json:"limit,omitempty"`
	Offset          int               `json:"offset,omitempty"`
}

// KBSearchHit pairs a matched KBRecord (lightweight index card by default) with ranking telemetry and snippet.
type KBSearchHit struct {
	Record      KBRecord `json:"record"`
	Score       float64  `json:"score"`
	MatchSource string   `json:"match_source"` // "code_exact" | "hybrid" | "semantic" | "lexical" | "browse"
	Snippet     string   `json:"snippet"`
}

// KBSearchResult returns paginated search results and execution metadata.
type KBSearchResult struct {
	TenantID         string        `json:"tenant_id"`
	Query            string        `json:"query"`
	SearchModeUsed   string        `json:"search_mode_used"`
	DegradedSemantic bool          `json:"degraded_semantic"`
	TotalCount       int           `json:"total_count"`
	TotalIsExact     bool          `json:"total_is_exact"`
	HasMore          bool          `json:"has_more"`
	LatencyMS        int64         `json:"latency_ms"`
	Items            []KBSearchHit `json:"items"`
}

// KBCreateRecordInput creates a new knowledge archive record and its initial v1 snapshot.
type KBCreateRecordInput struct {
	TenantID     string          `json:"tenant_id,omitempty"`
	RecordCode   string          `json:"record_code,omitempty"`
	CategorySlug string          `json:"category_slug,omitempty"`
	Title        string          `json:"title"`
	Summary      string          `json:"summary,omitempty"`
	BodyMarkdown string          `json:"body_markdown"`
	Tags         []string        `json:"tags,omitempty"`
	Status       string          `json:"status,omitempty"`
	ScopeDomain  string          `json:"scope_domain,omitempty"`
	Metadata     json.RawMessage `json:"metadata,omitempty"`
	RelatedCodes []string        `json:"related_codes,omitempty"`
	ChangeNote   string          `json:"change_note,omitempty"`
	EditorActor  string          `json:"editor_actor,omitempty"`
	TrustTier    TrustTier       `json:"-"`
	ActiveMode   PersonaMode     `json:"-"`
	HasWorkTools bool            `json:"-"`
}

// KBUpdateRecordInput updates an existing record and appends an immutable version snapshot.
type KBUpdateRecordInput struct {
	TenantID        string           `json:"tenant_id,omitempty"`
	RecordID        string           `json:"record_id,omitempty"`
	RecordCode      string           `json:"record_code,omitempty"`
	CategorySlug    *string          `json:"category_slug,omitempty"`
	Title           *string          `json:"title,omitempty"`
	Summary         *string          `json:"summary,omitempty"`
	BodyMarkdown    *string          `json:"body_markdown,omitempty"`
	Tags            *[]string        `json:"tags,omitempty"`
	Status          *string          `json:"status,omitempty"`
	ScopeDomain     *string          `json:"scope_domain,omitempty"`
	Metadata        *json.RawMessage `json:"metadata,omitempty"`
	ChangeNote      string           `json:"change_note,omitempty"`
	EditorActor     string           `json:"editor_actor,omitempty"`
	TrustTier       TrustTier        `json:"-"`
	ActiveMode      PersonaMode      `json:"-"`
	HasWorkTools    bool             `json:"-"`
	ExpectedVersion *int32           `json:"expected_version,omitempty"`
}

// KBRecordWriteResult reports the persisted record or staged pending proposal along with sanitization stats.
type KBRecordWriteResult struct {
	Record           KBRecord `json:"record"`
	RedactedSecrets  int      `json:"redacted_secrets"`
	Embedded         bool     `json:"embedded"`
	LinksCreated     int      `json:"links_created,omitempty"`
	PendingReview    bool     `json:"pending_review,omitempty"`
	StagedProposalID string   `json:"staged_proposal_id,omitempty"`
}

// KBAppendEntryInput appends a timestamped timeline entry onto an existing record.
type KBAppendEntryInput struct {
	TenantID     string      `json:"tenant_id,omitempty"`
	RecordID     string      `json:"record_id,omitempty"`
	RecordCode   string      `json:"record_code,omitempty"`
	EntryKind    string      `json:"entry_kind,omitempty"`
	EntryText    string      `json:"entry_text"`
	AuthorActor  string      `json:"author_actor,omitempty"`
	TrustTier    TrustTier   `json:"-"`
	ActiveMode   PersonaMode `json:"-"`
	HasWorkTools bool        `json:"-"`
}

// KBAppendEntryResult reports an appended entry or a staged pending-review proposal.
type KBAppendEntryResult struct {
	RecordCode       string         `json:"record_code"`
	Entry            *KBRecordEntry `json:"entry,omitempty"`
	RedactedSecrets  int            `json:"redacted_secrets"`
	PendingReview    bool           `json:"pending_review,omitempty"`
	StagedProposalID string         `json:"staged_proposal_id,omitempty"`
}

// KBDeleteRecordInput soft-deletes or permanently purges a record.
type KBDeleteRecordInput struct {
	TenantID     string      `json:"tenant_id,omitempty"`
	RecordID     string      `json:"record_id,omitempty"`
	RecordCode   string      `json:"record_code,omitempty"`
	HardDelete   bool        `json:"hard_delete,omitempty"`
	TrustTier    TrustTier   `json:"-"`
	ActiveMode   PersonaMode `json:"-"`
	HasWorkTools bool        `json:"-"`
}

// KBDeleteRecordResult reports soft-delete, staged proposal, or permanent purge status.
type KBDeleteRecordResult struct {
	RecordID         string     `json:"record_id"`
	RecordCode       string     `json:"record_code"`
	HardDelete       bool       `json:"hard_delete"`
	DeletedAt        *time.Time `json:"deleted_at,omitempty"`
	PendingReview    bool       `json:"pending_review,omitempty"`
	StagedProposalID string     `json:"staged_proposal_id,omitempty"`
}

// KBRestoreRecordInput restores a soft-deleted record from trash.
type KBRestoreRecordInput struct {
	TenantID     string      `json:"tenant_id,omitempty"`
	RecordID     string      `json:"record_id,omitempty"`
	RecordCode   string      `json:"record_code,omitempty"`
	TrustTier    TrustTier   `json:"-"`
	ActiveMode   PersonaMode `json:"-"`
	HasWorkTools bool        `json:"-"`
}

// KBWriteProposal captures a staged create/update/append proposal awaiting human approval.
type KBWriteProposal struct {
	ProposalID       string          `json:"proposal_id"`
	TenantID         string          `json:"tenant_id"`
	ActionType       string          `json:"action_type"` // "create" | "update" | "append"
	TargetRecordID   string          `json:"target_record_id,omitempty"`
	TargetRecordCode string          `json:"target_record_code,omitempty"`
	CategorySlug     string          `json:"category_slug"`
	ProposedPayload  json.RawMessage `json:"proposed_payload"`
	ChangeNote       string          `json:"change_note"`
	ProposerActor    string          `json:"proposer_actor"`
	SourceTrustTier  string          `json:"source_trust_tier"`
	Status           string          `json:"status"` // "pending" | "approved" | "rejected"
	ReviewNote       string          `json:"review_note,omitempty"`
	CreatedAt        time.Time       `json:"created_at"`
	DecidedAt        *time.Time      `json:"decided_at,omitempty"`
}

// KBListProposalsRequest filters staged write proposals.
type KBListProposalsRequest struct {
	TenantID     string      `json:"tenant_id,omitempty"`
	Status       string      `json:"status,omitempty"`
	Limit        int         `json:"limit,omitempty"`
	ActiveMode   PersonaMode `json:"active_mode,omitempty"`
	HasWorkTools bool        `json:"has_work_tools,omitempty"`
}

// KBListProposalsResult returns staged write proposals.
type KBListProposalsResult struct {
	TenantID  string            `json:"tenant_id"`
	Proposals []KBWriteProposal `json:"proposals"`
}

// KBReviewProposalInput approves or rejects a staged write proposal.
type KBReviewProposalInput struct {
	TenantID   string    `json:"tenant_id,omitempty"`
	ProposalID string    `json:"proposal_id"`
	Action     string    `json:"action"` // "approve" | "reject"
	ReviewNote string    `json:"review_note,omitempty"`
	TrustTier  TrustTier `json:"-"`
}

// KBReviewProposalResult summarizes the review decision and any applied record write.
type KBReviewProposalResult struct {
	Proposal    KBWriteProposal      `json:"proposal"`
	Applied     *KBRecordWriteResult `json:"applied,omitempty"`
	AppliedLog  *KBAppendEntryResult `json:"applied_log,omitempty"`
	AppliedLink *KBLinkResult        `json:"applied_link,omitempty"`
}

// KBRecordHistoryRequest queries revision history and an optional unified diff between two versions.
type KBRecordHistoryRequest struct {
	TenantID           string      `json:"tenant_id,omitempty"`
	RecordID           string      `json:"record_id,omitempty"`
	RecordCode         string      `json:"record_code,omitempty"`
	CompareFromVersion int32       `json:"compare_from_version,omitempty"`
	CompareToVersion   int32       `json:"compare_to_version,omitempty"`
	ActiveMode         PersonaMode `json:"active_mode,omitempty"`
	HasWorkTools       bool        `json:"has_work_tools,omitempty"`
}

// KBRecordHistoryResult returns version snapshots and a server-computed unified diff.
type KBRecordHistoryResult struct {
	RecordID       string            `json:"record_id"`
	RecordCode     string            `json:"record_code"`
	CurrentVersion int32             `json:"current_version"`
	Versions       []KBRecordVersion `json:"versions"`
	CompareFrom    int32             `json:"compare_from,omitempty"`
	CompareTo      int32             `json:"compare_to,omitempty"`
	UnifiedDiff    string            `json:"unified_diff,omitempty"`
}

// KBRollbackInput restores a record to a previous version non-destructively as version N+1.
type KBRollbackInput struct {
	TenantID      string      `json:"tenant_id,omitempty"`
	RecordID      string      `json:"record_id,omitempty"`
	RecordCode    string      `json:"record_code,omitempty"`
	TargetVersion int32       `json:"target_version"`
	Reason        string      `json:"reason,omitempty"`
	EditorActor   string      `json:"editor_actor,omitempty"`
	TrustTier     TrustTier   `json:"-"`
	ActiveMode    PersonaMode `json:"-"`
	HasWorkTools  bool        `json:"-"`
}

// KBLinkInput adds or removes a directed link between two archive records.
type KBLinkInput struct {
	TenantID     string      `json:"tenant_id,omitempty"`
	Action       string      `json:"action"` // "add" | "remove"
	SrcCode      string      `json:"src_code"`
	DstCode      string      `json:"dst_code"`
	RelationType string      `json:"relation_type,omitempty"`
	Note         string      `json:"note,omitempty"`
	TrustTier    TrustTier   `json:"-"`
	ActiveMode   PersonaMode `json:"-"`
	HasWorkTools bool        `json:"-"`
}

// KBLinkResult reports the outcome of a link management operation or staged proposal.
type KBLinkResult struct {
	Action           string `json:"action"`
	SrcCode          string `json:"src_code"`
	DstCode          string `json:"dst_code"`
	RelationType     string `json:"relation_type"`
	Affected         int64  `json:"affected"`
	PendingReview    bool   `json:"pending_review,omitempty"`
	StagedProposalID string `json:"staged_proposal_id,omitempty"`
}

// KBGraphRequest queries an archive link network graph.
type KBGraphRequest struct {
	TenantID     string      `json:"tenant_id,omitempty"`
	CenterCode   string      `json:"center_code,omitempty"`
	CategorySlug string      `json:"category_slug,omitempty"`
	ActiveMode   PersonaMode `json:"active_mode,omitempty"`
	HasWorkTools bool        `json:"has_work_tools,omitempty"`
	MaxNodes     int         `json:"max_nodes,omitempty"`
}

// KBGraphNode represents a record vertex in the archive graph.
type KBGraphNode struct {
	RecordID     string `json:"record_id"`
	RecordCode   string `json:"record_code"`
	CategorySlug string `json:"category_slug"`
	Title        string `json:"title"`
	Status       string `json:"status"`
	ScopeDomain  string `json:"scope_domain"`
}

// KBGraphEdge represents a link edge between two archive vertices.
type KBGraphEdge struct {
	LinkID       string `json:"link_id"`
	SrcCode      string `json:"src_code"`
	DstCode      string `json:"dst_code"`
	RelationType string `json:"relation_type"`
	Note         string `json:"note,omitempty"`
}

// KBGraphResult returns nodes and edges for interactive graph rendering or traversal.
type KBGraphResult struct {
	TenantID string        `json:"tenant_id"`
	Nodes    []KBGraphNode `json:"nodes"`
	Edges    []KBGraphEdge `json:"edges"`
}

// KBExportRequest configures batch export of archive categories, records, entries, and links.
type KBExportRequest struct {
	TenantID       string      `json:"tenant_id,omitempty"`
	CategorySlug   string      `json:"category_slug,omitempty"`
	Status         string      `json:"status,omitempty"`
	Format         string      `json:"format,omitempty"` // "json" | "markdown"
	IncludeDeleted bool        `json:"include_deleted,omitempty"`
	ActiveMode     PersonaMode `json:"active_mode,omitempty"`
	HasWorkTools   bool        `json:"has_work_tools,omitempty"`
}

// KBExportRecord pairs a KBRecord with its entries, outgoing links, and optional Markdown document.
type KBExportRecord struct {
	Record        KBRecord        `json:"record"`
	Entries       []KBRecordEntry `json:"entries,omitempty"`
	OutgoingLinks []KBRecordLink  `json:"outgoing_links,omitempty"`
	MarkdownFile  string          `json:"markdown_file,omitempty"`
}

// KBExportBundle holds an exported knowledge base snapshot.
type KBExportBundle struct {
	SchemaVersion string           `json:"schema_version"`
	TenantID      string           `json:"tenant_id"`
	Format        string           `json:"format"`
	ExportedAt    time.Time        `json:"exported_at"`
	Categories    []KBCategory     `json:"categories"`
	Records       []KBExportRecord `json:"records"`
}

// KBImportItemInput represents one record item in an import bundle.
type KBImportItemInput struct {
	RecordCode      string          `json:"record_code,omitempty"`
	CategorySlug    string          `json:"category_slug,omitempty"`
	Title           string          `json:"title,omitempty"`
	Summary         string          `json:"summary,omitempty"`
	BodyMarkdown    string          `json:"body_markdown,omitempty"`
	MarkdownContent string          `json:"markdown_content,omitempty"` // Optional YAML frontmatter + Markdown document
	Tags            []string        `json:"tags,omitempty"`
	Status          string          `json:"status,omitempty"`
	ScopeDomain     string          `json:"scope_domain,omitempty"`
	Metadata        json.RawMessage `json:"metadata,omitempty"`
	RelatedCodes    []string        `json:"related_codes,omitempty"`
}

// KBImportRequest configures batch import into the knowledge base.
type KBImportRequest struct {
	TenantID   string                  `json:"tenant_id,omitempty"`
	Categories []KBCategoryUpsertInput `json:"categories,omitempty"`
	Items      []KBImportItemInput     `json:"items"`
	OnConflict string                  `json:"on_conflict,omitempty"` // "skip" | "update" | "new_code"
	DryRun     bool                    `json:"dry_run,omitempty"`
	Actor      string                  `json:"actor,omitempty"`
	TrustTier  TrustTier               `json:"-"`
}

// KBImportItemResult reports per-item outcome of an import run.
type KBImportItemResult struct {
	Index      int    `json:"index"`
	RecordCode string `json:"record_code"`
	Action     string `json:"action"` // "created" | "updated" | "skipped" | "error"
	Error      string `json:"error,omitempty"`
}

// KBImportResult summarizes a batch import operation.
type KBImportResult struct {
	TenantID           string               `json:"tenant_id"`
	DryRun             bool                 `json:"dry_run"`
	CategoriesUpserted int                  `json:"categories_upserted"`
	Created            int                  `json:"created"`
	Updated            int                  `json:"updated"`
	Skipped            int                  `json:"skipped"`
	Failed             int                  `json:"failed"`
	Items              []KBImportItemResult `json:"items"`
}

// KnowledgeBaseService provides dual-use archive operations for Agents and human users.
type KnowledgeBaseService interface {
	ListTaxonomy(ctx context.Context, tenantID string, tagLimit int, workIsolated bool) (KBTaxonomyResult, error)
	UpsertCategory(ctx context.Context, in KBCategoryUpsertInput) (KBCategory, error)
	DeleteCategory(ctx context.Context, in KBDeleteCategoryInput) (KBDeleteCategoryResult, error)
	Search(ctx context.Context, req KBSearchRequest) (KBSearchResult, error)
	GetRecord(ctx context.Context, req KBGetRecordRequest) (KBRecordDetail, error)
	CreateRecord(ctx context.Context, in KBCreateRecordInput) (KBRecordWriteResult, error)
	UpdateRecord(ctx context.Context, in KBUpdateRecordInput) (KBRecordWriteResult, error)
	AppendEntry(ctx context.Context, in KBAppendEntryInput) (KBAppendEntryResult, error)
	DeleteRecord(ctx context.Context, in KBDeleteRecordInput) (KBDeleteRecordResult, error)
	RestoreRecord(ctx context.Context, in KBRestoreRecordInput) (KBRecord, error)
	ListProposals(ctx context.Context, req KBListProposalsRequest) (KBListProposalsResult, error)
	ReviewProposal(ctx context.Context, in KBReviewProposalInput) (KBReviewProposalResult, error)
	RecordHistory(ctx context.Context, req KBRecordHistoryRequest) (KBRecordHistoryResult, error)
	RollbackRecord(ctx context.Context, in KBRollbackInput) (KBRecordWriteResult, error)
	ManageLink(ctx context.Context, in KBLinkInput) (KBLinkResult, error)
	GetLinkGraph(ctx context.Context, req KBGraphRequest) (KBGraphResult, error)
	ExportBundle(ctx context.Context, req KBExportRequest) (KBExportBundle, error)
	ImportBundle(ctx context.Context, req KBImportRequest) (KBImportResult, error)
}
