package memory

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

func makeEpisodeRow(scope, session, content string, at time.Time) reflectionRow {
	var ts pgtype.Timestamptz
	if !at.IsZero() {
		ts = pgtype.Timestamptz{Time: at, Valid: true}
	}
	return reflectionRow{
		ID:              uuid.New(),
		Kind:            "episode",
		ScopeDomain:     scope,
		Content:         content,
		SourceSessionID: session,
		SourceTrustTier: sqlcgen.SourceTrustTierEnumUserExplicit,
		EventTime:       ts,
	}
}

func makeFactRow(scope, subject, predicate, objectKey, content string, exclusive bool, validFrom, validTo time.Time) reflectionRow {
	var fromTS, toTS pgtype.Timestamptz
	if !validFrom.IsZero() {
		fromTS = pgtype.Timestamptz{Time: validFrom, Valid: true}
	}
	if !validTo.IsZero() {
		toTS = pgtype.Timestamptz{Time: validTo, Valid: true}
	}
	return reflectionRow{
		ID:              uuid.New(),
		Kind:            "fact",
		ScopeDomain:     scope,
		Content:         content,
		SourceTrustTier: sqlcgen.SourceTrustTierEnumUserExplicit,
		EventTime:       fromTS,
		ValidTo:         toTS,
		Subject:         subject,
		Predicate:       predicate,
		ObjectKey:       objectKey,
		IsExclusive:     exclusive,
	}
}

func relationKinds(rels []core.EvidenceRelation, kind string) []core.EvidenceRelation {
	var out []core.EvidenceRelation
	for _, rel := range rels {
		if rel.Kind == kind {
			out = append(out, rel)
		}
	}
	return out
}

func TestReflectionChineseCausalNotTreatedAsProof(t *testing.T) {
	base := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	rows := []reflectionRow{
		makeEpisodeRow("work", "s1", "由于配置错误，连接失败。", base),
		makeEpisodeRow("work", "s2", "之所以任务积压，是因为连接失败。", base.Add(time.Minute)),
		makeEpisodeRow("work", "s3", "任务积压，因此队列告警。", base.Add(2*time.Minute)),
	}
	result := core.ReflectSynthesisResult{Topic: "配置错误"}
	analyzeEvidence(&result, rows)
	rendered := renderReflection(result)

	if len(result.Conflicts) != 0 {
		t.Fatalf("unexpected conflicts: %+v", result.Conflicts)
	}
	reported := relationKinds(result.Relations, "reported_cause")
	if len(reported) != 3 {
		t.Fatalf("expected 3 reported_cause relations, got %+v", reported)
	}
	chains := relationKinds(result.Relations, "possible_chain")
	if len(chains) != 2 {
		t.Fatalf("expected 2 possible_chain relations, got %+v", chains)
	}
	if canStageReflection(rows, result) {
		t.Fatal("reported_cause and possible_chain alone must never authorize staging a mental model")
	}
	for _, want := range []string{
		"记录所述因果，未经独立验证：配置错误 → 连接失败",
		"可能的关联链（不是因果证明）：配置错误 → 连接失败 → 任务积压",
		"可能的关联链（不是因果证明）：连接失败 → 任务积压 → 队列告警",
	} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("rendered output missing %q:\n%s", want, rendered)
		}
	}
	for _, rel := range result.Relations {
		if rel.Kind != "reported_cause" && rel.Kind != "possible_chain" {
			t.Fatalf("unexpected relation kind: %+v", rel)
		}
	}
}

