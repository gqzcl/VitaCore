package dream

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

// Lookup is a bounded read of the proposal's own sources. The reviewer never
// gets a database connection or the ability to choose IDs, sessions or SQL.
type reviewSource struct {
	Kind    string `json:"kind"`
	Date    string `json:"date"`
	Text    string `json:"text"`
	Session int    `json:"session_group,omitempty"`
}

const reviewSources = `
WITH linked AS (
 SELECT t.turn_id,t.session_id,t.created_at,t.role FROM conversation_turns t
 WHERE t.tenant_id=@tenant AND t.scope_domain=@scope AND t.turn_id=ANY(@turns::uuid[])
 AND t.session_kind='interactive' AND t.erased_at IS NULL AND t.role IN ('user','assistant')
 AND t.source_trust_tier IN ('user_explicit','user_implicit','assistant_derived')
), evidence_turns AS (
 SELECT turn_id FROM linked
 UNION
 -- Paired captures can cite just the question. Supplement only the immediate
 -- answer saved at the same instant, never a later turn in a long session.
 SELECT reply.turn_id FROM linked l CROSS JOIN LATERAL (
  SELECT a.turn_id,a.role FROM conversation_turns a
  WHERE a.tenant_id=@tenant AND a.scope_domain=@scope AND a.session_id=l.session_id
  AND a.created_at=l.created_at AND a.turn_id>l.turn_id ORDER BY a.turn_id LIMIT 1
 ) reply WHERE @expand AND l.role='user' AND reply.role='assistant'
), sources AS (
 SELECT t.role kind,t.created_at at_time,t.clean_content body,t.turn_id id,1 priority,dense_rank() over(order by t.session_id) grp
 FROM conversation_turns t JOIN evidence_turns USING(turn_id)
 WHERE t.tenant_id=@tenant AND t.scope_domain=@scope
 AND t.session_kind='interactive' AND t.erased_at IS NULL AND t.role IN ('user','assistant')
 AND t.source_trust_tier IN ('user_explicit','user_implicit','assistant_derived')
 AND NOT EXISTS(SELECT FROM forgotten_sessions f WHERE f.tenant_id=t.tenant_id AND f.session_id=t.session_id)
 UNION ALL
 SELECT '记忆摘要',m.occurred_at,m.summary_text,m.episode_id,2,0
 FROM memory_episodes m
 WHERE m.tenant_id=@tenant AND m.scope_domain=@scope
 AND (m.episode_id=ANY(@episodes::uuid[]) OR (@expand AND m.source_turn_ids && @turns::uuid[]))
 AND m.lifecycle_state IN ('active','deprioritised') AND m.trust_state IN ('verified','corroborated')
 AND m.source_trust_tier IN ('user_explicit','user_implicit','assistant_derived')
 AND m.disclosure_channel='explicit' AND m.mention_policy='proactive_ok'
 AND NOT EXISTS(SELECT FROM forgotten_sessions f WHERE f.tenant_id=m.tenant_id AND f.session_id=m.source_session_id)
 UNION ALL
 SELECT '经历记录',e.occurred_at,e.process_text,e.event_id,3,0
 FROM experience_events e
 WHERE e.tenant_id=@tenant AND e.scope_domain=@scope AND e.event_id=ANY(@events::uuid[])
 AND NOT EXISTS(SELECT FROM forgotten_sessions f WHERE f.tenant_id=e.tenant_id AND f.session_id=e.source_session_id)
 UNION ALL
 SELECT '已有心智模型',m.updated_at,m.markdown_content,m.model_page_id,4,0
 FROM mental_models m WHERE m.tenant_id=@tenant AND m.scope_domain=@scope
 AND (m.topic_slug=@slug OR (@expand AND m.evidence_turn_ids && @turns::uuid[]))
 AND NOT EXISTS(SELECT FROM forgotten_sessions f WHERE f.tenant_id=m.tenant_id AND f.session_id=ANY(m.evidence_session_ids))
)
SELECT kind,at_time,body,grp FROM (
 SELECT *,row_number() over(partition by priority order by at_time,id) as position FROM sources
) ranked ORDER BY position,priority LIMIT @limit`

