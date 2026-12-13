package memory

import (
	"context"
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

func TestLexicalBuildersAndExtensions(t *testing.T) {
	for _, build := range []func(string) (string, error){BuildLexicalEpisodeSQL, BuildLexicalFactSQL} {
		for _, test := range []struct{ backend, match, score string }{
			{"", "fts_tsv @@", "ts_rank_cd"},
			{"fts_simple_trgm", "word_similarity", "ts_rank_cd"},
			{"pgroonga", "&@~", "pgroonga_score"},
			{"pg_search", "@@@", "paradedb.score"},
		} {
			sql, err := build(test.backend)
			if err != nil || !strings.Contains(sql, test.match) || !strings.Contains(sql, test.score) ||
				!strings.Contains(sql, "r.tenant_id = $1") || !strings.Contains(sql, "r.scope_domain = ANY($2") ||
				!strings.Contains(sql, "trust_state IN ('verified','corroborated')") {
				t.Errorf("backend %q generated %q, %v", test.backend, sql, err)
			}
		}
		if sql, err := build("pg_search; arbitrary"); err == nil || sql != "" {
			t.Fatalf("invalid backend generated %q, %v", sql, err)
		}
	}
	for _, backend := range []LexicalBackend{LexicalFTSSimpleTrgm, LexicalPGSearch, LexicalPGroonga} {
		if _, _, err := lexicalExtensions(backend, []string{"pg_search", "vchord_bm25"}); !errors.Is(err, errLexicalExtensionConflict) {
			t.Fatalf("conflicting extensions accepted for %q: %v", backend, err)
		}
	}
	for _, backend := range []LexicalBackend{LexicalPGSearch, LexicalPGroonga} {
		effective, warning, err := lexicalExtensions(backend, []string{"vector"})
		if err != nil || effective != string(LexicalFTSSimpleTrgm) || !strings.Contains(warning, string(backend)) {
			t.Fatalf("missing extension fallback = %q, %q, %v", effective, warning, err)
		}
		effective, warning, err = lexicalExtensions(backend, []string{string(backend)})
		if err != nil || effective != string(backend) || warning != "" {
			t.Fatalf("installed extension = %q, %q, %v", effective, warning, err)
		}
	}
}

func TestExtractTemporalBounds(t *testing.T) {
	anchor := time.Date(2026, time.December, 1, 13, 30, 0, 0, time.FixedZone("UTC-7", -7*3600))
	tests := []struct{ sentence, start, end, evidence string }{
		{"2024-02-29 I live in Denver", "2024-02-29", "2024-03-01", "2024-02-29"},
		{"2024年2月29日我住在成都", "2024-02-29", "2024-03-01", "2024年2月29日"},
		{"2024年2月我住在成都", "2024-02-01", "2024-03-01", "2024年2月"},
		{"从2024年2月起我住在成都", "2024-02-01", "", "从2024年2月起"},
		{"I live in Denver since 2024-02", "2024-02-01", "", "since 2024-02"},
		{"I live in Denver since yesterday", "2026-11-30", "", "since yesterday"},
		{"从昨天起我住在成都", "2026-11-30", "", "从昨天起"},
		{"from 2024-02-01 to 2024-03-01 I live in Denver", "2024-02-01", "2024-03-01", "from 2024-02-01 to 2024-03-01"},
		{"2024-02-01至2024-03-01我住在成都", "2024-02-01", "2024-03-01", "2024-02-01至2024-03-01"},
		{"昨天我住在成都", "2026-11-30", "2026-12-01", "昨天"},
		{"I live in Denver today", "2026-12-01", "2026-12-02", "today"},
		{"I live in Denver yesterday", "2026-11-30", "2026-12-01", "yesterday"},
		{"今天我住在成都", "2026-12-01", "2026-12-02", "今天"},
		{"去年我住在成都", "2025-01-01", "2026-01-01", "去年"},
		{"I live in Denver last year", "2025-01-01", "2026-01-01", "last year"},
		{"上周我住在成都", "2026-11-23", "2026-11-30", "上周"},
		{"I live in Denver last week", "2026-11-23", "2026-11-30", "last week"},
		{"I live in Denver", "", "", ""},
		{"2025-02-29 I live in Denver", "", "", ""},
		{"2024-03-01至2024-02-01", "", "", ""},
		{"I changed my mind on 2024-01-01 and 2024-01-03", "", "", ""},
	}
	date := func(value *time.Time) string {
		if value == nil {
			return ""
		}
		if value.Location() != anchor.Location() || value.Hour() != 0 {
			t.Errorf("date not in anchor's calendar: %v", value)
		}
		return value.Format(time.DateOnly)
	}
	for _, tt := range tests {
		t.Run(tt.sentence, func(t *testing.T) {
			from, to, evidence := ExtractTemporalBounds(tt.sentence, anchor)
			if date(from) != tt.start || date(to) != tt.end || evidence != tt.evidence {
				t.Fatalf("bounds = %v, %v, %q", from, to, evidence)
			}
		})
	}
	if from, to, evidence := ExtractTemporalBounds("yesterday", time.Time{}); from != nil || to != nil || evidence != "" {
		t.Fatal("resolved a relative date without an anchor")
	}
}

func TestTemporalExtractorUsesSourceTurnTime(t *testing.T) {
	turn := sqlcgen.ConversationTurn{Role: "user", CleanContent: "从2024年2月起我住在成都", CreatedAt: timestamp(time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC))}
	got, err := (RuleBasedExtractor{}).Extract(t.Context(), []sqlcgen.ConversationTurn{turn})
	if err != nil || len(got.Facts) != 1 {
		t.Fatalf("extraction = %+v, %v", got, err)
	}
	fact := got.Facts[0]
	if fact.Object != "成都" || fact.ValidFrom == nil || fact.ValidFrom.Format(time.DateOnly) != "2024-02-01" || fact.ValidTo != nil || fact.TimeEvidence != "从2024年2月起" {
		t.Fatalf("fact = %+v", fact)
	}
}

