package memory

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

func TestAuditDBAssistantInsightCannotSupersedeVerifiedEdge(t *testing.T) {
	pool, svc, tenant := integrationMemory(t)
	ctx := t.Context()
	baseline := requireInsight(t, svc, core.InsightInput{
		SessionID: "confirmed", Summary: "I live in Fontaine", TrustTier: core.TrustUserExplicit,
		SubjectEntity: "User", Predicate: "lives_in", ObjectValue: "Fontaine",
	})
	newer := requireInsight(t, svc, core.InsightInput{
		SessionID: "inferred", Summary: "The user moved to Liyue", TrustTier: core.TrustAssistantDerived,
		SubjectEntity: "User", Predicate: "lives_in", ObjectValue: "Liyue",
	})
	var episodeState, edgeState string
	var conflict bool
	err := pool.QueryRow(ctx, `SELECT e.trust_state::text, g.trust_state::text, g.conflict_flag
		FROM memory_episodes e JOIN kg_edges g ON g.tenant_id = e.tenant_id
		WHERE e.tenant_id = $1 AND e.episode_id = $2 AND g.edge_id = $3`, tenant, newer.EpisodeID, newer.EdgeID).
		Scan(&episodeState, &edgeState, &conflict)
	if err != nil || newer.TrustState != "candidate" || episodeState != "candidate" || edgeState != "candidate" || !conflict {
		t.Fatalf("assistant insight = %+v, episode=%s edge=%s conflict=%t, %v", newer, episodeState, edgeState, conflict, err)
	}
	repeated := requireInsight(t, svc, core.InsightInput{
		SessionID: "repeated", Summary: "The user lives in Fontaine", TrustTier: core.TrustAssistantDerived,
		SubjectEntity: "User", Predicate: "lives_in", ObjectValue: "Fontaine",
	})
	if repeated.ConflictFlag || repeated.TrustState != "verified" {
		t.Fatalf("same-value insight caused unexpected conflict: %+v", repeated)
	}
	nonConflicting := requireInsight(t, svc, core.InsightInput{
		SessionID: "clean-agent", Summary: "The user enjoys pour-over coffee.", TrustTier: core.TrustAssistantDerived,
		SubjectEntity: "User", Predicate: "prefers_style", ObjectValue: "pour-over coffee",
	})
	if nonConflicting.TrustState != "verified" || nonConflicting.ConflictFlag {
		t.Fatalf("non-conflicting assistant insight = %+v, want verified", nonConflicting)
	}
	var intact bool
	err = pool.QueryRow(ctx, `SELECT trust_state = 'verified' AND upper_inf(valid_period)
		AND upper_inf(system_period) AND superseded_by_edge_id IS NULL AND proof_count = 1
		FROM kg_edges WHERE tenant_id = $1 AND edge_id = $2`, tenant, baseline.EdgeID).Scan(&intact)
	if err != nil || !intact {
		t.Fatalf("original verified edge intact = %t, %v", intact, err)
	}
}

func TestAuditDBBranchReplayKeepsOriginalScope(t *testing.T) {
	pool, svc, tenant := integrationMemory(t)
	ctx := t.Context()
	const session = "branched"
	ingest := func(scope string, want int, messages ...string) {
		t.Helper()
		turns := make([]core.TurnIngestRecord, len(messages))
		for i, content := range messages {
			role := "user"
			if i%2 == 1 {
				role = "assistant"
			}
			turns[i] = core.TurnIngestRecord{SessionID: session, ScopeDomain: scope, Role: role, RawContent: content}
		}
		if n, err := svc.IngestTurnsAtomic(ctx, turns, "extract"); err != nil || n != want {
			t.Fatalf("ingest %v = %d, %v, want %d", messages, n, err, want)
		}
	}
	ingest("personal_life", 4, "A", "ok", "C", "ok")
	ingest("work", 2, "A", "ok", "E", "ok")
	ingest("work", 1, "A", "ok", "E", "ok", "G")
	ingest("work", 0, "A", "ok", "E", "ok")

	var work, personal []string
	var workOpening string
	err := pool.QueryRow(ctx, `SELECT
		array_agg(clean_content ORDER BY created_at, turn_id) FILTER (WHERE scope_domain = 'work'),
		array_agg(clean_content ORDER BY created_at, turn_id) FILTER (WHERE scope_domain = 'personal_life'),
		max(turn_chain_hash) FILTER (WHERE clean_content = 'E' AND scope_domain = 'work')
		FROM conversation_turns WHERE tenant_id = $1 AND session_id = $2`, tenant, session).Scan(&work, &personal, &workOpening)
	a := svc.ComputeChainHash("genesis", "user", "A")
	b := svc.ComputeChainHash(a, "assistant", "ok")
	if err != nil || !slices.Equal(work, []string{"E", "ok", "G"}) || !slices.Equal(personal, []string{"A", "ok", "C", "ok"}) ||
		workOpening != svc.ComputeChainHash(b, "user", "E") {
		t.Fatalf("branch work=%v personal=%v first work hash=%q, %v", work, personal, workOpening, err)
	}
}

