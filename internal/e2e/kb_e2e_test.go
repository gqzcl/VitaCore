package e2e_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vitacore/vitacore/internal/app"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/store"
)

func callKBTool[T any](t *testing.T, ctx context.Context, session *mcp.ClientSession, name string, args map[string]any) T {
	t.Helper()
	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s failed: %v", name, err)
	}
	if res.IsError {
		errRaw, _ := json.Marshal(res.Content)
		t.Fatalf("%s returned tool error: %s", name, string(errRaw))
	}
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatalf("marshal %s structured content: %v", name, err)
	}
	var out T
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal %s structured content (%s): %v", name, string(raw), err)
	}
	return out
}

func connectKBMCP(t *testing.T, ctx context.Context, endpoint, apiKey string) *mcp.ClientSession {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "kb-e2e", Version: "1.0.0"}, nil)
	httpClient := &http.Client{Timeout: 10 * time.Second}
	if apiKey != "" {
		httpClient.Transport = bearerHeaderTransport{key: apiKey}
	}
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:             endpoint,
		DisableStandaloneSSE: true,
		HTTPClient:           httpClient,
	}, nil)
	if err != nil {
		t.Fatalf("connect MCP (%s): %v", endpoint, err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func callKBToolError(t *testing.T, ctx context.Context, session *mcp.ClientSession, name string, args map[string]any) {
	t.Helper()
	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err == nil && (res == nil || !res.IsError) {
		t.Fatalf("expected %s to fail, got res=%+v", name, res)
	}
}

func TestKBArchiveE2E(t *testing.T) {
	embedURL := startMockInt8EmbedServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	tenantID := "test_kb_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	cfg := testConfig(t, tenantID)
	cfg.MemoryAPIKey = "kb-e2e-agent-key"
	cfg.AdminAPIKey = "kb-e2e-admin-key"
	cfg.EmbeddingProvider = "openai_compatible"
	cfg.EmbeddingBaseURL = embedURL
	cfg.EmbeddingModel = "bge-m3-int8"
	cfg.EmbeddingDim = 1024

	application, err := app.New(ctx, cfg, app.Options{})
	if err != nil {
		t.Fatalf("app.New: %v", err)
	}
	t.Cleanup(application.Close)
	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanCancel()
		_ = store.CleanupTenantForTest(cleanCtx, application.Pool, tenantID)
	})

	srv := httptest.NewServer(application.HTTPHandler())
	t.Cleanup(srv.Close)

	adminSession := connectKBMCP(t, ctx, srv.URL+"/mcp", cfg.AdminAPIKey)
	session := connectKBMCP(t, ctx, srv.URL+"/mcp", cfg.MemoryAPIKey)

	// 1. Default taxonomy auto-seeded + custom category upsert (admin)
	tax := callKBTool[core.KBTaxonomyResult](t, ctx, session, "kb_list_categories", nil)
	if len(tax.Categories) < 6 {
		t.Fatalf("expected >= 6 default categories, got %d", len(tax.Categories))
	}
	customCat := callKBTool[core.KBCategory](t, ctx, adminSession, "kb_upsert_category", map[string]any{
		"slug":        "intel",
		"code_prefix": "INTL",
		"name":        "情报档案",
		"description": "外部技术侦察与情报记录",
	})
	if customCat.Slug != "intel" || customCat.CodePrefix != "INTL" {
		t.Fatalf("unexpected custom category: %+v", customCat)
	}

	// 2. Create primary tech archive with secret redaction and embedding, plus a personal_life archive.
	createdTech := callKBTool[core.KBRecordWriteResult](t, ctx, session, "kb_create_record", map[string]any{
		"category_slug": "tech",
		"title":         "星图引擎 QuantumMesh 同步规范",
		"summary":       "描述星图引擎跨节点低延迟同步参数",
		"body_markdown": "# 协议说明\n使用 QuantumMesh 协议同步节点。\n测试密钥拦截：sk-1234567890abcdef123456\n",
		"tags":          []string{"QuantumMesh", "Network"},
		"status":        "active",
		"scope_domain":  "knowledge",
		"metadata":      map[string]any{"clearance": "A1", "node_count": 4},
	})
	if createdTech.Record.RecordCode != "TECH-0001" || createdTech.RedactedSecrets < 1 || !createdTech.Embedded {
		t.Fatalf("unexpected createdTech: %+v", createdTech)
	}
	if strings.Contains(createdTech.Record.BodyMarkdown, "sk-123456") {
		t.Fatalf("secret leaked in persisted KB body: %s", createdTech.Record.BodyMarkdown)
	}

	createdPersonal := callKBTool[core.KBRecordWriteResult](t, ctx, session, "kb_create_record", map[string]any{
		"category_slug": "intel",
		"title":         "私人旅行与生活备忘",
		"summary":       "周末休假安排",
		"body_markdown": "# 私人记录\n周末去海边度假，不涉及工作。\n",
		"tags":          []string{"life"},
		"scope_domain":  "personal_life",
		"related_codes": []string{"TECH-0001"},
	})
	if createdPersonal.Record.RecordCode != "INTL-0001" || createdPersonal.LinksCreated != 1 {
		t.Fatalf("unexpected createdPersonal: %+v", createdPersonal)
	}

	// 3. Multi-modal search: exact_code, lexical, semantic, hybrid, browse, tag filter, cross-tag visibility.
	exactRes := callKBTool[core.KBSearchResult](t, ctx, session, "kb_search", map[string]any{
		"query":       "tech-0001",
		"search_mode": "exact_code",
	})
	if exactRes.TotalCount != 1 || exactRes.Items[0].MatchSource != "code_exact" {
		t.Fatalf("exact_code search failed: %+v", exactRes)
	}

	lexRes := callKBTool[core.KBSearchResult](t, ctx, session, "kb_search", map[string]any{
		"query":       "同步规范",
		"search_mode": "lexical",
		"tags":        []string{"network"},
	})
	if lexRes.TotalCount != 1 || lexRes.Items[0].Record.RecordCode != "TECH-0001" {
		t.Fatalf("lexical + tag search failed: %+v", lexRes)
	}

	semRes := callKBTool[core.KBSearchResult](t, ctx, session, "kb_search", map[string]any{
		"query":       "星图引擎",
		"search_mode": "semantic",
	})
	if semRes.TotalCount == 0 || semRes.DegradedSemantic || semRes.Items[0].Record.RecordCode != "TECH-0001" {
		t.Fatalf("semantic search failed: %+v", semRes)
	}

	shared := callKBTool[core.KBSearchResult](t, ctx, session, "kb_search", map[string]any{
		"query":          "",
		"has_work_tools": true,
		"mode":           "work_engineering",
	})
	foundLife := false
	for _, hit := range shared.Items {
		foundLife = foundLife || hit.Record.ScopeDomain == "personal_life"
	}
	if !foundLife {
		t.Fatal("missing personal archive")
	}

	// 4. Bidirectional links & GetRecord
	_ = callKBTool[core.KBLinkResult](t, ctx, session, "kb_manage_links", map[string]any{
		"action":        "add",
		"src_code":      "TECH-0001",
		"dst_code":      "INTL-0001",
		"relation_type": "references",
		"note":          "测试反向引用",
	})
	detail := callKBTool[core.KBRecordDetail](t, ctx, session, "kb_get_record", map[string]any{
		"record_code":      "TECH-0001",
		"include_versions": true,
	})
	if len(detail.OutgoingLinks) != 1 || len(detail.IncomingLinks) != 1 || len(detail.Versions) != 1 {
		t.Fatalf("unexpected TECH-0001 detail links/versions: %+v", detail)
	}

	// 5. Optimistic concurrency check, update to v2, history diff, and rollback to v1 (creating v3).
	staleRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "kb_update_record",
		Arguments: map[string]any{
			"record_code":      "TECH-0001",
			"title":            "Stale",
			"expected_version": 99,
		},
	})
	if err != nil || !staleRes.IsError {
		t.Fatalf("expected optimistic lock conflict error, got res=%+v err=%v", staleRes, err)
	}

	newBody := "# 协议说明\n使用 QuantumMesh v2 协议同步节点。\n新增容灾降级章节。\n"
	updated := callKBTool[core.KBRecordWriteResult](t, ctx, session, "kb_update_record", map[string]any{
		"record_code":      "TECH-0001",
		"body_markdown":    newBody,
		"status":           "deprecated",
		"expected_version": 1,
		"change_note":      "升级协议到 v2 并标记旧版状态",
	})
	if updated.Record.CurrentVersion != 2 || updated.Record.Status != "deprecated" {
		t.Fatalf("unexpected updated record: %+v", updated)
	}

	hist := callKBTool[core.KBRecordHistoryResult](t, ctx, session, "kb_record_history", map[string]any{
		"record_code":          "TECH-0001",
		"compare_from_version": 1,
		"compare_to_version":   2,
	})
	if len(hist.Versions) != 2 || !strings.Contains(hist.UnifiedDiff, "-Status: active") || !strings.Contains(hist.UnifiedDiff, "+Status: deprecated") {
		t.Fatalf("unexpected history diff: %+v", hist)
	}

	rolled := callKBTool[core.KBRecordWriteResult](t, ctx, session, "kb_rollback_record", map[string]any{
		"record_code":    "TECH-0001",
		"target_version": 1,
		"reason":         "恢复 v1 规范",
	})
	if rolled.Record.CurrentVersion != 3 || rolled.Record.Status != "active" {
		t.Fatalf("unexpected rollback result: %+v", rolled)
	}

	hist3 := callKBTool[core.KBRecordHistoryResult](t, ctx, session, "kb_record_history", map[string]any{
		"record_code": "TECH-0001",
	})
	if len(hist3.Versions) != 3 || hist3.Versions[0].RolledBackFromVersion == nil || *hist3.Versions[0].RolledBackFromVersion != 1 {
		t.Fatalf("expected v3 rolled_back_from_version=1, got %+v", hist3.Versions)
	}

	// 6. MCP Resources: kb://categories and kb://records/TECH-0001
	catRes, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: "kb://categories"})
	if err != nil || len(catRes.Contents) == 0 || !strings.Contains(catRes.Contents[0].Text, "TECH") {
		t.Fatalf("ReadResource(kb://categories) failed: err=%v res=%+v", err, catRes)
	}
	recRes, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: "kb://records/TECH-0001"})
	if err != nil || len(recRes.Contents) == 0 || !strings.Contains(recRes.Contents[0].Text, "TECH-0001") {
		t.Fatalf("ReadResource(kb://records/TECH-0001) failed: err=%v res=%+v", err, recRes)
	}

	// 7. Reembed kb_records backfill
	if _, err := application.Pool.Exec(ctx,
		`UPDATE kb_records SET embedding = NULL WHERE tenant_id = $1 AND record_code = 'TECH-0001'`, tenantID); err != nil {
		t.Fatalf("clear kb embedding: %v", err)
	}
	dryReembed, err := application.Memory.Reembed(ctx, core.ReembedRequest{
		TenantID: tenantID,
		Tables:   []string{"kb_records"},
		DryRun:   true,
	})
	if err != nil || dryReembed.TotalSeen != 1 || dryReembed.TotalDone != 0 {
		t.Fatalf("unexpected kb dry reembed: %+v (err=%v)", dryReembed, err)
	}
	applyReembed, err := application.Memory.Reembed(ctx, core.ReembedRequest{
		TenantID: tenantID,
		Tables:   []string{"kb_records"},
		DryRun:   false,
	})
	if err != nil || applyReembed.TotalSeen != 1 || applyReembed.TotalDone != 1 {
		t.Fatalf("unexpected kb apply reembed: %+v (err=%v)", applyReembed, err)
	}
}

