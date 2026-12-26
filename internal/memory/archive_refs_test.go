package memory

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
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
	first := requireInsight(t, svc, in)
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
	codes := map[string]bool{}
	for _, a := range got.Archives {
		codes[a.RecordCode] = true
	}
	if err != nil || got.Degraded || len(got.Archives) != 2 || !codes["NOTE-1"] || !codes["NOTE-2"] || got.IncludedTokens > 1500 {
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

	anchor, err := svc.ReadTimeline(ctx, scopes, "", first.EventID, 10, false, nil, false)
	if err != nil || len(anchor.Archives) != 1 || anchor.Archives[0].RecordCode != "NOTE-1" {
		t.Fatal(anchor, err)
	}
	checkReviews := func(scopes []string, topic string) []core.ArchiveReview {
		t.Helper()
		brief, err := svc.Briefing(ctx, core.MemoryBriefingRequest{AllowedScopes: scopes, Topic: topic})
		if err != nil || brief.ReviewDegraded {
			t.Fatal(brief, err)
		}
		return brief.Reviews
	}
	brief, err := svc.Briefing(ctx, core.MemoryBriefingRequest{HasWorkTools: true})
	if err != nil || len(brief.Reviews) != 1 || !brief.Reviews[0].HasLesson || brief.Reviews[0].Sessions != 1 || brief.Reviews[0].SampleID == "" || len(brief.Reviews[0].Sources) != 0 {
		t.Fatal(brief, err)
	}
	// Another keyword appearing in the same text is not a reason to
	// suggest the dossier when a different topic was explicitly requested.
	if hints := checkReviews([]string{"project"}, "导出"); len(hints) != 0 {
		t.Fatal(hints)
	}
	reviews := checkReviews([]string{"project"}, "蓝月")
	if len(reviews) != 1 || reviews[0].Sessions != 1 {
		t.Fatal(reviews)
	}
	if src := reviews[0].Sources; len(src) != 3 || src[0].Kind != "lesson" || !src[0].PredatesVersion || !src[0].RecordedAt.After(src[0].OccurredAt) {
		t.Fatal(src)
	}
	if hints := checkReviews([]string{"work"}, "蓝月"); len(hints) != 0 {
		t.Fatal(hints)
	}
	if hints := checkReviews([]string{"project"}, "昨天 蓝月"); len(hints) != 0 {
		t.Fatal(hints)
	}
	in.SessionID = "codex:another:turn"
	in.Summary = "蓝月又有了新的进展。"
	requireInsight(t, svc, in)
	if reviews = checkReviews([]string{"project"}, "蓝月"); len(reviews) != 1 || reviews[0].Sessions != 2 {
		t.Fatal(reviews)
	}
	// A visible correction must replace the old guidance in review samples.
	previous := reviews[0].SampleID
	in.Kind = "lesson"
	in.ThematicScope = "lesson"
	in.OccurredAt = &now
	in.SessionID = "new-method"
	in.Summary = "蓝月导出已经自动刷新缓存。"
	replacement := requireInsight(t, svc, in)
	if err := svc.LinkMemory(ctx, scopes, Link{From: replacement.EpisodeID, To: previous, Relation: "corrects"}); err != nil {
		t.Fatal(err)
	}
	in.SessionID = "duplicate-method"
	requireInsight(t, svc, in)
	if _, err := svc.Forget(ctx, core.ForgetRequest{SessionID: "codex:another:turn", Reason: "test"}); err != nil {
		t.Fatal(err)
	}
	hints := checkReviews([]string{"project"}, "蓝月")
	if len(hints) != 1 || len(hints[0].Sources) != 3 {
		t.Fatal(hints)
	}
	lessons := 0
	for _, src := range hints[0].Sources {
		if src.ID == previous || src.Excerpt == "蓝月又有了新的进展。" {
			t.Fatal(src)
		}
		if src.Kind == "lesson" {
			lessons++
		}
	}
	if lessons != 1 {
		t.Fatal(hints)
	}
	if _, err = pool.Exec(ctx, "UPDATE kb_records SET updated_at=now() WHERE tenant_id=$1", tenant); err != nil {
		t.Fatal(err)
	}
	if hints := checkReviews(scopes, "蓝月"); len(hints) > 0 {
		t.Fatal(hints)
	}
	// Use identical vectors with two different model identifiers, no lexical overlap.
	_, err = pool.Exec(ctx, `UPDATE kb_records SET embedding=('[1'||repeat(',0',1023)||']')::halfvec,embedding_model='bge-m3-int8' WHERE tenant_id=$1`, tenant)
	if err != nil {
		t.Fatal(err)
	}
	emb := &phase2Embedder{model: "bge-m3-int8"}
	svc.embedder = emb
	req.QueryText = "文件输出故障"
	semantic, err := svc.Recall(ctx, req)
	if err != nil || len(semantic.Archives) != 1 || !semantic.Archives[0].Semantic || semantic.Archives[0].RecordCode != "NOTE-1" || emb.calls != 1 {
		t.Fatal(semantic, err, emb.calls)
	}
	svc.embedder = &phase2Embedder{model: "bge-m3"}
	other, err := svc.Recall(ctx, req)
	if err != nil || other.Degraded || len(other.Archives) != 0 {
		t.Fatal(other, err)
	}
}

