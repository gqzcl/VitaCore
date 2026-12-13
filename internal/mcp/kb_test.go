package mcp

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vitacore/vitacore/internal/core"
)

type testKB struct {
	taxonomies      chan string
	upserts         chan core.KBCategoryUpsertInput
	searches        chan core.KBSearchRequest
	gets            chan string
	creates         chan core.KBCreateRecordInput
	updates         chan core.KBUpdateRecordInput
	histories       chan core.KBRecordHistoryRequest
	rollbacks       chan core.KBRollbackInput
	links           chan core.KBLinkInput
	appends         chan core.KBAppendEntryInput
	deletes         chan core.KBDeleteRecordInput
	restores        chan core.KBRestoreRecordInput
	proposals       chan core.KBListProposalsRequest
	reviews         chan core.KBReviewProposalInput
	categoryDeletes chan core.KBDeleteCategoryInput
	graphs          chan core.KBGraphRequest
	exports         chan core.KBExportRequest
	imports         chan core.KBImportRequest
	pendingReply    bool
}

func newTestKB() *testKB {
	return &testKB{
		taxonomies:      make(chan string, 8),
		upserts:         make(chan core.KBCategoryUpsertInput, 8),
		searches:        make(chan core.KBSearchRequest, 8),
		gets:            make(chan string, 8),
		creates:         make(chan core.KBCreateRecordInput, 8),
		updates:         make(chan core.KBUpdateRecordInput, 8),
		histories:       make(chan core.KBRecordHistoryRequest, 8),
		rollbacks:       make(chan core.KBRollbackInput, 8),
		links:           make(chan core.KBLinkInput, 8),
		appends:         make(chan core.KBAppendEntryInput, 8),
		deletes:         make(chan core.KBDeleteRecordInput, 8),
		restores:        make(chan core.KBRestoreRecordInput, 8),
		proposals:       make(chan core.KBListProposalsRequest, 8),
		reviews:         make(chan core.KBReviewProposalInput, 8),
		categoryDeletes: make(chan core.KBDeleteCategoryInput, 8),
		graphs:          make(chan core.KBGraphRequest, 8),
		exports:         make(chan core.KBExportRequest, 8),
		imports:         make(chan core.KBImportRequest, 8),
	}
}

func (k *testKB) ListTaxonomy(_ context.Context, tenantID string, _ int, _ bool) (core.KBTaxonomyResult, error) {
	k.taxonomies <- tenantID
	return core.KBTaxonomyResult{
		TenantID: tenantID,
		Categories: []core.KBCategory{{
			CategoryID: "cat-1", Slug: "tech", CodePrefix: "TECH", Name: "技术资料", NextSeq: 2, RecordCount: 1,
		}},
		TopTags: []core.KBTagCount{{Tag: "pg18", Count: 1}},
	}, nil
}

func (k *testKB) UpsertCategory(_ context.Context, in core.KBCategoryUpsertInput) (core.KBCategory, error) {
	k.upserts <- in
	return core.KBCategory{
		CategoryID: "cat-2", Slug: in.Slug, CodePrefix: in.CodePrefix, Name: in.Name, Description: in.Description, NextSeq: 1,
		FieldSchema: in.FieldSchema, AgentWritePolicy: in.AgentWritePolicy,
	}, nil
}

func (k *testKB) Search(_ context.Context, req core.KBSearchRequest) (core.KBSearchResult, error) {
	k.searches <- req
	return core.KBSearchResult{
		TenantID:       req.TenantID,
		Query:          req.Query,
		SearchModeUsed: "hybrid",
		TotalCount:     1,
		Items: []core.KBSearchHit{{
			Record: core.KBRecord{
				RecordID: "rec-1", TenantID: req.TenantID, RecordCode: "TECH-0001", CategorySlug: "tech",
				Title: "Test Archive", BodyMarkdown: "# Body", Tags: []string{"pg18"}, Status: "active",
				ScopeDomain: "knowledge", CurrentVersion: 1, Metadata: json.RawMessage(`{"tier":1}`),
			},
			Score:       0.9,
			MatchSource: "hybrid",
			Snippet:     "Test Archive",
		}},
	}, nil
}

