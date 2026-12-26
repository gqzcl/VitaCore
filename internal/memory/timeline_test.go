package memory

import (
	"slices"
	"testing"
	"time"

	"github.com/vitacore/vitacore/internal/core"
)

func TestMemoryDBAdminTimelinePaginationAndOrder(t *testing.T) {
	_, svc, _ := integrationMemory(t)
	ctx := t.Context()
	t1 := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 12, 11, 8, 0, 0, 123456000, time.UTC)
	t3 := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)

	e1 := requireInsight(t, svc, core.InsightInput{
		SessionID: "tl:1", ScopeDomain: "project", Kind: "event", OccurredAt: &t1,
		Summary: "第一步完成设计", TrustTier: core.TrustAssistantDerived, MentionPolicy: "proactive_ok",
	})
	e2 := requireInsight(t, svc, core.InsightInput{
		SessionID: "tl:2", ScopeDomain: "project", Kind: "event", OccurredAt: &t2,
		Summary: "第二步同时间戳经历", TrustTier: core.TrustAssistantDerived, MentionPolicy: "proactive_ok",
	})
	m2 := requireInsight(t, svc, core.InsightInput{
		SessionID: "tl:2", ScopeDomain: "project", Kind: "memory", OccurredAt: &t2,
		Summary: "第二步同时间戳记忆", TrustTier: core.TrustAssistantDerived, MentionPolicy: "proactive_ok",
	})
	l3 := requireInsight(t, svc, core.InsightInput{
		SessionID: "tl:3", ScopeDomain: "project", Kind: "lesson", ThematicScope: "lesson", OccurredAt: &t3,
		Summary: "第三步经验总结", TrustTier: core.TrustAssistantDerived, MentionPolicy: "proactive_ok",
	})

	if err := svc.LinkMemory(ctx, []string{"project"}, Link{From: m2.EpisodeID, To: e2.EventID, Relation: "derived_from"}); err != nil {
		t.Fatal(err)
	}
	if err := svc.LinkMemory(ctx, []string{"project"}, Link{From: l3.EpisodeID, To: m2.EpisodeID, Relation: "related"}); err != nil {
		t.Fatal(err)
	}

	// Empty scopes returns empty cleanly.
	empty, err := svc.ReadAdminTimeline(ctx, AdminTimelineFilter{Scopes: nil})
	if err != nil || len(empty.Nodes) != 0 || empty.Total != 0 || empty.Order != "desc" {
		t.Fatalf("empty scopes = %+v err=%v", empty, err)
	}

	// Paginate all 4 nodes with limit=2 in desc order (default), crossing the identical t2 timestamp boundary.
	collect := func(order string) []string {
		t.Helper()
		var ids []string
		var cursor *TimelineCursor
		for range 5 {
			page, err := svc.ReadAdminTimeline(ctx, AdminTimelineFilter{
				Scopes: []string{"project"},
				Order:  order,
				Limit:  2,
				Cursor: cursor,
			})
			if err != nil {
				t.Fatalf("order=%s page err: %v", order, err)
			}
			if page.Total != 4 {
				t.Fatalf("order=%s total=%d want 4", order, page.Total)
			}
			for _, n := range page.Nodes {
				ids = append(ids, n.ID)
			}
			if !page.HasMore {
				if page.NextCursor != nil {
					t.Fatalf("unexpected next_cursor when has_more=false: %+v", page.NextCursor)
				}
				break
			}
			if page.NextCursor == nil {
				t.Fatalf("missing next_cursor when has_more=true")
			}
			cursor = page.NextCursor
		}
		return ids
	}

	descIDs := collect("desc")
	if len(descIDs) != 4 {
		t.Fatalf("desc len=%d ids=%v", len(descIDs), descIDs)
	}
	if descIDs[0] != l3.EpisodeID || descIDs[3] != e1.EventID {
		t.Fatalf("desc order wrong: %v (want first=%s last=%s)", descIDs, l3.EpisodeID, e1.EventID)
	}

	ascIDs := collect("asc")
	if len(ascIDs) != 4 {
		t.Fatalf("asc len=%d ids=%v", len(ascIDs), ascIDs)
	}
	wantAsc := slices.Clone(descIDs)
	slices.Reverse(wantAsc)
	if !slices.Equal(ascIDs, wantAsc) {
		t.Fatalf("asc=%v does not reverse desc=%v", ascIDs, descIDs)
	}

	// Kind filter returns only lessons.
	lessons, err := svc.ReadAdminTimeline(ctx, AdminTimelineFilter{
		Scopes: []string{"project"},
		Kind:   "lesson",
		Limit:  10,
	})
	if err != nil || lessons.Total != 1 || len(lessons.Nodes) != 1 || lessons.Nodes[0].ID != l3.EpisodeID {
		t.Fatalf("lesson filter = %+v err=%v", lessons, err)
	}

	// Query filter matches substring.
	queried, err := svc.ReadAdminTimeline(ctx, AdminTimelineFilter{
		Scopes: []string{"project"},
		Query:  "同时间戳",
		Limit:  10,
	})
	if err != nil || queried.Total != 2 || len(queried.Nodes) != 2 || len(queried.Links) != 2 {
		t.Fatalf("query filter = %+v err=%v", queried, err)
	}

	// Anchor two-hop mode respects order.
	anchorDesc, err := svc.ReadAdminTimeline(ctx, AdminTimelineFilter{
		Scopes: []string{"project"},
		Anchor: l3.EpisodeID,
		Order:  "desc",
	})
	if err != nil || len(anchorDesc.Nodes) != 3 || anchorDesc.Nodes[0].ID != l3.EpisodeID {
		t.Fatalf("anchor desc = %+v err=%v", anchorDesc, err)
	}
	anchorAsc, err := svc.ReadAdminTimeline(ctx, AdminTimelineFilter{
		Scopes: []string{"project"},
		Anchor: l3.EpisodeID,
		Order:  "asc",
	})
	if err != nil || len(anchorAsc.Nodes) != 3 || anchorAsc.Nodes[len(anchorAsc.Nodes)-1].ID != l3.EpisodeID {
		t.Fatalf("anchor asc = %+v err=%v", anchorAsc, err)
	}
}

func TestCrossTagTimeline(t *testing.T) {
	_, svc, _ := integrationMemory(t)
	ctx := t.Context()
	add := func(tag string) string {
		return requireInsight(t, svc, core.InsightInput{SessionID: tag, ScopeDomain: tag, Summary: "跨标签验证 " + tag, TrustTier: core.TrustUserExplicit, MentionPolicy: "proactive_ok"}).EpisodeID
	}
	a, b := add("work"), add("personal_life")
	link := Link{From: a, To: b, Relation: "related"}
	for _, one := range []string{"work", "personal_life"} {
		if err := svc.LinkMemory(ctx, []string{one}, link); err == nil {
			t.Fatal("link ignored explicit filter", one)
		}
	}
	all := core.ResolveEffectiveScopes(nil, core.ModeWorkEngineering, true)
	if err := svc.LinkMemory(ctx, all, link); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		tags []string
		want int
	}{{all, 2}, {[]string{"work"}, 1}} {
		got, err := svc.Timeline(ctx, tc.tags, "", a, 10, false, nil)
		if err != nil || len(got.Nodes) != tc.want || len(got.Links) != tc.want-1 {
			t.Fatal(got, err)
		}
		page, err := svc.ReadAdminTimeline(ctx, AdminTimelineFilter{Scopes: tc.tags})
		if err != nil || len(page.Nodes) != tc.want || len(page.Links) != tc.want-1 {
			t.Fatal(page, err)
		}
	}
}
