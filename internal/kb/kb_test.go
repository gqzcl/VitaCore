package kb

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/memory"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

func TestUnifiedDiff(t *testing.T) {
	from := core.KBRecordVersion{
		VersionNo:    1,
		CategorySlug: "tech",
		Title:        "PG18 索引笔记",
		Status:       "draft",
		ScopeDomain:  "knowledge",
		Tags:         []string{"pg18"},
		Summary:      "初始摘要",
		Metadata:     json.RawMessage(`{"env":"dev"}`),
		BodyMarkdown: "# 标题\n第一行\n第二行\n第三行\n",
	}
	to := core.KBRecordVersion{
		VersionNo:    2,
		CategorySlug: "tech",
		Title:        "PG18 索引笔记（修订）",
		Status:       "active",
		ScopeDomain:  "knowledge",
		Tags:         []string{"pg18", "vector"},
		Summary:      "更新摘要",
		Metadata:     json.RawMessage(`{"env":"prod"}`),
		BodyMarkdown: "# 标题\n第一行\n第二行（已更新）\n第三行\n第四行\n",
	}

	diff := UnifiedDiff("TECH-0001@v1", "TECH-0001@v2", formatVersionSnapshot(from), formatVersionSnapshot(to))
	for _, want := range []string{
		"--- TECH-0001@v1",
		"+++ TECH-0001@v2",
		"-Title: PG18 索引笔记",
		"+Title: PG18 索引笔记（修订）",
		"-Status: draft",
		"+Status: active",
		"-第二行",
		"+第二行（已更新）",
		"+第四行",
	} {
		if !strings.Contains(diff, want) {
			t.Fatalf("diff missing %q:\n%s", want, diff)
		}
	}

	if same := UnifiedDiff("a", "b", "hello\n", "hello\n"); same != "" {
		t.Fatalf("expected empty diff for identical inputs, got %q", same)
	}
}

func TestNormalizeTagsAndMetadata(t *testing.T) {
	d := memory.Defense{}
	tags, red := normalizeTags(d, []string{" PG18 ", "pg18", "", "  Vector ", "sk-1234567890abcdef123456"})
	if red != 1 {
		t.Fatalf("expected 1 redacted secret in tags, got %d", red)
	}
	wantTags := []string{"pg18", "vector", "[redacted_secret]"}
	if !slices.Equal(tags, wantTags) {
		t.Fatalf("tags = %v, want %v", tags, wantTags)
	}

	raw := json.RawMessage(`{"owner":"alice","api_token":"sk-1234567890abcdef123456","nested":["ok","ghp_abcdefghijklmnopqrstuv"]}`)
	cleaned, metaRed, err := cleanMetadataJSON(d, raw)
	if err != nil {
		t.Fatalf("cleanMetadataJSON failed: %v", err)
	}
	if metaRed != 2 {
		t.Fatalf("expected 2 redacted secrets in metadata, got %d (%s)", metaRed, string(cleaned))
	}
	if strings.Contains(string(cleaned), "sk-123456") || strings.Contains(string(cleaned), "ghp_") {
		t.Fatalf("secret leaked in cleaned metadata: %s", string(cleaned))
	}
	if _, _, err := cleanMetadataJSON(d, json.RawMessage(`["not","an","object"]`)); err == nil {
		t.Fatal("expected error for non-object JSON metadata")
	}
}

func TestMatchesRecordFiltersAndSnippet(t *testing.T) {
	now := time.Now().UTC()
	rec := core.KBRecord{
		RecordCode:   "TECH-0001",
		CategorySlug: "tech",
		Title:        "QuantumMesh 协议手册",
		Summary:      "",
		BodyMarkdown: "在边缘节点部署时，需要使用 QuantumMesh 协议保证亚毫秒同步。",
		Tags:         []string{"network", "quantummesh"},
		Status:       "active",
		ScopeDomain:  "personal_life",
		UpdatedAt:    now,
	}

	if matchesRecordFilters(rec, "", "", "", []string{"personal_life"}, nil, nil, nil) {
		t.Fatal("expected personal_life to be excluded by excludeScopes")
	}
	if !matchesRecordFilters(rec, "tech", "active", "personal_life", nil, []string{"network"}, nil, nil) {
		t.Fatal("expected filter match")
	}
	if matchesRecordFilters(rec, "tech", "active", "", nil, []string{"missing"}, nil, nil) {
		t.Fatal("expected tag filter mismatch")
	}

	snippet := buildSnippet(rec, "QuantumMesh")
	if !strings.Contains(snippet, "QuantumMesh") {
		t.Fatalf("expected snippet to include query term, got %q", snippet)
	}
}

