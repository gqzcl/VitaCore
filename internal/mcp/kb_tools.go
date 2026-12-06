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

func (s *Server) registerKBTools() {
	mcp.AddTool(s.mcpServer, s.tool(&mcp.Tool{
		Name:        "kb_list_categories",
		Description: "List categories, code counters, record counts, and common tags before choosing archive filters. Use kb_search to find individual records.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(false)},
	}), s.kbListCategories)

	mcp.AddTool(s.mcpServer, s.tool(&mcp.Tool{
		Name:        "kb_upsert_category",
		Description: "Set a category code prefix, metadata schema, or agent write policy as an administrator. Use kb_create_record to add an entry to an existing category.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(false)},
	}), s.kbUpsertCategory)

	mcp.AddTool(s.mcpServer, s.tool(&mcp.Tool{
		Name:        "kb_search",
		Description: "Find project dossiers, runbooks, and technical notes by text, meaning, or archive code. Use kb_get_record when you already have a code and need full detail.",
		InputSchema: enumSchema[kbSearchInput](map[string]enumProperty{
			"mode":         modeProperty,
			"search_mode":  {description: "Choose combined, text-only, meaning-based, or exact archive-code lookup.", values: []any{"hybrid", "lexical", "semantic", "exact_code"}},
			"deleted_mode": {description: "Show live records (default), trash only, or both.", values: []any{"active", "only_deleted", "all"}},
		}),
		Annotations:  &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(false)},
		OutputSchema: rawJSONSchema[core.KBSearchResult](&jsonschema.Schema{}),
	}), s.kbSearch)

	mcp.AddTool(s.mcpServer, s.tool(&mcp.Tool{
		Name:         "kb_get_record",
		Description:  "Read a full archive record by code or UUID, with links and optional version summaries. Use kb_search when you need to discover the record first.",
		InputSchema:  enumSchema[kbGetRecordInput](map[string]enumProperty{"mode": modeProperty}),
		Annotations:  &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(false)},
		OutputSchema: rawJSONSchema[core.KBRecordDetail](&jsonschema.Schema{}),
	}), s.kbGetRecord)

	mcp.AddTool(s.mcpServer, s.tool(&mcp.Tool{
		Name:         "kb_create_record",
		Description:  "Create a classified Markdown dossier or runbook with metadata and a version history. Use kb_update_record for an existing record and record_insight for a single preference.",
		Annotations:  &mcp.ToolAnnotations{DestructiveHint: new(false)},
		InputSchema:  rawJSONSchema[kbCreateInput](&jsonschema.Schema{}),
		OutputSchema: rawJSONSchema[core.KBRecordWriteResult](&jsonschema.Schema{}),
	}), s.kbCreateRecord)

	mcp.AddTool(s.mcpServer, s.tool(&mcp.Tool{
		Name:         "kb_update_record",
		Description:  "Revise an existing archive record and save a version snapshot. Supply the expected version when editing a known revision. Use kb_append_entry for timeline events.",
		Annotations:  &mcp.ToolAnnotations{DestructiveHint: new(false)},
		InputSchema:  rawJSONSchema[kbUpdateInput](&jsonschema.Schema{}),
		OutputSchema: rawJSONSchema[core.KBRecordWriteResult](&jsonschema.Schema{}),
	}), s.kbUpdateRecord)

	mcp.AddTool(s.mcpServer, s.tool(&mcp.Tool{
		Name:         "kb_record_history",
		Description:  "Inspect saved record revisions and optionally compare two versions with a unified diff. Use kb_get_record to read only the current record.",
		InputSchema:  enumSchema[kbHistoryInput](map[string]enumProperty{"mode": modeProperty}),
		Annotations:  &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(false)},
		OutputSchema: rawJSONSchema[core.KBRecordHistoryResult](&jsonschema.Schema{}),
	}), s.kbRecordHistory)

	mcp.AddTool(s.mcpServer, s.tool(&mcp.Tool{
		Name:         "kb_rollback_record",
		Description:  "Restore the contents of a prior revision by creating a new version. Inspect kb_record_history first and use kb_restore_record for a trashed record.",
		Annotations:  &mcp.ToolAnnotations{DestructiveHint: new(true)},
		OutputSchema: rawJSONSchema[core.KBRecordWriteResult](&jsonschema.Schema{}),
	}), s.kbRollbackRecord)

	mcp.AddTool(s.mcpServer, s.tool(&mcp.Tool{
		Name:        "kb_manage_links",
		Description: "Add or remove a directed relationship between two archive records. Use kb_link_graph to inspect relationships without changing them.",
		InputSchema: enumSchema[kbManageLinksInput](map[string]enumProperty{
			"action": {description: "Add or remove the directed relation from src_code to dst_code.", values: []any{"add", "remove"}},
		}),
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(false)},
	}), s.kbManageLinks)

	mcp.AddTool(s.mcpServer, s.tool(&mcp.Tool{
		Name:        "kb_append_entry",
		Description: "Append a log, note, milestone, or incident to an existing record timeline. Use kb_update_record when the record body itself needs revision.",
		InputSchema: enumSchema[kbAppendInput](map[string]enumProperty{
			"entry_kind": {description: "Classify the timeline entry as a log (default), note, milestone, or incident.", values: []any{"log", "note", "milestone", "incident"}},
		}),
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(false)},
	}), s.kbAppendEntry)

	mcp.AddTool(s.mcpServer, s.tool(&mcp.Tool{
		Name:        "kb_delete_record",
		Description: "Move an archive record to trash when removal is requested. Reserve hard_delete for authorized permanent erasure. Use kb_update_record for revisions.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(true)},
	}), s.kbDeleteRecord)

	mcp.AddTool(s.mcpServer, s.tool(&mcp.Tool{
		Name:         "kb_restore_record",
		Description:  "Move a soft-deleted archive record out of trash. Use kb_rollback_record to restore an earlier version of an active record.",
		Annotations:  &mcp.ToolAnnotations{DestructiveHint: new(false)},
		OutputSchema: rawJSONSchema[core.KBRecord](&jsonschema.Schema{}),
	}), s.kbRestoreRecord)

	mcp.AddTool(s.mcpServer, s.tool(&mcp.Tool{
		Name:         "kb_list_proposals",
		Description:  "List staged archive writes by review status when checking pending changes. Use kb_review_proposal to apply an administrator decision.",
		InputSchema:  enumSchema[core.KBListProposalsRequest](map[string]enumProperty{"active_mode": modeProperty}),
		Annotations:  &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(false)},
		OutputSchema: rawJSONSchema[core.KBListProposalsResult](&jsonschema.Schema{}),
	}), s.kbListProposals)

	mcp.AddTool(s.mcpServer, s.tool(&mcp.Tool{
		Name:        "kb_review_proposal",
		Description: "Approve or reject a staged archive write as an administrator after inspecting the proposal. Use kb_list_proposals for a read-only status check.",
		InputSchema: enumSchema[core.KBReviewProposalInput](map[string]enumProperty{
			"action": {description: "Approve the staged change or reject it without applying it.", values: []any{"approve", "reject"}},
		}),
		Annotations:  &mcp.ToolAnnotations{DestructiveHint: new(false)},
		OutputSchema: rawJSONSchema[core.KBReviewProposalResult](&jsonschema.Schema{}),
	}), s.kbReviewProposal)

	mcp.AddTool(s.mcpServer, s.tool(&mcp.Tool{
		Name:        "kb_delete_category",
		Description: "Remove a category as an administrator and optionally move its records to a replacement category. Use kb_delete_record for individual records.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(true)},
	}), s.kbDeleteCategory)

	mcp.AddTool(s.mcpServer, s.tool(&mcp.Tool{
		Name:        "kb_link_graph",
		Description: "Explore linked archive records around a code or within a category. Use kb_get_record for a single record and its immediate links.",
		InputSchema: enumSchema[core.KBGraphRequest](map[string]enumProperty{"active_mode": modeProperty}),
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(false)},
	}), s.kbLinkGraph)

	mcp.AddTool(s.mcpServer, s.tool(&mcp.Tool{
		Name:         "kb_export_bundle",
		Description:  "Export a scoped archive bundle with categories, records, timeline entries, and links for transfer. Use kb_get_record to read one record.",
		InputSchema:  enumSchema[core.KBExportRequest](map[string]enumProperty{"active_mode": modeProperty}),
		Annotations:  &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(false)},
		OutputSchema: rawJSONSchema[core.KBExportBundle](&jsonschema.Schema{}),
	}), s.kbExportBundle)

	mcp.AddTool(s.mcpServer, s.tool(&mcp.Tool{
		Name:        "kb_import_bundle",
		Description: "Import an archive bundle as an administrator. Use a dry run to preview conflicts and kb_create_record for a single new dossier.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(false)},
		InputSchema: rawJSONSchema[kbImportInput](&jsonschema.Schema{}),
	}), s.kbImportBundle)
}