func (k *testKB) GetRecord(_ context.Context, req core.KBGetRecordRequest) (core.KBRecordDetail, error) {
	k.gets <- req.TenantID + ":" + req.Ref
	tenantID, ref := req.TenantID, req.Ref
	if ref == "MISSING-9999" {
		return core.KBRecordDetail{}, fmt.Errorf("lookup: %w", sql.ErrNoRows)
	}
	detail := core.KBRecordDetail{
		Record: core.KBRecord{
			RecordID: "rec-1", TenantID: tenantID, RecordCode: "TECH-0001", CategorySlug: "tech",
			Title: "Test Archive", Summary: "Summary", BodyMarkdown: "# Body",
			Tags: []string{"pg18"}, Status: "active", ScopeDomain: "knowledge",
			CurrentVersion: 1, Metadata: json.RawMessage(`{"owner":"me"}`), UpdatedAt: time.Now().UTC(),
		},
		OutgoingLinks: []core.KBRecordLink{},
		IncomingLinks: []core.KBRecordLink{},
		Entries: []core.KBRecordEntry{{
			EntryKind: core.KBEntryMilestone, EntryText: "Archive opened",
			CreatedAt: time.Date(2026, time.December, 2, 12, 0, 0, 0, time.UTC),
		}},
	}
	if ref == "OLD-0001" {
		detail.RedirectedFrom = ref
	}
	return detail, nil
}

func (k *testKB) CreateRecord(_ context.Context, in core.KBCreateRecordInput) (core.KBRecordWriteResult, error) {
	k.creates <- in
	return core.KBRecordWriteResult{
		Record: core.KBRecord{
			RecordID: "rec-1", TenantID: in.TenantID, RecordCode: "TECH-0001", CategorySlug: in.CategorySlug,
			Title: in.Title, BodyMarkdown: in.BodyMarkdown, Tags: in.Tags, Status: "active",
			ScopeDomain: "knowledge", SourceTrustTier: string(in.TrustTier), CurrentVersion: 1,
			Metadata: in.Metadata,
		},
		Embedded: true,
	}, nil
}

func (k *testKB) UpdateRecord(_ context.Context, in core.KBUpdateRecordInput) (core.KBRecordWriteResult, error) {
	k.updates <- in
	return core.KBRecordWriteResult{
		Record: core.KBRecord{
			RecordID: "rec-1", TenantID: in.TenantID, RecordCode: in.RecordCode, CategorySlug: "tech",
			Title: "Updated", BodyMarkdown: "# Updated", Tags: []string{}, Status: "active",
			ScopeDomain: "knowledge", SourceTrustTier: string(in.TrustTier), CurrentVersion: 2,
			Metadata: json.RawMessage(`{}`),
		},
	}, nil
}

func (k *testKB) RecordHistory(_ context.Context, req core.KBRecordHistoryRequest) (core.KBRecordHistoryResult, error) {
	k.histories <- req
	return core.KBRecordHistoryResult{
		RecordID: "rec-1", RecordCode: "TECH-0001", CurrentVersion: 2,
		Versions:    []core.KBRecordVersion{{VersionID: "v-2", VersionNo: 2, Metadata: json.RawMessage(`{}`)}},
		CompareFrom: req.CompareFromVersion, CompareTo: req.CompareToVersion, UnifiedDiff: "--- a\n+++ b\n",
	}, nil
}

func (k *testKB) RollbackRecord(_ context.Context, in core.KBRollbackInput) (core.KBRecordWriteResult, error) {
	k.rollbacks <- in
	if k.pendingReply {
		return core.KBRecordWriteResult{PendingReview: true, StagedProposalID: "prop-rb"}, nil
	}
	return core.KBRecordWriteResult{
		Record: core.KBRecord{
			RecordID: "rec-1", TenantID: in.TenantID, RecordCode: in.RecordCode, CategorySlug: "tech",
			Title: "Rolled back", BodyMarkdown: "# Body", Tags: []string{}, Status: "active",
			ScopeDomain: "knowledge", SourceTrustTier: string(in.TrustTier), CurrentVersion: 3,
			Metadata: json.RawMessage(`{}`),
		},
	}, nil
}

