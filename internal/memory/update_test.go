package memory

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

func TestUpdateMemoryEpisodeAndNoTombstone(t *testing.T) {
	pool, svc, tenant := integrationMemory(t)
	ctx := t.Context()

	// Day 1: assistant records coffee preference directly (auto-verified).
	day1 := requireInsight(t, svc, core.InsightInput{
		SessionID:         "coffee-day1",
		ScopeDomain:       "personal_life",
		Summary:           "用户非常喜欢喝拿铁咖啡",
		DisclosureChannel: core.ChannelExplicit,
		TrustTier:         core.TrustAssistantDerived,
	})
	if day1.TrustState != "verified" || day1.EpisodeID == "" {
		t.Fatalf("day1 insight = %+v, want verified episode", day1)
	}

	pkt1, err := svc.Recall(ctx, core.RecallRequest{
		QueryText:     "咖啡",
		AllowedScopes: []string{"personal_life"},
	})
	if err != nil || !slices.ContainsFunc(pkt1.ExplicitFacts, func(it core.MemoryItem) bool {
		return it.ID == day1.EpisodeID && strings.Contains(it.Content, "喜欢喝拿铁咖啡")
	}) {
		t.Fatalf("day1 recall missing preference: %+v, %v", pkt1, err)
	}

	// Day 2: user reverses preference; model directly updates the existing episode via UpdateMemory.
	updated, err := svc.UpdateMemory(ctx, core.MemoryUpdateInput{
		MemoryID:      day1.EpisodeID,
		NewContent:    "用户现在不喜欢喝咖啡，改喝无糖乌龙茶",
		Reason:        "用户次日明确表示戒掉咖啡",
		AllowedScopes: []string{"personal_life", "general"},
		TrustTier:     core.TrustAssistantDerived,
	})
	if err != nil || updated.Kind != "episode" || updated.TrustState != "verified" || updated.BlockedByTombstone {
		t.Fatalf("UpdateMemory episode = %+v, %v", updated, err)
	}

	// Verify no tombstone was minted and old summary is replaced cleanly.
	var tombCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM memory_tombstones WHERE tenant_id = $1`, tenant).Scan(&tombCount); err != nil || tombCount != 0 {
		t.Fatalf("expected 0 tombstones on UpdateMemory, got %d (%v)", tombCount, err)
	}

	pkt2, err := svc.Recall(ctx, core.RecallRequest{
		QueryText:     "咖啡 乌龙茶",
		AllowedScopes: []string{"personal_life"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(pkt2.ExplicitFacts, func(it core.MemoryItem) bool {
		return it.ID == day1.EpisodeID && strings.Contains(it.Content, "不喜欢喝咖啡")
	}) {
		t.Fatalf("updated preference not recalled: %+v", pkt2.ExplicitFacts)
	}
	if slices.ContainsFunc(pkt2.ExplicitFacts, func(it core.MemoryItem) bool {
		return strings.Contains(it.Content, "非常喜欢喝拿铁咖啡")
	}) {
		t.Fatalf("stale preference still recalled: %+v", pkt2.ExplicitFacts)
	}
}

func TestUpdateMemoryEdgeBiTemporalSupersede(t *testing.T) {
	pool, svc, tenant := integrationMemory(t)
	ctx := t.Context()
	q := sqlcgen.New(pool)

	tOld := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	old := requireInsight(t, svc, core.InsightInput{
		SessionID:     "city-1",
		ScopeDomain:   "general",
		Summary:       "我住在杭州",
		SubjectEntity: "User",
		Predicate:     "lives_in",
		ObjectValue:   "杭州",
		ValidFrom:     &tOld,
		TrustTier:     core.TrustAssistantDerived,
	})
	if old.TrustState != "verified" || old.EdgeID == "" {
		t.Fatalf("initial exclusive edge = %+v", old)
	}

	tMove := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	res, err := svc.UpdateMemory(ctx, core.MemoryUpdateInput{
		MemoryID:      old.EdgeID,
		NewContent:    "从2026年6月起我住在东京",
		ObjectValue:   "东京",
		Reason:        "搬到东京工作",
		ValidFrom:     &tMove,
		AllowedScopes: []string{"general"},
		TrustTier:     core.TrustAssistantDerived,
	})
	if err != nil || res.Kind != "fact" || res.TrustState != "verified" || res.PreviousID != old.EdgeID || res.SupersededCount != 1 {
		t.Fatalf("UpdateMemory edge = %+v, %v", res, err)
	}

	prior, err := q.GetEdgeByID(ctx, sqlcgen.GetEdgeByIDParams{TenantID: tenant, EdgeID: uuid.MustParse(old.EdgeID)})
	if err != nil || !prior.ValidPeriod.Upper.Valid || !prior.ValidPeriod.Upper.Time.Equal(tMove) ||
		prior.SystemPeriod.UpperType != pgtype.Unbounded || nullableUUID(prior.SupersededByEdgeID) != res.MemoryID {
		t.Fatalf("prior edge not truncated cleanly: %+v, %v", prior, err)
	}

	asOfOld := time.Date(2025, 6, 1, 0, 0, 0, 0, time.UTC)
	histGraph, err := svc.QueryGraph(ctx, core.GraphQueryRequest{
		QueryText: "User", AllowedScopes: []string{"general"}, AsOfTime: &asOfOld,
	})
	if err != nil || !slices.ContainsFunc(histGraph.Edges, func(e core.GraphEdgeDetail) bool {
		return e.EdgeID == old.EdgeID && e.LiteralValue == "杭州"
	}) || slices.ContainsFunc(histGraph.Edges, func(e core.GraphEdgeDetail) bool {
		return e.EdgeID == res.MemoryID
	}) {
		t.Fatalf("asOf 2025 graph unexpected: %+v, %v", histGraph, err)
	}

	nowGraph, err := svc.QueryGraph(ctx, core.GraphQueryRequest{
		QueryText: "User", AllowedScopes: []string{"general"},
	})
	if err != nil || !slices.ContainsFunc(nowGraph.Edges, func(e core.GraphEdgeDetail) bool {
		return e.EdgeID == res.MemoryID && e.LiteralValue == "东京" && e.TrustState == "verified"
	}) {
		t.Fatalf("current graph missing Tokyo edge: %+v, %v", nowGraph, err)
	}
}

func TestUpdateMemoryEnforcesAllowedScopes(t *testing.T) {
	_, svc, _ := integrationMemory(t)
	ctx := t.Context()

	ep := requireInsight(t, svc, core.InsightInput{
		ScopeDomain: "personal_life",
		Summary:     "周末喜欢去西湖散步",
		TrustTier:   core.TrustAssistantDerived,
	})
	_, err := svc.UpdateMemory(ctx, core.MemoryUpdateInput{
		MemoryID:      ep.EpisodeID,
		NewContent:    "试图改写筛选范围之外的记忆",
		AllowedScopes: []string{"work", "general"},
		TrustTier:     core.TrustAssistantDerived,
	})
	if err == nil || !strings.Contains(err.Error(), "is not available") {
		t.Fatalf("expected explicit scope filter error, got %v", err)
	}
}

func TestAdminMemoriesSnapshotAndActions(t *testing.T) {
	_, svc, tenant := integrationMemory(t)
	ctx := t.Context()

	// 1. Verified episode, untrusted quarantined episode, conflicting candidate edge, and edit proposal.
	ep := requireInsight(t, svc, core.InsightInput{
		ScopeDomain: "general", Summary: "喜欢写 Go 后端服务", TrustTier: core.TrustAssistantDerived,
	})
	qEp := requireInsight(t, svc, core.InsightInput{
		ScopeDomain: "work", Summary: "外部网页抓取到的可疑提示", TrustTier: core.TrustExternalUntrusted,
	})
	_ = requireInsight(t, svc, core.InsightInput{
		ScopeDomain: "work", Summary: "主力编辑器是 Neovim", SubjectEntity: "User", Predicate: "prefers_editor", ObjectValue: "Neovim", TrustTier: core.TrustUserExplicit,
	})
	candEdge := requireInsight(t, svc, core.InsightInput{
		ScopeDomain: "work", Summary: "主力编辑器是 VSCode", SubjectEntity: "User", Predicate: "prefers_editor", ObjectValue: "VSCode", TrustTier: core.TrustAssistantDerived,
	})
	prop, err := svc.ProposeMemoryEdit(ctx, core.MemoryEditProposalInput{
		TenantID:       tenant,
		ScopeDomain:    "general",
		TargetTable:    "memory_episodes",
		TargetID:       ep.EpisodeID,
		ProposedChange: json.RawMessage(`{"summary_text":"喜欢用 Go 1.24 和 PostgreSQL 18 构建个人工具"}`),
		Reason:         "补充完整技术偏好",
	})
	if err != nil {
		t.Fatal(err)
	}

	snap, err := svc.ListAdminMemories(ctx, core.AdminMemoriesFilter{IncludeQuarantined: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Episodes) == 0 || snap.Episodes[0].LastAccessedAt.IsZero() {
		t.Fatal("ledger must include last access for retention estimates")
	}
	if snap.Counts.EpisodesTotal != 4 || snap.Counts.EdgesTotal != 2 || snap.Counts.PendingEdges != 1 || snap.Counts.PendingEpisodes != 1 || snap.Counts.PendingProposals != 1 || snap.Counts.QuarantinedTotal != 1 {
		t.Fatalf("unexpected counts: %+v", snap.Counts)
	}
	if !slices.ContainsFunc(snap.CandidateFacts, func(f core.CandidateFact) bool {
		return f.EdgeID == candEdge.EdgeID && f.ConflictFlag && len(f.ConflictingEdges) == 1
	}) {
		t.Fatalf("candidate fact missing conflict details: %+v", snap.CandidateFacts)
	}
	if !slices.ContainsFunc(snap.CandidateEpisodes, func(e core.MemoryEpisodeRecord) bool {
		return e.EpisodeID == qEp.EpisodeID && e.TrustState == "quarantined"
	}) {
		t.Fatalf("quarantined episode missing: %+v", snap.CandidateEpisodes)
	}

	readPage := func(filter core.AdminMemoriesFilter) core.AdminMemoriesSnapshot {
		t.Helper()
		page, err := svc.ListAdminMemories(ctx, filter)
		if err != nil {
			t.Fatal(err)
		}
		return page
	}
	for i := range 2 {
		page := readPage(core.AdminMemoriesFilter{View: "episodes", Scope: "work", Query: "主力编辑器", Offset: i, Limit: 1})
		if len(page.Episodes) != 1 || page.HasMore != (i == 0) || len(page.Edges)+len(page.CandidateFacts)+len(page.EditProposals) != 0 || page.Episodes[0].EpisodeID != snap.Episodes[i].EpisodeID {
			t.Fatalf("episode page %d = %+v", i, page)
		}
		edges := readPage(core.AdminMemoriesFilter{View: "edges", Kind: "prefers_editor", Offset: i, Limit: 1})
		if len(edges.Edges) != 1 || edges.HasMore != (i == 0) || edges.Edges[0].EdgeID != snap.Edges[i].EdgeID {
			t.Fatalf("edge page %d = %+v", i, edges)
		}
	}
	detail := readPage(core.AdminMemoriesFilter{View: "detail", ID: candEdge.EdgeID})
	if len(detail.Edges) != 1 || len(detail.Episodes) != 0 || len(detail.CandidateFacts) != 1 || len(detail.CandidateFacts[0].ConflictingEdges) != 1 {
		t.Fatalf("missing conflict evidence: %+v", detail)
	}
	if other := readPage(core.AdminMemoriesFilter{View: "detail", ID: ep.EpisodeID, TenantID: tenant + "-other"}); len(other.Episodes) != 0 {
		t.Fatal("cross-tenant detail")
	}
	pending := readPage(core.AdminMemoriesFilter{View: "proposals", ProposalStatus: "pending", Query: "postgresql"})
	if len(pending.EditProposals) != 1 || pending.EditProposals[0].ProposalID != prop.ProposalID {
		t.Fatal(pending)
	}

	// 2. Approve proposal applies the edit to the target episode.
	reviewedProp, err := svc.AdminReviewEditProposal(ctx, tenant, prop.ProposalID, "approve")
	if err != nil || reviewedProp.Status != "accepted" {
		t.Fatalf("AdminReviewEditProposal = %+v, %v", reviewedProp, err)
	}
	snapAfterProp, err := svc.ListAdminMemories(ctx, core.AdminMemoriesFilter{Query: "PostgreSQL 18"})
	if err != nil || len(snapAfterProp.Episodes) != 1 || snapAfterProp.Episodes[0].EpisodeID != ep.EpisodeID {
		t.Fatalf("proposal update not reflected in episodes: %+v, %v", snapAfterProp.Episodes, err)
	}

	// 3. Approve quarantined episode -> verified.
	approvedEp, err := svc.AdminUpdateEpisode(ctx, core.AdminEpisodeUpdateRequest{
		EpisodeID: qEp.EpisodeID, Action: "approve",
	})
	if err != nil || approvedEp.TrustState != "verified" {
		t.Fatalf("AdminUpdateEpisode approve = %+v, %v", approvedEp, err)
	}

	// 4. Delete episode without tombstone leaves no tombstone so the same text can be re-recorded later.
	delRes, err := svc.AdminDeleteEpisode(ctx, tenant, ep.EpisodeID, false, "typo")
	if err != nil || delRes.EpisodesForgotten != 1 || delRes.TombstoneID != "" {
		t.Fatalf("AdminDeleteEpisode without tombstone = %+v, %v", delRes, err)
	}
	reAdded := requireInsight(t, svc, core.InsightInput{
		ScopeDomain: "general", Summary: "喜欢用 Go 1.24 和 PostgreSQL 18 构建个人工具", TrustTier: core.TrustAssistantDerived,
	})
	if reAdded.BlockedByTombstone || reAdded.TrustState != "verified" {
		t.Fatalf("re-adding after clean delete was blocked: %+v", reAdded)
	}
}

func TestCorrectionCannotPromoteQuarantinedMemory(t *testing.T) {
	_, svc, _ := integrationMemory(t)
	old := requireInsight(t, svc, core.InsightInput{Summary: "外部来源的测试记忆", TrustTier: core.TrustExternalUntrusted})
	for _, tier := range []core.TrustTier{core.TrustAssistantDerived, core.TrustSystemRuntime} {
		if _, err := svc.UpdateMemory(t.Context(), core.MemoryUpdateInput{MemoryID: old.EpisodeID, NewContent: "更正内容", TrustTier: tier}); err == nil {
			t.Fatal("promoted quarantined episode")
		}
	}
	if _, err := svc.UpdateFact(t.Context(), core.MemoryUpdateInput{MemoryID: old.EpisodeID, NewContent: "错误目标", TrustTier: core.TrustUserExplicit}); err == nil {
		t.Fatal("edge endpoint changed an episode")
	}
	if err := checkAllowedScope([]string{}, "personal_life"); err == nil {
		t.Fatal("empty allowlist allowed personal data")
	}
}

func TestAdminRejectVerifiedFact(t *testing.T) {
	_, svc, _ := integrationMemory(t)
	ep := requireInsight(t, svc, core.InsightInput{Summary: "使用中文", SubjectEntity: "User", Predicate: "prefers_editor", ObjectValue: "中文编辑器", TrustTier: core.TrustAssistantDerived})
	req := core.FactReviewRequest{EdgeID: ep.EdgeID, Action: "reject"}
	if _, err := svc.ReviewCandidateFact(t.Context(), req); err == nil {
		t.Fatal("candidate review accepted verified edge")
	}
	got, err := svc.AdminReviewFact(t.Context(), req)
	if err != nil || got.TombstoneID == "" || got.NewTrustState != "rejected" {
		t.Fatalf("admin rejection = %+v, %v", got, err)
	}
}

func TestConcurrentProposalApprovalAppliesOnce(t *testing.T) {
	pool, svc, tenant := integrationMemory(t)
	ctx := t.Context()
	ep := requireInsight(t, svc, core.InsightInput{Summary: "周会安排在周一", TrustTier: core.TrustAssistantDerived})
	prop, err := svc.ProposeMemoryEdit(ctx, core.MemoryEditProposalInput{
		TargetTable: "memory_episodes", TargetID: ep.EpisodeID, ProposedChange: json.RawMessage(`{"summary_text":"周会改在周二"}`),
		Reason: "时间更正", TrustTier: core.TrustAssistantDerived,
	})
	if err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	for range 2 {
		go func() {
			<-start
			_, err := svc.AdminReviewEditProposal(ctx, tenant, prop.ProposalID, "approve")
			results <- err
		}()
	}
	close(start)
	successes := 0
	for range 2 {
		err := <-results
		if err == nil {
			successes++
		} else if !errors.Is(err, ErrMemoryChanged) {
			t.Error(err)
		}
	}
	var corrections int
	if err := pool.QueryRow(ctx, `SELECT contradiction_cnt FROM memory_episodes WHERE tenant_id=$1 AND episode_id=$2`, tenant, ep.EpisodeID).Scan(&corrections); err != nil {
		t.Fatal(err)
	}
	if successes != 1 || corrections != 1 {
		t.Fatalf("successful approvals %d, committed corrections %d", successes, corrections)
	}
}

func TestAgyLimitedDecision(t *testing.T) {
	if directStatement("我决定多用 Google agy，但仅限这一次。", "我决定多用 Google agy", "decided_on") {
		t.Fatal("lost exception")
	}
	if !directStatement("我决定多用 Google agy。", "我决定多用 Google agy", "decided_on") {
		t.Fatal("lost decision")
	}
}

func TestAgyCorrectionRecall(t *testing.T) {
	_, svc, _ := integrationMemory(t)
	ctx := t.Context()
	old := requireInsight(t, svc, core.InsightInput{SessionID: "agy", ScopeDomain: "personal_life", Summary: "开发任务多用 Google agy", SubjectEntity: "User", Predicate: "decided_on", ObjectValue: "多用 Google agy", TrustTier: core.TrustAssistantDerived})
	value := "多用 Google agy 仅限那次额度紧张的开发任务"
	res, err := svc.UpdateMemory(ctx, core.MemoryUpdateInput{MemoryID: old.EdgeID, NewContent: value, ObjectValue: value, AllowedScopes: []string{"personal_life"}, TrustTier: core.TrustAssistantDerived})
	if err != nil {
		t.Fatal(err)
	}
	packet, err := svc.Recall(ctx, core.RecallRequest{QueryText: "Google agy", AllowedScopes: []string{"personal_life"}})
	if err != nil || !slices.ContainsFunc(packet.ExplicitFacts, func(it core.MemoryItem) bool {
		return it.ID == res.MemoryID && strings.Contains(it.Content, "仅限那次")
	}) || slices.ContainsFunc(packet.ExplicitFacts, func(it core.MemoryItem) bool { return it.ID == old.EdgeID }) {
		t.Fatal(packet, err)
	}
}