func TestKBArchiveV2E2E(t *testing.T) {
	embedURL := startMockInt8EmbedServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	tenantID := "test_kbv2_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	cfg := testConfig(t, tenantID)
	cfg.MemoryAPIKey = "kbv2-e2e-agent-key"
	cfg.AdminAPIKey = "kbv2-e2e-admin-key"
	cfg.EmbeddingProvider = "openai_compatible"
	cfg.EmbeddingBaseURL = embedURL
	cfg.EmbeddingModel = "bge-m3-int8"
	cfg.EmbeddingDim = 1024

	application, err := app.New(ctx, cfg, app.Options{})
	if err != nil {
		t.Fatalf("app.New: %v", err)
	}
	t.Cleanup(application.Close)
	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanCancel()
		_ = store.CleanupTenantForTest(cleanCtx, application.Pool, tenantID)
	})

	srv := httptest.NewServer(application.HTTPHandler())
	t.Cleanup(srv.Close)

	adminSession := connectKBMCP(t, ctx, srv.URL+"/mcp", cfg.AdminAPIKey)
	session := connectKBMCP(t, ctx, srv.URL+"/mcp", cfg.MemoryAPIKey)

	// 1. Dynamic field_schema + pending_review category & direct category (admin only).
	catDirect := callKBTool[core.KBCategory](t, ctx, adminSession, "kb_upsert_category", map[string]any{
		"slug":               "runbooks",
		"code_prefix":        "RUN",
		"name":               "排障手册",
		"description":        "系统排障记录",
		"agent_write_policy": "direct",
		"field_schema": []map[string]any{
			{"key": "component", "label": "组件", "type": "text", "required": true},
			{"key": "env", "label": "环境", "type": "enum", "options": []string{"prod", "dev"}},
		},
	})
	if len(catDirect.FieldSchema) != 2 || catDirect.AgentWritePolicy != core.KBPolicyDirect {
		t.Fatalf("unexpected direct category: %+v", catDirect)
	}

	catGuarded := callKBTool[core.KBCategory](t, ctx, adminSession, "kb_upsert_category", map[string]any{
		"slug":               "core-sop",
		"code_prefix":        "CSOP",
		"name":               "核心规程",
		"agent_write_policy": "pending_review",
	})
	if catGuarded.AgentWritePolicy != core.KBPolicyPendingReview {
		t.Fatalf("unexpected guarded category: %+v", catGuarded)
	}

	// 2. Create two records in direct category, then test progressive disclosure & metadata_filters.
	rec1 := callKBTool[core.KBRecordWriteResult](t, ctx, session, "kb_create_record", map[string]any{
		"category_slug": "runbooks",
		"title":         "PG18 向量索引调优手册",
		"summary":       "iterative_scan 与 halfvec 参数",
		"body_markdown": "# 详细正文\n必须在只读事务中设置 `hnsw.iterative_scan = relaxed_order`。\n",
		"tags":          []string{"pg18", "hnsw"},
		"metadata":      map[string]any{"component": "pgvector", "env": "prod"},
	})
	rec2 := callKBTool[core.KBRecordWriteResult](t, ctx, session, "kb_create_record", map[string]any{
		"category_slug": "runbooks",
		"title":         "MCP 网关鉴权清单",
		"summary":       "Origin 校验与内存态 API Key",
		"body_markdown": "# 鉴权要点\n严格校验 Origin 与路由头。\n",
		"tags":          []string{"mcp"},
		"metadata":      map[string]any{"component": "mcp", "env": "dev"},
		"related_codes": []string{rec1.Record.RecordCode},
	})

	searchLightweight := callKBTool[core.KBSearchResult](t, ctx, session, "kb_search", map[string]any{
		"query":            "iterative_scan",
		"metadata_filters": map[string]string{"component": "pgvector"},
	})
	if searchLightweight.TotalCount != 1 || searchLightweight.Items[0].Record.BodyMarkdown != "" || searchLightweight.Items[0].Snippet == "" {
		t.Fatalf("progressive disclosure failed: %+v", searchLightweight)
	}
	searchFull := callKBTool[core.KBSearchResult](t, ctx, session, "kb_search", map[string]any{
		"query":            "iterative_scan",
		"metadata_filters": map[string]string{"component": "pgvector"},
		"include_body":     true,
	})
	if len(searchFull.Items) != 1 || !strings.Contains(searchFull.Items[0].Record.BodyMarkdown, "relaxed_order") {
		t.Fatalf("include_body search failed: %+v", searchFull)
	}

	// 3. Timeline append log + MCP resource check.
	appended := callKBTool[core.KBAppendEntryResult](t, ctx, session, "kb_append_entry", map[string]any{
		"record_code":  rec1.Record.RecordCode,
		"entry_kind":   "milestone",
		"entry_text":   "已在生产库验证 max_scan_tuples=20000 生效。",
		"author_actor": "agent_e2e",
	})
	if appended.PendingReview || appended.Entry == nil || appended.Entry.EntryKind != "milestone" {
		t.Fatalf("unexpected append result: %+v", appended)
	}
	detail1 := callKBTool[core.KBRecordDetail](t, ctx, session, "kb_get_record", map[string]any{
		"record_code": rec1.Record.RecordCode,
	})
	if len(detail1.Entries) != 1 || !strings.Contains(detail1.Entries[0].EntryText, "max_scan_tuples") {
		t.Fatalf("expected timeline entry in detail: %+v", detail1)
	}
	resMD, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: "kb://records/" + rec1.Record.RecordCode})
	if err != nil || len(resMD.Contents) == 0 || !strings.Contains(resMD.Contents[0].Text, "## Timeline Log") {
		t.Fatalf("expected ## Timeline Log in resource, got err=%v res=%+v", err, resMD)
	}

	// 4. Guarded category (pending_review): stage create + append proposals, list, approve/reject.
	stagedCreate := callKBTool[core.KBRecordWriteResult](t, ctx, session, "kb_create_record", map[string]any{
		"category_slug": "core-sop",
		"title":         "高危变更审批 SOP",
		"body_markdown": "# SOP\n需人工批准后生效。\n",
	})
	if !stagedCreate.PendingReview || stagedCreate.StagedProposalID == "" {
		t.Fatalf("expected pending_review create staging, got %+v", stagedCreate)
	}
	proposals := callKBTool[core.KBListProposalsResult](t, ctx, session, "kb_list_proposals", map[string]any{
		"status": "pending",
	})
	if len(proposals.Proposals) != 1 || proposals.Proposals[0].ProposalID != stagedCreate.StagedProposalID {
		t.Fatalf("unexpected pending proposals: %+v", proposals)
	}
	// Agent must not self-approve its staged proposal.
	callKBToolError(t, ctx, session, "kb_review_proposal", map[string]any{
		"proposal_id": stagedCreate.StagedProposalID,
		"action":      "approve",
	})
	reviewed := callKBTool[core.KBReviewProposalResult](t, ctx, adminSession, "kb_review_proposal", map[string]any{
		"proposal_id": stagedCreate.StagedProposalID,
		"action":      "approve",
		"review_note": "批准建档",
	})
	if reviewed.Proposal.Status != "approved" || reviewed.Applied == nil || reviewed.Applied.Record.RecordCode != "CSOP-0001" {
		t.Fatalf("unexpected proposal approval: %+v", reviewed)
	}

	// Stage a second proposal and reject it (admin).
	stagedAppend := callKBTool[core.KBAppendEntryResult](t, ctx, session, "kb_append_entry", map[string]any{
		"record_code": "CSOP-0001",
		"entry_kind":  "note",
		"entry_text":  "待拒绝的测试日志",
	})
	if !stagedAppend.PendingReview || stagedAppend.StagedProposalID == "" {
		t.Fatalf("expected pending_review append staging, got %+v", stagedAppend)
	}
	rejected := callKBTool[core.KBReviewProposalResult](t, ctx, adminSession, "kb_review_proposal", map[string]any{
		"proposal_id": stagedAppend.StagedProposalID,
		"action":      "reject",
		"review_note": "不需要记录",
	})
	if rejected.Proposal.Status != "rejected" {
		t.Fatalf("expected rejected proposal, got %+v", rejected)
	}

	// 5. Link graph check.
	graph := callKBTool[core.KBGraphResult](t, ctx, session, "kb_link_graph", map[string]any{
		"center_code": rec2.Record.RecordCode,
		"max_nodes":   20,
	})
	if len(graph.Nodes) < 2 || len(graph.Edges) < 1 {
		t.Fatalf("unexpected link graph: %+v", graph)
	}

	// 6. Soft delete -> Trash browse -> Restore -> Permanent purge (hard delete requires admin).
	softDel := callKBTool[core.KBDeleteRecordResult](t, ctx, session, "kb_delete_record", map[string]any{
		"record_code": rec2.Record.RecordCode,
	})
	if softDel.HardDelete || softDel.DeletedAt == nil {
		t.Fatalf("expected soft delete timestamp, got %+v", softDel)
	}
	activeAfterDel := callKBTool[core.KBSearchResult](t, ctx, session, "kb_search", map[string]any{
		"query":       "MCP 网关鉴权清单",
		"search_mode": "lexical",
	})
	if activeAfterDel.TotalCount != 0 {
		t.Fatalf("soft-deleted record leaked into active lexical search: %+v", activeAfterDel)
	}
	hybridAfterDel := callKBTool[core.KBSearchResult](t, ctx, session, "kb_search", map[string]any{
		"query": "MCP 网关鉴权清单",
	})
	for _, hit := range hybridAfterDel.Items {
		if hit.Record.RecordCode == rec2.Record.RecordCode {
			t.Fatalf("soft-deleted record %s leaked into hybrid search: %+v", rec2.Record.RecordCode, hit)
		}
	}
	trashList := callKBTool[core.KBSearchResult](t, ctx, session, "kb_search", map[string]any{
		"deleted_mode": "only_deleted",
	})
	if trashList.TotalCount != 1 || trashList.Items[0].Record.RecordCode != rec2.Record.RecordCode {
		t.Fatalf("expected 1 record in trash, got %+v", trashList)
	}
	restored := callKBTool[core.KBRecord](t, ctx, session, "kb_restore_record", map[string]any{
		"record_code": rec2.Record.RecordCode,
	})
	if restored.DeletedAt != nil {
		t.Fatalf("expected nil deleted_at after restore, got %+v", restored)
	}
	callKBToolError(t, ctx, session, "kb_delete_record", map[string]any{
		"record_code": rec2.Record.RecordCode,
		"hard_delete": true,
	})
	purged := callKBTool[core.KBDeleteRecordResult](t, ctx, adminSession, "kb_delete_record", map[string]any{
		"record_code": rec2.Record.RecordCode,
		"hard_delete": true,
	})
	if !purged.HardDelete {
		t.Fatalf("expected hard_delete=true, got %+v", purged)
	}

	// 7. Category merge with renumber + transparent alias redirect (admin).
	oldCode := rec1.Record.RecordCode // RUN-0001
	mergedCat := callKBTool[core.KBDeleteCategoryResult](t, ctx, adminSession, "kb_delete_category", map[string]any{
		"slug":        "runbooks",
		"target_slug": "tech",
		"renumber":    true,
	})
	if mergedCat.MigratedRecords != 1 || mergedCat.AliasesCreated != 1 {
		t.Fatalf("unexpected category merge result: %+v", mergedCat)
	}
	redirected := callKBTool[core.KBRecordDetail](t, ctx, session, "kb_get_record", map[string]any{
		"record_code": oldCode,
	})
	if redirected.RedirectedFrom != oldCode || redirected.Record.RecordCode != "TECH-0001" {
		t.Fatalf("expected alias redirect %s -> TECH-0001, got %+v", oldCode, redirected)
	}
	aliasRes, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: "kb://records/" + oldCode})
	if err != nil || len(aliasRes.Contents) == 0 || !strings.Contains(aliasRes.Contents[0].Text, "TECH-0001") {
		t.Fatalf("expected resource alias redirect, got err=%v res=%+v", err, aliasRes)
	}

	// 8. Export & Import bundle (admin required for import).
	exportedMD := callKBTool[core.KBExportBundle](t, ctx, session, "kb_export_bundle", map[string]any{
		"category_slug": "tech",
		"format":        "markdown",
	})
	if len(exportedMD.Records) != 1 || exportedMD.Records[0].MarkdownFile == "" {
		t.Fatalf("unexpected markdown export bundle: %+v", exportedMD)
	}
	dryImport := callKBTool[core.KBImportResult](t, ctx, adminSession, "kb_import_bundle", map[string]any{
		"on_conflict": "new_code",
		"dry_run":     true,
		"items": []map[string]any{
			{"markdown_content": exportedMD.Records[0].MarkdownFile},
		},
	})
	if !dryImport.DryRun || dryImport.Created != 1 {
		t.Fatalf("unexpected dry-run import: %+v", dryImport)
	}
	applyImport := callKBTool[core.KBImportResult](t, ctx, adminSession, "kb_import_bundle", map[string]any{
		"on_conflict": "new_code",
		"dry_run":     false,
		"items": []map[string]any{
			{"markdown_content": exportedMD.Records[0].MarkdownFile},
		},
	})
	if applyImport.DryRun || applyImport.Created != 1 || applyImport.Items[0].RecordCode != "TECH-0002" {
		t.Fatalf("unexpected apply import: %+v", applyImport)
	}
}