type kbListCategoriesInput struct {
	TenantID string `json:"tenant_id,omitempty"`
	TagLimit int    `json:"tag_limit,omitempty"`
}

func (s *Server) kbListCategories(ctx context.Context, _ *mcp.CallToolRequest, in kbListCategoriesInput) (*mcp.CallToolResult, core.KBTaxonomyResult, error) {
	if s.deps.KnowledgeBase == nil {
		return nil, core.KBTaxonomyResult{}, errKBUnavailable
	}
	res, err := s.deps.KnowledgeBase.ListTaxonomy(ctx, s.tenant(ctx, in.TenantID), in.TagLimit)
	if err != nil {
		return nil, res, err
	}
	return structuredResult(fmt.Sprintf("Listed %d categories and %d top tags.", len(res.Categories), len(res.TopTags)), res), res, nil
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
	return structuredResult(fmt.Sprintf("Saved category %s (%s).", res.Slug, res.CodePrefix), res), res, nil
}

type kbSearchInput struct {
	TenantID        string            `json:"tenant_id,omitempty"`
	Query           string            `json:"query,omitempty"`
	SearchMode      string            `json:"search_mode,omitempty"`
	CategorySlug    string            `json:"category_slug,omitempty"`
	Tags            []string          `json:"tags,omitempty"`
	Status          string            `json:"status,omitempty" jsonschema:"draft, active, archived, or deprecated"`
	ScopeDomain     string            `json:"scope_domain,omitempty"`
	MetadataFilters map[string]string `json:"metadata_filters,omitempty"`
	DeletedMode     string            `json:"deleted_mode,omitempty"`
	IncludeBody     bool              `json:"include_body,omitempty"`
	Mode            core.PersonaMode  `json:"mode,omitempty"`
	HasWorkTools    bool              `json:"has_work_tools,omitempty"`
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
	return structuredResult(fmt.Sprintf("Found %d archive records (mode=%s, returned=%d).", res.TotalCount, res.SearchModeUsed, len(res.Items)), res), res, nil
}