func TestMemoryDBLessonCorrection(t *testing.T) {
	_, svc, _ := integrationMemory(t)
	ctx := t.Context()
	in := core.InsightInput{Kind: "lesson", ThematicScope: "lesson", SessionID: "old", ScopeDomain: "project", Summary: "蓝月导出需要先手工刷新缓存。", TrustTier: core.TrustAssistantDerived, MentionPolicy: "proactive_ok"}
	old := requireInsight(t, svc, in)
	in.SessionID = "new"
	in.Summary = "蓝月导出已经会自动刷新缓存，重复刷新反而会失败。"
	newer := requireInsight(t, svc, in)
	scopes := []string{"project"}
	if err := svc.LinkMemory(ctx, scopes, Link{From: newer.EpisodeID, To: old.EpisodeID, Relation: "corrects"}); err != nil {
		t.Fatal(err)
	}
	req := core.RecallRequest{QueryText: "蓝月导出", AccessTrack: "mcp", AllowedScopes: scopes}
	got, err := svc.Recall(ctx, req)
	if err != nil || len(got.ExplicitFacts) != 2 || got.ExplicitFacts[0].ID != newer.EpisodeID || !got.ExplicitFacts[1].HasCorrection {
		t.Fatal(got, err)
	}
	req.Automatic = true
	got, err = svc.Recall(ctx, req)
	if err != nil || len(got.ExplicitFacts) != 1 || got.ExplicitFacts[0].ID != newer.EpisodeID {
		t.Fatal(got, err)
	}
	if _, err := svc.Forget(ctx, core.ForgetRequest{SessionID: "new", Reason: "test"}); err != nil {
		t.Fatal(err)
	}
	got, err = svc.Recall(ctx, req)
	if err != nil || len(got.ExplicitFacts) != 1 || got.ExplicitFacts[0].ID != old.EpisodeID || got.ExplicitFacts[0].HasCorrection {
		t.Fatal(got, err)
	}
}

func TestTopicPackingKeepsOriginalEvidence(t *testing.T) {
	var items []core.MemoryItem
	for i := 0; i < 2; i++ {
		for _, kind := range []string{"episode", "event"} {
			items = append(items, core.MemoryItem{ID: uuid.NewString(), Kind: kind, ScopeDomain: "project", Content: "同一段摘要", DisclosureChannel: core.ChannelExplicit})
		}
	}
	pack := func(req core.RecallRequest) core.RecallPacket {
		packet, _ := packRecall(req, []string{"project"}, items, nil, nil, nil, nil)
		return packet
	}
	if p := pack(core.RecallRequest{}); len(p.ExplicitFacts) != 3 || p.OmittedDiagnostics["duplicate_summary"] != 1 {
		t.Fatal(p)
	}
	for _, req := range []core.RecallRequest{{Trace: true}, {TimeWindow: &core.RecallWindow{Start: time.Now().Add(-time.Hour), End: time.Now()}}} {
		if p := pack(req); len(p.ExplicitFacts) != 4 {
			t.Fatal(p)
		}
	}
}
