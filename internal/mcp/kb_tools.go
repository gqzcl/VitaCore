package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vitacore/vitacore/internal/core"
)

var errKBUnavailable = errors.New("knowledge base service is unavailable: check database availability and run pavo doctor to diagnose")

const kbWritingGuidance = `Search for related records and read relevant matches first. Maintain one self-contained document per topic in the user's language. Preserve dates, evidence, limits and conflicts. Distinguish confirmed facts from reports, proposals and open questions. Keep credentials out. Choose a live category by purpose, for example projects for status and decisions, tech for findings, sop for reproducible procedures, events for chronology, people for profiles and notes for ideas. Verify the receipt. If pending_review, report the proposal ID and stop dependent changes. Otherwise reread the saved record.`

var (
	kbStatusValues           = []any{"draft", "active", "archived", "deprecated"}
	kbSortByValues           = []any{"relevance", "updated_desc", "created_desc", "code_asc"}
	kbProposalStatusValues   = []any{"pending", "approved", "rejected"}
	kbExportFormatValues     = []any{"json", "markdown"}
	deprecatedActiveModeProp = enumProperty{description: "Deprecated alias for mode. Prefer mode; omit to use the server-configured mode."}
	kbWorkToolsProp          = enumProperty{description: "Coding/ops context hint."}
)

func coalesceKBMode(mode, activeMode core.PersonaMode) core.PersonaMode {
	if strings.TrimSpace(string(mode)) != "" {
		return mode
	}
	return activeMode
}