func TestSearchProgressiveDisclosure(t *testing.T) {
	record := core.KBRecord{
		RecordCode: "TECH-0001", Summary: "Summary for browse.",
		BodyMarkdown: strings.Repeat("织", 210) + " QuantumMesh 与边缘节点 " + strings.Repeat("尾", 210),
	}
	for _, source := range []string{"browse", "code_exact", "hybrid", "lexical", "semantic"} {
		t.Run(source, func(t *testing.T) {
			query, wantSnippet := "QuantumMesh", "QuantumMesh"
			if source == "browse" {
				query, wantSnippet = "", record.Summary
			}
			card := makeSearchHit(record, 1, source, query, false)
			full := makeSearchHit(record, 1, source, query, true)
			if card.Record.BodyMarkdown != "" || full.Record.BodyMarkdown != record.BodyMarkdown {
				t.Fatalf("body disclosure mismatch for %s", source)
			}
			if !strings.Contains(card.Snippet, wantSnippet) || card.Snippet != full.Snippet {
				t.Fatalf("snippet lost after stripping the body: %q", card.Snippet)
			}
			encoded, err := json.Marshal(card)
			if err != nil || strings.Contains(string(encoded), "body_markdown") {
				t.Fatalf("lightweight card contains body_markdown: %s (%v)", encoded, err)
			}
		})
	}
}

func TestExtractQueryTerms(t *testing.T) {
	query := "  PG18, 向量检索; a/b / Foo_Bar / PG18  "
	want := []string{"pg18, 向量检索; a/b / foo_bar / pg18", "pg18", "向量检索", "foo_bar"}
	if got := extractQueryTerms(query); !slices.Equal(got, want) {
		t.Fatalf("terms = %q, want %q", got, want)
	}
	if got := extractQueryTerms(" \t "); len(got) != 0 {
		t.Fatalf("blank query produced terms: %q", got)
	}
	// Unicode lowercasing can change bytes without changing rune positions.
	record := core.KBRecord{BodyMarkdown: strings.Repeat("İ", 250) + " Match " + strings.Repeat("尾", 250)}
	if got := buildSnippet(record, "match"); !strings.Contains(got, "Match") {
		t.Fatalf("snippet missed the matching word: %q", got)
	}
}

func TestFieldSchemaValidation(t *testing.T) {
	svc := NewService(nil, nil, "unit")
	valid := []core.KBFieldSchema{
		{Key: "组件", Type: "text", Label: "组件"},
		{Key: "severity", Type: "enum", Options: []string{"P0", "P1"}, Required: true},
		{Key: "repo_url", Type: "url"}, {Key: "published-on", Type: "date"}, {Key: "count2", Type: "number"},
	}
	params, err := svc.categoryParams(core.KBCategoryUpsertInput{Slug: "tech", Name: "Technical", FieldSchema: valid})
	if err != nil || params.AgentWritePolicy != core.KBPolicyDirect {
		t.Fatalf("category params: %+v (%v)", params, err)
	}
	row, err := toCoreCategory(sqlcgen.KbCategory{Slug: "tech", FieldSchema: params.FieldSchema}, 3)
	if err != nil || !reflect.DeepEqual(row.FieldSchema, valid) || row.RecordCount != 3 || row.AgentWritePolicy != core.KBPolicyDirect {
		t.Fatalf("category round trip: %+v (%v)", row, err)
	}
	empty, err := marshalFieldSchema(nil)
	if err != nil || string(empty) != "[]" {
		t.Fatalf("empty field_schema = %s (%v)", empty, err)
	}
	for _, fields := range [][]core.KBFieldSchema{
		{{Key: "", Type: "text"}},
		{{Key: "bad\x00key", Type: "text"}},
		{{Key: "color", Type: "unsupported"}},
		{{Key: " count ", Type: "text"}, {Key: "count", Type: "number"}},
	} {
		if _, err := marshalFieldSchema(fields); err == nil {
			t.Fatalf("accepted invalid field_schema %+v", fields)
		}
	}
	if _, err := svc.categoryParams(core.KBCategoryUpsertInput{
		Slug: "tech", Name: "Technical", AgentWritePolicy: "unknown",
	}); err == nil {
		t.Fatal("accepted unknown write policy")
	}
	if !needsReview(core.KBPolicyPendingReview, "") ||
		!needsReview(core.KBPolicyPendingReview, core.TrustAssistantDerived) ||
		needsReview(core.KBPolicyPendingReview, core.TrustUserExplicit) ||
		needsReview(core.KBPolicyDirect, core.TrustAssistantDerived) {
		t.Fatal("write policy did not enforce the explicit trust tier")
	}
}

