package memory

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

func TestDefaultLexicalBackendNeedsNoDatabase(t *testing.T) {
	for _, backend := range []string{"", "fts_simple_trgm"} {
		if got, warning, err := ValidateLexicalExtensions(t.Context(), nil, backend); got != "fts_simple_trgm" || warning != "" || err != nil {
			t.Fatalf("default backend = %q, %q, %v", got, warning, err)
		}
	}
	retriever := NewPGTRetriever(nil, nil, 0)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if got, warning, err := retriever.recallLexicalBackend(ctx, "pg_search"); got != "fts_simple_trgm" || warning == "" || err != nil {
		t.Fatalf("optional probe failure = %q, %q, %v", got, warning, err)
	}
	cached := retriever.lexicalValidation.Load()
	_, _, _ = retriever.recallLexicalBackend(ctx, "pg_search")
	if retriever.lexicalValidation.Load() != cached {
		t.Fatal("repeated an extension probe with a fresh cache entry")
	}
	if _, _, err := lexicalExtensions(LexicalPGSearch, []string{"pg_search", "vchord_bm25"}); !errors.Is(err, errLexicalExtensionConflict) {
		t.Fatalf("extension conflict = %v", err)
	}
}

func TestPackRecallMentionPolicies(t *testing.T) {
	rows := []sqlcgen.HybridRecallRow{
		{ItemID: uuid.New(), ItemKind: "fact", ScopeDomain: "work", Content: "blocked PostgreSQL detail", DisclosureChannel: "explicit", MentionPolicy: "do_not_mention"},
		{ItemID: uuid.New(), ItemKind: "fact", ScopeDomain: "work", Content: "implicit PostgreSQL hint", DisclosureChannel: "explicit", MentionPolicy: "implicit_only"},
		{ItemID: uuid.New(), ItemKind: "fact", ScopeDomain: "work", Content: "The PostgreSQL version is 18", DisclosureChannel: "explicit", MentionPolicy: "explicit_ask_only"},
		{ItemID: uuid.New(), ItemKind: "fact", ScopeDomain: "work", Content: "当前稳定环境依赖枫丹引擎", DisclosureChannel: "explicit", MentionPolicy: "explicit_ask_only"},
	}
	for _, tc := range []struct {
		query string
		want  []string
	}{
		{"what is the SQL versionless product?", nil},
		{"which PostgreSQL release?", []string{rows[2].ItemID.String()}},
		{"枫丹引擎如何运行？", []string{rows[3].ItemID.String()}},
	} {
		req := core.RecallRequest{QueryText: tc.query}
		packet, _ := packRecall(req, []string{"work"}, rankRecall(rows, req, false), nil, nil, nil, nil)
		var explicit []string
		for _, item := range packet.ExplicitFacts {
			explicit = append(explicit, item.ID)
		}
		if !slices.Equal(explicit, tc.want) || len(packet.SubconsciousHints) != len(rows)-len(tc.want)-1 ||
			packet.OmittedDiagnostics["mention_policy_blocked"] != 1 {
			t.Fatalf("%q packed %+v", tc.query, packet)
		}
	}
}