func (s *Server) registerKBTools() {
	registerTool(s, &mcp.Tool{
		Name:        "kb_list_categories",
		Description: "Before filing or filtering, check the live category_slug, field_schema and review policy. Use kb_search for the records themselves.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(false)},
	}, s.kbListCategories)

	registerTool(s, &mcp.Tool{
		Name:        "kb_upsert_category",
		Description: "Set a category code prefix, metadata schema, or agent write policy as an administrator. Use kb_create_record to add an entry to an existing category.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(false)},
	}, s.kbUpsertCategory)

	registerTool(s, &mcp.Tool{
		Name:        "kb_search",
		Description: "Find current documents and runbooks. Omit query to browse. Keep filters and search mode when paging. Pass the chosen record_code to kb_get_record. Use recall_memory for experiences.",
		InputSchema: enumSchema[kbSearchInput](map[string]enumProperty{
			"mode":         modeProperty,
			"search_mode":  {description: "Choose combined, text-only, meaning-based, or exact archive-code lookup.", values: []any{"hybrid", "lexical", "semantic", "exact_code"}},
			"deleted_mode": {description: "Show live records (default), trash only, or both.", values: []any{"active", "only_deleted", "all"}},
			"status":       {description: "Filter by record status.", values: kbStatusValues},
			"sort_by":      {description: "Sort order.", values: kbSortByValues},
		}),
		Annotations:  &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(false)},
		OutputSchema: rawJSONSchema[core.KBSearchResult](&jsonschema.Schema{}),
	}, s.kbSearch)

	registerTool(s, &mcp.Tool{
		Name:         "kb_get_record",
		Description:  "Read one dossier by record_code or record_id. Check its body, timeline and links. Copy current_version to expected_version for updates. include_versions can return older bodies.",
		InputSchema:  enumSchema[kbGetRecordInput](map[string]enumProperty{"mode": modeProperty}),
		Annotations:  &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(false)},
		OutputSchema: rawJSONSchema[core.KBRecordDetail](&jsonschema.Schema{}),
	}, s.kbGetRecord)

	registerTool(s, &mcp.Tool{
		Name:        "kb_create_record",
		Description: "Create only a distinct topic. Check kb_list_categories for required metadata and policy. If staged, follow the proposal ID with kb_list_proposals. Otherwise read back the code with kb_get_record.\n\n" + kbWritingGuidance,
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(false)},
		InputSchema: applyEnumProps(rawJSONSchema[kbCreateInput](&jsonschema.Schema{Type: "object", Description: "Use the category field_schema from kb_list_categories."}), map[string]enumProperty{
			"status":       {description: "Record status (default active).", values: kbStatusValues},
			"scope_domain": {description: "Context tag (general, work, project, knowledge, personal_life)."},
		}),
		OutputSchema: rawJSONSchema[core.KBRecordWriteResult](&jsonschema.Schema{}),
	}, s.kbCreateRecord)

	registerTool(s, &mcp.Tool{
		Name:        "kb_update_record",
		Description: "Use kb_get_record first. Pass its current_version as expected_version and only changed fields. body_markdown replaces the whole body. On conflict reread and merge. For a dated milestone use kb_append_entry.\n\n" + kbWritingGuidance,
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(false)},
		InputSchema: applyEnumProps(rawJSONSchema[kbUpdateInput](&jsonschema.Schema{Type: "object", Description: "Use the category field_schema from kb_list_categories."}), map[string]enumProperty{
			"status":       {description: "Optional new record status.", values: kbStatusValues},
			"scope_domain": {description: "Optional new context tag (general, work, project, knowledge, personal_life)."},
		}),
		OutputSchema: rawJSONSchema[core.KBRecordWriteResult](&jsonschema.Schema{}),
	}, s.kbUpdateRecord)

	registerTool(s, &mcp.Tool{
		Name:         "kb_record_history",
		Description:  "Inspect revisions before rollback. Set both compare_from_version and compare_to_version for a diff. For past bodies use kb_get_record with include_versions.",
		InputSchema:  enumSchema[kbHistoryInput](map[string]enumProperty{"mode": modeProperty}),
		Annotations:  &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(false)},
		OutputSchema: rawJSONSchema[core.KBRecordHistoryResult](&jsonschema.Schema{}),
	}, s.kbRecordHistory)

	registerTool(s, &mcp.Tool{
		Name:         "kb_rollback_record",
		Description:  "After kb_record_history confirms the requested target_version, restore that content as a new revision. Check for review or verify via kb_get_record. For trash use kb_restore_record.",
		Annotations:  &mcp.ToolAnnotations{DestructiveHint: new(true)},
		OutputSchema: rawJSONSchema[core.KBRecordWriteResult](&jsonschema.Schema{}),
	}, s.kbRollbackRecord)

	registerTool(s, &mcp.Tool{
		Name:        "kb_manage_links",
		Description: "Inspect kb_link_graph first. Add or remove a directed link between existing codes. Removing without relation_type drops every link in that direction. Verify affected links or check the staged proposal.",
		InputSchema: enumSchema[kbManageLinksInput](map[string]enumProperty{
			"action":        {description: "Add or remove the directed relation from src_code to dst_code.", values: []any{"add", "remove"}},
			"relation_type": {description: "Link relation (default related; common: related, references, depends_on, supersedes, part_of). Omit on remove to delete all links between src and dst."},
		}),
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(false)},
	}, s.kbManageLinks)

	registerTool(s, &mcp.Tool{
		Name:        "kb_append_entry",
		Description: "Add one dated milestone, note, log or incident with evidence and verification status. Check kb_get_record for duplicates first. This leaves the body and version unchanged. Use kb_update_record for changed guidance.",
		InputSchema: enumSchema[kbAppendInput](map[string]enumProperty{
			"entry_kind": {description: "Classify the timeline entry as a log (default), note, milestone, or incident.", values: []any{"log", "note", "milestone", "incident"}},
		}),
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(false)},
	}, s.kbAppendEntry)

	registerTool(s, &mcp.Tool{
		Name:        "kb_delete_record",
		Description: "Move an archive record to trash (recoverable soft delete) when removal is requested. Permanent purge is admin-only. Use kb_update_record for revisions.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(true)},
	}, s.kbDeleteRecord)

	registerTool(s, &mcp.Tool{
		Name:         "kb_restore_record",
		Description:  "Recover a trashed record found by kb_search with deleted_mode=only_deleted. A protected category can require an administrator. For prior contents use kb_rollback_record.",
		Annotations:  &mcp.ToolAnnotations{DestructiveHint: new(false)},
		OutputSchema: rawJSONSchema[core.KBRecord](&jsonschema.Schema{}),
	}, s.kbRestoreRecord)

	registerTool(s, &mcp.Tool{
		Name:        "kb_list_proposals",
		Description: "After a staged archive write, check its proposal ID and status. Pending means the change is awaiting human review. After approval verify the live record with kb_get_record.",
		InputSchema: enumSchema[kbListProposalsInput](map[string]enumProperty{
			"mode":           modeProperty,
			"active_mode":    deprecatedActiveModeProp,
			"has_work_tools": kbWorkToolsProp,
			"status":         {description: "Filter proposals by review status.", values: kbProposalStatusValues},
		}),
		Annotations:  &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(false)},
		OutputSchema: rawJSONSchema[core.KBListProposalsResult](&jsonschema.Schema{}),
	}, s.kbListProposals)

	registerTool(s, &mcp.Tool{
		Name:        "kb_review_proposal",
		Description: "Approve or reject a staged archive write as an administrator after inspecting the proposal. Use kb_list_proposals for a read-only status check.",
		InputSchema: enumSchema[core.KBReviewProposalInput](map[string]enumProperty{
			"action": {description: "Approve the staged change or reject it without applying it.", values: []any{"approve", "reject"}},
		}),
		Annotations:  &mcp.ToolAnnotations{DestructiveHint: new(false)},
		OutputSchema: rawJSONSchema[core.KBReviewProposalResult](&jsonschema.Schema{}),
	}, s.kbReviewProposal)

	registerTool(s, &mcp.Tool{
		Name:        "kb_delete_category",
		Description: "Remove a category as an administrator and optionally move its records to a replacement category. Use kb_delete_record for individual records.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(true)},
	}, s.kbDeleteCategory)

	registerTool(s, &mcp.Tool{
		Name:        "kb_link_graph",
		Description: "Explore linked archive records around a code or within a category. Use kb_get_record for a single record and its immediate links.",
		InputSchema: enumSchema[kbGraphInput](map[string]enumProperty{
			"mode":           modeProperty,
			"active_mode":    deprecatedActiveModeProp,
			"has_work_tools": kbWorkToolsProp,
		}),
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(false)},
	}, s.kbLinkGraph)

	registerTool(s, &mcp.Tool{
		Name:        "kb_export_bundle",
		Description: "Export a scoped archive bundle with categories, records, timeline entries, and links for transfer. Use kb_get_record to read one record.",
		InputSchema: enumSchema[kbExportInput](map[string]enumProperty{
			"mode":           modeProperty,
			"active_mode":    deprecatedActiveModeProp,
			"has_work_tools": kbWorkToolsProp,
			"status":         {description: "Optional record status filter.", values: kbStatusValues},
			"format":         {description: "Export format (default json).", values: kbExportFormatValues},
		}),
		Annotations:  &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(false)},
		OutputSchema: rawJSONSchema[core.KBExportBundle](&jsonschema.Schema{}),
	}, s.kbExportBundle)

	registerTool(s, &mcp.Tool{
		Name:        "kb_import_bundle",
		Description: "Import an archive bundle as an administrator. Use a dry run to preview conflicts and kb_create_record for a single new dossier.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(false)},
		InputSchema: rawJSONSchema[kbImportInput](&jsonschema.Schema{}),
	}, s.kbImportBundle)
}