func (k *testKB) ManageLink(_ context.Context, in core.KBLinkInput) (core.KBLinkResult, error) {
	k.links <- in
	if k.pendingReply {
		return core.KBLinkResult{PendingReview: true, StagedProposalID: "prop-link"}, nil
	}
	return core.KBLinkResult{
		Action: in.Action, SrcCode: in.SrcCode, DstCode: in.DstCode, RelationType: in.RelationType, Affected: 1,
	}, nil
}

func (k *testKB) AppendEntry(_ context.Context, in core.KBAppendEntryInput) (core.KBAppendEntryResult, error) {
	k.appends <- in
	return core.KBAppendEntryResult{
		RecordCode: in.RecordCode,
		Entry: &core.KBRecordEntry{
			EntryID: "entry-1", RecordID: "rec-1", EntryKind: in.EntryKind, EntryText: in.EntryText,
			AuthorActor: in.AuthorActor, SourceTrustTier: string(in.TrustTier),
		},
	}, nil
}

func (k *testKB) DeleteRecord(_ context.Context, in core.KBDeleteRecordInput) (core.KBDeleteRecordResult, error) {
	k.deletes <- in
	if k.pendingReply {
		return core.KBDeleteRecordResult{PendingReview: true, StagedProposalID: "prop-del"}, nil
	}
	return core.KBDeleteRecordResult{RecordID: "rec-1", RecordCode: "TECH-0001", HardDelete: in.HardDelete}, nil
}

func (k *testKB) RestoreRecord(_ context.Context, in core.KBRestoreRecordInput) (core.KBRecord, error) {
	k.restores <- in
	return core.KBRecord{TenantID: in.TenantID, RecordCode: in.RecordCode, Metadata: json.RawMessage(`{"owner":"me"}`)}, nil
}

func (k *testKB) ListProposals(_ context.Context, req core.KBListProposalsRequest) (core.KBListProposalsResult, error) {
	k.proposals <- req
	return core.KBListProposalsResult{
		TenantID: req.TenantID,
		Proposals: []core.KBWriteProposal{{
			ProposalID: "proposal-1", Status: req.Status, ProposedPayload: json.RawMessage(`{"entry_text":"Test note"}`),
		}},
	}, nil
}

func (k *testKB) ReviewProposal(_ context.Context, in core.KBReviewProposalInput) (core.KBReviewProposalResult, error) {
	k.reviews <- in
	return core.KBReviewProposalResult{
		Proposal: core.KBWriteProposal{
			ProposalID: in.ProposalID, Status: "approved", ReviewNote: in.ReviewNote,
			ProposedPayload: json.RawMessage(`{"title":"New Dossier"}`),
		},
		Applied: &core.KBRecordWriteResult{
			Record: core.KBRecord{RecordCode: "TECH-0001", Metadata: json.RawMessage(`{"priority":2}`)},
		},
	}, nil
}

func (k *testKB) DeleteCategory(_ context.Context, in core.KBDeleteCategoryInput) (core.KBDeleteCategoryResult, error) {
	k.categoryDeletes <- in
	return core.KBDeleteCategoryResult{DeletedSlug: in.Slug, TargetSlug: in.TargetSlug, MigratedRecords: 1, AliasesCreated: 1}, nil
}

func (k *testKB) GetLinkGraph(_ context.Context, req core.KBGraphRequest) (core.KBGraphResult, error) {
	k.graphs <- req
	return core.KBGraphResult{
		TenantID: req.TenantID,
		Nodes:    []core.KBGraphNode{{RecordCode: req.CenterCode}, {RecordCode: "PROJ-0001"}},
		Edges:    []core.KBGraphEdge{{SrcCode: req.CenterCode, DstCode: "PROJ-0001", RelationType: core.KBRelReferences}},
	}, nil
}

func (k *testKB) ExportBundle(_ context.Context, req core.KBExportRequest) (core.KBExportBundle, error) {
	k.exports <- req
	return core.KBExportBundle{
		TenantID: req.TenantID, Format: req.Format,
		Records: []core.KBExportRecord{{
			Record: core.KBRecord{RecordCode: "TECH-0001", Metadata: json.RawMessage(`{"owner":"me"}`)},
		}},
	}, nil
}