type kbGetRecordInput struct {
	TenantID        string           `json:"tenant_id,omitempty"`
	RecordCode      string           `json:"record_code,omitempty"`
	RecordID        string           `json:"record_id,omitempty"`
	IncludeLinks    *bool            `json:"include_links,omitempty"`
	IncludeVersions bool             `json:"include_versions,omitempty"`
	Mode            core.PersonaMode `json:"mode,omitempty"`
	HasWorkTools    bool             `json:"has_work_tools,omitempty"`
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
	return structuredResult(fmt.Sprintf("Loaded archive record %s (v%d).", res.Record.RecordCode, res.Record.CurrentVersion), res), res, nil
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
		return structuredResult(fmt.Sprintf("Staged archive creation proposal %s for review.", res.StagedProposalID), res), res, nil
	}
	return structuredResult(fmt.Sprintf("Created archive record %s (v%d).", res.Record.RecordCode, res.Record.CurrentVersion), res), res, nil
}

type kbUpdateInput struct {
	TenantID        string          `json:"tenant_id,omitempty"`
	RecordID        string          `json:"record_id,omitempty"`
	RecordCode      string          `json:"record_code,omitempty"`
	CategorySlug    *string         `json:"category_slug,omitempty"`
	Title           *string         `json:"title,omitempty"`
	Summary         *string         `json:"summary,omitempty"`
	BodyMarkdown    *string         `json:"body_markdown,omitempty"`
	Tags            *[]string       `json:"tags,omitempty"`
	Status          *string         `json:"status,omitempty"`
	ScopeDomain     *string         `json:"scope_domain,omitempty"`
	Metadata        json.RawMessage `json:"metadata,omitempty"`
	ChangeNote      string          `json:"change_note,omitempty"`
	EditorActor     string          `json:"editor_actor,omitempty"`
	ExpectedVersion *int32          `json:"expected_version,omitempty"`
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
		return structuredResult(fmt.Sprintf("Staged archive update proposal %s for review.", res.StagedProposalID), res), res, nil
	}
	return structuredResult(fmt.Sprintf("Updated archive record %s to v%d.", res.Record.RecordCode, res.Record.CurrentVersion), res), res, nil
}

type kbHistoryInput struct {
	TenantID           string           `json:"tenant_id,omitempty"`
	RecordID           string           `json:"record_id,omitempty"`
	RecordCode         string           `json:"record_code,omitempty"`
	CompareFromVersion int32            `json:"compare_from_version,omitempty"`
	CompareToVersion   int32            `json:"compare_to_version,omitempty"`
	Mode               core.PersonaMode `json:"mode,omitempty"`
	HasWorkTools       bool             `json:"has_work_tools,omitempty"`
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
	return structuredResult(fmt.Sprintf("Loaded %d versions for %s (current v%d).", len(res.Versions), res.RecordCode, res.CurrentVersion), res), res, nil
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
		return structuredResult(fmt.Sprintf("Staged archive rollback proposal %s for review.", res.StagedProposalID), res), res, nil
	}
	return structuredResult(fmt.Sprintf("Rolled back %s to v%d (new current v%d).", res.Record.RecordCode, in.TargetVersion, res.Record.CurrentVersion), res), res, nil
}