type kbListCategoriesInput struct {
	TenantID string `json:"tenant_id,omitempty"`
	TagLimit int    `json:"tag_limit,omitempty"`
}

func (s *Server) kbListCategories(ctx context.Context, _ *mcp.CallToolRequest, in kbListCategoriesInput) (*mcp.CallToolResult, core.KBTaxonomyResult, error) {
	if s.deps.KnowledgeBase == nil {
		return nil, core.KBTaxonomyResult{}, errKBUnavailable
	}
	if s.incognito(ctx) {
		return nil, core.KBTaxonomyResult{}, errors.New("archive categories disabled in incognito")
	}
	res, err := s.deps.KnowledgeBase.ListTaxonomy(ctx, s.tenant(ctx, in.TenantID), in.TagLimit, s.effectiveHasWorkTools(ctx, false))
	if err != nil {
		return nil, res, err
	}
	return textResult(formatTaxonomyText(res)), res, nil
}

func (s *Server) kbUpsertCategory(ctx context.Context, _ *mcp.CallToolRequest, in core.KBCategoryUpsertInput) (*mcp.CallToolResult, core.KBCategory, error) {
	if s.deps.KnowledgeBase == nil {
		return nil, core.KBCategory{}, errKBUnavailable
	}
	if err := s.requireAdmin(ctx); err != nil {
		return nil, core.KBCategory{}, err
	}
	in.TenantID = s.tenant(ctx, in.TenantID)
	in.TrustTier = s.callerTier(ctx)
	res, err := s.deps.KnowledgeBase.UpsertCategory(ctx, in)
	if err != nil {
		return nil, res, err
	}
	return textResult(fmt.Sprintf("Saved category %s (%s).", res.Slug, res.CodePrefix)), res, nil
}

type kbSearchInput struct {
	TenantID        string            `json:"tenant_id,omitempty"`
	Query           string            `json:"query,omitempty"`
	SearchMode      string            `json:"search_mode,omitempty"`
	CategorySlug    string            `json:"category_slug,omitempty"`
	Tags            []string          `json:"tags,omitempty"`
	Status          string            `json:"status,omitempty" jsonschema:"draft, active, archived, or deprecated"`
	ScopeDomain     string            `json:"scope_domain,omitempty" jsonschema:"Tag filter: general, work, project, knowledge, personal_life."`
	MetadataFilters map[string]string `json:"metadata_filters,omitempty"`
	DeletedMode     string            `json:"deleted_mode,omitempty"`
	IncludeBody     bool              `json:"include_body,omitempty"`
	Mode            core.PersonaMode  `json:"mode,omitempty"`
	HasWorkTools    bool              `json:"has_work_tools,omitempty" jsonschema:"Coding/ops context hint."`
	UpdatedAfter    *time.Time        `json:"updated_after,omitempty"`
	UpdatedBefore   *time.Time        `json:"updated_before,omitempty"`
	SortBy          string            `json:"sort_by,omitempty" jsonschema:"relevance, updated_desc, created_desc, or code_asc"`
	Limit           int               `json:"limit,omitempty"`
	Offset          int               `json:"offset,omitempty"`
}