func TestTemporalExtractorKeepsGroundedStanceAndEntity(t *testing.T) {
	turn := sqlcgen.ConversationTurn{Role: "user", CleanContent: "I moved to Denver yesterday",
		CreatedAt: timestamp(time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC))}
	got, err := (RuleBasedExtractor{}).Extract(t.Context(), []sqlcgen.ConversationTurn{turn})
	if err != nil || len(got.Facts) != 1 {
		t.Fatalf("extraction = %+v, %v", got, err)
	}
	fact := got.Facts[0]
	if fact.StanceDelta != "moved to" || fact.Object != "Denver" || fact.ValidFrom == nil || fact.ValidFrom.Format(time.DateOnly) != "2026-01-01" {
		t.Fatalf("grounded relocation = %+v", fact)
	}
}

func TestExtractEntityAlias(t *testing.T) {
	for _, tt := range []struct{ input, name, alias string }{
		{" VitaCore (pavo) ", "VitaCore", "pavo"},
		{"维塔核心（pavo）", "维塔核心", "pavo"},
		{"A (a)", "A (a)", ""},
		{"plain", "plain", ""},
		{"x (y) z", "x (y) z", ""},
		{"x（y)", "x（y)", ""},
		{"(orphan)", "(orphan)", ""},
	} {
		name, alias := extractEntityAlias(tt.input)
		if name != tt.name || alias != tt.alias {
			t.Errorf("%q produced %q, %q", tt.input, name, alias)
		}
	}
}

type phase2Embedder struct {
	model string
	calls int
}

func (e *phase2Embedder) EmbeddingSpace() string { return e.model }

func (e *phase2Embedder) Embed(_ context.Context, _ string) ([]float32, error) {
	e.calls++
	v := make([]float32, embeddingDim)
	v[0] = 1
	return v, nil
}

