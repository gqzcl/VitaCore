package memory

import (
	"github.com/vitacore/vitacore/internal/core"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestReflectionExpansionAndScope(t *testing.T) {
	pool, service, tenant := integrationMemory(t)
	ctx := t.Context()
	add := func(session, text, policy, scope string) string {
		return requireInsight(t, service, core.InsightInput{ScopeDomain: scope, SessionID: session, Summary: text, MentionPolicy: policy, TrustTier: core.TrustUserExplicit}).EpisodeID
	}
	first := add("a", "配置错误导致连接失败", "proactive_ok", "work")
	second := add("b", "连接失败导致任务积压", "proactive_ok", "work")
	third := add("c", "任务积压导致队列告警", "proactive_ok", "work")
	neighbor := add("a", "执行回滚", "proactive_ok", "work")
	add("d", "连接失败导致隐私内容", "proactive_ok", "personal_life")
	add("b", "任务积压导致隐式内容", "implicit_only", "work")
	add("a", "连接失败导致被动内容", "explicit_ask_only", "work")
	req := core.ReflectSynthesisRequest{Topic: "配置错误", AllowedScopes: []string{"work", "personal_life"}, ReadOnly: true, HasWorkTools: true}
	got, err := service.ReflectSynthesis(ctx, req)
	if err != nil || len(got.Rounds) != 3 || got.Rounds[2].Added != 1 || len(got.EvidenceIDs) != 4 || got.StagedProposal != "" {
		t.Fatalf("reflection %+v %v", got, err)
	}
	for _, id := range []string{first, second, third, neighbor} {
		if !slices.Contains(got.EvidenceIDs, id) {
			t.Fatal(id)
		}
	}
	if !strings.Contains(got.Synthesized, "配置错误 → 连接失败 → 任务积压") || !strings.Contains(got.Synthesized, "时间先后，非因果") || strings.Contains(got.Synthesized, "内容") {
		t.Fatal(got.Synthesized)
	}
	var count int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM memory_edit_proposals WHERE tenant_id=$1", tenant).Scan(&count); err != nil || count != 0 {
		t.Fatal(count, err)
	}
}

func TestReflectionOppositeDirectives(t *testing.T) {
	_, service, _ := integrationMemory(t)
	for _, summary := range []string{"部署必须清空缓存", "部署禁止清空缓存", "调试必须清空缓存"} {
		requireInsight(t, service, core.InsightInput{ScopeDomain: "work", Summary: summary, MentionPolicy: "proactive_ok"})
	}
	result, err := service.ReflectSynthesis(t.Context(), core.ReflectSynthesisRequest{Topic: "部署必须", AllowedScopes: []string{"work"}})
	if err != nil || len(result.Conflicts) != 1 || result.Conflicts[0].Kind != "directive_disagreement" || result.StagedProposal != "" {
		t.Fatalf("expected conflicting instructions: %+v, %v", result, err)
	}
}