func (s *Server) kbSearch(ctx context.Context, _ *mcp.CallToolRequest, in kbSearchInput) (*mcp.CallToolResult, core.KBSearchResult, error) {
	if s.deps.KnowledgeBase == nil {
		return nil, core.KBSearchResult{}, errKBUnavailable
	}
	mode := s.resolveMode(ctx, in.Mode)
	res, err := s.deps.KnowledgeBase.Search(ctx, core.KBSearchRequest{
		TenantID:        s.tenant(ctx, in.TenantID),
		Query:           in.Query,
		SearchMode:      in.SearchMode,
		CategorySlug:    in.CategorySlug,
		Tags:            in.Tags,
		Status:          in.Status,
		ScopeDomain:     in.ScopeDomain,
		MetadataFilters: in.MetadataFilters,
		DeletedMode:     in.DeletedMode,
		IncludeBody:     in.IncludeBody,
		ActiveMode:      s.effectivePolicyMode(mode),
		HasWorkTools:    s.effectiveWorkForMode(ctx, in.HasWorkTools, mode),
		UpdatedAfter:    in.UpdatedAfter,
		UpdatedBefore:   in.UpdatedBefore,
		SortBy:          in.SortBy,
		Limit:           in.Limit,
		Offset:          in.Offset,
	})
	if err != nil {
		return nil, res, err
	}
	text := formatKBSearchText(res, in.Offset)
	if len(res.Items) == 0 && in.CategorySlug != "" && in.Offset == 0 {
		if s.compactCatalog(ctx) {
			text += "\n\n" + `核对 category_slug，调用 vitacore_read({"action":"kb_list_categories","params":{}})。`
		} else {
			text += "\n\n用 kb_list_categories 核对 category_slug。"
		}
	}
	return textResult(text), res, nil
}

type kbGetRecordInput struct {
	TenantID        string           `json:"tenant_id,omitempty"`
	RecordCode      string           `json:"record_code,omitempty" jsonschema:"Archive code, e.g. TECH-0001 (or record_id)."`
	RecordID        string           `json:"record_id,omitempty" jsonschema:"Archive UUID (or record_code)."`
	IncludeLinks    *bool            `json:"include_links,omitempty"`
	IncludeVersions bool             `json:"include_versions,omitempty"`
	Mode            core.PersonaMode `json:"mode,omitempty"`
	HasWorkTools    bool             `json:"has_work_tools,omitempty" jsonschema:"Coding/ops context hint."`
}

func (s *Server) kbGetRecord(ctx context.Context, _ *mcp.CallToolRequest, in kbGetRecordInput) (*mcp.CallToolResult, core.KBRecordDetail, error) {
	if s.deps.KnowledgeBase == nil {
		return nil, core.KBRecordDetail{}, errKBUnavailable
	}
	ref := strings.TrimSpace(in.RecordID)
	if ref == "" {
		ref = strings.TrimSpace(in.RecordCode)
	}
	if ref == "" {
		return nil, core.KBRecordDetail{}, errors.New("record_code or record_id is required")
	}
	includeLinks := true
	if in.IncludeLinks != nil {
		includeLinks = *in.IncludeLinks
	}
	mode := s.resolveMode(ctx, in.Mode)
	res, err := s.deps.KnowledgeBase.GetRecord(ctx, core.KBGetRecordRequest{
		TenantID: s.tenant(ctx, in.TenantID), Ref: ref, IncludeLinks: includeLinks,
		IncludeVersions: in.IncludeVersions, ActiveMode: s.effectivePolicyMode(mode),
		HasWorkTools: s.effectiveWorkForMode(ctx, in.HasWorkTools, mode),
	})
	if err != nil {
		return nil, res, err
	}
	return textResult(formatKBRecordText(res)), res, nil
}

type kbCreateInput struct {
	TenantID        string          `json:"tenant_id,omitempty"`
	RecordCode      string          `json:"record_code,omitempty"`
	CategorySlug    string          `json:"category_slug,omitempty"`
	Title           string          `json:"title"`
	Summary         string          `json:"summary,omitempty"`
	BodyMarkdown    string          `json:"body_markdown"`
	Tags            []string        `json:"tags,omitempty"`
	Status          string          `json:"status,omitempty"`
	ScopeDomain     string          `json:"scope_domain,omitempty"`
	Metadata        json.RawMessage `json:"metadata,omitempty"`
	RelatedCodes    []string        `json:"related_codes,omitempty"`
	ChangeNote      string          `json:"change_note,omitempty"`
	EditorActor     string          `json:"editor_actor,omitempty"`
	SourceTrustTier string          `json:"source_trust_tier,omitempty" jsonschema:"Ignored by the server"`
}

func (s *Server) kbCreateRecord(ctx context.Context, _ *mcp.CallToolRequest, in kbCreateInput) (*mcp.CallToolResult, core.KBRecordWriteResult, error) {
	if s.deps.KnowledgeBase == nil {
		return nil, core.KBRecordWriteResult{}, errKBUnavailable
	}
	mode := s.resolveMode(ctx, "")
	res, err := s.deps.KnowledgeBase.CreateRecord(ctx, core.KBCreateRecordInput{
		TenantID:     s.tenant(ctx, in.TenantID),
		RecordCode:   in.RecordCode,
		CategorySlug: in.CategorySlug,
		Title:        in.Title,
		Summary:      in.Summary,
		BodyMarkdown: in.BodyMarkdown,
		Tags:         in.Tags,
		Status:       in.Status,
		ScopeDomain:  in.ScopeDomain,
		Metadata:     in.Metadata,
		RelatedCodes: in.RelatedCodes,
		ChangeNote:   in.ChangeNote,
		EditorActor:  in.EditorActor,
		TrustTier:    s.callerTier(ctx),
		ActiveMode:   s.effectivePolicyMode(mode),
		HasWorkTools: s.effectiveWorkForMode(ctx, false, mode),
	})
	if err != nil {
		return nil, res, err
	}
	if res.PendingReview {
		return archiveWriteReceipt(fmt.Sprintf("Staged archive creation proposal %s for review.", res.StagedProposalID), res.RedactedSecrets), res, nil
	}
	summary := fmt.Sprintf("Created archive record %s (v%d).", res.Record.RecordCode, res.Record.CurrentVersion)
	if res.LinksCreated > 0 {
		summary += fmt.Sprintf(" Created %d links.", res.LinksCreated)
	}
	return archiveWriteReceipt(summary, res.RedactedSecrets), res, nil
}