func TestAuditDBForgetRedactsDreamLineage(t *testing.T) {
	pool, svc, tenant := integrationMemory(t)
	ctx := t.Context()
	const session = "private-session"
	turn := core.TurnIngestRecord{SessionID: session, Role: "user", RawContent: "Private details", TrustTier: core.TrustUserExplicit}
	if n, err := svc.IngestTurnsAtomic(ctx, []core.TurnIngestRecord{turn}, "extract"); err != nil || n != 1 {
		t.Fatalf("ingest = %d, %v", n, err)
	}
	insertID := func(query string, args ...any) uuid.UUID {
		t.Helper()
		var id uuid.UUID
		if err := pool.QueryRow(ctx, query, args...).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	turnID := insertID(`SELECT turn_id FROM conversation_turns WHERE tenant_id = $1 AND session_id = $2`, tenant, session)
	insight := requireInsight(t, svc, core.InsightInput{
		SessionID: session, Summary: "I live in Fontaine", TrustTier: core.TrustUserExplicit,
		SubjectEntity: "User", Predicate: "lives_in", ObjectValue: "Fontaine",
	})
	edgeID, episodeID := uuid.MustParse(insight.EdgeID), uuid.MustParse(insight.EpisodeID)
	if _, err := pool.Exec(ctx, `UPDATE kg_edges SET source_session_id = 'other-session', source_turn_ids = ARRAY[$3::uuid]
		WHERE tenant_id = $1 AND edge_id = $2`, tenant, edgeID, turnID); err != nil {
		t.Fatal(err)
	}
	model := func(slug string, sessions []string, turns, edges []uuid.UUID) uuid.UUID {
		return insertID(`INSERT INTO mental_models (tenant_id, topic_slug, title, markdown_content,
			evidence_session_ids, evidence_turn_ids, source_edge_ids)
			VALUES ($1, $2, $2, 'model notes', $3, $4, $5) RETURNING model_page_id`, tenant, slug, sessions, turns, edges)
	}
	model("by-session", []string{session}, []uuid.UUID{}, []uuid.UUID{})
	model("by-turn", []string{}, []uuid.UUID{turnID}, []uuid.UUID{})
	tainted := model("by-edge", []string{}, []uuid.UUID{}, []uuid.UUID{edgeID})
	unrelated := model("unrelated", []string{"unrelated-session"}, []uuid.UUID{}, []uuid.UUID{})

	staged := insertID(`INSERT INTO dream_runs (tenant_id, watermark_from, watermark_to, status,
		unified_diff_md, narrative_diary, rollback_snapshot) VALUES ($1, now(), now(), 'staged', 'private diff',
		'private diary', '{"private":"rollback"}') RETURNING dream_run_id`, tenant)
	decidedAt := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	applied := insertID(`INSERT INTO dream_runs (tenant_id, watermark_from, watermark_to, status,
		unified_diff_md, rollback_snapshot, decided_at) VALUES ($1, now(), now(), 'applied', 'private diff',
		'{"private":"rollback"}', $2) RETURNING dream_run_id`, tenant, decidedAt)
	proposal := func(run uuid.UUID, key, table, decision string, target *uuid.UUID, sessions []string, turns []uuid.UUID) uuid.UUID {
		return insertID(`INSERT INTO dream_proposals (dream_run_id, operation_hash, phase, action_type, risk_level,
			target_table, target_id, decision, before_state, after_state, evidence_quotes, evidence_session_ids, evidence_turn_ids)
			VALUES ($1, $2, 'deep', 'fixture', 'high_review', $3, $4, $5, '{"private":"before"}',
			'{"private":"after"}', '["private quote"]', $6, $7) RETURNING proposal_id`, run, key, table, target, decision, sessions, turns)
	}
	redacted := []uuid.UUID{
		proposal(staged, "session", "mental_models", "pending", nil, []string{session}, []uuid.UUID{}),
		proposal(staged, "turn", "mental_models", "pending", nil, []string{}, []uuid.UUID{turnID}),
		proposal(staged, "episode", "memory_episodes", "pending", &episodeID, []string{}, []uuid.UUID{}),
		proposal(staged, "edge", "kg_edges", "pending", &edgeID, []string{}, []uuid.UUID{}),
		proposal(applied, "model", "mental_models", "accepted", &tainted, []string{}, []uuid.UUID{}),
	}
	untouched := proposal(staged, "unrelated", "mental_models", "pending", &unrelated, []string{}, []uuid.UUID{})
	result, err := svc.Forget(ctx, core.ForgetRequest{SessionID: session})
	if err != nil || !result.SessionForgotten || result.TurnsErased != 1 || result.ModelsDeleted != 3 || result.DreamProposalsRedacted != int64(len(redacted)) {
		t.Fatalf("forget result = %+v, %v", result, err)
	}
	var keptModels []uuid.UUID
	err = pool.QueryRow(ctx, `SELECT ARRAY(SELECT model_page_id FROM mental_models WHERE tenant_id = $1)`, tenant).Scan(&keptModels)
	if err != nil || !slices.Equal(keptModels, []uuid.UUID{unrelated}) {
		t.Fatalf("remaining models = %v, %v", keptModels, err)
	}
	var redactedCount int
	err = pool.QueryRow(ctx, `SELECT count(*) FROM dream_proposals WHERE proposal_id = ANY($1::uuid[])
		AND evidence_quotes = '[]'::jsonb AND before_state IS NULL
		AND after_state = '{"redacted":true,"reason":"session_forgotten"}'::jsonb
		AND evidence_session_ids = '{}' AND evidence_turn_ids = '{}'
		AND decision = CASE WHEN dream_run_id = $2 THEN 'accepted' ELSE 'rejected' END`, redacted, applied).Scan(&redactedCount)
	if err != nil || redactedCount != len(redacted) {
		t.Fatalf("sanitized proposals = %d, %v", redactedCount, err)
	}
	var intact bool
	err = pool.QueryRow(ctx, `SELECT decision = 'pending' AND evidence_quotes = '["private quote"]'::jsonb
		FROM dream_proposals WHERE proposal_id = $1`, untouched).Scan(&intact)
	if err != nil || !intact {
		t.Fatalf("unrelated proposal intact = %t, %v", intact, err)
	}
	const marker = "[REDACTED: source session forgotten]"
	for _, run := range []uuid.UUID{staged, applied} {
		var status, diff string
		var diary *string
		var snapshotCleared bool
		var decisionTime time.Time
		err := pool.QueryRow(ctx, `SELECT status, unified_diff_md, narrative_diary, rollback_snapshot IS NULL, decided_at
			FROM dream_runs WHERE dream_run_id = $1`, run).Scan(&status, &diff, &diary, &snapshotCleared, &decisionTime)
		if err != nil || diff != marker || !snapshotCleared {
			t.Fatalf("run %s diff=%q snapshot cleared=%t, %v", run, diff, snapshotCleared, err)
		}
		if run == staged && (status != "discarded" || diary == nil || *diary != marker || decisionTime.IsZero()) ||
			run == applied && (status != "applied" || diary != nil || !decisionTime.Equal(decidedAt)) {
			t.Fatalf("run %s status=%q diary=%v decided=%v", run, status, diary, decisionTime)
		}
	}
}

type auditExtractor struct{ ExtractedBatch }

func (e auditExtractor) Extract(context.Context, []sqlcgen.ConversationTurn) (ExtractedBatch, error) {
	return e.ExtractedBatch, nil
}

func TestAuditDBGroundedFactDoesNotVerifyHallucinatedSummary(t *testing.T) {
	pool, svc, tenant := integrationMemory(t)
	ctx := t.Context()
	const sentence = "I live in Fontaine"
	const summary = "The user lives in Fontaine"
	turn := core.TurnIngestRecord{SessionID: "extraction", Role: "user", RawContent: sentence, TrustTier: core.TrustUserExplicit}
	if n, err := svc.IngestTurnsAtomic(ctx, []core.TurnIngestRecord{turn}, "extract"); err != nil || n != 1 {
		t.Fatalf("ingest = %d, %v", n, err)
	}
	worker := NewWorkerForTenant(pool, auditExtractor{ExtractedBatch{Summary: summary, OneSentenceSum: sentence,
		Facts: []FactTriple{{Subject: "User", Predicate: "lives_in", Object: "Fontaine", Sentence: sentence}},
	}}, nil, tenant)
	if ok, err := worker.ProcessOnce(ctx); err != nil || !ok {
		t.Fatalf("worker = %t, %v", ok, err)
	}
	var gotSummary, state, fact string
	err := pool.QueryRow(ctx, `SELECT e.summary_text, e.trust_state::text, g.fact_sentence
		FROM memory_episodes e JOIN kg_edges g ON g.tenant_id = e.tenant_id AND g.source_turn_ids = e.source_turn_ids
		WHERE e.tenant_id = $1 AND e.source_session_id = $2`, tenant, turn.SessionID).Scan(&gotSummary, &state, &fact)
	if err != nil || state != "verified" || gotSummary != summary || fact != sentence {
		t.Fatalf("clean extraction state=%q summary=%q fact=%q, %v", state, gotSummary, fact, err)
	}
	toolTurn := core.TurnIngestRecord{SessionID: "tool-session", Role: "tool", RawContent: "I live in Snezhnaya", TrustTier: core.TrustExternalUntrusted}
	if n, err := svc.IngestTurnsAtomic(ctx, []core.TurnIngestRecord{toolTurn}, "extract"); err != nil || n != 1 {
		t.Fatalf("tool ingest = %d, %v", n, err)
	}
	if ok, err := worker.ProcessOnce(ctx); !ok || err != nil {
		t.Fatalf("tool worker = %t, %v", ok, err)
	}
	var toolState string
	err = pool.QueryRow(ctx, `SELECT trust_state::text FROM memory_episodes WHERE tenant_id = $1 AND source_session_id = $2`,
		tenant, toolTurn.SessionID).Scan(&toolState)
	if err != nil || toolState != "quarantined" {
		t.Fatalf("tool episode state=%q, %v", toolState, err)
	}
}

func TestAuditDBBypassFingerprintsPersistPerSession(t *testing.T) {
	pool, svc, tenant := integrationMemory(t)
	ctx := t.Context()
	const session = "bypass"
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := pool.Exec(ctx, `DELETE FROM proxy_bypass_fingerprints WHERE tenant_id = $1`, tenant); err != nil {
			t.Error(err)
		}
	})
	if err := svc.RecordBypassFingerprints(ctx, "", session, []string{"a", "", "b", "a"}); err != nil {
		t.Fatal(err)
	}
	reader := NewService(pool, nil, tenant)
	got, err := reader.ListBypassFingerprints(ctx, tenant, session)
	slices.Sort(got)
	if err != nil || !slices.Equal(got, []string{"a", "b"}) {
		t.Fatalf("persisted fingerprints = %v, %v", got, err)
	}
	for _, scope := range [][2]string{{tenant, "other-session"}, {tenant + "_other", session}} {
		got, err := reader.ListBypassFingerprints(ctx, scope[0], scope[1])
		if err != nil || len(got) != 0 {
			t.Fatalf("other tenant/session read = %v, %v", got, err)
		}
	}
	if err := reader.ClearBypassFingerprint(ctx, "", session, "a"); err != nil {
		t.Fatal(err)
	}
	got, err = svc.ListBypassFingerprints(ctx, "", session)
	if err != nil || !slices.Equal(got, []string{"b"}) {
		t.Fatalf("remaining fingerprints = %v, %v", got, err)
	}
}

func TestAuditBypassFingerprintsWithoutDatabase(t *testing.T) {
	svc := NewService(nil, nil, "")
	ctx := t.Context()
	if err := svc.RecordBypassFingerprints(ctx, "", "session", []string{"a"}); err != nil {
		t.Fatal(err)
	}
	if got, err := svc.ListBypassFingerprints(ctx, "", "session"); len(got) != 0 || err != nil {
		t.Fatalf("no-database list = %v, %v", got, err)
	}
	if err := svc.ClearBypassFingerprint(ctx, "", "session", "a"); err != nil {
		t.Fatal(err)
	}
}