func TestParseMarkdownFrontmatter(t *testing.T) {
	document := "\ufeff---\r\nrecord_code: TECH-0001\r\ncategory_slug: tech\r\n" +
		"title: 'YAML: 标题'\r\nsummary: >-\r\n  two\r\n  lines\r\n" +
		"status: draft\r\nscope_domain: knowledge\r\ntags: [one, two]\r\n" +
		"metadata:\r\n  env: dev\r\n  fields: [1, true]\r\nrelated_codes: [NOTE-0002]\r\n---\r\n" +
		"# Body\r\n\r\n---\r\nText after a Markdown separator.\r\n"
	item, err := parseMarkdownItem(core.KBImportItemInput{MarkdownContent: document, Title: "Explicit title"})
	if err != nil {
		t.Fatal(err)
	}
	if item.Title != "Explicit title" || item.RecordCode != "TECH-0001" || item.CategorySlug != "tech" ||
		item.Summary != "two lines" || item.Status != "draft" || item.ScopeDomain != "knowledge" ||
		!slices.Equal(item.Tags, []string{"one", "two"}) || !slices.Equal(item.RelatedCodes, []string{"NOTE-0002"}) ||
		string(item.Metadata) != `{"env":"dev","fields":[1,true]}` ||
		item.BodyMarkdown != "# Body\r\n\r\n---\r\nText after a Markdown separator.\r\n" {
		t.Fatalf("parsed fields: %+v", item)
	}
	for _, malformed := range []string{
		"---\ntitle: no closing delimiter\n",
		"---\ntitle: [\n---\nbody",
		"---\nmetadata: [one, two]\n---\nbody",
	} {
		if _, err := parseMarkdownItem(core.KBImportItemInput{MarkdownContent: malformed}); err == nil {
			t.Fatalf("accepted malformed frontmatter %q", malformed)
		}
	}
	plain, err := parseMarkdownItem(core.KBImportItemInput{Title: "Explicit", MarkdownContent: "# Plain\n"})
	if err != nil || plain.BodyMarkdown != "# Plain\n" {
		t.Fatalf("plain Markdown body: %+v (%v)", plain, err)
	}
}