type kbUpdateInput struct {
	TenantID        string          `json:"tenant_id,omitempty"`
	RecordID        string          `json:"record_id,omitempty"`
	RecordCode      string          `json:"record_code,omitempty"`
	CategorySlug    *string         `json:"category_slug,omitempty"`
	Title           *string         `json:"title,omitempty"`
	Summary         *string         `json:"summary,omitempty"`
	BodyMarkdown    *string         `json:"body_markdown,omitempty" jsonschema:"Full merged Markdown replaces the body. Omit to keep it."`
	Tags            *[]string       `json:"tags,omitempty"`
	Status          *string         `json:"status,omitempty"`
	ScopeDomain     *string         `json:"scope_domain,omitempty"`
	Metadata        json.RawMessage `json:"metadata,omitempty"`
	ChangeNote      string          `json:"change_note,omitempty"`
	EditorActor     string          `json:"editor_actor,omitempty"`
	ExpectedVersion *int32          `json:"expected_version,omitempty" jsonschema:"Copy current_version from kb_get_record. Reread on conflict."`
	SourceTrustTier string          `json:"source_trust_tier,omitempty" jsonschema:"Ignored by the server"`
}

func (s *Server) kbUpdateRecord(ctx context.Context, _ *mcp.CallToolRequest, in kbUpdateInput) (*mcp.CallToolResult, core.KBRecordWriteResult, error) {
	if s.deps.KnowledgeBase == nil {
		return nil, core.KBRecordWriteResult{}, errKBUnavailable
	}
	var metaPtr *json.RawMessage
	if len(in.Metadata) > 0 {
		m := in.Metadata
		metaPtr = &m
	}
	mode := s.resolveMode(ctx, "")
	res, err := s.deps.KnowledgeBase.UpdateRecord(ctx, core.KBUpdateRecordInput{
		TenantID:        s.tenant(ctx, in.TenantID),
		RecordID:        in.RecordID,
		RecordCode:      in.RecordCode,
		CategorySlug:    in.CategorySlug,
		Title:           in.Title,
		Summary:         in.Summary,
		BodyMarkdown:    in.BodyMarkdown,
		Tags:            in.Tags,
		Status:          in.Status,
		ScopeDomain:     in.ScopeDomain,
		Metadata:        metaPtr,
		ChangeNote:      in.ChangeNote,
		EditorActor:     in.EditorActor,
		ExpectedVersion: in.ExpectedVersion,
		TrustTier:       s.callerTier(ctx),
		ActiveMode:      s.effectivePolicyMode(mode),
		HasWorkTools:    s.effectiveWorkForMode(ctx, false, mode),
	})
	if err != nil {
		return nil, res, err
	}
	if res.PendingReview {
		return archiveWriteReceipt(fmt.Sprintf("Staged archive update proposal %s for review.", res.StagedProposalID), res.RedactedSecrets), res, nil
	}
	summary := fmt.Sprintf("Updated archive record %s to v%d.", res.Record.RecordCode, res.Record.CurrentVersion)
	return archiveWriteReceipt(summary, res.RedactedSecrets), res, nil
}

type kbHistoryInput struct {
	TenantID           string           `json:"tenant_id,omitempty"`
	RecordID           string           `json:"record_id,omitempty"`
	RecordCode         string           `json:"record_code,omitempty"`
	CompareFromVersion int32            `json:"compare_from_version,omitempty"`
	CompareToVersion   int32            `json:"compare_to_version,omitempty"`
	Mode               core.PersonaMode `json:"mode,omitempty"`
	HasWorkTools       bool             `json:"has_work_tools,omitempty" jsonschema:"Coding/ops context hint."`
}

func (s *Server) kbRecordHistory(ctx context.Context, _ *mcp.CallToolRequest, in kbHistoryInput) (*mcp.CallToolResult, core.KBRecordHistoryResult, error) {
	if s.deps.KnowledgeBase == nil {
		return nil, core.KBRecordHistoryResult{}, errKBUnavailable
	}
	mode := s.resolveMode(ctx, in.Mode)
	res, err := s.deps.KnowledgeBase.RecordHistory(ctx, core.KBRecordHistoryRequest{
		TenantID:           s.tenant(ctx, in.TenantID),
		RecordID:           in.RecordID,
		RecordCode:         in.RecordCode,
		CompareFromVersion: in.CompareFromVersion,
		CompareToVersion:   in.CompareToVersion,
		ActiveMode:         s.effectivePolicyMode(mode), HasWorkTools: s.effectiveWorkForMode(ctx, in.HasWorkTools, mode),
	})
	if err != nil {
		return nil, res, err
	}
	return textResult(formatKBHistoryText(res)), res, nil
}

