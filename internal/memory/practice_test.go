package memory

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

func TestMemoryDBPracticeSettings(t *testing.T) {
	_, svc, tenant := integrationMemory(t)
	ctx := t.Context()
	get := func(tenant string) []core.Practice {
		t.Helper()
		b, err := svc.Briefing(ctx, core.MemoryBriefingRequest{TenantID: tenant})
		if err != nil || b.PracticeDegraded {
			t.Fatal(b, err)
		}
		return b.Practices
	}
	if len(get(tenant)) != 0 {
		t.Fatal("unexpected defaults")
	}
	if _, err := svc.SetPractice(ctx, "identity", "guided", 0); err == nil {
		t.Fatal("accepted unknown habit")
	}
	if _, err := svc.SetPractice(ctx, "evidence", "custom instruction", 0); err == nil {
		t.Fatal("accepted arbitrary text")
	}
	p, err := svc.SetPractice(ctx, "evidence", "guided", 0)
	if err != nil || p.Revision != 1 || p.Prompt == "" {
		t.Fatal(p, err)
	}
	if current := get(tenant); len(current) != 1 || current[0] != p || len(get(tenant+"other")) != 0 {
		t.Fatal(current)
	}
	results := make(chan error, 2)
	for range 2 {
		go func() { _, err := svc.SetPractice(ctx, "evidence", "brief", 1); results <- err }()
	}
	if (<-results == nil) == (<-results == nil) {
		t.Fatal("expected exactly one concurrent edit")
	}
	if _, err := svc.SetPractice(ctx, "evidence", "guided", 0); err == nil {
		t.Fatal("overwrote setting")
	}
	if _, err := svc.SetPractice(ctx, "evidence", "off", 2); err != nil {
		t.Fatal(err)
	}
	if got := get(tenant); len(got) != 1 || got[0].Prompt != "" || got[0].Revision != 3 {
		t.Fatal(got)
	}
}
func TestMemoryDBPracticeLinks(t *testing.T) {
	_, svc, _ := integrationMemory(t)
	ctx := t.Context()
	scopes := []string{"project"}
	now := time.Now().Truncate(time.Second)
	past := now.Add(-time.Hour)
	event := func(id string, at time.Time) string {
		t.Helper()
		return requireInsight(t, svc, core.InsightInput{SessionID: id, Kind: "event", Summary: "青石缓存实际检验" + id, OccurredAt: &at, ScopeDomain: "project", TrustTier: core.TrustAssistantDerived}).EventID
	}
	a, b, c := event("first", past), event("second", now), event("third", now)
	lesson := requireInsight(t, svc, core.InsightInput{SessionID: "lesson", Kind: "lesson", ThematicScope: "lesson", Summary: "青石缓存恢复时需检查磁盘。", ScopeDomain: "project", MentionPolicy: "proactive_ok", TrustTier: core.TrustAssistantDerived}).EpisodeID
	link := func(from, to, rel string, ok bool) {
		t.Helper()
		err := svc.LinkMemory(ctx, scopes, Link{From: from, To: to, Relation: rel})
		if (err == nil) != ok {
			t.Fatalf("%s %s %s: %v", from, rel, to, err)
		}
	}
	link(b, a, "continues", true)
	link(c, b, "continues", true)
	link(b, c, "continues", false)
	link(a, b, "continues", false)
	link(b, lesson, "continues", false)
	link(a, b, "supports", false)
	link(a, lesson, "supports", true)
	link(a, lesson, "supports", true)
	link(a, lesson, "challenges", false)
	link(c, lesson, "challenges", true)
	check := func(scope string, w *core.RecallWindow, supports, challenges int) {
		t.Helper()
		tl, err := svc.Timeline(ctx, []string{scope}, "", lesson, 10, false, w)
		if err != nil {
			t.Fatal(err)
		}
		if scope == "work" && len(tl.Nodes) == 0 {
			return
		}
		for _, n := range tl.Nodes {
			if n.ID == lesson && n.Supports == supports && n.Challenges == challenges {
				return
			}
		}
		t.Fatal(tl)
	}
	req := core.RecallRequest{QueryText: "青石缓存", AccessTrack: "mcp", AllowedScopes: scopes}
	got, err := svc.Recall(ctx, req)
	if err != nil || len(got.PracticeLinks) != 4 || got.PracticeLinks[0].Relation != "challenges" {
		t.Fatal(got, err)
	}
	req.Automatic = true
	got, err = svc.Recall(ctx, req)
	if err != nil || len(got.PracticeLinks) != 0 {
		t.Fatal(got, err)
	}
	check("project", nil, 1, 1)
	check("work", nil, 0, 0)
	check("project", &core.RecallWindow{Start: now.Add(-time.Minute), End: now.Add(time.Hour)}, 0, 1)
}

func TestMemoryDBReviewRotation(t *testing.T) {
	pool, svc, tenant := integrationMemory(t)
	ctx := t.Context()
	if _, err := pool.Exec(ctx, `INSERT INTO kb_categories(tenant_id,slug,code_prefix,name) VALUES ($1,'notes','NOTE','笔记')`, tenant); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO kb_records(tenant_id,record_code,category_slug,title,body_markdown,tags,scope_domain) SELECT $1,'NOTE-'||n,'notes','青石项目'||n,'独立正文',ARRAY['青石'],'project' FROM generate_series(1,5) AS n`, tenant); err != nil {
		t.Fatal(err)
	}
	requireInsight(t, svc, core.InsightInput{SessionID: "practice", Kind: "lesson", ThematicScope: "lesson", Summary: "青石归档后复查版本。", ScopeDomain: "project", MentionPolicy: "proactive_ok", TrustTier: core.TrustAssistantDerived})
	seen := map[string]bool{}
	for day := 1; day <= 3; day++ {
		for _, topic := range []string{"", "青石"} {
			rows, err := sqlcgen.New(pool).ArchiveReviewHints(ctx, sqlcgen.ArchiveReviewHintsParams{TenantID: tenant, AllowedScopes: []string{"project"}, Topic: topic, ReviewDay: pgtype.Date{Time: time.Date(2026, 12, day, 0, 0, 0, 0, time.UTC), Valid: true}})
			if err != nil || len(rows) != 3 || rows[0].RecordCode != "NOTE-1" || rows[1].RecordCode != "NOTE-2" {
				t.Fatal(rows, err)
			}
			if topic == "" {
				seen[rows[2].RecordCode] = true
			} else if rows[2].RecordCode != "NOTE-3" {
				t.Fatal(rows)
			}
		}
	}
	if len(seen) != 3 {
		t.Fatal(seen)
	}
}
