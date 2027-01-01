package e2e_test

import (
	"encoding/json"
	"github.com/vitacore/vitacore/internal/library"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLibraryMCP(t *testing.T) {
	a, tenant := setupIsolatedApp(t)
	srv := httptest.NewServer(a.HTTPHandler())
	defer srv.Close()
	ctx := t.Context()
	agent := connectKBMCP(t, ctx, srv.URL+"/mcp", a.Cfg.MemoryAPIKey)
	admin := connectKBMCP(t, ctx, srv.URL+"/mcp", a.Cfg.AdminAPIKey)
	type obj = map[string]any
	write := func(args obj) obj { return callKBTool[obj](t, ctx, agent, "library_write", args) }
	read := func(args obj) obj { return callKBTool[obj](t, ctx, admin, "library_read", args) }
	file := obj{"path": "folder/SKILL.md", "content": "示例资料🔖abc"}
	receipt := write(obj{"action": "save", "patch": obj{"title": "测试收藏100%", "tags": []string{"工具"}, "collections": []string{"专题"}, "notes": "保留备注", "path": "folder", "repository": "https://example.org/repo"}, "files": []any{file}})
	code := receipt["code"].(string)
	if !strings.HasPrefix(code, "LIB-") {
		t.Fatal(receipt)
	}
	found := read(obj{"action": "search", "query": "收藏100%", "tag": "工具", "collection": "专题"})
	if len(found["items"].([]any)) != 1 {
		t.Fatal(found)
	}
	if len(read(obj{"action": "collections"})["collections"].([]any)) != 1 {
		t.Fatal("collection")
	}
	if _, err := (library.Store{Pool: a.Pool, Tenant: tenant + "other"}).Read(ctx, library.Query{Action: "get", Code: code}); err == nil {
		t.Fatal("tenant leak")
	}
	patch := obj{"action": "update", "code": code, "expected_version": 1, "patch": obj{"summary": "正式摘要", "processing_status": "organized"}}
	write(patch)
	callKBToolError(t, ctx, agent, "library_write", patch)
	callKBToolError(t, ctx, agent, "library_write", obj{"action": "snapshot", "code": code, "expected_version": 2, "files": []any{obj{"path": "../bad", "content": "oops"}}})
	got := read(obj{"action": "get", "code": code})["data"].(obj)
	if got["notes"] != "保留备注" || got["summary"] != "正式摘要" {
		t.Fatal(got)
	}
	write(obj{"action": "snapshot", "code": code, "expected_version": 2, "files": []any{file, obj{"path": "copy", "content": file["content"]}}})
	var n int
	if err := a.Pool.QueryRow(ctx, "SELECT count(*) FROM library_blobs WHERE tenant_id=$1", tenant).Scan(&n); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	write(obj{"action": "trash", "code": code, "expected_version": 3})
	if len(read(obj{"action": "list"})["items"].([]any)) != 0 {
		t.Fatal("trash leak")
	}
	write(obj{"action": "restore", "code": code, "expected_version": 4, "target_version": 1})
	if len(read(obj{"action": "history", "code": code})["history"].([]any)) != 5 {
		t.Fatal("history")
	}
	if len(read(obj{"action": "files", "code": code})["files"].([]any)) != 1 {
		t.Fatal("manifest not restored")
	}
	chunk := read(obj{"action": "read_file", "code": code, "path": file["path"], "offset": 4, "limit": 1})
	if chunk["content"] != "🔖" || chunk["more"] != true {
		t.Fatal(chunk)
	}
	boot := callKBTool[obj](t, ctx, agent, "bootstrap_session", obj{})
	b, _ := json.Marshal(boot)
	if strings.Contains(string(b), "测试收藏100%") || !strings.Contains(string(b), "library_read") {
		t.Fatal("unexpected library bootstrap")
	}
	for _, table := range []string{"memory_jobs", "conversation_turns", "kb_records"} {
		if err := a.Pool.QueryRow(ctx, "SELECT count(*) FROM "+table+" WHERE tenant_id=$1", tenant).Scan(&n); err != nil || n != 0 {
			t.Fatal(table, n, err)
		}
	}
}