type kbRollbackInput struct {
	TenantID        string `json:"tenant_id,omitempty"`
	RecordID        string `json:"record_id,omitempty"`
	RecordCode      string `json:"record_code,omitempty"`
	TargetVersion   int32  `json:"target_version"`
	Reason          string `json:"reason,omitempty"`
	EditorActor     string `json:"editor_actor,omitempty"`
	SourceTrustTier string `json:"source_trust_tier,omitempty" jsonschema:"Ignored by the server"`
}

func (s *Server) kbRollbackRecord(ctx context.Context, _ *mcp.CallToolRequest, in kbRollbackInput) (*mcp.CallToolResult, core.KBRecordWriteResult, error) {
	if s.deps.KnowledgeBase == nil {
		return nil, core.KBRecordWriteResult{}, errKBUnavailable
	}
	mode := s.resolveMode(ctx, "")
	res, err := s.deps.KnowledgeBase.RollbackRecord(ctx, core.KBRollbackInput{
		TenantID:      s.tenant(ctx, in.TenantID),
		RecordID:      in.RecordID,
		RecordCode:    in.RecordCode,
		TargetVersion: in.TargetVersion,
		Reason:        in.Reason,
		EditorActor:   in.EditorActor,
		TrustTier:     s.callerTier(ctx),
		ActiveMode:    s.effectivePolicyMode(mode),
		HasWorkTools:  s.effectiveWorkForMode(ctx, false, mode),
	})
	if err != nil {
		return nil, res, err
	}
	if res.PendingReview {
		return textResult(fmt.Sprintf("Staged archive rollback proposal %s for review.", res.StagedProposalID)), res, nil
	}
	return textResult(fmt.Sprintf("Rolled back %s to v%d (new current v%d).", res.Record.RecordCode, in.TargetVersion, res.Record.CurrentVersion)), res, nil
}

type kbManageLinksInput struct {
	TenantID     string `json:"tenant_id,omitempty"`
	Action       string `json:"action"`
	SrcCode      string `json:"src_code"`
	DstCode      string `json:"dst_code"`
	RelationType string `json:"relation_type,omitempty" jsonschema:"On remove, omitting this clears all types from src_code to dst_code."`
	Note         string `json:"note,omitempty"`
}

func (s *Server) kbManageLinks(ctx context.Context, _ *mcp.CallToolRequest, in kbManageLinksInput) (*mcp.CallToolResult, core.KBLinkResult, error) {
	if s.deps.KnowledgeBase == nil {
		return nil, core.KBLinkResult{}, errKBUnavailable
	}
	mode := s.resolveMode(ctx, "")
	res, err := s.deps.KnowledgeBase.ManageLink(ctx, core.KBLinkInput{
		TenantID:     s.tenant(ctx, in.TenantID),
		Action:       in.Action,
		SrcCode:      in.SrcCode,
		DstCode:      in.DstCode,
		RelationType: in.RelationType,
		Note:         in.Note,
		TrustTier:    s.callerTier(ctx),
		ActiveMode:   s.effectivePolicyMode(mode),
		HasWorkTools: s.effectiveWorkForMode(ctx, false, mode),
	})
	if err != nil {
		return nil, res, err
	}
	if res.PendingReview {
		return textResult(fmt.Sprintf("Staged archive link proposal %s for review.", res.StagedProposalID)), res, nil
	}
	return textResult(fmt.Sprintf("Link %s between %s and %s (%s, affected=%d).", res.Action, res.SrcCode, res.DstCode, res.RelationType, res.Affected)), res, nil
}

type kbAppendInput struct {
	core.KBAppendEntryInput
	SourceTrustTier string `json:"source_trust_tier,omitempty" jsonschema:"Ignored by the server"`
}

func (s *Server) kbAppendEntry(ctx context.Context, _ *mcp.CallToolRequest, in kbAppendInput) (*mcp.CallToolResult, core.KBAppendEntryResult, error) {
	if s.deps.KnowledgeBase == nil {
		return nil, core.KBAppendEntryResult{}, errKBUnavailable
	}
	in.TenantID = s.tenant(ctx, in.TenantID)
	in.TrustTier = s.callerTier(ctx)
	resolved := s.resolveMode(ctx, "")
	in.ActiveMode = s.effectivePolicyMode(resolved)
	in.HasWorkTools = s.effectiveWorkForMode(ctx, false, resolved)
	res, err := s.deps.KnowledgeBase.AppendEntry(ctx, in.KBAppendEntryInput)
	if err != nil {
		return nil, res, err
	}
	if res.PendingReview {
		return archiveWriteReceipt(fmt.Sprintf("Staged timeline entry proposal %s for review.", res.StagedProposalID), res.RedactedSecrets), res, nil
	}
	summary := fmt.Sprintf("Appended a timeline entry to %s.", res.RecordCode)
	if res.Entry != nil && res.Entry.EntryID != "" {
		summary += " Entry ID: " + res.Entry.EntryID + "."
	}
	return archiveWriteReceipt(summary, res.RedactedSecrets), res, nil
}