func TestReflectionEvidenceDisagreement(t *testing.T) {
	_, service, _ := integrationMemory(t)
	for session, text := range map[string]string{"a": "升级导致超时", "b": "升级没有导致超时", "c": "重启导致超时"} {
		requireInsight(t, service, core.InsightInput{SessionID: session, Summary: text, ScopeDomain: "work", MentionPolicy: "proactive_ok"})
	}
	got, err := service.ReflectSynthesis(t.Context(), core.ReflectSynthesisRequest{Topic: "超时", AllowedScopes: []string{"work"}})
	if err != nil || len(got.Conflicts) != 1 || got.Conflicts[0].Kind != "causal_disagreement" || len(got.Conflicts[0].EvidenceIDs) != 2 || got.StagedProposal != "" || len(got.Observations) != 1 {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestReviewReflection(t *testing.T) {
	for _, action := range []string{"approve", "reject", "changed"} {
		t.Run(action, func(t *testing.T) {
			pool, service, tenant := integrationMemory(t)
			ctx := t.Context()
			var source string
			for _, session := range []string{"部署", "重启"} {
				source = requireInsight(t, service, core.InsightInput{ScopeDomain: "work", SessionID: session, Summary: "每次" + session + "后，我都会检查连接状态。", MentionPolicy: "proactive_ok"}).EpisodeID
			}
			result, err := service.ReflectSynthesis(ctx, core.ReflectSynthesisRequest{Topic: "检查连接状态", AllowedScopes: []string{"work"}})
			if err != nil || result.StagedProposal == "" {
				t.Fatal(result, err)
			}
			if action == "changed" {
				requireInsight(t, service, core.InsightInput{ScopeDomain: "work", SessionID: "升级", Summary: "每次升级后，我都会检查连接状态。", MentionPolicy: "proactive_ok"})
				if _, err := service.AdminReviewEditProposal(ctx, tenant, result.StagedProposal, "approve"); err != ErrMemoryChanged {
					t.Fatal("expected stale evidence rejection", err)
				}
			} else if _, err := service.AdminReviewEditProposal(ctx, tenant, result.StagedProposal, action); err != nil {
				t.Fatal(err)
			}
			if action == "approve" {
				var count int
				err := pool.QueryRow(ctx, `SELECT evidence_count FROM mental_models WHERE tenant_id=$1 AND scope_domain='work'
					AND topic_slug=$2 AND NOT is_pinned_briefing AND cardinality(evidence_session_ids)=2`,
					tenant, "reflection-"+result.StagedProposal).Scan(&count)
				if err != nil || count != 2 {
					t.Fatal(count, err)
				}
				if _, err := service.UpdateMemory(ctx, core.MemoryUpdateInput{MemoryID: source, NewContent: "只检查日志", AllowedScopes: []string{"work"}}); err != nil {
					t.Fatal(err)
				}
			}
			var exists bool
			if err := pool.QueryRow(ctx, "SELECT EXISTS(SELECT FROM mental_models WHERE tenant_id=$1)", tenant).Scan(&exists); err != nil || exists {
				t.Fatal("unexpected reflection model", err)
			}
		})
	}
}

func TestObservationAndStagedEvidenceLifecycle(t *testing.T) {
	for _, action := range []string{"forget", "correct", "session", "admin-edit", "admin-reject", "admin-delete"} {
		t.Run(action, func(t *testing.T) {
			pool, service, tenant := integrationMemory(t)
			ctx := t.Context()
			var id string
			for _, session := range []string{"部署", "重启"} {
				id = requireInsight(t, service, core.InsightInput{ScopeDomain: "work", SessionID: session, Summary: "每次" + session + "后，我都会检查连接状态。", MentionPolicy: "proactive_ok"}).EpisodeID
			}
			request := core.RecallRequest{QueryText: "检查连接状态", AllowedScopes: []string{"work"}}
			packet, err := service.Recall(ctx, request)
			if err != nil || len(packet.Observations) != 1 || !packet.Observations[0].SupportedBy(packet.ExplicitFacts) {
				t.Fatalf("%+v %v", packet, err)
			}
			got, err := service.ReflectSynthesis(ctx, core.ReflectSynthesisRequest{Topic: request.QueryText, AllowedScopes: request.AllowedScopes})
			if err != nil || got.StagedProposal == "" || len(got.Observations) != 1 {
				t.Fatalf("%+v %v", got, err)
			}
			switch action {
			case "admin-edit":
				_, err = service.AdminUpdateEpisode(ctx, core.AdminEpisodeUpdateRequest{EpisodeID: id, Action: "update", DisclosureChannel: "subconscious"})
			case "admin-reject":
				_, err = service.AdminUpdateEpisode(ctx, core.AdminEpisodeUpdateRequest{EpisodeID: id, Action: "reject"})
			case "admin-delete":
				_, err = service.AdminDeleteEpisode(ctx, tenant, id, false, "")
			case "forget":
				_, err = service.Forget(ctx, core.ForgetRequest{MemoryID: id})
			case "session":
				_, err = service.Forget(ctx, core.ForgetRequest{SessionID: "重启"})
			case "correct":
				_, err = service.UpdateMemory(ctx, core.MemoryUpdateInput{MemoryID: id, NewContent: "只核对日志", AllowedScopes: request.AllowedScopes})
			}
			if err != nil {
				t.Fatal(err)
			}
			var status, body string
			if err := pool.QueryRow(ctx, "SELECT status,proposed_change::text FROM memory_edit_proposals WHERE tenant_id=$1 AND proposal_id=$2", tenant, got.StagedProposal).Scan(&status, &body); err != nil || status != "rejected" || strings.Contains(body, "检查连接状态") {
				t.Fatal(status, body, err)
			}
			packet, err = service.Recall(ctx, request)
			if err != nil || packet.Degraded || len(packet.Observations) != 0 {
				t.Fatal(packet, err)
			}
		})
	}
}

func TestReflectionExclusiveHistory(t *testing.T) {
	_, service, _ := integrationMemory(t)
	from := time.Date(2021, 1, 1, 0, 0, 0, 0, time.UTC)
	change := from.AddDate(1, 0, 0)
	write := func(value string, start time.Time, end *time.Time) core.InsightResult {
		return requireInsight(t, service, core.InsightInput{ScopeDomain: "work", Summary: "Atlas uses " + value, SubjectEntity: "Atlas", Predicate: "primary_lang", ObjectValue: value, ValidFrom: &start, ValidTo: end})
	}
	prior := write("Ruby", from, &change)
	current := write("Golang", change, nil)
	got, err := service.ReflectSynthesis(t.Context(), core.ReflectSynthesisRequest{Topic: "Golang", ReadOnly: true, AllowedScopes: []string{"work"}})
	if err != nil || len(got.Conflicts) != 0 || !slices.ContainsFunc(got.Relations, func(rel core.EvidenceRelation) bool {
		return rel.Kind == "value_changed" && slices.Equal(rel.EvidenceIDs, []string{prior.EdgeID, current.EdgeID})
	}) {
		t.Fatalf("history %+v %v", got, err)
	}
}

func TestReflectionContestedFact(t *testing.T) {
	_, service, _ := integrationMemory(t)
	for _, value := range []string{"Ruby", "OtherCandidate"} {
		requireInsight(t, service, core.InsightInput{ScopeDomain: "work", Summary: "Atlas uses " + value, SubjectEntity: "Atlas", Predicate: "primary_lang", ObjectValue: value})
	}
	got, err := service.ReflectSynthesis(t.Context(), core.ReflectSynthesisRequest{Topic: "Atlas", AllowedScopes: []string{"work"}})
	if err != nil || len(got.Conflicts) != 1 || got.StagedProposal != "" || strings.Contains(got.Synthesized, "OtherCandidate") {
		t.Fatalf("candidate leaked %+v %v", got, err)
	}
}
