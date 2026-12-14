package memory

import (
	"context"
	"testing"
	"time"

	"github.com/vitacore/vitacore/internal/core"
)

func TestMemoryDBTopicRecall(t *testing.T) {
	pool, svc, tenant := integrationMemory(t)
	ctx := t.Context()
	_, err := pool.Exec(ctx, "INSERT INTO kb_categories(tenant_id,slug,code_prefix,name) VALUES ($1,'notes','NOTE','笔记')", tenant)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx := context.Background()
		pool.Exec(ctx, "DELETE FROM kb_records WHERE tenant_id=$1", tenant)
		pool.Exec(ctx, "DELETE FROM kb_categories WHERE tenant_id=$1", tenant)
	})
	_, err = pool.Exec(ctx, `INSERT INTO kb_records(tenant_id,record_code,category_slug,title,body_markdown,tags,scope_domain,status,deleted_at)
 SELECT $1,code,'notes','蓝月项目','独立正文',ARRAY['蓝月'],domain,state,removed FROM (VALUES
 ('NOTE-1','project','active',NULL::timestamptz),('NOTE-2','personal_life','active',NULL),
 ('NOTE-3','project','draft',NULL),('NOTE-4','project','active',now()),('NOTE-5','project','deprecated',NULL)) AS x(code,domain,state,removed)`, tenant)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Truncate(time.Second)
	earlier := now.Add(-time.Hour)
	in := core.InsightInput{SessionID: "codex:test:blue", ScopeDomain: "project", Kind: "event", OccurredAt: &now, Summary: "蓝月导出失败，刷新缓存后重试成功。", TrustTier: core.TrustAssistantDerived, MentionPolicy: "proactive_ok"}
	requireInsight(t, svc, in)
	in.Kind = "lesson"
	in.ThematicScope = "lesson"
	in.Summary = "蓝月导出前应检查缓存有效期。"
	requireInsight(t, svc, in)
	in.Kind = "event"
	in.SessionID = "codex:test:early"
	in.OccurredAt = &earlier
	in.Summary = "蓝月开始测试导出。"
	requireInsight(t, svc, in)
	scopes := []string{"project", "personal_life"}
	req := core.RecallRequest{QueryText: "蓝月", HasWorkTools: true, AllowedScopes: scopes, IncludeArchives: true, AccessTrack: "mcp"}
	got, err := svc.Recall(ctx, req)
	if err != nil || got.Degraded || len(got.Archives) != 1 || got.Archives[0].RecordCode != "NOTE-1" || got.IncludedTokens > 1500 {
		t.Fatal(got, err)
	}
	var lesson, event bool
	for _, item := range got.ExplicitFacts {
		lesson = lesson || item.IsLesson
		event = event || item.Kind == "event"
	}
	if !lesson || !event {
		t.Fatal(got)
	}
	win := &core.RecallWindow{Start: earlier.Add(-time.Minute), End: now.Add(time.Minute)}
	for _, change := range []func(*core.RecallRequest){
		func(q *core.RecallRequest) { q.TimeWindow = win },
		func(q *core.RecallRequest) { q.AllowedScopes = []string{"work"} },
		func(q *core.RecallRequest) { q.Automatic = true },
		func(q *core.RecallRequest) { q.BudgetTokens = 10 },
		func(q *core.RecallRequest) { q.IncludeArchives = false },
		func(q *core.RecallRequest) { q.TenantID = tenant + "-other" },
	} {
		q := req
		change(&q)
		p, err := svc.Recall(ctx, q)
		if err != nil || p.Degraded || len(p.Archives) != 0 {
			t.Fatal(q, p, err)
		}
	}
	tl, err := svc.ReadTimeline(ctx, scopes, "", "", 30, false, win, true)
	if err != nil || len(tl.Nodes) != 2 || len(tl.Links) != 0 || !tl.Nodes[0].OccurredAt.Equal(earlier) || !tl.Nodes[1].OccurredAt.Equal(now) {
		t.Fatal(tl, err)
	}
}