func TestReembedValidationAndDryRun(t *testing.T) {
	svc := NewService(nil, nil, "configured")
	for _, tt := range []struct {
		req  core.ReembedRequest
		want string
	}{
		{core.ReembedRequest{BatchSize: -1}, "nonnegative"},
		{core.ReembedRequest{Limit: -1}, "nonnegative"},
		{core.ReembedRequest{DryRun: true, Tables: []string{"persona_revisions"}}, "unknown or duplicate"},
		{core.ReembedRequest{DryRun: true, Tables: []string{"edges", "edges"}}, "unknown or duplicate"},
		{core.ReembedRequest{}, "requires an embedder"},
	} {
		if _, err := svc.Reembed(t.Context(), tt.req); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Fatalf("%+v: error %v, want %q", tt.req, err, tt.want)
		}
	}
	// Validation reaches the DB availability check without an embedder on a dry run.
	got, err := svc.Reembed(t.Context(), core.ReembedRequest{DryRun: true, TargetModel: "bge-m3-int8"})
	if !errors.Is(err, errMemoryDB) || !got.DryRun || got.TenantID != "configured" || got.TargetModel != "bge-m3-int8" {
		t.Fatalf("dry-run validation = %+v, %v", got, err)
	}
	embedder := &phase2Embedder{model: "bge-m3-int8"}
	svc.embedder = embedder
	if _, err := svc.Reembed(t.Context(), core.ReembedRequest{TargetModel: "bge-m3"}); err == nil || !strings.Contains(err.Error(), "embedding space") || embedder.calls != 0 {
		t.Fatalf("mismatched target validation = %v, %d calls", err, embedder.calls)
	}
}

type dryRunQueries struct {
	sqlcgen.Querier
	t *testing.T
}

func (q dryRunQueries) ListEdgesNeedingEmbedding(_ context.Context, in sqlcgen.ListEdgesNeedingEmbeddingParams) ([]sqlcgen.ListEdgesNeedingEmbeddingRow, error) {
	q.t.Helper()
	if in.TenantID != "requested" || in.SourceModel != "bge-m3" || in.TargetModel != "bge-m3-int8" || in.BatchLimit != 1 {
		q.t.Fatalf("wrong dry-run query: %+v", in)
	}
	return []sqlcgen.ListEdgesNeedingEmbeddingRow{{EdgeID: uuid.New(), FactSentence: "legacy", EmbeddingModel: "bge-m3"}}, nil
}

func TestReembedDryRunCountsWithoutMutating(t *testing.T) {
	embedder := &phase2Embedder{model: "bge-m3-int8"}
	svc := NewService(nil, embedder, "default")
	got, err := svc.runReembed(t.Context(), dryRunQueries{t: t}, core.ReembedRequest{
		DryRun: true, SourceModel: "bge-m3", TargetModel: "bge-m3-int8", Tables: []string{"edges", "episodes"}, BatchSize: 1, Limit: 1,
	}, core.ReembedResult{TenantID: "requested", TargetModel: "bge-m3-int8", DryRun: true})
	if err != nil || got.TotalSeen != 1 || got.TotalDone != 0 || embedder.calls != 0 ||
		!slices.Equal(got.Tables, []core.ReembedTableStats{{Table: "edges", Candidate: 1}, {Table: "episodes"}}) {
		t.Fatalf("dry-run = %+v, %v; embedding calls = %d", got, err, embedder.calls)
	}
}

func TestProposeMemoryEditRejectsL0(t *testing.T) {
	svc := NewService(nil, nil, "")
	for _, target := range []string{"L0", "persona-repo/identity.md", " PERSONA_REVISIONS ", "public.persona_revisions", "style_anchors"} {
		_, err := svc.ProposeMemoryEdit(t.Context(), core.MemoryEditProposalInput{
			TargetTable: target, ProposedChange: json.RawMessage(`{"set":"something"}`), Reason: "test",
		})
		if err == nil || !strings.Contains(err.Error(), "read-only") {
			t.Errorf("target %q failed to reach L0 rejection: %v", target, err)
		}
	}
}

func hasRecallItem(packet core.RecallPacket, id string) bool {
	for _, items := range [][]core.MemoryItem{packet.ExplicitFacts, packet.SubconsciousHints} {
		for _, item := range items {
			if item.ID == id {
				return true
			}
		}
	}
	return false
}

