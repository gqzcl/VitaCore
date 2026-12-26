package dream

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vitacore/vitacore/internal/config"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/store"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

func TestDreamEntryPointsWithoutPool(t *testing.T) {
	ctx := t.Context()
	for _, receiver := range []struct {
		name string
		e    *Engine
	}{{"nil receiver", nil}, {"nil pool", NewEngine(nil, config.Config{})}} {
		t.Run(receiver.name, func(t *testing.T) {
			e := receiver.e
			for name, call := range map[string]func() error{
				"RunDry":                 func() error { _, err := e.RunDry(ctx, "", time.Time{}, time.Time{}); return err },
				"runDry":                 func() error { _, err := e.runDry(ctx, "", window{}, false); return err },
				"RunDreamJob":            func() error { return e.RunDreamJob(ctx, "", nil) },
				"Inspect":                func() error { _, err := e.Inspect(ctx, "", ""); return err },
				"InspectWithOptions":     func() error { _, err := e.InspectWithOptions(ctx, "", "", true); return err },
				"LatestDiary":            func() error { _, err := e.LatestDiary(ctx, ""); return err },
				"inspect":                func() error { _, err := e.inspect(ctx, "", "", false, false); return err },
				"TriggerAsync":           func() error { _, err := e.TriggerAsync(ctx, core.DreamTriggerRequest{}); return err },
				"ApplyDecision":          func() error { return e.ApplyDecision(ctx, "", "", nil) },
				"ApplyDecisionForTenant": func() error { return e.ApplyDecisionForTenant(ctx, "", "", "", nil) },
				"Rollback":               func() error { return e.Rollback(ctx, "") },
				"RollbackForTenant":      func() error { return e.RollbackForTenant(ctx, "", "") },
			} {
				t.Run(name, func(t *testing.T) {
					if err := call(); !errors.Is(err, errDreamDBUnavailable) {
						t.Errorf("got %v, want %v", err, errDreamDBUnavailable)
					}
				})
			}
		})
	}
}

func TestDreamProposalLineage(t *testing.T) {
	quote, source, canonical := uuid.New(), uuid.New(), uuid.New()
	keepID := uuid.New()
	d := stageData{byTurn: map[uuid.UUID]sqlcgen.ConversationTurn{quote: {SessionID: "quoted"}}}
	lineage, err := json.Marshal(map[string]any{"source_session_id": "source", "source_turn_ids": []uuid.UUID{quote, source, source}})
	if err != nil {
		t.Fatal(err)
	}
	p := proposal{
		action: "dedup_episode", before: lineage,
		after: episodeChange{KeepID: &keepID}, quotes: []quoteRef{{TurnID: quote}, {TurnID: quote}},
	}
	sessions, turns, err := d.proposalLineage(p, map[uuid.UUID]sqlcgen.MemoryEpisode{
		keepID: {SourceSessionID: "canonical", SourceTurnIds: []uuid.UUID{canonical}},
	})
	wantTurns := []uuid.UUID{quote, source, canonical}
	slices.SortFunc(wantTurns, compareUUID)
	if err != nil || !slices.Equal(sessions, []string{"canonical", "quoted", "source"}) || !slices.Equal(turns, wantTurns) {
		t.Fatalf("proposal lineage = %v %v (%v)", sessions, turns, err)
	}
	sessions, turns, err = d.proposalLineage(proposal{}, nil)
	if err != nil || sessions == nil || len(sessions) != 0 || turns == nil || len(turns) != 0 {
		t.Fatalf("empty proposal lineage = %#v %#v (%v)", sessions, turns, err)
	}
}

func TestMentalModelSnapshotFromBeforeLineageMigration(t *testing.T) {
	key := rowKey{Table: modelsTable}
	saved := json.RawMessage(`{"title":"model"}`)
	empty := json.RawMessage(`{"title":"model","evidence_session_ids":[],"evidence_turn_ids":[]}`)
	active := json.RawMessage(`{"title":"model","evidence_session_ids":["session-1"],"evidence_turn_ids":[]}`)
	if !snapshotMatches(key, empty, saved) || snapshotMatches(key, active, saved) {
		t.Fatal("legacy snapshot should match only while added lineage fields are empty")
	}
}

func TestEbbinghaus(t *testing.T) {
	s, r := ebbinghaus(30, 3, 0.6, 0.4, 2)
	expected := 7 * (1 + 1.5*math.Log(4) + 2.5*0.6 + 0.4) / 4
	if math.Abs(s-expected) > 1e-12 || math.Abs(r-math.Exp(-30/expected)) > 1e-12 {
		t.Fatalf("strength=%g retention=%g, expected strength=%g", s, r, expected)
	}
	_, r = ebbinghaus(2, 0, 0, 0, 12)
	if r != math.Exp(-2) {
		t.Fatalf("strength floor was not applied: %g", r)
	}
	for _, tc := range []struct {
		retention float64
		pinned    bool
		want      string
	}{
		{0.25, false, ""}, {0.249, false, "deprioritised"},
		{0.08, false, "deprioritised"}, {0.079, false, "archived"},
		{0.079, true, "deprioritised"}, {0.25, true, ""},
	} {
		if got := lifecycleTarget(tc.retention, tc.pinned); got != tc.want {
			t.Errorf("retention=%g pinned=%t: %q, want %q", tc.retention, tc.pinned, got, tc.want)
		}
	}
}

func TestPromotionGate(t *testing.T) {
	gate := NewEngine(nil, config.Config{}).gate
	full := ruleMetrics{evidenceDensity: 1, recurrence: 3, recalls: 3, uniqueQueries: 2, clean: true, specificity: 1}
	score, passed := gate.evaluate(full)
	if math.Abs(score-1) > 1e-12 || !passed {
		t.Fatalf("full score=%g passed=%t", score, passed)
	}
	full.recurrence = 2
	if _, passed := gate.evaluate(full); passed {
		t.Fatal("score alone waived recurrence")
	}
	full.blessed = true
	if _, passed := gate.evaluate(full); !passed {
		t.Fatal("blessing did not waive recurrence")
	}
	full.evidenceDensity = 0.4
	full.recalls, full.uniqueQueries, full.specificity = 1, 1, 0.5
	if score, passed := gate.evaluate(full); math.Abs(score-0.65) > 1e-12 || passed {
		t.Fatalf("weak calibrated score=%g passed=%t", score, passed)
	}
	gate.minScore = 0.6
	if _, passed := gate.evaluate(full); !passed {
		t.Fatal("custom gate did not apply")
	}
	for _, tier := range []sqlcgen.SourceTrustTierEnum{"external_tool_untrusted", "system_runtime", ""} {
		if cleanTier(tier) {
			t.Fatalf("tier %s was classified as clean", tier)
		}
		full.clean = cleanTier(tier)
		gate.minScore = 0
		if _, passed := gate.evaluate(full); passed {
			t.Fatal("score bypassed structural taint")
		}
	}
}