func (k *testKB) ImportBundle(_ context.Context, req core.KBImportRequest) (core.KBImportResult, error) {
	k.imports <- req
	return core.KBImportResult{
		TenantID: req.TenantID, DryRun: req.DryRun, Created: 1,
		Items: []core.KBImportItemResult{{Index: 0, RecordCode: "TECH-0001", Action: "created"}},
	}, nil
}

type longRecordKB struct {
	core.KnowledgeBaseService
	body string
}

func (k longRecordKB) GetRecord(context.Context, core.KBGetRecordRequest) (core.KBRecordDetail, error) {
	return core.KBRecordDetail{
		Record: core.KBRecord{
			RecordCode: "TECH-0001", Title: "长档案", BodyMarkdown: k.body, EmbeddingModel: "internal-model",
			Metadata: json.RawMessage(`{"owner":"技术组"}`),
		},
		Entries: []core.KBRecordEntry{{EntryText: "多行记录\n\n后续说明"}},
	}, nil
}

func TestMCPRecordModelTextPreservesLongMarkdown(t *testing.T) {
	body := "正文\n\n```go\n" + strings.Repeat("// 多字节内容\n", 3000) + "```\n\n末尾标记\n"
	deps, _, _ := testDependencies(core.TrustAssistantDerived)
	deps.KnowledgeBase = longRecordKB{body: body}
	ctx, session := connectStatelessMCP(t, deps)
	result, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "kb_get_record", Arguments: map[string]any{"record_code": "TECH-0001"},
	})
	if err != nil {
		t.Fatal(err)
	}
	text := modelText(t, "kb_get_record", result)
	for _, want := range []string{body, "## 时间线\n\n- ", "多行记录\n  \n  后续说明", "技术组"} {
		if !strings.Contains(text, want) {
			t.Errorf("model text lost content or layout (%d bytes of expected text)", len(want))
		}
	}
	data, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var detail core.KBRecordDetail
	if err := json.Unmarshal(data, &detail); err != nil {
		t.Fatal(err)
	}
	if detail.Record.BodyMarkdown != body || detail.Record.EmbeddingModel != "internal-model" {
		t.Fatal("structured record no longer contains the original body or metadata")
	}
}