func TestPhase2DBFactVectorIsolationAndReembed(t *testing.T) {
	pool, svc, tenant := integrationMemory(t)
	ctx := t.Context()
	active := &phase2Embedder{model: "bge-m3-int8"}
	svc.embedder = active
	legacy := NewService(pool, &phase2Embedder{model: "bge-m3"}, tenant)
	write := func(s *Service, subject, object, sentence string) core.InsightResult {
		return requireInsight(t, s, core.InsightInput{ScopeDomain: "work", Summary: sentence, TrustTier: core.TrustUserExplicit,
			SubjectEntity: subject, Predicate: "uses_tech", ObjectValue: object, IsObjectEntity: true})
	}
	currentEdge := write(svc, "Northwind", "PostgreSQL", "Northwind stores data in PostgreSQL.")
	legacyEdge := write(legacy, "Sundial", "SQLite", "Sundial persists records in SQLite.")
	q := sqlcgen.New(pool)
	edge, err := q.GetEdgeByID(ctx, sqlcgen.GetEdgeByIDParams{TenantID: tenant, EdgeID: uuid.MustParse(currentEdge.EdgeID)})
	if err != nil || edge.Embedding == nil || edge.EmbeddingModel != active.model || edge.EmbeddingDim != embeddingDim || !edge.DstEntityID.Valid {
		t.Fatalf("active edge embedding = %+v, %v", edge, err)
	}
	for _, id := range []uuid.UUID{edge.SrcEntityID, edge.DstEntityID.Bytes} {
		entity, err := q.GetEntityByID(ctx, sqlcgen.GetEntityByIDParams{TenantID: tenant, EntityID: id})
		if err != nil || entity.Embedding == nil || entity.EmbeddingModel != active.model || entity.EmbeddingDim != embeddingDim {
			t.Fatalf("entity embedding = %+v, %v", entity, err)
		}
	}
	request := core.RecallRequest{QueryText: "哪些系统可以持久化信息", AllowedScopes: []string{"work"}}
	packet, err := svc.Recall(ctx, request)
	if err != nil || packet.Degraded || !hasRecallItem(packet, currentEdge.EdgeID) || hasRecallItem(packet, legacyEdge.EdgeID) {
		t.Fatalf("model-isolated semantic recall = %+v, %v", packet, err)
	}
	backfill := core.ReembedRequest{SourceModel: "bge-m3", Tables: []string{"edges", "episodes"}, BatchSize: 1, DryRun: true}
	calls := active.calls
	preview, err := svc.Reembed(ctx, backfill)
	if err != nil || preview.TotalSeen != 2 || preview.TotalDone != 0 || active.calls != calls {
		t.Fatalf("dry-run = %+v, %v; embed calls %d -> %d", preview, err, calls, active.calls)
	}
	old, err := q.GetEdgeByID(ctx, sqlcgen.GetEdgeByIDParams{TenantID: tenant, EdgeID: uuid.MustParse(legacyEdge.EdgeID)})
	if err != nil || old.EmbeddingModel != "bge-m3" {
		t.Fatalf("dry-run changed edge: %+v, %v", old, err)
	}
	backfill.DryRun = false
	applied, err := svc.Reembed(ctx, backfill)
	if err != nil || applied.TotalSeen != 2 || applied.TotalDone != 2 {
		t.Fatalf("backfill = %+v, %v", applied, err)
	}
	packet, err = svc.Recall(ctx, request)
	if err != nil || packet.Degraded || !hasRecallItem(packet, legacyEdge.EdgeID) || !hasRecallItem(packet, legacyEdge.EpisodeID) {
		t.Fatalf("semantic recall after migration = %+v, %v", packet, err)
	}
}

