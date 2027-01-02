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
	found := read(obj{"action": "search", "kind": "other", "query": "收藏100%", "tag": "工具", "collection": "专题"})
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
	if got["kind"] != "other" || got["notes"] != "保留备注" || got["summary"] != "正式摘要" {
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

func TestLibraryRetiredKinds(t *testing.T) {
	a, tenant := setupIsolatedApp(t)
	ctx := t.Context()
	store := library.Store{Pool: a.Pool, Tenant: tenant, Editor: "test"}
	for _, kind := range []string{"link", "script"} {
		item, err := store.Write(ctx, library.Write{Action: "save", Patch: library.Object{"url": "https://example.org/" + kind, "kind": kind}})
		if err != nil {
			t.Fatal(err)
		}
		var saved string
		if err = a.Pool.QueryRow(ctx, "SELECT data->>'kind' FROM library_items WHERE tenant_id=$1 AND code=$2", tenant, item["code"]).Scan(&saved); err != nil || saved != "other" {
			t.Fatal(saved, err)
		}
	}

	// Seed a pre-upgrade item and its immutable first version.
	var code string
	err := a.Pool.QueryRow(ctx, `WITH old AS (
 INSERT INTO library_items(tenant_id,data,search_text,editor)
 VALUES ($1,'{"kind":"script","title":"旧脚本","tags":["旧版"]}', '旧脚本','test') RETURNING *
 ), saved AS (
 INSERT INTO library_versions(item_id,version,data,manifest,trashed,editor,updated_at)
 SELECT id,version,data,manifest,trashed,editor,updated_at FROM old
 ) SELECT code FROM old`, tenant).Scan(&code)
	if err != nil {
		t.Fatal(err)
	}
	list, err := store.Read(ctx, library.Query{Action: "list", Kind: "other", Tag: "旧版"})
	if err != nil || len(list["items"].([]library.Object)) != 1 {
		t.Fatal(list, err)
	}
	get, err := store.Read(ctx, library.Query{Action: "get", Code: code})
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range []library.Object{get, list["items"].([]library.Object)[0]} {
		var data library.Object
		if err := json.Unmarshal(row["data"].(json.RawMessage), &data); err != nil || data["kind"] != "other" || data["title"] != "旧脚本" {
			t.Fatal(data, err)
		}
	}
}