func checkKBTools(t *testing.T, ctx context.Context, session *mcp.ClientSession, deps Dependencies, kb *testKB, spoofed core.TrustTier) {
	t.Helper()
	tenant := deps.Config.TenantID

	tax := callTool[core.KBTaxonomyResult](t, ctx, session, "kb_list_categories", map[string]any{"tag_limit": 10})
	checkForwarded(t, kb.taxonomies, tenant)
	if len(tax.Categories) != 1 || tax.Categories[0].CodePrefix != "TECH" {
		t.Errorf("kb_list_categories returned %+v", tax)
	}

	fields := []core.KBFieldSchema{{Key: "owner", Label: "Owner", Type: "text", Required: true}}
	cat := callTool[core.KBCategory](t, ctx, session, "kb_upsert_category", map[string]any{
		"slug": "ops", "code_prefix": "OPS", "name": "运维档案", "description": "Runbooks",
		"field_schema": fields, "agent_write_policy": core.KBPolicyPendingReview,
	})
	checkForwarded(t, kb.upserts, core.KBCategoryUpsertInput{
		TenantID: tenant, Slug: "ops", CodePrefix: "OPS", Name: "运维档案", Description: "Runbooks",
		FieldSchema: fields, AgentWritePolicy: core.KBPolicyPendingReview, TrustTier: deps.DefaultTrustTier,
	})
	if cat.Slug != "ops" || cat.AgentWritePolicy != core.KBPolicyPendingReview || len(cat.FieldSchema) != 1 || cat.FieldSchema[0].Key != "owner" {
		t.Errorf("kb_upsert_category returned %+v", cat)
	}

	searched := callTool[core.KBSearchResult](t, ctx, session, "kb_search", map[string]any{
		"query": "PG18", "category_slug": "tech", "tags": []string{"pg18"}, "mode": "work_engineering", "has_work_tools": true,
		"include_body": true, "metadata_filters": map[string]string{"tier": "1"}, "deleted_mode": core.KBDeletedModeAll,
	})
	checkForwarded(t, kb.searches, core.KBSearchRequest{
		TenantID: tenant, Query: "PG18", CategorySlug: "tech", Tags: []string{"pg18"},
		ActiveMode: core.ModeWorkEngineering, HasWorkTools: true,
		IncludeBody: true, MetadataFilters: map[string]string{"tier": "1"}, DeletedMode: core.KBDeletedModeAll,
	})
	if searched.TotalCount != 1 || len(searched.Items) != 1 ||
		searched.Items[0].Record.RecordCode != "TECH-0001" || searched.Items[0].Record.BodyMarkdown != "# Body" ||
		string(searched.Items[0].Record.Metadata) != `{"tier":1}` {
		t.Errorf("kb_search returned %+v", searched)
	}

	got := callTool[core.KBRecordDetail](t, ctx, session, "kb_get_record", map[string]any{
		"record_code": "TECH-0001", "include_versions": true,
	})
	checkForwarded(t, kb.gets, tenant+":TECH-0001")
	if got.Record.RecordCode != "TECH-0001" {
		t.Errorf("kb_get_record returned %+v", got)
	}

	created := callTool[core.KBRecordWriteResult](t, ctx, session, "kb_create_record", map[string]any{
		"category_slug": "tech", "title": "New Dossier", "body_markdown": "# Content",
		"tags": []string{"a"}, "metadata": map[string]any{"priority": 1}, "source_trust_tier": spoofed,
	})
	forwardedCreate := received(t, kb.creates)
	if forwardedCreate.TrustTier != deps.DefaultTrustTier || created.Record.SourceTrustTier != string(deps.DefaultTrustTier) {
		t.Errorf("kb_create_record trust tier mismatch: got=%s want=%s", forwardedCreate.TrustTier, deps.DefaultTrustTier)
	}

	newTitle := "Updated Title"
	expectedVer := int32(1)
	updated := callTool[core.KBRecordWriteResult](t, ctx, session, "kb_update_record", map[string]any{
		"record_code": "TECH-0001", "title": newTitle, "expected_version": expectedVer,
		"metadata": map[string]any{"priority": 2}, "source_trust_tier": spoofed,
	})
	forwardedUpdate := received(t, kb.updates)
	if forwardedUpdate.TrustTier != deps.DefaultTrustTier || updated.Record.CurrentVersion != 2 {
		t.Errorf("kb_update_record returned %+v (forwarded=%+v)", updated, forwardedUpdate)
	}

	hist := callTool[core.KBRecordHistoryResult](t, ctx, session, "kb_record_history", map[string]any{
		"record_code": "TECH-0001", "compare_from_version": 1, "compare_to_version": 2,
	})
	checkForwarded(t, kb.histories, core.KBRecordHistoryRequest{
		TenantID: tenant, RecordCode: "TECH-0001", CompareFromVersion: 1, CompareToVersion: 2,
	})
	if hist.UnifiedDiff == "" || len(hist.Versions) != 1 {
		t.Errorf("kb_record_history returned %+v", hist)
	}

	rb := callTool[core.KBRecordWriteResult](t, ctx, session, "kb_rollback_record", map[string]any{
		"record_code": "TECH-0001", "target_version": 1, "reason": "revert", "source_trust_tier": spoofed,
	})
	checkForwarded(t, kb.rollbacks, core.KBRollbackInput{
		TenantID: tenant, RecordCode: "TECH-0001", TargetVersion: 1, Reason: "revert", TrustTier: deps.DefaultTrustTier,
	})
	if rb.Record.CurrentVersion != 3 {
		t.Errorf("kb_rollback_record returned %+v", rb)
	}

	linked := callTool[core.KBLinkResult](t, ctx, session, "kb_manage_links", map[string]any{
		"action": "add", "src_code": "TECH-0001", "dst_code": "PROJ-0001", "relation_type": "references", "note": "spec",
	})
	checkForwarded(t, kb.links, core.KBLinkInput{
		TenantID: tenant, Action: "add", SrcCode: "TECH-0001", DstCode: "PROJ-0001", RelationType: "references", Note: "spec", TrustTier: deps.DefaultTrustTier,
	})
	if linked.Affected != 1 {
		t.Errorf("kb_manage_links returned %+v", linked)
	}

	appended := callTool[core.KBAppendEntryResult](t, ctx, session, "kb_append_entry", map[string]any{
		"record_code": "TECH-0001", "entry_kind": core.KBEntryNote, "entry_text": "Test note",
		"author_actor": "test-author", "source_trust_tier": spoofed,
	})
	checkForwarded(t, kb.appends, core.KBAppendEntryInput{
		TenantID: tenant, RecordCode: "TECH-0001", EntryKind: core.KBEntryNote, EntryText: "Test note",
		AuthorActor: "test-author", TrustTier: deps.DefaultTrustTier,
	})
	if appended.Entry == nil || appended.Entry.EntryText != "Test note" || appended.Entry.SourceTrustTier != string(deps.DefaultTrustTier) {
		t.Errorf("kb_append_entry returned %+v", appended)
	}

	deleted := callTool[core.KBDeleteRecordResult](t, ctx, session, "kb_delete_record", map[string]any{
		"record_id": "rec-1", "hard_delete": true,
	})
	checkForwarded(t, kb.deletes, core.KBDeleteRecordInput{TenantID: tenant, RecordID: "rec-1", HardDelete: true, TrustTier: deps.DefaultTrustTier})
	if deleted.RecordID != "rec-1" || !deleted.HardDelete {
		t.Errorf("kb_delete_record returned %+v", deleted)
	}

	// Verify pending_review text receipts for rollback, link, and soft delete do not claim immediate mutation.
	kb.rollbacks = make(chan core.KBRollbackInput, 1)
	kb.links = make(chan core.KBLinkInput, 1)
	kb.deletes = make(chan core.KBDeleteRecordInput, 1)
	kb.pendingReply = true
	rbStagedRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "kb_rollback_record", Arguments: map[string]any{"record_code": "TECH-0001", "target_version": 1},
	})
	if err != nil || rbStagedRes.IsError || !strings.Contains(rbStagedRes.Content[0].(*mcp.TextContent).Text, "Staged archive rollback proposal") {
		t.Fatalf("unexpected staged rollback receipt: err=%v res=%+v", err, rbStagedRes)
	}
	linkStagedRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "kb_manage_links", Arguments: map[string]any{"action": "add", "src_code": "TECH-0001", "dst_code": "PROJ-0001"},
	})
	if err != nil || linkStagedRes.IsError || !strings.Contains(linkStagedRes.Content[0].(*mcp.TextContent).Text, "Staged archive link proposal") {
		t.Fatalf("unexpected staged link receipt: err=%v res=%+v", err, linkStagedRes)
	}
	delStagedRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "kb_delete_record", Arguments: map[string]any{"record_code": "TECH-0001"},
	})
	if err != nil || delStagedRes.IsError || !strings.Contains(delStagedRes.Content[0].(*mcp.TextContent).Text, "Staged archive delete proposal") {
		t.Fatalf("unexpected staged delete receipt: err=%v res=%+v", err, delStagedRes)
	}
	kb.pendingReply = false

	restored := callTool[core.KBRecord](t, ctx, session, "kb_restore_record", map[string]any{"record_code": "TECH-0001"})
	checkForwarded(t, kb.restores, core.KBRestoreRecordInput{TenantID: tenant, RecordCode: "TECH-0001", TrustTier: deps.DefaultTrustTier})
	if restored.RecordCode != "TECH-0001" || string(restored.Metadata) != `{"owner":"me"}` {
		t.Errorf("kb_restore_record returned %+v", restored)
	}

	proposals := callTool[core.KBListProposalsResult](t, ctx, session, "kb_list_proposals", map[string]any{"status": "pending", "limit": 12})
	checkForwarded(t, kb.proposals, core.KBListProposalsRequest{TenantID: tenant, Status: "pending", Limit: 12})
	if len(proposals.Proposals) != 1 || string(proposals.Proposals[0].ProposedPayload) != `{"entry_text":"Test note"}` {
		t.Errorf("kb_list_proposals returned %+v", proposals)
	}

	reviewed := callTool[core.KBReviewProposalResult](t, ctx, session, "kb_review_proposal", map[string]any{
		"proposal_id": "proposal-1", "action": "approve", "review_note": "Verified",
	})
	checkForwarded(t, kb.reviews, core.KBReviewProposalInput{TenantID: tenant, ProposalID: "proposal-1", Action: "approve", ReviewNote: "Verified", TrustTier: deps.DefaultTrustTier})
	if reviewed.Proposal.Status != "approved" || string(reviewed.Proposal.ProposedPayload) != `{"title":"New Dossier"}` ||
		reviewed.Applied == nil || string(reviewed.Applied.Record.Metadata) != `{"priority":2}` {
		t.Errorf("kb_review_proposal returned %+v", reviewed)
	}

	migrated := callTool[core.KBDeleteCategoryResult](t, ctx, session, "kb_delete_category", map[string]any{
		"slug": "ops", "target_slug": "tech", "renumber": true,
	})
	checkForwarded(t, kb.categoryDeletes, core.KBDeleteCategoryInput{TenantID: tenant, Slug: "ops", TargetSlug: "tech", Renumber: true, TrustTier: deps.DefaultTrustTier})
	if migrated.DeletedSlug != "ops" || migrated.TargetSlug != "tech" || migrated.AliasesCreated != 1 {
		t.Errorf("kb_delete_category returned %+v", migrated)
	}

	graph := callTool[core.KBGraphResult](t, ctx, session, "kb_link_graph", map[string]any{
		"center_code": "TECH-0001", "category_slug": "tech", "max_nodes": 3,
		"active_mode": core.ModeWorkEngineering, "has_work_tools": true,
	})
	checkForwarded(t, kb.graphs, core.KBGraphRequest{
		TenantID: tenant, CenterCode: "TECH-0001", CategorySlug: "tech", MaxNodes: 3,
		ActiveMode: core.ModeWorkEngineering, HasWorkTools: true,
	})
	if len(graph.Nodes) != 2 || len(graph.Edges) != 1 || graph.Edges[0].SrcCode != "TECH-0001" {
		t.Errorf("kb_link_graph returned %+v", graph)
	}

	callTool[core.KBGraphResult](t, ctx, session, "kb_link_graph", map[string]any{
		"center_code": "TECH-0001", "mode": core.ModeWorkAnalysis,
	})
	checkForwarded(t, kb.graphs, core.KBGraphRequest{
		TenantID: tenant, CenterCode: "TECH-0001",
		ActiveMode: core.ModeWorkAnalysis, HasWorkTools: true,
	})

	exported := callTool[core.KBExportBundle](t, ctx, session, "kb_export_bundle", map[string]any{
		"format": "json", "category_slug": "tech", "status": core.KBStatusArchived, "include_deleted": true,
	})
	checkForwarded(t, kb.exports, core.KBExportRequest{
		TenantID: tenant, Format: "json", CategorySlug: "tech", Status: core.KBStatusArchived, IncludeDeleted: true,
	})
	if exported.Format != "json" || len(exported.Records) != 1 || string(exported.Records[0].Record.Metadata) != `{"owner":"me"}` {
		t.Errorf("kb_export_bundle returned %+v", exported)
	}

	categories := []core.KBCategoryUpsertInput{{Slug: "ops", Name: "运维档案", FieldSchema: fields}}
	items := []core.KBImportItemInput{{
		RecordCode: "TECH-0001", Title: "Imported", Metadata: json.RawMessage(`{"owner":"me","priority":2}`),
	}}
	imported := callTool[core.KBImportResult](t, ctx, session, "kb_import_bundle", map[string]any{
		"categories": categories, "items": items, "on_conflict": "new_code", "dry_run": true,
		"actor": "test-importer", "source_trust_tier": spoofed,
	})
	checkForwarded(t, kb.imports, core.KBImportRequest{
		TenantID: tenant, Categories: categories, Items: items, OnConflict: "new_code", DryRun: true,
		Actor: "test-importer", TrustTier: deps.DefaultTrustTier,
	})
	if !imported.DryRun || imported.Created != 1 || len(imported.Items) != 1 || imported.Items[0].RecordCode != "TECH-0001" {
		t.Errorf("kb_import_bundle returned %+v", imported)
	}
}