func TestReflectionRejectsCrossDomainCyclesAndContradictoryChains(t *testing.T) {
	base := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)

	t.Run("cross_domain_never_chains", func(t *testing.T) {
		rows := []reflectionRow{
			makeEpisodeRow("work", "s1", "由于配置错误，连接失败。", base),
			makeEpisodeRow("personal_life", "s2", "连接失败，因此任务积压。", base.Add(time.Minute)),
		}
		result := core.ReflectSynthesisResult{Topic: "连接失败"}
		analyzeEvidence(&result, rows)
		if chains := relationKinds(result.Relations, "possible_chain"); len(chains) != 0 {
			t.Fatalf("cross-domain chain leaked: %+v", chains)
		}
		if canStageReflection(rows, result) {
			t.Fatal("cross-domain rows must not be staged")
		}
	})

	t.Run("two_node_cycle", func(t *testing.T) {
		rows := []reflectionRow{
			makeEpisodeRow("work", "s1", "由于配置错误，连接失败。", base),
			makeEpisodeRow("work", "s2", "之所以配置错误，是因为连接失败。", base.Add(time.Minute)),
			makeEpisodeRow("work", "s3", "连接失败，因此任务积压。", base.Add(2*time.Minute)),
		}
		result := core.ReflectSynthesisResult{Topic: "配置错误"}
		analyzeEvidence(&result, rows)
		if len(result.Conflicts) != 1 || result.Conflicts[0].Kind != "causal_disagreement" {
			t.Fatalf("expected 1 causal_disagreement conflict for 2-cycle, got %+v", result.Conflicts)
		}
		if chains := relationKinds(result.Relations, "possible_chain"); len(chains) != 0 {
			t.Fatalf("2-cycle must not emit possible_chain: %+v", chains)
		}
		if canStageReflection(rows, result) {
			t.Fatal("cyclic causal evidence must not be staged")
		}
		// Calling joinCauses directly must still refuse cyclic edges.
		joinCauses(&result)
		if chains := relationKinds(result.Relations, "possible_chain"); len(chains) != 0 {
			t.Fatalf("direct joinCauses emitted chain on 2-cycle: %+v", chains)
		}
	})

	t.Run("three_node_cycle", func(t *testing.T) {
		rows := []reflectionRow{
			makeEpisodeRow("work", "s1", "由于配置错误，连接失败。", base),
			makeEpisodeRow("work", "s2", "连接失败，因此任务积压。", base.Add(time.Minute)),
			makeEpisodeRow("work", "s3", "之所以配置错误，是因为任务积压。", base.Add(2*time.Minute)),
		}
		result := core.ReflectSynthesisResult{Topic: "配置错误"}
		analyzeEvidence(&result, rows)
		if len(result.Conflicts) != 1 || result.Conflicts[0].Kind != "causal_disagreement" {
			t.Fatalf("expected 1 causal_disagreement conflict for 3-cycle, got %+v", result.Conflicts)
		}
		if len(result.Conflicts[0].EvidenceIDs) != 3 {
			t.Fatalf("expected all 3 cycle evidence IDs, got %+v", result.Conflicts[0].EvidenceIDs)
		}
		if chains := relationKinds(result.Relations, "possible_chain"); len(chains) != 0 {
			t.Fatalf("3-cycle must not emit possible_chain: %+v", chains)
		}
		joinCauses(&result)
		if chains := relationKinds(result.Relations, "possible_chain"); len(chains) != 0 {
			t.Fatalf("direct joinCauses emitted chain on 3-cycle: %+v", chains)
		}
	})

	t.Run("contradictory_two_hop_chain", func(t *testing.T) {
		rows := []reflectionRow{
			makeEpisodeRow("work", "s1", "由于配置错误，连接失败。", base),
			makeEpisodeRow("work", "s2", "连接失败，因此任务积压。", base.Add(time.Minute)),
			makeEpisodeRow("work", "s3", "配置错误并未导致任务积压。", base.Add(2*time.Minute)),
		}
		result := core.ReflectSynthesisResult{Topic: "配置错误"}
		analyzeEvidence(&result, rows)
		if len(result.Conflicts) != 1 || result.Conflicts[0].Kind != "causal_disagreement" {
			t.Fatalf("expected contradictory chain conflict, got %+v", result.Conflicts)
		}
		if len(result.Conflicts[0].EvidenceIDs) != 3 {
			t.Fatalf("expected 3 evidence IDs on contradictory chain conflict, got %+v", result.Conflicts[0].EvidenceIDs)
		}
		if chains := relationKinds(result.Relations, "possible_chain"); len(chains) != 0 {
			t.Fatalf("contradictory chain must not emit possible_chain: %+v", chains)
		}
		joinCauses(&result)
		if chains := relationKinds(result.Relations, "possible_chain"); len(chains) != 0 {
			t.Fatalf("direct joinCauses emitted contradicted chain: %+v", chains)
		}
	})

	t.Run("contradictory_three_hop_chain", func(t *testing.T) {
		rows := []reflectionRow{
			makeEpisodeRow("work", "s1", "由于配置错误，连接失败。", base),
			makeEpisodeRow("work", "s2", "连接失败，因此任务积压。", base.Add(time.Minute)),
			makeEpisodeRow("work", "s3", "之所以队列告警，是因为任务积压。", base.Add(2*time.Minute)),
			makeEpisodeRow("work", "s4", "配置错误没有导致队列告警。", base.Add(3*time.Minute)),
		}
		result := core.ReflectSynthesisResult{Topic: "配置错误"}
		analyzeEvidence(&result, rows)
		if len(result.Conflicts) != 1 || result.Conflicts[0].Kind != "causal_disagreement" {
			t.Fatalf("expected 3-hop contradictory chain conflict, got %+v", result.Conflicts)
		}
		if chains := relationKinds(result.Relations, "possible_chain"); len(chains) != 0 {
			t.Fatalf("3-hop contradictory chain must not emit possible_chain: %+v", chains)
		}
		joinCauses(&result)
		if chains := relationKinds(result.Relations, "possible_chain"); len(chains) != 0 {
			t.Fatalf("direct joinCauses emitted 3-hop contradicted chain: %+v", chains)
		}
	})

	t.Run("unrelated_denial_does_not_block_clean_chain", func(t *testing.T) {
		rows := []reflectionRow{
			makeEpisodeRow("work", "s1", "由于配置错误，连接失败。", base),
			makeEpisodeRow("work", "s2", "连接失败，因此任务积压。", base.Add(time.Minute)),
			makeEpisodeRow("work", "s3", "网络升级并未导致磁盘满。", base.Add(2*time.Minute)),
		}
		result := core.ReflectSynthesisResult{Topic: "配置错误"}
		analyzeEvidence(&result, rows)
		if len(result.Conflicts) != 0 {
			t.Fatalf("unrelated denial should not create conflict: %+v", result.Conflicts)
		}
		if chains := relationKinds(result.Relations, "possible_chain"); len(chains) != 1 {
			t.Fatalf("expected 1 clean possible_chain, got %+v", chains)
		}
	})

	t.Run("cross_domain_denial_does_not_leak", func(t *testing.T) {
		rows := []reflectionRow{
			makeEpisodeRow("work", "s1", "由于配置错误，连接失败。", base),
			makeEpisodeRow("work", "s2", "连接失败，因此任务积压。", base.Add(time.Minute)),
			makeEpisodeRow("personal_life", "s3", "配置错误并未导致任务积压。", base.Add(2*time.Minute)),
		}
		result := core.ReflectSynthesisResult{Topic: "配置错误"}
		analyzeEvidence(&result, rows)
		if len(result.Conflicts) != 0 {
			t.Fatalf("cross-domain denial should not create work conflict: %+v", result.Conflicts)
		}
		chains := relationKinds(result.Relations, "possible_chain")
		if len(chains) != 1 || chains[0].Scope != "work" {
			t.Fatalf("expected 1 work possible_chain, got %+v", chains)
		}
	})

	t.Run("diamond_dag_is_not_cycle_and_tail_into_cycle_is_blocked", func(t *testing.T) {
		diamond := []reflectionRow{
			makeEpisodeRow("work", "s1", "由于配置错误，连接失败。", base),
			makeEpisodeRow("work", "s2", "连接失败，因此队列告警。", base.Add(time.Minute)),
			makeEpisodeRow("work", "s3", "配置错误，因此任务积压。", base.Add(2*time.Minute)),
			makeEpisodeRow("work", "s4", "之所以队列告警，是因为任务积压。", base.Add(3*time.Minute)),
		}
		resDiamond := core.ReflectSynthesisResult{Topic: "配置错误"}
		analyzeEvidence(&resDiamond, diamond)
		if len(resDiamond.Conflicts) != 0 {
			t.Fatalf("acyclic diamond DAG should not conflict: %+v", resDiamond.Conflicts)
		}
		if chains := relationKinds(resDiamond.Relations, "possible_chain"); len(chains) != 2 {
			t.Fatalf("expected 2 possible_chain paths in diamond DAG, got %+v", chains)
		}

		tailCycle := []reflectionRow{
			makeEpisodeRow("work", "s1", "由于配置错误，连接失败。", base),
			makeEpisodeRow("work", "s2", "连接失败，因此任务积压。", base.Add(time.Minute)),
			makeEpisodeRow("work", "s3", "任务积压，因此队列告警。", base.Add(2*time.Minute)),
			makeEpisodeRow("work", "s4", "之所以连接失败，是因为队列告警。", base.Add(3*time.Minute)),
		}
		resTail := core.ReflectSynthesisResult{Topic: "配置错误"}
		analyzeEvidence(&resTail, tailCycle)
		if len(resTail.Conflicts) != 1 || resTail.Conflicts[0].Kind != "causal_disagreement" {
			t.Fatalf("expected 1 cycle conflict for tail-into-cycle, got %+v", resTail.Conflicts)
		}
		if chains := relationKinds(resTail.Relations, "possible_chain"); len(chains) != 0 {
			t.Fatalf("tail-into-cycle must not emit possible_chain: %+v", chains)
		}
		joinCauses(&resTail)
		if chains := relationKinds(resTail.Relations, "possible_chain"); len(chains) != 0 {
			t.Fatalf("direct joinCauses emitted chain into cycle: %+v", chains)
		}
	})
}