func TestMentalModelRetention(t *testing.T) {
	prior := "## Session checks\n- Keep the timeout\n- Preserve retry history\n1. Calibrate the load\n"
	atLimit := "## Session checks\n* Keep the timeout\n- Preserve retry history\n"
	if result, ok := retainModel(prior, atLimit); !ok || result != atLimit {
		t.Fatalf("25%% loss rejected: %q", result)
	}
	draft := "## New finding\n- Keep the timeout\n"
	if result, ok := retainModel(prior, draft); !ok || !strings.Contains(result, "- Preserve retry history\n1. Calibrate the load") {
		t.Fatalf("conservative merge failed: %q", result)
	}
	attempts := 0
	_, ok := mergeModel(prior, draft, func(text string, _ []string) string {
		attempts++
		return text
	})
	if ok || attempts != 3 {
		t.Fatalf("merge passed=%t after %d attempts", ok, attempts)
	}
	if _, ok := retainModel(prior, draft+"\n~~~\n"); ok {
		t.Fatal("entries appended inside an open code fence were counted")
	}
}

func TestREMQuoteGrounding(t *testing.T) {
	good, other := uuid.New(), uuid.New()
	turns := map[uuid.UUID]sqlcgen.ConversationTurn{
		good:  {CleanContent: "原文。 Keep the lock around the write."},
		other: {CleanContent: "Different text."},
	}
	ref := quoteRef{good, "原文。 Keep the lock"}
	refs := []quoteRef{
		ref, ref, {good, "keep the lock"}, {other, ref.Text}, {uuid.New(), ref.Text}, {good, " "},
	}
	if got := verifiedQuotes(refs, turns); !slices.Equal(got, []quoteRef{ref}) {
		t.Fatalf("unexpected verified quotes: %+v", got)
	}
	if got := verifiedQuotes(refs[2:], turns); len(got) != 0 {
		t.Fatalf("ungrounded draft retained evidence: %+v", got)
	}
}

func TestREMMixedLineage(t *testing.T) {
	const quote = "Always validate a durable transaction before acknowledgement."
	good, tool := uuid.New(), uuid.New()
	data := stageData{
		tenant: "test", noninteractive: map[string]bool{},
		byTurn: map[uuid.UUID]sqlcgen.ConversationTurn{
			good: {TurnID: good, SessionID: "session", ScopeDomain: "work", CleanContent: quote, SourceTrustTier: "user_explicit"},
			tool: {TurnID: tool, SessionID: "session", ScopeDomain: "work", CleanContent: quote, SourceTrustTier: "external_tool_untrusted"},
		},
		episodes: []sqlcgen.MemoryEpisode{
			{EpisodeID: uuid.New(), SourceTurnIds: []uuid.UUID{good, tool}, SourceSessionID: "session",
				ScopeDomain: "work", ThematicScope: "commit", SummaryText: quote, SourceTrustTier: "user_explicit",
				DisclosureChannel: "explicit", MentionPolicy: "proactive_ok"},
		},
	}
	if groups, dropped := data.observations(); len(groups) != 0 || dropped != 1 {
		t.Fatalf("mixed evidence produced dream claims: %v, dropped=%d", groups, dropped)
	}
	data.episodes[0].SourceTurnIds = []uuid.UUID{good}
	data.episodes[0].SummaryText = "An unsupported paraphrase."
	if groups, dropped := data.observations(); len(groups) != 0 || dropped != 1 {
		t.Fatalf("ungrounded source produced dream claims: %v, dropped=%d", groups, dropped)
	}
	data.episodes[0].SummaryText = quote
	if groups, dropped := data.observations(); len(groups) != 1 || dropped != 0 {
		t.Fatalf("trusted verbatim evidence was dropped: %v, dropped=%d", groups, dropped)
	}
}

type dreamDB struct {
	pool   *pgxpool.Pool
	ctx    context.Context
	tenant string
	now    time.Time
}

func openDreamDB(t *testing.T) dreamDB {
	t.Helper()
	url := os.Getenv("PAVO_DREAM_TEST_DATABASE_URL")
	if url == "" {
		url = os.Getenv("PAVO_MEMORY_TEST_DATABASE_URL")
	}
	if url == "" {
		t.Skip("set PAVO_DREAM_TEST_DATABASE_URL to a migrated PostgreSQL 18 test database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	t.Cleanup(cancel)
	pool, err := store.NewPool(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	var version int
	if err := pool.QueryRow(ctx, "SELECT current_setting('server_version_num')::int").Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version/10000 != 18 {
		t.Fatalf("integration test requires PostgreSQL 18, got %d", version)
	}
	tenant := "test_dream_" + uuid.NewString()
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := store.CleanupTenantForTest(cleanupCtx, pool, tenant); err != nil {
			t.Error(err)
		}
	})
	return dreamDB{pool, ctx, tenant, time.Now().UTC().Truncate(time.Second)}
}

func (db dreamDB) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := db.pool.Exec(db.ctx, sql, append([]any{db.tenant}, args...)...); err != nil {
		t.Fatal(err)
	}
}

func (db dreamDB) insert(t *testing.T, sql string, args ...any) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := db.pool.QueryRow(db.ctx, sql, append([]any{db.tenant}, args...)...).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func (db dreamDB) turn(t *testing.T, session, kind, trust, text string) uuid.UUID {
	t.Helper()
	return db.insert(t, `INSERT INTO conversation_turns
		(tenant_id,session_id,session_kind,scope_domain,channel,role,clean_content,source_trust_tier,turn_chain_hash,created_at)
		VALUES ($1,$2,$3,'work','test','user',$4,$5,$6,$7) RETURNING turn_id`,
		session, kind, text, trust, uuid.NewString(), db.now.Add(-time.Hour))
}

func (db dreamDB) episode(t *testing.T, session, theme, trust, text string, last time.Time, pin bool, turns ...uuid.UUID) uuid.UUID {
	t.Helper()
	if turns == nil {
		turns = []uuid.UUID{}
	}
	return db.insert(t, `INSERT INTO memory_episodes
		(tenant_id,scope_domain,thematic_scope,summary_text,source_session_id,source_turn_ids,occurred_at,source_trust_tier,
		 last_accessed_at,is_pinned,recall_count,unique_query_count)
		VALUES ($1,'work',$2,$3,$4,$5,$6,$7,$8,$9,3,2) RETURNING episode_id`,
		theme, text, session, turns, db.now.Add(-time.Hour), trust, last, pin)
}

