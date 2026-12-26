package e2e_test

import (
	"net/http/httptest"
	"testing"

	"github.com/vitacore/vitacore/internal/core"
)

func TestAgentArchiveWorkflow(t *testing.T) {
	application, tenant := setupIsolatedApp(t)
	srv := httptest.NewServer(application.HTTPHandler())
	t.Cleanup(srv.Close)
	ctx := t.Context()
	agent := connectKBMCP(t, ctx, srv.URL+"/mcp?mode=work_engineering", "")
	action := func(name string, params map[string]any) map[string]any {
		return map[string]any{"action": name, "params": params}
	}
	tax := callKBTool[core.KBTaxonomyResult](t, ctx, agent, "vitacore_read", action("kb_list_categories", map[string]any{}))
	if len(tax.Categories) == 0 {
		t.Fatal("missing taxonomy")
	}
	draft := action("kb_create_record", map[string]any{"category_slug": "tech", "title": "Agent 工作流验收", "body_markdown": "保留测试证据与验收范围。", "scope_domain": "work"})
	guide := callKBTool[struct {
		Checked bool
		Tool    string
	}](t, ctx, agent, "vitacore_guide", draft)
	if !guide.Checked || guide.Tool != "vitacore_write" {
		t.Fatalf("bad preview: %+v", guide)
	}
	var count int
	if err := application.Pool.QueryRow(ctx, "SELECT count(*) FROM kb_records WHERE tenant_id=$1", tenant).Scan(&count); err != nil || count != 0 {
		t.Fatalf("preview wrote records: %d (%v)", count, err)
	}
	created := callKBTool[core.KBRecordWriteResult](t, ctx, agent, guide.Tool, draft)
	code := created.Record.RecordCode
	if code == "" || created.Record.CurrentVersion != 1 || created.Record.SourceTrustTier != string(core.TrustAssistantDerived) {
		t.Fatalf("bad receipt: %+v", created)
	}
	read := func() core.KBRecordDetail {
		return callKBTool[core.KBRecordDetail](t, ctx, agent, "kb_get_record", map[string]any{"record_code": code})
	}
	rev := read().Record.CurrentVersion
	change := action("kb_update_record", map[string]any{"record_code": code, "expected_version": rev, "summary": "验收完成"})
	updated := callKBTool[core.KBRecordWriteResult](t, ctx, agent, guide.Tool, change)
	if updated.Record.CurrentVersion != 2 {
		t.Fatal("update did not advance version")
	}
	callKBToolError(t, ctx, agent, guide.Tool, change)
	callKBToolError(t, ctx, agent, guide.Tool, action("kb_update_record", map[string]any{"record_code": code, "summary": "stale"}))
	personal := callKBTool[core.KBRecordWriteResult](t, ctx, agent, guide.Tool, action("kb_create_record", map[string]any{"category_slug": "notes", "title": "private", "body_markdown": "private", "scope_domain": "personal_life"}))
	if personal.Record.ScopeDomain != "personal_life" {
		t.Fatal(personal)
	}
	callKBTool[core.KBAppendEntryResult](t, ctx, agent, guide.Tool, action("kb_append_entry", map[string]any{"record_code": code, "entry_text": "已验证写入和冲突处理。"}))
	detail := read()
	if detail.Record.Summary != "验收完成" || len(detail.Entries) != 1 {
		t.Fatalf("changes not retained: %+v", detail)
	}
	deleted := callKBTool[core.KBDeleteRecordResult](t, ctx, agent, "vitacore_manage", action("kb_delete_record", map[string]any{"record_code": code}))
	if deleted.HardDelete || deleted.DeletedAt == nil {
		t.Fatalf("expected trash, got %+v", deleted)
	}
	callKBTool[core.KBRecord](t, ctx, agent, "vitacore_manage", action("kb_restore_record", map[string]any{"record_code": code}))
	if read().Record.RecordCode != code {
		t.Fatal("restore lost code")
	}
}