func TestPhase2DBCandidatesTemporalReviewAndGraph(t *testing.T) {
	pool, svc, tenant := integrationMemory(t)
	ctx := t.Context()
	embedder := &phase2Embedder{model: "bge-m3-int8"}
	svc.embedder = embedder
	worker := NewWorkerForTenant(pool, nil, embedder, tenant)
	q := sqlcgen.New(pool)
	canonical, err := svc.RegisterAlias(ctx, core.EntityAliasInput{ScopeDomain: "work", CanonicalName: "VitaCore", AliasName: "pavo", EntityType: "project"})
	if err != nil {
		t.Fatal(err)
	}
	oldFrom := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	old := requireInsight(t, svc, core.InsightInput{ScopeDomain: "work", Summary: "I lived in Denver for a while.",
		SubjectEntity: "User", Predicate: "lives_in", ObjectValue: "Denver", ValidFrom: &oldFrom, TrustTier: core.TrustUserExplicit})
	turns := []core.TurnIngestRecord{
		{SessionID: "grounded-history", ScopeDomain: "work", Role: "user", RawContent: "从2024年2月起我住在成都"},
		{SessionID: "grounded-history", ScopeDomain: "work", Role: "user", RawContent: "我使用VitaCore (pavo)"},
		{SessionID: "grounded-history", ScopeDomain: "work", Role: "user", RawContent: "我喜欢简洁的图表"},
	}
	if n, err := svc.IngestTurnsAtomic(ctx, turns, "extract"); n != len(turns) || err != nil {
		t.Fatalf("ingest = %d, %v", n, err)
	}
	if ok, err := worker.ProcessOnce(ctx); !ok || err != nil {
		t.Fatalf("worker = %t, %v", ok, err)
	}
	candidates, err := svc.ListCandidateFacts(ctx, "", []string{"work"}, false, 10)
	if err != nil || len(candidates) != 1 {
		t.Fatalf("candidates = %+v, %v", candidates, err)
	}
	lives := candidates[0]
	if lives.Predicate != "lives_in" || lives.ValidFrom.Format(time.DateOnly) != "2024-02-01" || !lives.ValidUpperInf || lives.ValidTo != nil ||
		!lives.SystemFrom.After(lives.ValidFrom) || !lives.ConflictFlag || len(lives.ConflictingEdges) != 1 ||
		lives.ConflictingEdges[0].EdgeID != old.EdgeID || !slices.Equal(lives.SourceQuotes, []string{turns[0].RawContent}) {
		t.Fatalf("temporal candidate = %+v", lives)
	}
	result, err := svc.ReviewCandidateFact(ctx, core.FactReviewRequest{EdgeID: lives.EdgeID, Action: "approve"})
	if err != nil || result.NewTrustState != "verified" || result.SupersededCount != 1 {
		t.Fatalf("approve = %+v, %v", result, err)
	}
	prior, err := q.GetEdgeByID(ctx, sqlcgen.GetEdgeByIDParams{TenantID: tenant, EdgeID: uuid.MustParse(old.EdgeID)})
	if err != nil || !prior.ValidPeriod.Upper.Valid || !prior.ValidPeriod.Upper.Time.Equal(lives.ValidFrom) ||
		prior.SystemPeriod.UpperType != pgtype.Unbounded || nullableUUID(prior.SupersededByEdgeID) != lives.EdgeID {
		t.Fatalf("prior edge = %+v, %v", prior, err)
	}

	graph, err := svc.QueryGraph(ctx, core.GraphQueryRequest{QueryText: "pavo", AllowedScopes: []string{"work"}})
	if err != nil || len(graph.SeedEntities) != 1 || graph.SeedEntities[0].EntityID != canonical ||
		!slices.Contains(graph.Cooccurring, "User") || !slices.ContainsFunc(graph.Edges, func(edge core.GraphEdgeDetail) bool {
		return edge.Predicate == "uses_tech" && edge.DstEntityID == canonical && edge.TrustState == "verified" && edge.ValidUpperInf &&
			slices.Equal(edge.SourceQuotes, []string{turns[1].RawContent})
	}) {
		t.Fatalf("alias graph = %+v, %v", graph, err)
	}
	var projectEdgeID uuid.UUID
	for _, edge := range graph.Edges {
		if edge.Predicate == "uses_tech" {
			projectEdgeID = uuid.MustParse(edge.EdgeID)
			break
		}
	}
	projectEdge, err := q.GetEdgeByID(ctx, sqlcgen.GetEdgeByIDParams{TenantID: tenant, EdgeID: projectEdgeID})
	if err != nil || projectEdge.Embedding == nil || projectEdge.EmbeddingModel != embedder.model {
		t.Fatalf("worker fact vector = %+v, %v", projectEdge, err)
	}

	asOf := time.Date(2023, 6, 1, 0, 0, 0, 0, time.UTC)
	history, err := svc.QueryGraph(ctx, core.GraphQueryRequest{QueryText: "User", AllowedScopes: []string{"work"}, AsOfTime: &asOf})
	if err != nil || !slices.ContainsFunc(history.Edges, func(edge core.GraphEdgeDetail) bool { return edge.EdgeID == old.EdgeID }) ||
		slices.ContainsFunc(history.Edges, func(edge core.GraphEdgeDetail) bool { return edge.EdgeID == lives.EdgeID }) {
		t.Fatalf("valid-time historical graph = %+v, %v", history, err)
	}

	// Verify conflicting exclusive candidate can be rejected and creates a tombstone.
	wrongCity := requireInsight(t, svc, core.InsightInput{
		ScopeDomain: "work", Summary: "我住在错误城市",
		SubjectEntity: "User", Predicate: "lives_in", ObjectValue: "错误城市",
		TrustTier: core.TrustAssistantDerived,
	})
	if !wrongCity.ConflictFlag || wrongCity.TrustState != "candidate" {
		t.Fatalf("expected conflicting candidate for wrongCity, got %+v", wrongCity)
	}
	rejected, err := svc.ReviewCandidateFact(ctx, core.FactReviewRequest{EdgeID: wrongCity.EdgeID, Action: "reject", Reason: "test rejection"})
	if err != nil || rejected.NewTrustState != "rejected" || rejected.TombstoneID == "" {
		t.Fatalf("reject = %+v, %v", rejected, err)
	}
	closed, err := q.GetEdgeByID(ctx, sqlcgen.GetEdgeByIDParams{TenantID: tenant, EdgeID: uuid.MustParse(wrongCity.EdgeID)})
	if err != nil || closed.SystemPeriod.UpperType == pgtype.Unbounded || closed.TrustState != sqlcgen.TrustStateEnumRejected {
		t.Fatalf("rejected edge = %+v, %v", closed, err)
	}
	tombstone, err := q.CheckTombstoneByHash(ctx, sqlcgen.CheckTombstoneByHashParams{
		TenantID: tenant, ScopeDomain: "work", CanonicalKeyHash: canonicalHash("我住在错误城市"),
	})
	if err != nil || tombstone.TombstoneID.String() != rejected.TombstoneID || tombstone.Reason != "test rejection" {
		t.Fatalf("tombstone = %+v, %v", tombstone, err)
	}
	replay := requireInsight(t, svc, core.InsightInput{ScopeDomain: "work", Summary: "我住在错误城市"})
	if !replay.BlockedByTombstone {
		t.Fatalf("rejected claim resurfaced: %+v", replay)
	}
}