func (db dreamDB) graphEdge(t *testing.T, entity uuid.UUID, session, trust, sentence string, turns ...uuid.UUID) uuid.UUID {
	t.Helper()
	return db.insert(t, `INSERT INTO kg_edges
		(tenant_id,scope_domain,src_entity_id,predicate,literal_value,fact_sentence,source_session_id,source_turn_ids,source_trust_tier,created_at)
		VALUES ($1,'work',$2,'uses_tech','lock',$3,$4,$5,$6,$7) RETURNING edge_id`, entity, sentence, session, turns, trust, db.now)
}

func (db dreamDB) liveRows(t *testing.T) map[string]string {
	t.Helper()
	statements := map[string]string{
		episodesTable: `SELECT COALESCE(jsonb_agg(to_jsonb(t) ORDER BY episode_id), '[]') FROM memory_episodes t WHERE tenant_id = $1`,
		edgesTable:    `SELECT COALESCE(jsonb_agg(to_jsonb(t) ORDER BY edge_id), '[]') FROM kg_edges t WHERE tenant_id = $1`,
		rulesTable:    `SELECT COALESCE(jsonb_agg(to_jsonb(t) ORDER BY rule_id), '[]') FROM experience_rules t WHERE tenant_id = $1`,
		modelsTable:   `SELECT COALESCE(jsonb_agg(to_jsonb(t) ORDER BY model_page_id), '[]') FROM mental_models t WHERE tenant_id = $1`,
		pairsTable:    `SELECT COALESCE(jsonb_agg(to_jsonb(t) ORDER BY scope_domain, entity_id_1, entity_id_2), '[]') FROM kg_entity_cooccurrences t WHERE tenant_id = $1`,
	}
	out := make(map[string]string, len(statements))
	for table, query := range statements {
		var result string
		if err := db.pool.QueryRow(db.ctx, query, db.tenant).Scan(&result); err != nil {
			t.Fatal(err)
		}
		out[table] = result
	}
	return out
}

type testRuleEmbedder struct{}

func (testRuleEmbedder) EmbeddingSpace() string { return "bge-m3-int8" }

func (testRuleEmbedder) Embed(_ context.Context, _ string) ([]float32, error) {
	values := make([]float32, ruleEmbeddingDim)
	values[0], values[1] = 3, 4
	return values, nil
}