func TestKBSecurityHardeningE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	tenantID := "test_kbsec_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	cfg := testConfig(t, tenantID)
	cfg.MemoryAPIKey = "sec-agent-key"
	cfg.AdminAPIKey = "sec-admin-key"

	application, err := app.New(ctx, cfg, app.Options{})
	if err != nil {
		t.Fatalf("app.New: %v", err)
	}
	t.Cleanup(application.Close)
	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanCancel()
		_ = store.CleanupTenantForTest(cleanCtx, application.Pool, tenantID)
	})

	srv := httptest.NewServer(application.HTTPHandler())
	t.Cleanup(srv.Close)

	adminSession := connectKBMCP(t, ctx, srv.URL+"/mcp", cfg.AdminAPIKey)
	agentSession := connectKBMCP(t, ctx, srv.URL+"/mcp", cfg.MemoryAPIKey)

	// 1. Setup categories and baseline records as admin.
	_ = callKBTool[core.KBCategory](t, ctx, adminSession, "kb_upsert_category", map[string]any{
		"slug": "sec-guarded", "code_prefix": "SECG", "name": "受控档案", "agent_write_policy": "pending_review",
	})
	_ = callKBTool[core.KBCategory](t, ctx, adminSession, "kb_upsert_category", map[string]any{
		"slug": "sec-direct", "code_prefix": "SECD", "name": "常规档案", "agent_write_policy": "direct",
	})

	peerWork := callKBTool[core.KBRecordWriteResult](t, ctx, adminSession, "kb_create_record", map[string]any{
		"category_slug": "sec-direct",
		"title":         "工作域架构清单",
		"summary":       "用于验证数字与布尔元数据过滤",
		"body_markdown": "# 工作记录\n包含关键词 TrashMarkerAlpha 供后续检索验证。\n",
		"scope_domain":  "work",
		"metadata":      map[string]any{"priority": 1, "critical": true, "env": "prod"},
	})
	lifeRec := callKBTool[core.KBRecordWriteResult](t, ctx, adminSession, "kb_create_record", map[string]any{
		"category_slug": "sec-direct",
		"title":         "私人健康档案",
		"tags":          []string{"private-only-test-tag"},
		"summary":       "私人医疗与家庭隐私记录",
		"body_markdown": "# 私人信息\n跨标签检索样例。\n",
		"scope_domain":  "personal_life",
		"related_codes": []string{peerWork.Record.RecordCode},
	})

	workTax, err := application.KB.ListTaxonomy(ctx, tenantID, 30, true)
	if err != nil {
		t.Fatal(err)
	}
	foundTag := false
	for _, tag := range workTax.TopTags {
		foundTag = foundTag || tag.Tag == "private-only-test-tag"
	}
	if !foundTag {
		t.Fatal("personal tag missing")
	}
	for _, category := range workTax.Categories {
		if category.Slug == "sec-direct" && category.RecordCount != 2 {
			t.Fatalf("work category count = %d", category.RecordCount)
		}
	}
	// 2. Agent is blocked from admin-only management & destructive tools.
	callKBToolError(t, ctx, agentSession, "kb_upsert_category", map[string]any{
		"slug": "sec-guarded", "name": "篡改策略", "agent_write_policy": "direct",
	})
	callKBToolError(t, ctx, agentSession, "kb_delete_category", map[string]any{
		"slug": "sec-guarded", "target_slug": "sec-direct",
	})
	callKBToolError(t, ctx, agentSession, "kb_delete_record", map[string]any{
		"record_code": peerWork.Record.RecordCode, "hard_delete": true,
	})
	callKBToolError(t, ctx, agentSession, "kb_import_bundle", map[string]any{
		"items": []map[string]any{{"title": "bypass", "category_slug": "sec-direct", "body_markdown": "body"}},
	})
	callKBToolError(t, ctx, agentSession, "dream_decide", map[string]any{
		"dream_run_id": uuid.NewString(), "action": "accept",
	})

	// 3. Full 8-path safety valve under pending_review category.
	stagedCreate := callKBTool[core.KBRecordWriteResult](t, ctx, agentSession, "kb_create_record", map[string]any{
		"category_slug": "sec-guarded",
		"title":         "安全阀核心手册",
		"body_markdown": "# v1\n初始受控正文。\n",
	})
	if !stagedCreate.PendingReview || stagedCreate.StagedProposalID == "" {
		t.Fatalf("expected create proposal, got %+v", stagedCreate)
	}
	callKBToolError(t, ctx, agentSession, "kb_review_proposal", map[string]any{
		"proposal_id": stagedCreate.StagedProposalID, "action": "approve",
	})
	approvedCreate := callKBTool[core.KBReviewProposalResult](t, ctx, adminSession, "kb_review_proposal", map[string]any{
		"proposal_id": stagedCreate.StagedProposalID, "action": "approve",
	})
	guardedCode := approvedCreate.Applied.Record.RecordCode

	stagedUpdate := callKBTool[core.KBRecordWriteResult](t, ctx, agentSession, "kb_update_record", map[string]any{
		"record_code": guardedCode, "body_markdown": "# v2\n更新后的受控正文。\n",
	})
	if !stagedUpdate.PendingReview || stagedUpdate.StagedProposalID == "" {
		t.Fatalf("expected update proposal, got %+v", stagedUpdate)
	}
	_ = callKBTool[core.KBReviewProposalResult](t, ctx, adminSession, "kb_review_proposal", map[string]any{
		"proposal_id": stagedUpdate.StagedProposalID, "action": "approve",
	})

	stagedRollback := callKBTool[core.KBRecordWriteResult](t, ctx, agentSession, "kb_rollback_record", map[string]any{
		"record_code": guardedCode, "target_version": 1, "reason": "agent rollback",
	})
	if !stagedRollback.PendingReview || stagedRollback.StagedProposalID == "" {
		t.Fatalf("expected rollback proposal, got %+v", stagedRollback)
	}
	afterStageRollback := callKBTool[core.KBRecordDetail](t, ctx, adminSession, "kb_get_record", map[string]any{
		"record_code": guardedCode,
	})
	if afterStageRollback.Record.CurrentVersion != 2 {
		t.Fatalf("rollback mutated version before review: %+v", afterStageRollback.Record)
	}
	approvedRollback := callKBTool[core.KBReviewProposalResult](t, ctx, adminSession, "kb_review_proposal", map[string]any{
		"proposal_id": stagedRollback.StagedProposalID, "action": "approve",
	})
	if approvedRollback.Applied == nil || approvedRollback.Applied.Record.CurrentVersion != 3 {
		t.Fatalf("expected v3 after approving rollback, got %+v", approvedRollback)
	}

	stagedLink := callKBTool[core.KBLinkResult](t, ctx, agentSession, "kb_manage_links", map[string]any{
		"action": "add", "src_code": peerWork.Record.RecordCode, "dst_code": guardedCode, "relation_type": "references",
	})
	if !stagedLink.PendingReview || stagedLink.StagedProposalID == "" {
		t.Fatalf("expected link proposal when dst category is guarded, got %+v", stagedLink)
	}
	_ = callKBTool[core.KBReviewProposalResult](t, ctx, adminSession, "kb_review_proposal", map[string]any{
		"proposal_id": stagedLink.StagedProposalID, "action": "approve",
	})
	linkedDetail := callKBTool[core.KBRecordDetail](t, ctx, adminSession, "kb_get_record", map[string]any{
		"record_code": guardedCode,
	})
	if len(linkedDetail.IncomingLinks) != 1 || linkedDetail.IncomingLinks[0].PeerRecordCode != peerWork.Record.RecordCode {
		t.Fatalf("expected approved link on %s, got %+v", guardedCode, linkedDetail.IncomingLinks)
	}

	stagedDelete := callKBTool[core.KBDeleteRecordResult](t, ctx, agentSession, "kb_delete_record", map[string]any{
		"record_code": guardedCode,
	})
	if !stagedDelete.PendingReview || stagedDelete.StagedProposalID == "" {
		t.Fatalf("expected soft delete proposal, got %+v", stagedDelete)
	}
	_ = callKBTool[core.KBReviewProposalResult](t, ctx, adminSession, "kb_review_proposal", map[string]any{
		"proposal_id": stagedDelete.StagedProposalID, "action": "approve",
	})

	// Agent cannot restore from trash in guarded category; admin can.
	callKBToolError(t, ctx, agentSession, "kb_restore_record", map[string]any{
		"record_code": guardedCode,
	})
	restored := callKBTool[core.KBRecord](t, ctx, adminSession, "kb_restore_record", map[string]any{
		"record_code": guardedCode,
	})
	if restored.DeletedAt != nil {
		t.Fatalf("expected admin restore to clear deleted_at, got %+v", restored)
	}

	// 4. Tenant lock for agent HTTP MCP.
	crossCreate := callKBTool[core.KBRecordWriteResult](t, ctx, agentSession, "kb_create_record", map[string]any{
		"tenant_id": "other-tenant-attack", "category_slug": "sec-direct",
		"title": "租户锁定验证", "body_markdown": "body",
	})
	if crossCreate.Record.TenantID != tenantID {
		t.Fatalf("agent tenant override was not locked: got %q want %q", crossCreate.Record.TenantID, tenantID)
	}

	// 5. Read-path cross-tag reads and incognito isolation.
	stagedLifeUpdate := callKBTool[core.KBRecordWriteResult](t, ctx, adminSession, "kb_update_record", map[string]any{
		"record_code": lifeRec.Record.RecordCode, "summary": "更新私人摘要",
	})
	_ = stagedLifeUpdate
	// Stage a personal_life proposal via guarded move so kb_list_proposals sees a personal_life proposal too.
	moveToGuarded := "sec-guarded"
	stagedLifeProposal, err := application.KB.UpdateRecord(ctx, core.KBUpdateRecordInput{
		TenantID: tenantID, RecordCode: lifeRec.Record.RecordCode,
		CategorySlug: &moveToGuarded, TrustTier: core.TrustAssistantDerived,
	})
	if err != nil || !stagedLifeProposal.PendingReview {
		t.Fatalf("failed staging personal_life move proposal: %v %+v", err, stagedLifeProposal)
	}

	// Stage a link proposal from a work record (src) to a personal_life record (dst) via guarded category move,
	// or directly move peerWork to sec-guarded and link peerWork -> lifeRec so TargetRecordCode is peerWork!
	moveWorkGuarded := "sec-guarded"
	stagedWorkMove, err := application.KB.UpdateRecord(ctx, core.KBUpdateRecordInput{
		TenantID: tenantID, RecordCode: peerWork.Record.RecordCode,
		CategorySlug: &moveWorkGuarded, TrustTier: core.TrustUserExplicit,
	})
	if err != nil || stagedWorkMove.PendingReview {
		t.Fatalf("expected admin move of peerWork to guarded category, got err=%v %+v", err, stagedWorkMove)
	}
	stagedCrossLink, err := application.KB.ManageLink(ctx, core.KBLinkInput{
		TenantID: tenantID, Action: "add", SrcCode: peerWork.Record.RecordCode, DstCode: lifeRec.Record.RecordCode,
		RelationType: "references", TrustTier: core.TrustAssistantDerived,
	})
	if err != nil || !stagedCrossLink.PendingReview {
		t.Fatalf("expected pending link proposal from guarded work to personal_life: err=%v %+v", err, stagedCrossLink)
	}

	callKBToolError(t, ctx, agentSession, "kb_get_record", map[string]any{
		"record_code": lifeRec.Record.RecordCode, "mode": "incognito",
	})
	callKBToolError(t, ctx, agentSession, "kb_record_history", map[string]any{
		"record_code": lifeRec.Record.RecordCode, "mode": "incognito",
	})
	callKBToolError(t, ctx, agentSession, "kb_export_bundle", map[string]any{
		"active_mode": "incognito",
	})

	callKBTool[core.KBRecordDetail](t, ctx, agentSession, "kb_get_record", map[string]any{
		"record_code": lifeRec.Record.RecordCode, "mode": "work_engineering", "has_work_tools": true,
	})
	callKBTool[core.KBRecordHistoryResult](t, ctx, agentSession, "kb_record_history", map[string]any{
		"record_code": lifeRec.Record.RecordCode, "has_work_tools": true,
	})
	workDetail := callKBTool[core.KBRecordDetail](t, ctx, agentSession, "kb_get_record", map[string]any{
		"record_code": peerWork.Record.RecordCode, "mode": "work_engineering", "has_work_tools": true,
	})
	linked := false
	for _, link := range workDetail.IncomingLinks {
		linked = linked || link.PeerRecordCode == lifeRec.Record.RecordCode
	}
	if !linked {
		t.Fatal("missing cross-tag link")
	}
	workExport := callKBTool[core.KBExportBundle](t, ctx, agentSession, "kb_export_bundle", map[string]any{
		"active_mode": "work_engineering", "has_work_tools": true,
	})
	exported := false
	for _, rec := range workExport.Records {
		exported = exported || rec.Record.RecordCode == lifeRec.Record.RecordCode
	}
	if !exported {
		t.Fatal("missing personal record in export")
	}
	workProposals := callKBTool[core.KBListProposalsResult](t, ctx, agentSession, "kb_list_proposals", map[string]any{
		"status": "pending", "active_mode": "work_engineering", "has_work_tools": true,
	})
	var life, link bool
	for _, prop := range workProposals.Proposals {
		life = life || prop.ProposalID == stagedLifeProposal.StagedProposalID
		link = link || prop.ProposalID == stagedCrossLink.StagedProposalID
	}
	if !life || !link {
		t.Fatal("missing cross-tag proposals")
	}
	// Restore peerWork back to sec-direct before section 6 runs.
	moveWorkDirect := "sec-direct"
	if _, err := application.KB.UpdateRecord(ctx, core.KBUpdateRecordInput{
		TenantID: tenantID, RecordCode: peerWork.Record.RecordCode,
		CategorySlug: &moveWorkDirect, TrustTier: core.TrustUserExplicit,
	}); err != nil {
		t.Fatalf("restore peerWork category: %v", err)
	}
	incognitoProposals := callKBTool[core.KBListProposalsResult](t, ctx, agentSession, "kb_list_proposals", map[string]any{
		"status": "pending", "active_mode": "incognito",
	})
	if len(incognitoProposals.Proposals) != 0 {
		t.Fatalf("incognito proposals must be empty, got %+v", incognitoProposals.Proposals)
	}

	// 6. P2 scalar metadata filter consistency, lexical trash search, and bounded graph neighborhood.
	for _, mode := range []string{"", "lexical", "exact_code"} {
		args := map[string]any{
			"metadata_filters": map[string]string{"priority": "1", "critical": "true"},
		}
		switch mode {
		case "":
			args["query"] = ""
		case "lexical":
			args["query"] = "TrashMarkerAlpha"
			args["search_mode"] = "lexical"
		case "exact_code":
			args["query"] = peerWork.Record.RecordCode
			args["search_mode"] = "exact_code"
		}
		hit := callKBTool[core.KBSearchResult](t, ctx, agentSession, "kb_search", args)
		if hit.TotalCount != 1 || hit.Items[0].Record.RecordCode != peerWork.Record.RecordCode || !hit.TotalIsExact || hit.HasMore {
			t.Fatalf("metadata scalar filter mismatch (mode=%q): %+v", mode, hit)
		}
	}

	_ = callKBTool[core.KBDeleteRecordResult](t, ctx, agentSession, "kb_delete_record", map[string]any{
		"record_code": peerWork.Record.RecordCode,
	})
	trashLex := callKBTool[core.KBSearchResult](t, ctx, agentSession, "kb_search", map[string]any{
		"query": "TrashMarkerAlpha", "search_mode": "lexical", "deleted_mode": "only_deleted",
	})
	if trashLex.TotalCount != 1 || trashLex.Items[0].Record.RecordCode != peerWork.Record.RecordCode {
		t.Fatalf("expected lexical search in trash to match deleted record, got %+v", trashLex)
	}

	graph := callKBTool[core.KBGraphResult](t, ctx, agentSession, "kb_link_graph", map[string]any{
		"center_code": guardedCode, "max_nodes": 10,
	})
	if len(graph.Nodes) != 1 || graph.Nodes[0].RecordCode != guardedCode {
		t.Fatalf("expected only active node %s in graph after soft delete of peer, got %+v", guardedCode, graph)
	}
}