func TestPhase2DBLexicalFallbackAndUntrustedReview(t *testing.T) {
	pool, svc, tenant := integrationMemory(t)
	ctx := t.Context()
	for _, backend := range []string{"pgroonga", "pg_search"} {
		effective, _, err := ValidateLexicalExtensions(ctx, pool, backend)
		if err != nil {
			t.Fatal(err)
		}
		if effective != "fts_simple_trgm" {
			continue
		}
		if err := svc.SetLexicalBackend(backend); err != nil {
			t.Fatal(err)
		}
		written := requireInsight(t, svc, core.InsightInput{ScopeDomain: "work", Summary: "项目词法回归", TrustTier: core.TrustUserExplicit})
		packet, err := svc.Recall(ctx, core.RecallRequest{QueryText: "项目词法回归", AllowedScopes: []string{"work"}})
		if err != nil || packet.Degraded || packet.OmittedDiagnostics["lexical_backend_fallback"] != 1 || !hasRecallItem(packet, written.EpisodeID) {
			t.Fatalf("fallback for %s = %+v, %v", backend, packet, err)
		}
	}
	embedder := &phase2Embedder{model: "bge-m3-int8"}
	svc.embedder = embedder
	quarantined := requireInsight(t, svc, core.InsightInput{ScopeDomain: "work", Summary: "An external tool reported a fact.",
		SubjectEntity: "Tool", Predicate: "uses_tech", ObjectValue: "Example", IsObjectEntity: true, TrustTier: core.TrustExternalUntrusted})
	if embedder.calls != 0 {
		t.Fatalf("quarantined input was embedded %d times", embedder.calls)
	}
	if _, err := svc.ReviewCandidateFact(ctx, core.FactReviewRequest{EdgeID: quarantined.EdgeID, Action: "approve"}); err == nil {
		t.Fatal("untrusted fact promoted without bypass")
	}
	if result, err := svc.ReviewCandidateFact(ctx, core.FactReviewRequest{EdgeID: quarantined.EdgeID, Action: "approve", AllowUntrustedBypass: true}); err != nil || result.NewTrustState != "verified" {
		t.Fatalf("explicit by-pass review = %+v, %v", result, err)
	}
	handlerCalled := false
	worker := NewWorkerForTenant(pool, nil, nil, tenant)
	worker.SetDreamHandler(func(_ context.Context, gotTenant string, payload json.RawMessage) error {
		handlerCalled = gotTenant == tenant && json.Valid(payload)
		return nil
	})
	_, err := sqlcgen.New(pool).EnqueueMemoryJob(ctx, sqlcgen.EnqueueMemoryJobParams{
		TenantID: tenant, JobType: "dream_run", IdempotencyKey: "dream-hook", Payload: []byte(`{"window":"test"}`), Priority: 100,
	})
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := worker.ProcessOnce(ctx); !ok || err != nil || !handlerCalled {
		t.Fatalf("dream dispatch = %t, %v, handler called %t", ok, err, handlerCalled)
	}
}