func TestDreamPG18StageApplyRollback(t *testing.T) {
	db := openDreamDB(t)
	e := NewEngine(db.pool, config.Config{TenantID: db.tenant, EmbeddingModel: "bge-m3-int8"})
	e.SetEmbedder(testRuleEmbedder{}, "")
	e.now = func() time.Time { return db.now }
	const guidance = "Always use Atlas and Beacon to keep the lock around the write."
	const graveyard = "Abandoned approach: blind retries; failure reason: duplicate writes; working alternative: durable idempotency keys."
	var duplicateIDs []uuid.UUID
	for i := range 3 {
		session := fmt.Sprintf("case-%d", i)
		t1 := db.turn(t, session, "interactive", "user_explicit", guidance)
		t2 := db.turn(t, session, "interactive", "user_explicit", graveyard)
		duplicateIDs = append(duplicateIDs, db.episode(t, session, "write locks", "user_explicit", guidance, db.now, false, t1))
		db.episode(t, session, "retries", "user_explicit", graveyard, db.now, false, t2)
	}
	valid := db.turn(t, "valid-edge", "interactive", "user_explicit", "Atlas uses the reliable lock.")
	tool := db.turn(t, "tool", "interactive", "external_tool_untrusted", "Unsafe contaminant from Atlas and Beacon.")
	toolClean := db.turn(t, "tool", "interactive", "user_explicit", "This verbatim but mixed statement is tainted.")
	runtime := db.turn(t, "runtime", "interactive", "system_runtime", "System-only contaminant should stay out.")
	cron := db.turn(t, "cron", "cron", "user_explicit", "Scheduled contaminant mentions Atlas and Beacon.")
	forgotten := db.turn(t, "forgotten", "interactive", "user_explicit", "Forgotten contaminant mentions Atlas and Beacon.")
	db.exec(t, `INSERT INTO forgotten_sessions(tenant_id,session_id) VALUES($1,'forgotten')`)
	db.episode(t, "tool", "tainted topic", "user_explicit", "This verbatim but mixed statement is tainted.", db.now, false, toolClean, tool)
	db.episode(t, "runtime", "private runtime", "system_runtime", "System-only contaminant should stay out.", db.now, false, runtime)
	db.episode(t, "cron", "cron topic", "user_explicit", "Scheduled contaminant mentions Atlas and Beacon.", db.now.AddDate(-1, 0, 0), false, cron)
	db.episode(t, "forgotten", "forgotten topic", "user_explicit", "Forgotten contaminant mentions Atlas and Beacon.", db.now.AddDate(-1, 0, 0), false, forgotten)
	db.turn(t, "single-forget", "interactive", "user_explicit", "The removed claim must stay out of dream proposals.")
	db.exec(t, `INSERT INTO memory_tombstones(tenant_id,scope_domain,target_kind,canonical_key_hash,rejected_claim,reason)
		VALUES($1,'work','episode','test-tombstone','removed claim','test')`)
	unmatched := db.turn(t, "unmatched", "interactive", "user_explicit", "The original sentence reports ordinary progress.")
	db.episode(t, "unmatched", "invented topic", "user_explicit", "Invented claim with no verbatim evidence.", db.now, false, unmatched)
	stale := db.episode(t, "stale", "old episode", "user_explicit", "An old episode.", db.now.AddDate(-1, 0, 0), false)
	pinned := db.episode(t, "pinned", "old pinned", "user_explicit", "A pinned old episode.", db.now.AddDate(-1, 0, 0), true)
	entity := db.insert(t, `INSERT INTO kg_entities(tenant_id,scope_domain,canonical_name,entity_type)
		VALUES($1,'work','Atlas','tool') RETURNING entity_id`)
	db.insert(t, `INSERT INTO kg_entities(tenant_id,scope_domain,canonical_name,entity_type)
		VALUES($1,'work','Beacon','tool') RETURNING entity_id`)
	edge := db.graphEdge(t, entity, "valid-edge", "user_explicit", "Atlas uses the reliable lock.", valid)
	unverifiedEdge := db.graphEdge(t, entity, "valid-edge", "user_explicit", "Invented edge with no verbatim evidence.", valid)
	taintedEdge := db.graphEdge(t, entity, "tool", "user_explicit", "This verbatim but mixed statement is tainted.", toolClean, tool)
	priorTurn := db.turn(t, "prior-model-session", "interactive", "user_explicit", "Prior notes.")
	db.exec(t, `UPDATE conversation_turns SET created_at = $3 WHERE tenant_id = $1 AND turn_id = $2`, priorTurn, db.now.Add(-3*time.Hour))
	db.exec(t, `INSERT INTO mental_models(tenant_id,scope_domain,topic_slug,title,markdown_content,
		watermark_ts,version_no,is_pinned_briefing,updated_at,evidence_session_ids,evidence_turn_ids)
		VALUES ($1,'work','write-locks','Write locks',E'## Prior notes\n- One\n- Two\n- Three\n', $2, 7,true,$2,
		ARRAY['prior-model-session'], $3)`, db.now.Add(-2*time.Hour), []uuid.UUID{priorTurn})

	future := db.graphEdge(t, entity, "valid-edge", "user_explicit", "Atlas uses the reliable lock.", valid)
	db.exec(t, `UPDATE kg_edges SET created_at = $3 WHERE tenant_id = $1 AND edge_id = $2`, future, db.now.Add(time.Second))
	before := db.liveRows(t)
	run, err := e.RunDry(db.ctx, db.tenant, db.now.Add(-2*time.Hour), db.now)
	if err != nil {
		t.Fatal(err)
	}
	result, err := e.LatestDiary(db.ctx, db.tenant)
	if err != nil {
		t.Fatal(err)
	}
	if result.Run.Status != "staged" || result.Run.DreamRunID != run ||
		!strings.Contains(result.NarrativeDiary, "NEVER inject this diary into LLM context") ||
		len(result.UnifiedDiffMD) == 0 {
		t.Fatalf("invalid staged run: %+v", result.Run)
	}
	for _, include := range []bool{false, true} {
		inspected, err := e.InspectWithOptions(db.ctx, db.tenant, run, include)
		want := ""
		if include {
			want = result.NarrativeDiary
		}
		if err != nil || inspected.NarrativeDiary != want || len(inspected.Proposals) != len(result.Proposals) {
			t.Fatalf("inspect with diary=%v: %v", include, err)
		}
	}
	if got := db.liveRows(t); !reflect.DeepEqual(got, before) {
		t.Fatal("staging mutated live rows")
	}
	var draft modelChange
	for _, proposal := range result.Proposals {
		if proposal.ActionType == "upsert_mental_model" {
			var candidate modelChange
			if err := json.Unmarshal(proposal.AfterState, &candidate); err != nil {
				t.Fatal(err)
			}
			if candidate.TopicSlug == "write-locks" {
				draft = candidate
			}
		}
	}
	if len(draft.Patterns) != 1 || len(draft.Patterns[0].EvidenceIDs) != 3 || !strings.Contains(draft.Markdown, "跨会话观察（非规则）") {
		t.Fatalf("missing grounded pattern: %+v", draft)
	}
	counts := make(map[string]int)
	excluded := ""
	for _, p := range result.Proposals {
		counts[p.ActionType]++
		if p.Decision != "pending" {
			t.Fatalf("staged proposal %s was %s", p.ProposalID, p.Decision)
		}
		if p.Phase == "rem" && (len(p.EvidenceQuotes) == 0 || p.RiskLevel != "high_review") {
			t.Fatalf("REM proposal lacks evidence or review: %+v", p)
		}
		for _, bad := range []string{"contaminant", "is tainted", "Invented claim", "Invented edge", "removed claim",
			taintedEdge.String(), unverifiedEdge.String(), future.String()} {
			if strings.Contains(string(p.AfterState), bad) || p.TargetID == bad {
				t.Fatalf("excluded data appeared in %s", p.AfterState)
			}
		}
		if p.TargetID == stale.String() {
			if p.RiskLevel != "high_review" || !strings.Contains(string(p.AfterState), `"archived"`) {
				t.Fatal("archival decision had incorrect risk or state")
			}
			excluded = p.ProposalID
		}
	}
	for _, action := range []string{"dedup_episode", "update_cooccurrence", "promote_l1_edge", "create_l3_rule", "upsert_mental_model", "lifecycle_demote"} {
		if counts[action] == 0 {
			t.Errorf("missing %s proposal", action)
		}
	}
	if counts["create_l3_rule"] != 2 || counts["promote_l1_edge"] != 1 || counts["lifecycle_demote"] != 2 || excluded == "" {
		t.Fatalf("unexpected proposal counts %v, exclusion=%q", counts, excluded)
	}
	assertStagedModelLineage(t, db, uuid.MustParse(run), priorTurn)
	if err := e.ApplyDecision(db.ctx, run, "partial_accept", []string{excluded}); err != nil {
		t.Fatal(err)
	}
	result, err = e.Inspect(db.ctx, db.tenant, "")
	if err != nil || result.Run.Status != "partial_applied" {
		t.Fatalf("partial decision: %s, %v", result.Run.Status, err)
	}
	for _, p := range result.Proposals {
		want := "accepted"
		if p.ProposalID == excluded {
			want = "rejected"
		}
		if p.Decision != want {
			t.Errorf("proposal %s = %s, want %s", p.ProposalID, p.Decision, want)
		}
	}
	runID := uuid.MustParse(run)
	var snapshot []rowSnapshot
	var raw []byte
	if err := db.pool.QueryRow(db.ctx, `SELECT rollback_snapshot FROM dream_runs WHERE tenant_id=$1 AND dream_run_id=$2`,
		db.tenant, runID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &snapshot); err != nil || len(snapshot) != len(result.Proposals)-1 {
		t.Fatalf("rollback snapshot has %d rows, %v", len(snapshot), err)
	}
	for _, row := range snapshot {
		if row.Key.ID == uuid.Nil || len(row.After) == 0 || row.Key.ID == stale {
			t.Fatalf("invalid affected row in snapshot: %+v", row.Key)
		}
	}
	var staleState, pinnedState, edgeState string
	for id, state := range map[uuid.UUID]*string{stale: &staleState, pinned: &pinnedState} {
		if err := db.pool.QueryRow(db.ctx, `SELECT lifecycle_state FROM memory_episodes WHERE tenant_id=$1 AND episode_id=$2`,
			db.tenant, id).Scan(state); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.pool.QueryRow(db.ctx, `SELECT trust_state FROM kg_edges WHERE tenant_id=$1 AND edge_id=$2`,
		db.tenant, edge).Scan(&edgeState); err != nil {
		t.Fatal(err)
	}
	if staleState != "active" || pinnedState != "deprioritised" || edgeState != "verified" {
		t.Fatalf("states after review: stale=%s pinned=%s edge=%s", staleState, pinnedState, edgeState)
	}
	var pairs, demoted, rules, version int
	for _, check := range []struct {
		query string
		dest  *int
		args  []any
	}{
		{`SELECT cooccurrence_count FROM kg_entity_cooccurrences WHERE tenant_id=$1`, &pairs, nil},
		{`SELECT count(*) FROM memory_episodes WHERE tenant_id=$1 AND episode_id=ANY($2::uuid[]) AND lifecycle_state='deprioritised'`, &demoted, []any{duplicateIDs}},
		{`SELECT count(*) FROM experience_rules WHERE tenant_id=$1 AND trust_state='verified' AND recurrence_sessions=3
			AND embedding_model='bge-m3-int8' AND embedding_dim=1024 AND vector_dims(embedding)=1024
			AND abs(l2_norm(embedding)-1) < 0.001`, &rules, nil},
		{`SELECT version_no FROM mental_models WHERE tenant_id=$1 AND topic_slug='write-locks' AND is_pinned_briefing`, &version, nil},
	} {
		if err := db.pool.QueryRow(db.ctx, check.query, append([]any{db.tenant}, check.args...)...).Scan(check.dest); err != nil {
			t.Fatal(err)
		}
	}
	if pairs != 3 || demoted != 2 || rules != 2 || version != 8 {
		t.Fatalf("expected applied pair, episode, rule, model changes, got %d %d %d %d", pairs, demoted, rules, version)
	}
	assertAppliedModelLineage(t, db, runID)

	// A concurrent edit must make the whole rollback atomic, including rows
	// that would otherwise be restored earlier in reverse order.
	afterReview := db.liveRows(t)
	db.exec(t, `UPDATE kg_edges SET confidence = 0.9 WHERE tenant_id=$1 AND edge_id=$2`, edge)
	concurrentEdit := db.liveRows(t)
	if err := e.Rollback(db.ctx, run); err == nil {
		t.Fatal("rollback overwrote a subsequent edit")
	}
	if got := db.liveRows(t); !reflect.DeepEqual(got, concurrentEdit) {
		t.Fatal("failed rollback partially changed live rows")
	}
	db.exec(t, `UPDATE kg_edges SET confidence = 0.7 WHERE tenant_id=$1 AND edge_id=$2`, edge)
	if got := db.liveRows(t); !reflect.DeepEqual(got, afterReview) {
		t.Fatal("test fixture did not restore the post-review state")
	}

	if err := e.Rollback(db.ctx, run); err != nil {
		t.Fatal(err)
	}
	if after := db.liveRows(t); !reflect.DeepEqual(before, after) {
		for table, want := range before {
			if after[table] != want {
				t.Errorf("rollback changed rows in %s", table)
			}
		}
	}
	result, err = e.Inspect(db.ctx, db.tenant, run)
	if err != nil || result.Run.Status != "rolled_back" {
		t.Fatalf("rollback status: %s, %v", result.Run.Status, err)
	}
}

func assertStagedModelLineage(t *testing.T, db dreamDB, runID, priorTurn uuid.UUID) {
	t.Helper()
	proposals, err := sqlcgen.New(db.pool).ListDreamProposalsByRun(db.ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range proposals {
		if len(p.EvidenceSessionIds) == 0 || p.EvidenceTurnIds == nil {
			t.Fatalf("missing lineage arrays on %s proposal", p.ActionType)
		}
		if p.ActionType == "upsert_mental_model" && p.TargetID.Valid &&
			(!slices.Contains(p.EvidenceSessionIds, "prior-model-session") || !slices.Contains(p.EvidenceTurnIds, priorTurn)) {
			t.Fatal("updated model proposal lost prior lineage")
		}
	}
}

func assertAppliedModelLineage(t *testing.T, db dreamDB, runID uuid.UUID) {
	t.Helper()
	proposals, err := sqlcgen.New(db.pool).ListDreamProposalsByRun(db.ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	var inserted, updated bool
	for _, p := range proposals {
		if p.ActionType != "upsert_mental_model" || p.Decision != "accepted" {
			continue
		}
		var change modelChange
		if err := json.Unmarshal(p.AfterState, &change); err != nil {
			t.Fatal(err)
		}
		var sessions []string
		var turns []uuid.UUID
		err := db.pool.QueryRow(db.ctx, `SELECT evidence_session_ids,evidence_turn_ids FROM mental_models
			WHERE tenant_id=$1 AND scope_domain=$2 AND topic_slug=$3`, db.tenant, change.Evidence.Scope, change.TopicSlug).Scan(&sessions, &turns)
		if err != nil || len(sessions) == 0 || len(turns) == 0 ||
			!slices.Equal(sessions, change.EvidenceSessionIDs) || !slices.Equal(turns, change.EvidenceTurnIDs) {
			t.Fatalf("model %s persisted lineage = %v %v (%v), want %v %v", change.TopicSlug,
				sessions, turns, err, change.EvidenceSessionIDs, change.EvidenceTurnIDs)
		}
		inserted = inserted || !p.TargetID.Valid
		updated = updated || p.TargetID.Valid
	}
	if !inserted || !updated {
		t.Fatal("expected both inserted and updated mental models")
	}
}

func TestDreamPG18QueueAndReject(t *testing.T) {
	db := openDreamDB(t)
	e := NewEngine(db.pool, config.Config{TenantID: db.tenant})
	from := db.now.Add(-time.Hour)
	db.episode(t, "queue-old", "old episode", "user_explicit", "Old enough to archive.", db.now.AddDate(-1, 0, 0), false)
	before := db.liveRows(t)
	req := core.DreamTriggerRequest{From: &from, To: &db.now}
	first, err := e.TriggerAsync(db.ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	next, err := e.TriggerAsync(db.ctx, req)
	if err != nil || first != next {
		t.Fatalf("queue replay = %+v, %v", next, err)
	}
	var payload json.RawMessage
	var jobType string
	if err := db.pool.QueryRow(db.ctx, `SELECT job_type,payload FROM memory_jobs WHERE tenant_id=$1 AND job_id=$2`,
		db.tenant, uuid.MustParse(first.JobID)).Scan(&jobType, &payload); err != nil || jobType != "dream_run" {
		t.Fatalf("queued job = %s, %v", jobType, err)
	}
	for range 2 {
		if err := e.RunDreamJob(db.ctx, db.tenant, payload); err != nil {
			t.Fatal(err)
		}
	}
	var count int
	if err := db.pool.QueryRow(db.ctx, `SELECT count(*) FROM dream_runs WHERE tenant_id=$1`, db.tenant).Scan(&count); err != nil || count != 1 {
		t.Fatalf("queued run count = %d, %v", count, err)
	}
	result, err := e.Inspect(db.ctx, db.tenant, "")
	if err != nil {
		t.Fatal(err)
	}
	other := NewEngine(db.pool, config.Config{TenantID: "unrelated_test_tenant"})
	if err := other.ApplyDecision(db.ctx, result.Run.DreamRunID, "accept", nil); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("cross-tenant review returned %v", err)
	}
	if err := e.ApplyDecision(db.ctx, result.Run.DreamRunID, "reject", nil); err != nil {
		t.Fatal(err)
	}
	result, err = e.Inspect(db.ctx, db.tenant, "")
	if err != nil || result.Run.Status != "discarded" || len(result.Proposals) != 1 ||
		result.Proposals[0].Decision != "rejected" || !reflect.DeepEqual(before, db.liveRows(t)) {
		t.Fatalf("reject status = %s, error = %v", result.Run.Status, err)
	}

	discarded := result.Run.DreamRunID
	retry, err := e.TriggerAsync(db.ctx, req)
	if err != nil || retry.JobID == first.JobID {
		t.Fatalf("discarded run did not yield a fresh job: %v", err)
	}
	replayed, err := e.TriggerAsync(db.ctx, req)
	if err != nil || replayed != retry {
		t.Fatalf("fresh job was duplicated: %v", err)
	}
	if err := e.RunDreamJob(db.ctx, db.tenant, payload); err != nil {
		t.Fatal(err)
	}
	applied, err := e.Inspect(db.ctx, db.tenant, "")
	if err != nil || applied.Run.DreamRunID == discarded || applied.Run.Status != "staged" {
		t.Fatalf("discarded window was not restaged: %+v, %v", applied.Run, err)
	}
	if err := other.ApplyDecisionForTenant(db.ctx, db.tenant, applied.Run.DreamRunID, "accept", nil); err != nil {
		t.Fatal(err)
	}
	if err := other.RollbackForTenant(db.ctx, other.tenantID, applied.Run.DreamRunID); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("cross-tenant rollback returned %v", err)
	}
	if err := other.RollbackForTenant(db.ctx, db.tenant, applied.Run.DreamRunID); err != nil {
		t.Fatal(err)
	}
	for _, status := range []sqlcgen.JobStatusEnum{sqlcgen.JobStatusEnumDeadLetter, sqlcgen.JobStatusEnumCompleted} {
		fresh, err := e.TriggerAsync(db.ctx, req)
		if err != nil || fresh.JobID == retry.JobID {
			t.Fatalf("window could not be retriggered: %v", err)
		}
		db.exec(t, `UPDATE memory_jobs SET status=$3 WHERE tenant_id=$1 AND job_id=$2`, uuid.MustParse(fresh.JobID), status)
		retry = fresh
	}
	fresh, err := e.TriggerAsync(db.ctx, req)
	if err != nil || fresh.JobID == retry.JobID {
		t.Fatalf("completed job prevented retriggering: %v", err)
	}
	if err := e.RunDreamJob(db.ctx, db.tenant, payload); err != nil {
		t.Fatal(err)
	}
	restarted, err := e.Inspect(db.ctx, db.tenant, "")
	if err != nil || restarted.Run.DreamRunID == applied.Run.DreamRunID || restarted.Run.Status != "staged" {
		t.Fatalf("rolled-back window was not restaged: %+v, %v", restarted.Run, err)
	}
}

func TestSynthesizedStandaloneEdgeRequiresLivePairedEpisode(t *testing.T) {
	db := openDreamDB(t)
	entity := db.insert(t, "INSERT INTO kg_entities(tenant_id,scope_domain,canonical_name,entity_type) VALUES($1,'work','Atlas','tool') RETURNING entity_id")
	const sentence = "Atlas uses a verified local release key."
	edge := db.graphEdge(t, entity, "release", "assistant_derived", sentence, []uuid.UUID{}...)
	db.exec(t, "UPDATE kg_edges SET trust_state='verified', mention_policy='proactive_ok',disclosure_channel='explicit' WHERE tenant_id=$1")
	check := func(want int, sessions ...string) {
		t.Helper()
		tx, err := db.pool.Begin(db.ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(db.ctx)
		got, err := priorModelEdges(db.ctx, tx, db.tenant, "work", []uuid.UUID{edge}, sessions)
		if err != nil || len(got) != want {
			t.Fatalf("eligible=%v want %d err=%v", got, want, err)
		}
	}
	check(0, "release")
	db.episode(t, "release", "release", "assistant_derived", sentence, db.now, false)
	db.exec(t, "UPDATE memory_episodes SET trust_state='verified',mention_policy='proactive_ok',disclosure_channel='explicit' WHERE tenant_id=$1")
	check(0)
	check(0, "other")
	check(1, "release")
	db.exec(t, "UPDATE memory_episodes SET summary_text='corrected' WHERE tenant_id=$1")
	check(0, "release")
	db.exec(t, "UPDATE memory_episodes SET summary_text=$2,mention_policy='implicit_only' WHERE tenant_id=$1", sentence)
	check(0, "release")
	db.exec(t, "UPDATE memory_episodes SET mention_policy='proactive_ok' WHERE tenant_id=$1")
	db.exec(t, "UPDATE kg_edges SET source_turn_ids=ARRAY[uuidv7()] WHERE tenant_id=$1")
	check(0, "release")
}

func TestTaskPG18(t *testing.T) {
	db := openDreamDB(t)
	e := NewEngine(db.pool, config.Config{TenantID: db.tenant})
	const quote = "纸船项目发布前必须核对目录"
	turn := db.turn(t, "sample", "interactive", "assistant_derived", quote)
	ctx, tenant := db.ctx, db.tenant
	id, err := e.Delegate(ctx, tenant, []uuid.UUID{turn})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = e.ClaimTask(ctx, "other", id); err == nil {
		t.Fatal("cross tenant")
	}
	c, err := e.ClaimTask(ctx, tenant, id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = e.ClaimTask(ctx, tenant, id); err == nil {
		t.Fatal("double lease")
	}
	db.exec(t, "UPDATE dream_tasks SET lease_until=now()-interval '1 minute' WHERE tenant_id=$1")
	in := TaskResult{id, c.LeaseID, "发布检查", []string{"发布前逐章核对"}, []string{quote}}
	c, err = e.ClaimTask(ctx, tenant, id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = e.SubmitTask(ctx, tenant, in); err == nil {
		t.Fatal("stale lease")
	}
	in.LeaseID = c.LeaseID
	in.Quotes[0] = "不存在的错误原文"
	if _, err = e.SubmitTask(ctx, tenant, in); err == nil {
		t.Fatal("bad quote")
	}
	in.Quotes[0] = quote
	before := db.liveRows(t)
	r, err := e.SubmitTask(ctx, tenant, in)
	if err != nil {
		t.Fatal(err)
	}
	if replay, err := e.SubmitTask(ctx, tenant, in); err != nil || replay != r {
		t.Fatal(replay, err)
	}
	in.Title = "换标题"
	if _, err = e.SubmitTask(ctx, tenant, in); err == nil {
		t.Fatal("changed retry")
	}
	result, err := e.Inspect(ctx, tenant, r.RunID)
	if err != nil || result.Run.Status != "staged" || len(result.Proposals) != 1 || !reflect.DeepEqual(before, db.liveRows(t)) {
		t.Fatal(err, result.Run)
	}
	if err = e.ApplyDecisionForTenant(ctx, tenant, r.RunID, "accept", nil); err != nil {
		t.Fatal(err)
	}
	id, err = e.Delegate(ctx, tenant, []uuid.UUID{turn})
	if err != nil {
		t.Fatal(err)
	}
	db.exec(t, "UPDATE conversation_turns SET erased_at=now() WHERE tenant_id=$1")
	if _, err = e.ClaimTask(ctx, tenant, id); err == nil {
		t.Fatal("erased source")
	}
}

func TestTaskQuoteRefsPG18(t *testing.T) {
	db := openDreamDB(t)
	e := NewEngine(db.pool, config.Config{TenantID: db.tenant})
	const first = "纸船项目发布前必须逐章核对目录。"
	const excerpt = "审核时核对图表和正文是否一致。"
	ids := []uuid.UUID{
		db.turn(t, "book", "interactive", "user_explicit", first),
		db.turn(t, "book", "interactive", "user_explicit", excerpt+strings.Repeat("甲", 301)),
	}
	id, err := e.Delegate(db.ctx, db.tenant, ids)
	if err != nil {
		t.Fatal(err)
	}
	c, err := e.ClaimTask(db.ctx, db.tenant, id)
	if err != nil {
		t.Fatal(err)
	}
	in := TaskResult{TaskID: id, LeaseID: c.LeaseID, Title: "发布检查", Points: []string{"检查目录、图表与正文。"}}
	for _, quotes := range [][]string{{"T1"}, {"T2", excerpt}, {"T1", "T1"}, {"T1", "T2"}, {"T1", "T3"}} {
		in.Quotes = quotes
		if _, err = e.SubmitTask(db.ctx, db.tenant, in); err == nil {
			t.Fatal("accepted invalid refs", quotes)
		}
	}
	in.Quotes = []string{c.Items[0].Ref, excerpt}
	r, err := e.SubmitTask(db.ctx, db.tenant, in)
	if err != nil {
		t.Fatal(err)
	}
	if in.Quotes[0] != "T1" {
		t.Fatal("mutated caller's payload")
	}
	again, err := e.SubmitTask(db.ctx, db.tenant, in)
	if err != nil || again != r {
		t.Fatal(again, err)
	}
	got, err := e.Inspect(db.ctx, db.tenant, r.RunID)
	if err != nil || got.Run.Status != "staged" || len(got.Proposals) != 1 ||
		!slices.Equal(got.Proposals[0].EvidenceQuotes, []string{first, excerpt}) {
		t.Fatal("expected original evidence in staged proposal", err)
	}
}

func TestTaskPG18SourceGuards(t *testing.T) {
	db := openDreamDB(t)
	e := NewEngine(db.pool, config.Config{TenantID: db.tenant})
	const text = "发布前逐章核对目录"
	id := db.turn(t, "task-guard", "interactive", "user_explicit", text)
	ctx, tenant := db.ctx, db.tenant
	if _, err := e.Delegate(ctx, tenant, []uuid.UUID{id, id}); err == nil {
		t.Fatal("duplicate sources")
	}
	task, err := e.Delegate(ctx, tenant, []uuid.UUID{id})
	if err != nil {
		t.Fatal(err)
	}
	c, err := e.ClaimTask(ctx, tenant, task)
	if err != nil {
		t.Fatal(err)
	}
	db.exec(t, "UPDATE conversation_turns SET clean_content=clean_content||'，仅此一次' WHERE tenant_id=$1")
	if _, err = e.SubmitTask(ctx, tenant, TaskResult{task, c.LeaseID, "发布检查", []string{text}, []string{text}}); !errors.Is(err, errSource) {
		t.Fatalf("changed source: %v", err)
	}
	db.exec(t, "UPDATE conversation_turns SET scope_domain='personal_life' WHERE tenant_id=$1")
	if _, err = e.Delegate(ctx, tenant, []uuid.UUID{id}); !errors.Is(err, errSource) {
		t.Fatalf("private source: %v", err)
	}
}

func TestDailyTaskPG18(t *testing.T) {
	db := openDreamDB(t)
	e := NewEngine(db.pool, config.Config{TenantID: db.tenant})
	claim := func() (TaskClaim, error) { return e.ClaimTask(db.ctx, db.tenant, "daily") }
	if _, err := claim(); err == nil {
		t.Fatal("daily mode should default off")
	}
	e.dailyTasks = true
	if out, err := claim(); err != nil || out.Status != "idle" {
		t.Fatal(out, err)
	}
	const quote = "纸船项目每次发布前都要核验目录和正文是否一致。"
	db.turn(t, "daily", "interactive", "user_explicit", quote)
	private := db.turn(t, "private", "interactive", "user_explicit", "这句话必须始终保留在私人会话中不能用于工作任务。")
	db.exec(t, "UPDATE conversation_turns SET scope_domain='personal_life' WHERE tenant_id=$1 AND turn_id=$2", private)
	type result struct {
		c   TaskClaim
		err error
	}
	ch := make(chan result, 2)
	for range 2 {
		go func() { c, err := claim(); ch <- result{c, err} }()
	}
	var task TaskClaim
	for range 2 {
		r := <-ch
		if r.err != nil {
			t.Fatal(r.err)
		}
		if r.c.Status == "idle" {
			continue
		}
		if task.TaskID != "" || len(r.c.Items) != 1 || r.c.Items[0].Text != quote {
			t.Fatal("bad claim", r.c)
		}
		task = r.c
	}
	if task.TaskID == "" {
		t.Fatal("no bundle")
	}
	db.exec(t, "UPDATE dream_tasks SET lease_until=now()-interval '1 minute' WHERE tenant_id=$1")
	next, err := claim()
	if err != nil || next.TaskID != task.TaskID || next.LeaseID == task.LeaseID {
		t.Fatal(next, err)
	}
	if _, err = e.SubmitTask(db.ctx, db.tenant, TaskResult{next.TaskID, next.LeaseID, "发布核验", []string{quote}, []string{quote}}); err != nil {
		t.Fatal(err)
	}
	db.turn(t, "later", "interactive", "user_explicit", "另一份新的发布计划只允许明天整理到待审。")
	if c, err := claim(); err != nil || c.Status != "idle" {
		t.Fatal(c, err)
	}
}

func TestDailyTaskContextTagsPG18(t *testing.T) {
	for _, tag := range []string{"general", "knowledge", "project"} {
		t.Run(tag, func(t *testing.T) {
			db := openDreamDB(t)
			e := NewEngine(db.pool, config.Config{TenantID: db.tenant, DailyDreamTasks: true})
			const text = "会议结束后约定下次演示时补充完整的验收结果。"
			db.turn(t, "shared", "interactive", "user_explicit", text)
			db.exec(t, "UPDATE conversation_turns SET scope_domain=$2 WHERE tenant_id=$1", tag)
			c, err := e.ClaimTask(db.ctx, db.tenant, "daily")
			if err != nil || c.ScopeDomain != tag || len(c.Items) != 1 || c.Items[0].Text != text {
				t.Fatal(c, err)
			}
			r, err := e.SubmitTask(db.ctx, db.tenant, TaskResult{c.TaskID, c.LeaseID, "下次演示", []string{"约定补充验收结果。"}, []string{text}})
			if err != nil || r.Status != "staged" {
				t.Fatal(r, err)
			}
		})
	}
}

func TestPersonalTaskPG18(t *testing.T) {
	db := openDreamDB(t)
	tenant, ctx := db.tenant, db.ctx
	e := NewEngine(db.pool, config.Config{TenantID: tenant, DailyDreamTasks: true, PersonalDreamTasks: true, ForceWorkMode: true})
	disabled := NewEngine(db.pool, config.Config{TenantID: tenant, DailyDreamTasks: true})
	const quote = "周末有空时我喜欢去公园散步，看看新开的花。"
	turn := db.turn(t, "personal", "interactive", "user_explicit", quote)
	db.exec(t, "UPDATE conversation_turns SET scope_domain='personal_life' WHERE tenant_id=$1")
	if c, err := disabled.ClaimTask(ctx, tenant, "daily"); err != nil || c.Status != "idle" {
		t.Fatal(c.Status, err)
	}
	work := db.turn(t, "office", "interactive", "user_explicit", "测试工作材料")
	if _, err := e.Delegate(ctx, tenant, []uuid.UUID{turn, work}); !errors.Is(err, errSource) {
		t.Fatal("scope confusion", err)
	}
	c, err := e.ClaimTask(ctx, tenant, "daily")
	if err != nil || c.ScopeDomain != "personal_life" || len(c.Items) != 1 || c.Items[0].Text != quote {
		t.Fatal(c, err)
	}
	in := TaskResult{c.TaskID, c.LeaseID, "周末散步", []string{"有空时喜欢去公园散步。"}, []string{quote}}
	if _, err = disabled.SubmitTask(ctx, tenant, in); !errors.Is(err, errSource) {
		t.Fatal(err)
	}
	r, err := e.SubmitTask(ctx, tenant, in)
	if err != nil {
		t.Fatal(err)
	}
	if err = e.ApplyDecisionForTenant(ctx, tenant, r.RunID, "accept", nil); err != nil {
		t.Fatal(err)
	}
	var scope string
	if err = db.pool.QueryRow(ctx, "SELECT scope_domain FROM mental_models WHERE tenant_id=$1", tenant).Scan(&scope); err != nil || scope != "personal_life" {
		t.Fatal(scope, err)
	}
}

func TestMaskTaskPG18(t *testing.T) {
	db := openDreamDB(t)
	tenant, ctx := db.tenant, db.ctx
	e := NewEngine(db.pool, config.Config{TenantID: tenant, DailyDreamTasks: true, PersonalDreamTasks: true})
	const quote = "今晚散步时碰到一只橘猫，在树下晒太阳。"
	space := "mask:" + strings.Repeat("a", 64)
	turn := db.turn(t, "qq:orange:aurabot:"+space+":"+strings.Repeat("b", 64), "interactive", "assistant_derived", quote)
	db.exec(t, "UPDATE conversation_turns SET scope_domain='personal_life',channel='qq_aurabot' WHERE tenant_id=$1")
	if _, err := e.Delegate(ctx, tenant, []uuid.UUID{turn}); !errors.Is(err, errSource) {
		t.Fatal(err)
	}
	db.exec(t, "INSERT INTO mask_spaces(tenant_id,mask_id,owner_hash,space) VALUES($1,'orange','owner',$2)", space)
	db.exec(t, `INSERT INTO runtime_settings(tenant_id,setting_key,setting_value) VALUES($1,'masks.v1','{"masks":[{"id":"orange","enabled":true,"dream":true}]}')`)
	defer db.exec(t, "DELETE FROM mask_spaces WHERE tenant_id=$1")
	defer db.exec(t, "DELETE FROM runtime_settings WHERE tenant_id=$1")
	c, err := e.ClaimTask(ctx, tenant, "daily")
	if err != nil || len(c.Items) != 1 {
		t.Fatal(c, err)
	}
	in := TaskResult{c.TaskID, c.LeaseID, "橘猫", []string{"散步时看到橘猫。"}, []string{quote}}
	db.exec(t, `UPDATE runtime_settings SET setting_value='{"masks":[]}' WHERE tenant_id=$1`)
	if _, err = e.SubmitTask(ctx, tenant, in); !errors.Is(err, errSource) {
		t.Fatal("revoked mask", err)
	}
	db.exec(t, `UPDATE runtime_settings SET setting_value='{"masks":[{"id":"orange","enabled":true,"dream":true}]}' WHERE tenant_id=$1`)
	r, err := e.SubmitTask(ctx, tenant, in)
	if err != nil {
		t.Fatal(err)
	}
	if err = e.ApplyDecisionForTenant(ctx, tenant, r.RunID, "accept", nil); err != nil {
		t.Fatal(err)
	}
}