func TestRenderMarkdownExport(t *testing.T) {
	record := core.KBRecord{
		RecordCode: "TECH-0001", CategorySlug: "tech", Title: "设计: #1",
		Summary: "first line\nsecond line", Status: core.KBStatusActive, ScopeDomain: "knowledge",
		Tags: []string{"vector", "中文"}, Metadata: json.RawMessage(`{"description":"a: # b","count":123456789012345678901}`),
		BodyMarkdown: "# Title\n\nBody with delimiter\n---\n",
	}
	file, err := renderMarkdownFile(record, []core.KBRecordLink{
		{PeerRecordCode: "NOTE-0001"}, {PeerRecordCode: "NOTE-0001"}, {PeerRecordCode: "SOP-0001"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"---\nrecord_code: TECH-0001\ncategory_slug: tech\n", "related_codes:\n",
		"metadata: " + string(record.Metadata) + "\n", "\n---\n" + record.BodyMarkdown,
	} {
		if !strings.Contains(file, want) {
			t.Fatalf("Markdown export missing %q:\n%s", want, file)
		}
	}
	imported, err := parseMarkdownItem(core.KBImportItemInput{MarkdownContent: file})
	if err != nil {
		t.Fatal(err)
	}
	if imported.RecordCode != record.RecordCode || imported.CategorySlug != record.CategorySlug ||
		imported.Title != record.Title || imported.Summary != record.Summary || imported.Status != record.Status ||
		imported.ScopeDomain != record.ScopeDomain || !slices.Equal(imported.Tags, record.Tags) ||
		!slices.Equal(imported.RelatedCodes, []string{"NOTE-0001", "SOP-0001"}) ||
		string(imported.Metadata) != string(record.Metadata) || imported.BodyMarkdown != record.BodyMarkdown {
		t.Fatalf("export did not round-trip: %+v", imported)
	}
	metadata, _, err := cleanMetadataJSON(memory.Defense{}, imported.Metadata)
	if err != nil || !strings.Contains(string(metadata), "123456789012345678901") {
		t.Fatalf("metadata number lost precision: %s (%v)", metadata, err)
	}
}

func TestSearchMetadataAndDeletedModes(t *testing.T) {
	record := core.KBRecord{Metadata: json.RawMessage(`{"env":"prod","count":2,"ratio":2.5,"exponent":1e3,"enabled":true,"empty":null,"nested":{"x":1},"items":[1]}`)}
	for _, filter := range []map[string]string{{"env": "prod"}, {"count": "2"}, {"ratio": "2.5"}, {"exponent": "1000"}, {"enabled": "true"}} {
		if !matchesMetadataFilters(record.Metadata, filter) {
			t.Fatalf("expected scalar metadata filter to match: %#v", filter)
		}
	}
	for _, filter := range []map[string]string{{"env": "stage"}, {"empty": ""}, {"nested": "[object Object]"}, {"items": "1"}, {"count": "2.0"}} {
		if matchesMetadataFilters(record.Metadata, filter) {
			t.Fatalf("unexpected metadata match: %#v", filter)
		}
	}
	if !matchesDeletedMode(record, core.KBDeletedModeActive) || matchesDeletedMode(record, core.KBDeletedModeOnlyDeleted) {
		t.Fatal("active record in wrong deleted mode")
	}
	now := time.Now()
	record.DeletedAt = &now
	if matchesDeletedMode(record, core.KBDeletedModeActive) ||
		!matchesDeletedMode(record, core.KBDeletedModeOnlyDeleted) || !matchesDeletedMode(record, core.KBDeletedModeAll) {
		t.Fatal("soft-deleted record in wrong deleted mode")
	}
}

func TestRequireHumanAdmin(t *testing.T) {
	if err := requireHumanAdmin(core.TrustUserExplicit); err != nil {
		t.Fatalf("explicit human tier rejected: %v", err)
	}
	for _, tier := range []core.TrustTier{"", core.TrustUserImplicit, core.TrustAssistantDerived, core.TrustExternalUntrusted, core.TrustSystemRuntime} {
		if err := requireHumanAdmin(tier); !errors.Is(err, ErrAdminRequired) {
			t.Errorf("tier %q error = %v", tier, err)
		}
	}
}

func TestKBModeGuards(t *testing.T) {
	ctx := context.Background()
	svc := NewService(nil, nil, "tenant")
	if _, err := svc.GetRecord(ctx, core.KBGetRecordRequest{Ref: "TECH-0001", ActiveMode: core.ModeIncognito}); !errors.Is(err, ErrIncognitoBlocked) {
		t.Errorf("GetRecord incognito error = %v", err)
	}
	if _, err := svc.ExportBundle(ctx, core.KBExportRequest{ActiveMode: core.ModeIncognito}); !errors.Is(err, ErrIncognitoBlocked) {
		t.Errorf("ExportBundle incognito error = %v", err)
	}
	if _, err := svc.RecordHistory(ctx, core.KBRecordHistoryRequest{RecordCode: "TECH-0001", ActiveMode: core.ModeIncognito}); !errors.Is(err, ErrIncognitoBlocked) {
		t.Errorf("RecordHistory incognito error = %v", err)
	}
	if got := excludedKBScopes(core.ModeWorkEngineering, false); !slices.Equal(got, []string{"personal_life"}) {
		t.Errorf("work-mode excluded scopes = %v", got)
	}
	if got := excludedKBScopes(core.ModeCasualChat, true); !slices.Equal(got, []string{"personal_life"}) {
		t.Errorf("work-tools excluded scopes = %v", got)
	}
	if err := scopeAccessError(core.ModeWorkAnalysis, false, "personal_life"); !errors.Is(err, ErrScopeRestricted) {
		t.Errorf("work-mode scope error = %v", err)
	}
	if err := scopeAccessError(core.ModeCasualChat, false, "personal_life"); err != nil {
		t.Errorf("normal-mode scope error = %v", err)
	}
}

func TestSearchPaginationMetadata(t *testing.T) {
	hits := make([]core.KBSearchHit, 3)
	res := core.KBSearchResult{Items: []core.KBSearchHit{hits[0], hits[1]}}
	res.TotalCount = 3
	setBrowsePagination(&res, 0)
	if !res.TotalIsExact || !res.HasMore {
		t.Fatalf("browse pagination = exact:%v hasMore:%v", res.TotalIsExact, res.HasMore)
	}
	setCandidateSearchPage(&res, hits, 0, 2, true)
	if !res.TotalIsExact || !res.HasMore || len(res.Items) != 2 || res.TotalCount != 3 {
		t.Fatalf("exact candidate pagination = %+v", res)
	}
	setCandidateSearchPage(&res, hits, 3, 2, false)
	if res.TotalIsExact || !res.HasMore || len(res.Items) != 0 {
		t.Fatalf("truncated candidate pagination = %+v", res)
	}
	setCandidateSearchPage(&res, hits, 3, 2, true)
	if !res.TotalIsExact || res.HasMore || len(res.Items) != 0 {
		t.Fatalf("exhausted candidate pagination = %+v", res)
	}
}