func TestPhase2DBBriefingAndStagedReflection(t *testing.T) {
	pool, svc, tenant := integrationMemory(t)
	ctx := t.Context()
	visible := requireInsight(t, svc, core.InsightInput{ScopeDomain: "work", Summary: "Cedar uses Postgres.",
		SubjectEntity: "Cedar", Predicate: "uses_tech", ObjectValue: "Postgres", TrustTier: core.TrustUserExplicit})
	requireInsight(t, svc, core.InsightInput{ScopeDomain: "personal_life", Summary: "Cedar is also in a private note."})
	request := core.ReflectSynthesisRequest{Topic: "Cedar", AllowedScopes: []string{"work", "personal_life"}, HasWorkTools: true}
	reflection, err := svc.ReflectSynthesis(ctx, request)
	if err != nil || reflection.StagedProposal == "" || !slices.Contains(reflection.EvidenceIDs, visible.EdgeID) ||
		!slices.Contains(reflection.EvidenceIDs, visible.EpisodeID) || strings.Contains(reflection.Synthesized, "private note") {
		t.Fatalf("scope-limited staged reflection = %+v, %v", reflection, err)
	}
	if _, err := svc.ReflectSynthesis(ctx, request); err == nil {
		t.Fatal("reflection quota was not enforced")
	}
	if _, err := svc.ProposeMemoryEdit(ctx, core.MemoryEditProposalInput{
		TargetTable: "mental_models", Reason: reflectionReason, ProposedChange: json.RawMessage(`{}`),
	}); err == nil {
		t.Fatal("generic edit should not masquerade as reflection")
	}
	if _, err := svc.AdminReviewEditProposal(ctx, tenant, reflection.StagedProposal, "approve"); err != nil {
		t.Fatal(err)
	}
	slug := "reflection-" + reflection.StagedProposal
	model, err := svc.GetMentalModel(ctx, tenant, []string{"work"}, slug)
	if err != nil || model.Pinned || model.MarkdownContent != reflection.Synthesized {
		t.Fatalf("approved reflection = %+v, %v", model, err)
	}
	if _, err := svc.GetMentalModel(ctx, tenant, []string{"personal_life"}, slug); err == nil {
		t.Fatal("approved model leaked across scopes")
	}
	proposal, err := svc.ProposeMemoryEdit(ctx, core.MemoryEditProposalInput{ScopeDomain: "work", TargetTable: "kg_edges",
		TargetID: visible.EdgeID, ProposedChange: json.RawMessage(`{"label":"staged"}`), Reason: "evidence review", TrustTier: core.TrustUserExplicit})
	if err != nil || proposal.Status != "pending" {
		t.Fatalf("edit proposal = %+v, %v", proposal, err)
	}
	var tier string
	err = pool.QueryRow(ctx, "SELECT source_trust_tier::text FROM memory_edit_proposals WHERE tenant_id = $1 AND proposal_id = $2",
		tenant, proposal.ProposalID).Scan(&tier)
	if err != nil || tier != string(core.TrustAssistantDerived) {
		t.Fatalf("proposal trust = %q, %v", tier, err)
	}
	brief, err := svc.Briefing(ctx, core.MemoryBriefingRequest{HasWorkTools: true})
	if err != nil || slices.Contains(brief.ActiveScopes, "personal_life") || !slices.ContainsFunc(brief.KeyFacts, func(item core.MemoryItem) bool {
		return item.ID == visible.EdgeID
	}) {
		t.Fatalf("briefing = %+v, %v", brief, err)
	}
}
