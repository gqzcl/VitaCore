package memory

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func TestAdminModelHistory(t *testing.T) {
	pool, svc, tenant := integrationMemory(t)
	ctx := t.Context()
	var id uuid.UUID
	err := pool.QueryRow(ctx, `INSERT INTO mental_models(tenant_id,scope_domain,topic_slug,title,markdown_content)
 VALUES($1,'personal_life','sample','旧标题',E'# 旧标题\n正文') RETURNING model_page_id`, tenant).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	visible := []string{"personal_life"}
	title := "新标题"
	pin := true
	edit := ModelEdit{ID: id, Version: 1, Title: &title, Pinned: &pin}
	if err := svc.EditAdminModel(ctx, tenant, []string{"work"}, edit); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatal("scope escape", err)
	}
	if err := svc.EditAdminModel(ctx, tenant+"x", visible, edit); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatal("tenant escape", err)
	}
	if err := svc.EditAdminModel(ctx, tenant, visible, edit); err != nil {
		t.Fatal(err)
	}
	if err := svc.EditAdminModel(ctx, tenant, visible, edit); !errors.Is(err, ErrMemoryChanged) {
		t.Fatal("stale write accepted", err)
	}
	pages, err := svc.AdminModels(ctx, tenant, visible, nil)
	if err != nil || len(pages) != 1 {
		t.Fatal(err, pages)
	}
	page := pages[0]
	var old []AdminModel
	if json.Unmarshal(page.History, &old) != nil || len(old) != 1 || old[0].Title != "旧标题" || page.VersionNo != 2 || !page.Pinned || page.MarkdownContent != "# 新标题\n正文" {
		t.Fatal(page)
	}
	pages, err = svc.AdminModels(ctx, tenant, []string{"work"}, nil)
	if err != nil || len(pages) != 0 {
		t.Fatal("visible outside scope", err)
	}
	if _, err := pool.Exec(ctx, "DELETE FROM mental_models WHERE model_page_id=$1", id); err != nil {
		t.Fatal(err)
	}
	var remains bool
	if err := pool.QueryRow(ctx, "SELECT EXISTS(SELECT FROM mental_model_versions WHERE model_page_id=$1)", id).Scan(&remains); err != nil || remains {
		t.Fatal("orphan revision", err)
	}
}