func sourceMaterial(ctx context.Context, db sqlcgen.DBTX, tenant string, p sqlcgen.DreamProposal, expand bool) ([]reviewSource, error) {
	var change struct {
		Evidence evidence    `json:"evidence"`
		Topic    string      `json:"topic_slug"`
		Scope    string      `json:"scope_domain"`
		Turns    []uuid.UUID `json:"evidence_turn_ids"`
	}
	if err := json.Unmarshal(p.AfterState, &change); err != nil {
		return nil, err
	}
	ev := change.Evidence
	if p.ActionType == "update_cooccurrence" {
		ev.Scope, ev.Turns = change.Scope, change.Turns
	}
	if ev.Scope == "" {
		return nil, nil
	}
	limit, size := 16, 900
	if expand {
		limit, size = 32, 3000
	}
	rows, err := db.Query(ctx, reviewSources, pgx.NamedArgs{
		"tenant": tenant, "scope": ev.Scope, "turns": ev.Turns, "episodes": ev.Episodes, "events": ev.Events,
		"slug": change.Topic, "expand": expand, "limit": limit,
	})
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (reviewSource, error) {
		var at time.Time
		var source reviewSource
		err := row.Scan(&source.Kind, &at, &source.Text, &source.Session)
		source.Date = at.In(time.Local).Format("2006-01-02 15:04")
		source.Text = truncateRunes(sanitizeDreamText(source.Text), size)
		return source, err
	})
}

// Decay is a mechanical policy, not a claim that requires a human quote.
// Withhold the episode's private content. Check the actual state and expose
// only the numeric basis needed to judge the proposed transition.
func decayBasis(ctx context.Context, db sqlcgen.DBTX, tenant string, p sqlcgen.DreamProposal) (string, error) {
	var at time.Time
	var ep sqlcgen.MemoryEpisode
	var change episodeChange
	if err := json.Unmarshal(p.AfterState, &change); err != nil {
		return "", err
	}
	err := db.QueryRow(ctx, `SELECT r.started_at,e.lifecycle_state::text,e.last_accessed_at,e.recall_count,e.importance_score,
 e.arousal_score,e.contradiction_cnt,e.is_pinned
 FROM memory_episodes e JOIN dream_runs r USING(tenant_id)
 WHERE e.tenant_id=$1 AND e.episode_id=$2 AND r.dream_run_id=$3 AND e.lifecycle_state<>'forgotten'
 AND NOT EXISTS(SELECT FROM forgotten_sessions f WHERE f.tenant_id=e.tenant_id AND f.session_id=e.source_session_id)`,
		tenant, p.TargetID, p.DreamRunID).Scan(&at, &ep.LifecycleState, &ep.LastAccessedAt, &ep.RecallCount, &ep.ImportanceScore, &ep.ArousalScore, &ep.ContradictionCnt, &ep.IsPinned)
	if err != nil {
		return "", err
	}
	score := episodeRetention(ep, at)
	return fmt.Sprintf("当前状态 %s，置顶 %t，生成时距上次访问 %.1f 天，召回 %d 次，重要性 %.3f，唤醒度 %.3f，矛盾 %d 次。提案保留值 %.4f，按批次开始时间复算 %.4f，规则目标 %s。低于 0.25 降权，低于 0.08 且未置顶才归档。降权保留原文。", ep.LifecycleState, ep.IsPinned, at.Sub(ep.LastAccessedAt.Time).Hours()/24, ep.RecallCount, ep.ImportanceScore, ep.ArousalScore, ep.ContradictionCnt, change.Retention, score, lifecycleTarget(score, ep.IsPinned)), nil
}

func reviewMaterial(ctx context.Context, db sqlcgen.DBTX, tenant string, p sqlcgen.DreamProposal, expand bool) (reviewInput, error) {
	views, err := proposalViews([]sqlcgen.DreamProposal{p})
	if err != nil {
		return reviewInput{}, err
	}
	limit := 1800
	if expand {
		limit = 6000
	}
	inputs, err := reviewInputs(views, limit)
	if err != nil {
		return reviewInput{}, err
	}
	item := inputs[0]
	item.Expanded = expand
	if p.ActionType == "lifecycle_demote" {
		item.Before = nil
		item.Related, err = decayBasis(ctx, db, tenant, p)
		return item, err
	}
	var change struct {
		Evidence evidence `json:"evidence"`
	}
	if err := json.Unmarshal(p.AfterState, &change); err != nil {
		return item, err
	}
	for _, q := range change.Evidence.QuoteContexts[:min(len(change.Evidence.QuoteContexts), 5)] {
		item.Dialogue = append(item.Dialogue, quoteContext{Role: sanitizeDreamText(q.Role), Text: truncateRunes(sanitizeDreamText(q.Text), 600), Previous: truncateRunes(sanitizeDreamText(q.Previous), 300)})
	}
	item.Related, err = relatedText(ctx, db, tenant, p)
	if err != nil {
		return item, err
	}
	item.Sources, err = sourceMaterial(ctx, db, tenant, p, expand)
	if err != nil {
		return item, err
	}
	return item, nil
}