func TestMemoryDBRulesModelsAndAudit(t *testing.T) {
	pool, svc, tenant := integrationMemory(t)
	ctx := t.Context()
	svc.embedder = &phase2Embedder{model: "bge-m3-int8"}
	for _, fixture := range []struct {
		kind, scope, title, state string
		vector                    bool
	}{
		{"graveyard", "work", "fresh orchard", "verified", false},
		{"graveyard", "work", "indexed vineyard", "verified", true},
		{"rule", "work", "orchard rule", "corroborated", false},
		{"judgment", "work", "indexed vineyard judgment", "verified", true},
		{"rule", "work", "orchard candidate", "candidate", false},
		{"rule", "personal_life", "orchard private rule", "verified", false},
	} {
		var embedding any
		if fixture.vector {
			embedding = svc.embed(ctx, fixture.title).String()
		}
		_, err := pool.Exec(ctx, `INSERT INTO experience_rules (tenant_id,scope_domain,rule_kind,title,trigger_condition,guidance_body,
			abandoned_approach,failure_reason,working_alternative,trust_state,embedding_model,embedding)
			VALUES ($1,$2,$3,$4,'When relevant','Follow the guidance','old approach','stale','new approach',$5,'bge-m3-int8',$6::text::halfvec)`,
			tenant, fixture.scope, fixture.kind, fixture.title, fixture.state, embedding)
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `INSERT INTO mental_models (tenant_id,scope_domain,topic_slug,title,markdown_content,is_pinned_briefing) VALUES
		($1,'work','orchard','orchard model','work orchard notes',false),
		($1,'personal_life','orchard','orchard private model','private orchard notes',false),
		($1,'work','brief','orchard pinned','pinned orchard notes',true)`, tenant); err != nil {
		t.Fatal(err)
	}
	req := core.RecallRequest{QueryText: "orchard", AllowedScopes: []string{"work"},
		IncludeGraveyard: true, RequestID: uuid.NewString(), AccessTrack: "mcp", TargetModel: "gpt-test",
		PersonaCommitSHA: "test-commit", PrefixCacheKey: "preliminary-prefix"}
	packet, err := svc.Recall(ctx, req)
	if err != nil || packet.Degraded || len(packet.GraveyardWarnings) != 2 ||
		!strings.Contains(packet.GraveyardWarnings[0].Content, "fresh orchard") ||
		!slices.Equal(packet.PinnedMentalModels, []string{"pinned orchard notes"}) {
		t.Fatalf("rule/model recall = %+v, %v", packet, err)
	}
	var got []string
	for _, item := range packet.ExplicitFacts {
		got = append(got, item.Kind)
		if strings.Contains(item.Content, "candidate") || strings.Contains(item.Content, "private") {
			t.Fatalf("ineligible explicit item: %+v", item)
		}
	}
	if !slices.Equal(got, []string{"rule", "rule", "mental_model"}) {
		t.Fatalf("explicit rule/model order = %v", got)
	}
	var access, model, commit, prefix string
	deadline := time.Now().Add(2 * time.Second)
	for {
		err = pool.QueryRow(ctx, `SELECT access_track,target_model,persona_commit_sha,prefix_cache_key
			FROM retrieval_audit_logs WHERE tenant_id=$1 AND request_id=$2`, tenant, req.RequestID).Scan(&access, &model, &commit, &prefix)
		if err == nil || time.Now().After(deadline) {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if err != nil || access != req.AccessTrack || model != req.TargetModel || commit != req.PersonaCommitSHA || prefix != req.PrefixCacheKey {
		t.Fatalf("audit = %q %q %q %q, %v", access, model, commit, prefix, err)
	}
}

func TestMemoryDBNonGenesisHashCollision(t *testing.T) {
	pool, svc, tenant := integrationMemory(t)
	ctx := t.Context()
	turns := []core.TurnIngestRecord{
		{SessionID: "primary", ScopeDomain: "work", Role: "user", RawContent: "同一个开头"},
		{SessionID: "primary", ScopeDomain: "work", Role: "assistant", RawContent: "分叉以后"},
		{SessionID: "primary", ScopeDomain: "work", Role: "user", RawContent: "继续写入"},
	}
	if n, err := svc.IngestTurnsAtomic(ctx, turns[:1], "extract"); err != nil || n != 1 {
		t.Fatalf("seed ingest = %d, %v", n, err)
	}
	previous := svc.ComputeChainHash("genesis", "user", turns[0].RawContent)
	collision := svc.ComputeChainHash(previous, turns[1].Role, turns[1].RawContent)
	q := sqlcgen.New(pool)
	if _, err := q.InsertTurnIdempotent(ctx, sqlcgen.InsertTurnIdempotentParams{
		TenantID: tenant, SessionID: "fork", SessionKind: "interactive", ScopeDomain: "work", Channel: "proxy",
		Role: turns[1].Role, CleanContent: turns[1].RawContent, TurnChainHash: collision, SourceTrustTier: "assistant_derived",
	}); err != nil {
		t.Fatal(err)
	}
	if n, err := svc.IngestTurnsAtomic(ctx, turns, "extract"); err != nil || n != 2 {
		t.Fatalf("colliding batch = %d, %v", n, err)
	}
	if n, err := svc.IngestTurnsAtomic(ctx, turns, "extract"); err != nil || n != 0 {
		t.Fatalf("replay = %d, %v", n, err)
	}
	stored, err := q.ListSessionTurns(ctx, sqlcgen.ListSessionTurnsParams{TenantID: tenant, SessionID: "primary", Limit: 10})
	want := svc.ComputeChainHash(canonicalHash(previous+"\x1fprimary\x1f1"), turns[1].Role, turns[1].RawContent)
	if err != nil || len(stored) != 3 || stored[1].TurnChainHash != want || stored[2].TurnChainHash != svc.ComputeChainHash(want, turns[2].Role, turns[2].RawContent) {
		t.Fatalf("bad fork sequence: %v (%d rows)", err, len(stored))
	}
}

func TestMemoryDBCorroborationAndEpisodeGating(t *testing.T) {
	pool, svc, tenant := integrationMemory(t)
	ctx := t.Context()
	worker := NewWorkerForTenant(pool, nil, nil, tenant)
	process := func(session string, turns ...core.TurnIngestRecord) {
		t.Helper()
		for i := range turns {
			turns[i].SessionID, turns[i].ScopeDomain = session, "work"
		}
		if n, err := svc.IngestTurnsAtomic(ctx, turns, "extract"); n != len(turns) || err != nil {
			t.Fatalf("ingest = %d, %v", n, err)
		}
		if ok, err := worker.ProcessOnce(ctx); !ok || err != nil {
			t.Fatalf("process = %t, %v", ok, err)
		}
	}
	user := func(text string) core.TurnIngestRecord {
		return core.TurnIngestRecord{Role: "user", TrustTier: core.TrustUserExplicit, RawContent: text}
	}
	assistant := core.TurnIngestRecord{Role: "assistant", RawContent: "The assistant invented this entire episode."}
	process("only-assistant", assistant)
	process("mixed", user("Workshop starts at midday"), assistant)
	for session, want := range map[string]string{"only-assistant": "verified", "mixed": "verified"} {
		var state, summary string
		err := pool.QueryRow(ctx, `SELECT trust_state::text,summary_text FROM memory_episodes WHERE tenant_id=$1 AND source_session_id=$2`,
			tenant, session).Scan(&state, &summary)
		if err != nil || state != want || session == "mixed" && strings.Contains(summary, "invented") {
			t.Fatalf("episode %s = %q %q, %v", session, state, summary, err)
		}
	}
	process("first", user("我使用PostgreSQL"))
	process("second", user("我现在使用SQLite"), user("我使用PostgreSQL"))
	process("second", user("Follow-up before the repeated claim"), user("我使用PostgreSQL"))
	got := requireInsight(t, svc, core.InsightInput{SessionID: "manual", ScopeDomain: "work", Summary: "I use PostgreSQL.",
		SubjectEntity: "User", Predicate: "uses_tech", ObjectValue: "PostgreSQL", IsObjectEntity: true, TrustTier: core.TrustUserExplicit})
	repeated := requireInsight(t, svc, core.InsightInput{SessionID: "manual", ScopeDomain: "work", Summary: "My tool is PostgreSQL.",
		SubjectEntity: "User", Predicate: "uses_tech", ObjectValue: "PostgreSQL", IsObjectEntity: true, TrustTier: core.TrustUserExplicit})
	q := sqlcgen.New(pool)
	params := sqlcgen.GetEdgeByIDParams{TenantID: tenant, EdgeID: uuid.MustParse(got.EdgeID)}
	edge, err := q.GetEdgeByID(ctx, params)
	if err != nil || repeated.EdgeID != got.EdgeID || (edge.TrustState != "verified" && edge.TrustState != "corroborated") || edge.ProofCount != 3 || len(edge.SourceTurnIds) != 2 {
		t.Fatalf("corroborated edge = %+v, %v (repeated edge %s)", edge, err, repeated.EdgeID)
	}
	if _, err := svc.Forget(ctx, core.ForgetRequest{SessionID: "second"}); err != nil {
		t.Fatal(err)
	}
	edge, err = q.GetEdgeByID(ctx, params)
	if err != nil || edge.TrustState != "rejected" {
		t.Fatalf("edge still uses forgotten provenance: %+v, %v", edge, err)
	}
}

func TestMemoryDBReembedDoesNotTakeTenantLock(t *testing.T) {
	pool, svc, tenant := integrationMemory(t)
	svc.embedder = &phase2Embedder{model: "bge-m3-int8"}
	legacy := NewService(pool, nil, tenant)
	requireInsight(t, legacy, core.InsightInput{ScopeDomain: "work", Summary: "A note awaiting an embedding."})
	tx, err := pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.Background())
	if err := lockMemoryWrites(t.Context(), tx, tenant); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	result, err := svc.Reembed(ctx, core.ReembedRequest{Tables: []string{"episodes"}})
	if err != nil || result.TotalDone != 1 {
		t.Fatalf("re-embedding under a tenant lock = %+v, %v", result, err)
	}
}

func TestDreamCronParsingAndMinuteDeduplication(t *testing.T) {
	for _, invalid := range []string{"* * * *", "60 * * * *", "*/0 * * * *", "* * 0 * *", "* * * 13 *", "* * * * 8", "9-2 * * * *", "1,,2 * * * *"} {
		if _, err := parseDreamCron(invalid); err == nil {
			t.Errorf("accepted %q", invalid)
		}
	}
	at := func(day, hour, minute int) time.Time {
		return time.Date(2026, time.November, day, hour, minute, 0, 0, time.UTC)
	}
	worker := NewWorkerForTenant(nil, nil, nil, "fixture")
	var calls int
	if err := worker.SetDreamCron("*/15,7 9-11 4 11 7", func(_ context.Context, tenant string) error {
		if tenant != "fixture" {
			t.Errorf("trigger tenant = %q", tenant)
		}
		calls++
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, now := range []time.Time{at(1, 9, 7), at(1, 9, 7).Add(20 * time.Second), at(1, 9, 8), at(2, 9, 15), at(4, 11, 45), at(4, 12, 0)} {
		worker.checkDreamCron(t.Context(), now)
	}
	if calls != 2 {
		t.Fatalf("scheduled %d dry runs, want 2", calls)
	}
}

func TestMemoryDBExclusiveCorroboration(t *testing.T) {
	pool, svc, tenant := integrationMemory(t)
	ctx := t.Context()
	worker := NewWorkerForTenant(pool, nil, nil, tenant)
	for _, scope := range []string{"work", "general"} {
		if scope == "work" {
			requireInsight(t, svc, core.InsightInput{SessionID: "manual", ScopeDomain: scope, Summary: "The user lives in Fontaine.",
				SubjectEntity: "User", Predicate: "lives_in", ObjectValue: "Fontaine", IsObjectEntity: true, TrustTier: core.TrustUserExplicit})
		}
		for _, session := range []string{"one", "two"} {
			turn := core.TurnIngestRecord{SessionID: session + scope, ScopeDomain: scope, Role: "user", RawContent: "我住在上海"}
			if n, err := svc.IngestTurnsAtomic(ctx, []core.TurnIngestRecord{turn}, "extract"); n != 1 || err != nil {
				t.Fatalf("ingest = %d, %v", n, err)
			}
			if ok, err := worker.ProcessOnce(ctx); !ok || err != nil {
				t.Fatalf("process = %t, %v", ok, err)
			}
		}
		var state string
		var proofs int
		var conflict bool
		err := pool.QueryRow(ctx, `SELECT trust_state::text, proof_count, conflict_flag FROM kg_edges
			WHERE tenant_id=$1 AND scope_domain=$2 AND source_session_id=$3 AND upper_inf(system_period)`,
			tenant, scope, "one"+scope).Scan(&state, &proofs, &conflict)
		want := "verified"
		if scope == "work" {
			want = "candidate"
		}
		if err != nil || state != want || proofs != 2 || conflict != (scope == "work") {
			t.Fatalf("%s exclusive proof = %s %d %t, %v", scope, state, proofs, conflict, err)
		}
	}
}

func TestMemoryDBWorkerBatchedTombstoneChecks(t *testing.T) {
	pool, svc, tenant := integrationMemory(t)
	ctx := t.Context()
	embedder := &phase2Embedder{model: "bge-m3-int8"}
	svc.embedder = embedder
	worker := NewWorkerForTenant(pool, nil, embedder, tenant)
	if _, err := svc.Forget(ctx, core.ForgetRequest{ScopeDomain: "work", Claim: "a withdrawn claim"}); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ scope, text string }{
		{"work", "A WITHDRAWN CLAIM was repeated."},
		{"work", "Completely different words with the same fixture vector."},
		{"general", "An independent statement in another scope."},
	} {
		turn := core.TurnIngestRecord{SessionID: uuid.NewString(), ScopeDomain: test.scope, Role: "user", RawContent: test.text}
		if _, err := svc.IngestTurnsAtomic(ctx, []core.TurnIngestRecord{turn}, "extract"); err != nil {
			t.Fatal(err)
		}
		if ok, err := worker.ProcessOnce(ctx); !ok || err != nil {
			t.Fatalf("process = %t, %v", ok, err)
		}
	}
	var work, general int
	err := pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE scope_domain = 'work'),
		count(*) FILTER (WHERE scope_domain = 'general') FROM memory_episodes WHERE tenant_id = $1`, tenant).Scan(&work, &general)
	if err != nil || work != 0 || general != 1 {
		t.Fatalf("worker wrote %d work and %d general episodes, %v", work, general, err)
	}
}

func TestMemoryDBCaptureReplay(t *testing.T) {
	pool, svc, tenant := integrationMemory(t)
	ctx := t.Context()
	for _, tc := range []struct {
		id, channel string
		want        int
	}{
		{"codex:s1:t1", "codex", 0}, {"codex:agy-workspace:42", "codex", 0},
		{"codex:s1", "codex", 2}, {"codex:s2:t1", "other", 2},
	} {
		turns := []core.TurnIngestRecord{
			{SessionID: tc.id, Channel: tc.channel, ScopeDomain: "work", Role: "user", RawContent: "原始问题"},
			{SessionID: tc.id, Channel: tc.channel, ScopeDomain: "work", Role: "assistant", RawContent: "原始回答"},
		}
		if n, err := svc.IngestTurnsAtomic(ctx, turns, "extract_turns"); err != nil || n != 2 {
			t.Fatalf("%s seed %d %v", tc.id, n, err)
		}
		turns[0].RawContent = "客户端附加信息\n原始问题 "
		turns[1].RawContent = "不同格式的回答"
		if n, err := svc.IngestTurnsAtomic(ctx, turns, "extract_turns"); err != nil || n != tc.want {
			t.Fatalf("%s replay %d %v", tc.id, n, err)
		}
		var count int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM memory_jobs WHERE tenant_id=$1 AND payload->>'session_id'=$2`, tenant, tc.id).Scan(&count); err != nil || count != 1+tc.want/2 {
			t.Fatalf("%s jobs %d %v", tc.id, count, err)
		}
	}
}