func (s *Server) kbDeleteRecord(ctx context.Context, _ *mcp.CallToolRequest, in core.KBDeleteRecordInput) (*mcp.CallToolResult, core.KBDeleteRecordResult, error) {
	if s.deps.KnowledgeBase == nil {
		return nil, core.KBDeleteRecordResult{}, errKBUnavailable
	}
	if in.HardDelete {
		if err := s.requireAdmin(ctx); err != nil {
			return nil, core.KBDeleteRecordResult{}, err
		}
	}
	in.TenantID = s.tenant(ctx, in.TenantID)
	in.TrustTier = s.callerTier(ctx)
	resolved := s.resolveMode(ctx, "")
	in.ActiveMode = s.effectivePolicyMode(resolved)
	in.HasWorkTools = s.effectiveWorkForMode(ctx, false, resolved)
	res, err := s.deps.KnowledgeBase.DeleteRecord(ctx, in)
	if err != nil {
		return nil, res, err
	}
	if res.PendingReview {
		return textResult(fmt.Sprintf("Staged archive delete proposal %s for review.", res.StagedProposalID)), res, nil
	}
	if res.HardDelete {
		return textResult(fmt.Sprintf("Permanently deleted %s.", res.RecordCode)), res, nil
	}
	return textResult(fmt.Sprintf("Moved %s to trash.", res.RecordCode)), res, nil
}

func (s *Server) kbRestoreRecord(ctx context.Context, _ *mcp.CallToolRequest, in core.KBRestoreRecordInput) (*mcp.CallToolResult, core.KBRecord, error) {
	if s.deps.KnowledgeBase == nil {
		return nil, core.KBRecord{}, errKBUnavailable
	}
	in.TenantID = s.tenant(ctx, in.TenantID)
	in.TrustTier = s.callerTier(ctx)
	resolved := s.resolveMode(ctx, "")
	in.ActiveMode = s.effectivePolicyMode(resolved)
	in.HasWorkTools = s.effectiveWorkForMode(ctx, false, resolved)
	res, err := s.deps.KnowledgeBase.RestoreRecord(ctx, in)
	if err != nil {
		return nil, res, err
	}
	return textResult(fmt.Sprintf("Restored %s from trash.", res.RecordCode)), res, nil
}

type kbListProposalsInput struct {
	TenantID     string           `json:"tenant_id,omitempty"`
	Status       string           `json:"status,omitempty"`
	Limit        int              `json:"limit,omitempty"`
	Mode         core.PersonaMode `json:"mode,omitempty"`
	ActiveMode   core.PersonaMode `json:"active_mode,omitempty"`
	HasWorkTools bool             `json:"has_work_tools,omitempty"`
}

func (s *Server) kbListProposals(ctx context.Context, _ *mcp.CallToolRequest, in kbListProposalsInput) (*mcp.CallToolResult, core.KBListProposalsResult, error) {
	if s.deps.KnowledgeBase == nil {
		return nil, core.KBListProposalsResult{}, errKBUnavailable
	}
	resolved := s.resolveMode(ctx, coalesceKBMode(in.Mode, in.ActiveMode))
	res, err := s.deps.KnowledgeBase.ListProposals(ctx, core.KBListProposalsRequest{
		TenantID:     s.tenant(ctx, in.TenantID),
		Status:       in.Status,
		Limit:        in.Limit,
		ActiveMode:   s.effectivePolicyMode(resolved),
		HasWorkTools: s.effectiveWorkForMode(ctx, in.HasWorkTools, resolved),
	})
	if err != nil {
		return nil, res, err
	}
	return textResult(formatKBProposalsText(res)), res, nil
}

func (s *Server) kbReviewProposal(ctx context.Context, _ *mcp.CallToolRequest, in core.KBReviewProposalInput) (*mcp.CallToolResult, core.KBReviewProposalResult, error) {
	if s.deps.KnowledgeBase == nil {
		return nil, core.KBReviewProposalResult{}, errKBUnavailable
	}
	if err := s.requireAdmin(ctx); err != nil {
		return nil, core.KBReviewProposalResult{}, err
	}
	in.TenantID = s.tenant(ctx, in.TenantID)
	in.TrustTier = s.callerTier(ctx)
	res, err := s.deps.KnowledgeBase.ReviewProposal(ctx, in)
	if err != nil {
		return nil, res, err
	}
	summary := fmt.Sprintf("Reviewed archive proposal %s (%s).", res.Proposal.ProposalID, res.Proposal.Status)
	switch {
	case res.Applied != nil:
		summary += fmt.Sprintf(" Saved %s (v%d).", res.Applied.Record.RecordCode, res.Applied.Record.CurrentVersion)
	case res.AppliedLog != nil:
		summary += fmt.Sprintf(" Appended a timeline entry to %s.", res.AppliedLog.RecordCode)
	case res.AppliedLink != nil:
		summary += fmt.Sprintf(" Link %s between %s and %s (%s, affected=%d).",
			res.AppliedLink.Action, res.AppliedLink.SrcCode, res.AppliedLink.DstCode, res.AppliedLink.RelationType, res.AppliedLink.Affected)
	}
	return textResult(summary), res, nil
}