type kbManageLinksInput struct {
	TenantID     string `json:"tenant_id,omitempty"`
	Action       string `json:"action"`
	SrcCode      string `json:"src_code"`
	DstCode      string `json:"dst_code"`
	RelationType string `json:"relation_type,omitempty"`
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
		return structuredResult(fmt.Sprintf("Staged archive link proposal %s for review.", res.StagedProposalID), res), res, nil
	}
	return structuredResult(fmt.Sprintf("Link %s between %s and %s (%s, affected=%d).", res.Action, res.SrcCode, res.DstCode, res.RelationType, res.Affected), res), res, nil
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
		return structuredResult(fmt.Sprintf("Staged timeline entry proposal %s for review.", res.StagedProposalID), res), res, nil
	}
	return structuredResult(fmt.Sprintf("Appended a timeline entry to %s.", res.RecordCode), res), res, nil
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
		return structuredResult(fmt.Sprintf("Staged archive delete proposal %s for review.", res.StagedProposalID), res), res, nil
	}
	if res.HardDelete {
		return structuredResult(fmt.Sprintf("Permanently deleted %s.", res.RecordCode), res), res, nil
	}
	return structuredResult(fmt.Sprintf("Moved %s to trash.", res.RecordCode), res), res, nil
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
	return structuredResult(fmt.Sprintf("Restored %s from trash.", res.RecordCode), res), res, nil
}

func (s *Server) kbListProposals(ctx context.Context, _ *mcp.CallToolRequest, in core.KBListProposalsRequest) (*mcp.CallToolResult, core.KBListProposalsResult, error) {
	if s.deps.KnowledgeBase == nil {
		return nil, core.KBListProposalsResult{}, errKBUnavailable
	}
	in.TenantID = s.tenant(ctx, in.TenantID)
	resolved := s.resolveMode(ctx, in.ActiveMode)
	in.ActiveMode = s.effectivePolicyMode(resolved)
	in.HasWorkTools = s.effectiveWorkForMode(ctx, in.HasWorkTools, resolved)
	res, err := s.deps.KnowledgeBase.ListProposals(ctx, in)
	if err != nil {
		return nil, res, err
	}
	return structuredResult(fmt.Sprintf("Listed %d archive write proposals.", len(res.Proposals)), res), res, nil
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
	return structuredResult(fmt.Sprintf("Reviewed archive proposal %s (%s).", res.Proposal.ProposalID, res.Proposal.Status), res), res, nil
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
	return structuredResult(fmt.Sprintf("Deleted category %s (%d records moved, %d aliases created).", res.DeletedSlug, res.MigratedRecords, res.AliasesCreated), res), res, nil
}

func (s *Server) kbLinkGraph(ctx context.Context, _ *mcp.CallToolRequest, in core.KBGraphRequest) (*mcp.CallToolResult, core.KBGraphResult, error) {
	if s.deps.KnowledgeBase == nil {
		return nil, core.KBGraphResult{}, errKBUnavailable
	}
	in.TenantID = s.tenant(ctx, in.TenantID)
	resolved := s.resolveMode(ctx, in.ActiveMode)
	in.ActiveMode = s.effectivePolicyMode(resolved)
	in.HasWorkTools = s.effectiveWorkForMode(ctx, in.HasWorkTools, resolved)
	res, err := s.deps.KnowledgeBase.GetLinkGraph(ctx, in)
	if err != nil {
		return nil, res, err
	}
	return structuredResult(fmt.Sprintf("Loaded archive graph with %d nodes and %d links.", len(res.Nodes), len(res.Edges)), res), res, nil
}

func (s *Server) kbExportBundle(ctx context.Context, _ *mcp.CallToolRequest, in core.KBExportRequest) (*mcp.CallToolResult, core.KBExportBundle, error) {
	if s.deps.KnowledgeBase == nil {
		return nil, core.KBExportBundle{}, errKBUnavailable
	}
	in.TenantID = s.tenant(ctx, in.TenantID)
	resolved := s.resolveMode(ctx, in.ActiveMode)
	in.ActiveMode = s.effectivePolicyMode(resolved)
	in.HasWorkTools = s.effectiveWorkForMode(ctx, in.HasWorkTools, resolved)
	res, err := s.deps.KnowledgeBase.ExportBundle(ctx, in)
	if err != nil {
		return nil, res, err
	}
	return structuredResult(fmt.Sprintf("Exported %d categories and %d archive records.", len(res.Categories), len(res.Records)), res), res, nil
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
	return structuredResult(fmt.Sprintf("Archive import (dry run=%t): %d created, %d updated, %d skipped, %d failed.",
		res.DryRun, res.Created, res.Updated, res.Skipped, res.Failed), res), res, nil
}