func TestReflectionTemporalCodexThreadGroupingAndRigor(t *testing.T) {
	const (
		threadA = "0194f3e2-7c9a-7b10-8123-456789abcdef"
		threadB = "0194f3e2-7c9a-7b10-8123-456789abcde0"
		turn1   = "0194f3e3-0001-7b10-8123-456789abcdef"
		turn2   = "0194f3e3-0002-7b10-8123-456789abcdef"
		turn3   = "0194f3e3-0003-7b10-8123-456789abcdef"
		turn4   = "0194f3e3-0004-7b10-8123-456789abcdef"
	)
	base := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)

	t.Run("same_thread_merges_before_and_single_observation_session", func(t *testing.T) {
		s1 := "codex:" + threadA + ":" + turn1
		s2 := "codex:" + threadA + ":" + turn2
		ep1 := makeEpisodeRow("personal_life", s1, "每次部署后，我都会检查连接状态。", base)
		ep2 := makeEpisodeRow("personal_life", s2, "每次重启后，我都会检查连接状态。", base.Add(10*time.Minute))
		rows := []reflectionRow{ep2, ep1} // deliberately unsorted

		result := core.ReflectSynthesisResult{Topic: "检查连接状态"}
		analyzeEvidence(&result, rows)

		if len(result.Observations) != 0 {
			t.Fatalf("two turns of same codex thread must not count as 2 sessions: %+v", result.Observations)
		}
		befores := relationKinds(result.Relations, "before")
		if len(befores) != 1 || !slices.Equal(befores[0].EvidenceIDs, []string{ep1.ID.String(), ep2.ID.String()}) {
			t.Fatalf("expected 1 before relation ordered by time across codex turns, got %+v", befores)
		}
		if len(relationKinds(result.Relations, "reported_cause")) != 0 || len(relationKinds(result.Relations, "possible_chain")) != 0 {
			t.Fatalf("temporal sequence must never become causal: %+v", result.Relations)
		}
		if rows[0].SourceSessionID != s2 || rows[1].SourceSessionID != s1 {
			t.Fatalf("original SourceSessionID must not be mutated: %q, %q", rows[0].SourceSessionID, rows[1].SourceSessionID)
		}
		rendered := renderReflection(result)
		if !strings.Contains(rendered, "时间先后，非因果") {
			t.Fatalf("expected non-causal temporal label in output:\n%s", rendered)
		}
	})

	t.Run("different_threads_and_boundaries", func(t *testing.T) {
		epA1 := makeEpisodeRow("personal_life", "codex:"+threadA+":"+turn1, "每次部署后，我都会检查连接状态。", base)
		epA2 := makeEpisodeRow("personal_life", "codex:"+threadA+":"+turn2, "每次切换后，我都会检查连接状态。", base.Add(25*time.Hour))
		epACrossScope := makeEpisodeRow("work", "codex:"+threadA+":"+turn3, "每次回滚后，我都会检查连接状态。", base.Add(5*time.Minute))
		epB1 := makeEpisodeRow("personal_life", "codex:"+threadB+":"+turn4, "每次重启后，我都会检查连接状态。", base.Add(15*time.Minute))
		epUndated := makeEpisodeRow("personal_life", "codex:"+threadA+":"+turn3, "无时间戳记录", time.Time{})
		epEqual := makeEpisodeRow("personal_life", "codex:"+threadA+":"+turn3, "同时刻记录", base)
		rows := []reflectionRow{epA1, epA2, epACrossScope, epB1, epUndated, epEqual}

		result := core.ReflectSynthesisResult{Topic: "检查连接状态"}
		analyzeEvidence(&result, rows)

		if befores := relationKinds(result.Relations, "before"); len(befores) != 0 {
			t.Fatalf("expected no before relation (>24h, cross-scope, different thread, undated, equal-time), got %+v", befores)
		}
		if len(result.Observations) != 1 || !slices.Equal(result.Observations[0].EvidenceIDs, []string{epA1.ID.String(), epB1.ID.String()}) {
			t.Fatalf("expected 1 observation across threadA and threadB, got %+v", result.Observations)
		}
	})

	t.Run("non_standard_codex_ids_not_merged", func(t *testing.T) {
		ep1 := makeEpisodeRow("work", "codex:s1:t1", "先重启服务。", base)
		ep2 := makeEpisodeRow("work", "codex:s1:t2", "后观察日志。", base.Add(5*time.Minute))
		rows := []reflectionRow{ep1, ep2}

		result := core.ReflectSynthesisResult{Topic: "服务"}
		analyzeEvidence(&result, rows)

		if befores := relationKinds(result.Relations, "before"); len(befores) != 0 {
			t.Fatalf("non-standard codex IDs must not be merged for before: %+v", befores)
		}
	})

	t.Run("exclusive_fact_value_changed_rigor", func(t *testing.T) {
		t0 := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
		t1 := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
		t2 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

		// Valid closed prior -> value_changed.
		f1 := makeFactRow("work", "Atlas", "primary_lang", "ruby", "Atlas uses Ruby", true, t0, t1)
		f2 := makeFactRow("work", "Atlas", "primary_lang", "go", "Atlas uses Go", true, t1, time.Time{})
		// Invalid prior (ValidTo before EventTime) -> must NOT emit value_changed.
		bad1 := makeFactRow("work", "Beacon", "primary_lang", "ruby", "Beacon uses Ruby", true, t1, t0)
		bad2 := makeFactRow("work", "Beacon", "primary_lang", "go", "Beacon uses Go", true, t2, time.Time{})
		// Open prior (no ValidTo) -> must NOT emit value_changed.
		open1 := makeFactRow("work", "Ceres", "primary_lang", "ruby", "Ceres uses Ruby", true, t0, time.Time{})
		open2 := makeFactRow("work", "Ceres", "primary_lang", "go", "Ceres uses Go", true, t1, time.Time{})
		// Missing Subject/Predicate -> must NOT emit value_changed.
		empty1 := makeFactRow("work", "", "", "ruby", "Unknown uses Ruby", true, t0, t1)
		empty2 := makeFactRow("work", "", "", "go", "Unknown uses Go", true, t1, time.Time{})

		rows := []reflectionRow{f1, f2, bad1, bad2, open1, open2, empty1, empty2}
		result := core.ReflectSynthesisResult{Topic: "primary_lang"}
		analyzeEvidence(&result, rows)

		changes := relationKinds(result.Relations, "value_changed")
		if len(changes) != 1 || !slices.Equal(changes[0].EvidenceIDs, []string{f1.ID.String(), f2.ID.String()}) {
			t.Fatalf("expected only valid closed exclusive transition, got %+v", changes)
		}
	})
}