func (s *Server) kbDeleteCategory(ctx context.Context, _ *mcp.CallToolRequest, in core.KBDeleteCategoryInput) (*mcp.CallToolResult, core.KBDeleteCategoryResult, error) {
	if s.deps.KnowledgeBase == nil {
		return nil, core.KBDeleteCategoryResult{}, errKBUnavailable
	}
	if err := s.requireAdmin(ctx); err != nil {
		return nil, core.KBDeleteCategoryResult{}, err
	}
	in.TenantID = s.tenant(ctx, in.TenantID)
	in.TrustTier = s.callerTier(ctx)
	res, err := s.deps.KnowledgeBase.DeleteCategory(ctx, in)
	if err != nil {
		return nil, res, err
	}
	return textResult(fmt.Sprintf("Deleted category %s (%d records moved, %d aliases created).", res.DeletedSlug, res.MigratedRecords, res.AliasesCreated)), res, nil
}

type kbGraphInput struct {
	TenantID     string           `json:"tenant_id,omitempty"`
	CenterCode   string           `json:"center_code,omitempty"`
	CategorySlug string           `json:"category_slug,omitempty"`
	Mode         core.PersonaMode `json:"mode,omitempty"`
	ActiveMode   core.PersonaMode `json:"active_mode,omitempty"`
	HasWorkTools bool             `json:"has_work_tools,omitempty"`
	MaxNodes     int              `json:"max_nodes,omitempty"`
}

func (s *Server) kbLinkGraph(ctx context.Context, _ *mcp.CallToolRequest, in kbGraphInput) (*mcp.CallToolResult, core.KBGraphResult, error) {
	if s.deps.KnowledgeBase == nil {
		return nil, core.KBGraphResult{}, errKBUnavailable
	}
	resolved := s.resolveMode(ctx, coalesceKBMode(in.Mode, in.ActiveMode))
	res, err := s.deps.KnowledgeBase.GetLinkGraph(ctx, core.KBGraphRequest{
		TenantID:     s.tenant(ctx, in.TenantID),
		CenterCode:   in.CenterCode,
		CategorySlug: in.CategorySlug,
		ActiveMode:   s.effectivePolicyMode(resolved),
		HasWorkTools: s.effectiveWorkForMode(ctx, in.HasWorkTools, resolved),
		MaxNodes:     in.MaxNodes,
	})
	if err != nil {
		return nil, res, err
	}
	return textResult(formatKBGraphText(res)), res, nil
}

type kbExportInput struct {
	TenantID       string           `json:"tenant_id,omitempty"`
	CategorySlug   string           `json:"category_slug,omitempty"`
	Status         string           `json:"status,omitempty"`
	Format         string           `json:"format,omitempty"`
	IncludeDeleted bool             `json:"include_deleted,omitempty"`
	Mode           core.PersonaMode `json:"mode,omitempty"`
	ActiveMode     core.PersonaMode `json:"active_mode,omitempty"`
	HasWorkTools   bool             `json:"has_work_tools,omitempty"`
}

func (s *Server) kbExportBundle(ctx context.Context, _ *mcp.CallToolRequest, in kbExportInput) (*mcp.CallToolResult, core.KBExportBundle, error) {
	if s.deps.KnowledgeBase == nil {
		return nil, core.KBExportBundle{}, errKBUnavailable
	}
	resolved := s.resolveMode(ctx, coalesceKBMode(in.Mode, in.ActiveMode))
	res, err := s.deps.KnowledgeBase.ExportBundle(ctx, core.KBExportRequest{
		TenantID:       s.tenant(ctx, in.TenantID),
		CategorySlug:   in.CategorySlug,
		Status:         in.Status,
		Format:         in.Format,
		IncludeDeleted: in.IncludeDeleted,
		ActiveMode:     s.effectivePolicyMode(resolved),
		HasWorkTools:   s.effectiveWorkForMode(ctx, in.HasWorkTools, resolved),
	})
	if err != nil {
		return nil, res, err
	}
	// The export payload is itself the requested data interchange format.
	data, err := json.MarshalIndent(res, "", "  ")
	if err != nil {
		return nil, res, fmt.Errorf("encode archive export: %w", err)
	}
	return textResult(string(data)), res, nil
}

type kbImportInput struct {
	core.KBImportRequest
	SourceTrustTier string `json:"source_trust_tier,omitempty" jsonschema:"Ignored by the server"`
}

func (s *Server) kbImportBundle(ctx context.Context, _ *mcp.CallToolRequest, in kbImportInput) (*mcp.CallToolResult, core.KBImportResult, error) {
	if s.deps.KnowledgeBase == nil {
		return nil, core.KBImportResult{}, errKBUnavailable
	}
	if err := s.requireAdmin(ctx); err != nil {
		return nil, core.KBImportResult{}, err
	}
	in.TenantID = s.tenant(ctx, in.TenantID)
	in.TrustTier = s.callerTier(ctx)
	res, err := s.deps.KnowledgeBase.ImportBundle(ctx, in.KBImportRequest)
	if err != nil {
		return nil, res, err
	}
	return textResult(formatKBImportText(res)), res, nil
}
