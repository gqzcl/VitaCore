package memory

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vitacore/vitacore/internal/core"
)

// Store only bounded decision metadata in the existing job envelope. A preview
// is resolved from live source turns at read time, never copied into the job.
func routeJob(ctx context.Context, tx pgx.Tx, job uuid.UUID, tenant string, b ExtractedBatch, episode uuid.UUID) error {
	if b.Kind == "conversation" {
		b.Kind = routeEvent
	}
	if b.Kind == "" {
		b.Kind, b.Method, b.Reason = routeSkip, "gate", "缺少用户有效内容或仅为一次性指令"
	}
	if episode == uuid.Nil && b.Summary != "" {
		b.Kind, b.Reason = routeBlocked, "遗忘保护或写入条件未通过"
	}
	if b.Method == "" {
		b.Method = "rules"
	}
	info := map[string]string{"method": b.Method, "kind": b.Kind, "reason": b.Reason}
	if episode != uuid.Nil {
		info["episode_id"] = episode.String()
	}
	data, err := json.Marshal(info)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE memory_jobs SET payload=jsonb_set(payload,'{routing}',$3::jsonb) WHERE tenant_id=$1 AND job_id=$2`, tenant, job, data)
	return err
}

func listRouting(ctx context.Context, tx pgx.Tx, tenant, scope, kind string, limit, offset int) ([]core.RoutingDecision, error) {
	rows, err := tx.Query(ctx, `
 SELECT j.job_id::text,j.created_at,j.payload->>'scope_domain',j.payload#>>'{routing,kind}',j.payload#>>'{routing,reason}',j.payload#>>'{routing,method}',coalesce(j.payload#>>'{routing,episode_id}',''),
 EXISTS(SELECT 1 FROM experience_events ev WHERE ev.tenant_id=j.tenant_id AND ev.event_id=(j.payload#>>'{routing,episode_id}')::uuid),
 CASE WHEN j.payload#>>'{routing,kind}'='archive' AND NOT EXISTS (
  SELECT 1 FROM memory_tombstones x WHERE x.tenant_id=j.tenant_id AND x.scope_domain=j.payload->>'scope_domain' AND x.created_at>=j.created_at
 ) THEN coalesce((SELECT left(t.clean_content,180) FROM conversation_turns t
 WHERE t.tenant_id=j.tenant_id AND t.session_id=j.payload->>'session_id' AND t.scope_domain=j.payload->>'scope_domain'
 AND t.erased_at IS NULL AND t.role='user' AND j.payload->'turn_ids' ? t.turn_id::text ORDER BY t.created_at,t.turn_id LIMIT 1),'') ELSE '' END
 FROM memory_jobs j WHERE j.tenant_id=$1 AND j.payload ? 'routing' AND j.status='completed'
 AND ($2='' OR j.payload->>'scope_domain' = ANY(string_to_array($2, ',')))
 AND ($5='' OR j.payload#>>'{routing,kind}' = ANY(string_to_array($5, ',')))
 AND NOT EXISTS(SELECT 1 FROM forgotten_sessions f WHERE f.tenant_id=j.tenant_id AND f.session_id=j.payload->>'session_id')
 AND (NOT (j.payload->'routing' ? 'episode_id') OR EXISTS (
  SELECT 1 FROM memory_episodes ep WHERE ep.tenant_id=j.tenant_id AND ep.episode_id=(j.payload#>>'{routing,episode_id}')::uuid AND ep.lifecycle_state<>'forgotten') OR EXISTS(SELECT 1 FROM experience_events ev WHERE ev.tenant_id=j.tenant_id AND ev.event_id=(j.payload#>>'{routing,episode_id}')::uuid))
 ORDER BY j.created_at DESC,j.job_id DESC LIMIT $3 OFFSET $4`, tenant, scope, limit, offset, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []core.RoutingDecision
	for rows.Next() {
		var d core.RoutingDecision
		if err := rows.Scan(&d.JobID, &d.CreatedAt, &d.Scope, &d.Kind, &d.Reason, &d.Method, &d.EpisodeID, &d.IsEvent, &d.Preview); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// A reviewed digest depends on the live L2 summaries, never on external
// files. Invalidate only its derived pages when a summary is changed/erased.
func invalidateSummaryDrafts(ctx context.Context, tx pgx.Tx, tenant string, changed []uuid.UUID) error {
	_, err := tx.Exec(ctx, `WITH invalid AS MATERIALIZED (
 SELECT p.proposal_id,p.dream_run_id,p.after_state->>'topic_slug' AS slug,p.after_state#>>'{evidence,scope_domain}' AS scope,p.decision
 FROM dream_proposals p JOIN dream_runs r USING(dream_run_id)
 WHERE r.tenant_id=$1 AND p.action_type='upsert_mental_model' AND p.after_state->'evidence' ? 'summary_digest'
 AND p.after_state->>'topic_slug' LIKE 'summary-%'
 AND EXISTS(SELECT 1 FROM jsonb_array_elements_text(p.after_state#>'{evidence,episode_ids}') ref(id)
 WHERE ref.id::uuid=ANY($2::uuid[]) OR NOT EXISTS(
  SELECT 1 FROM memory_episodes ep WHERE ep.tenant_id=$1 AND ep.episode_id=ref.id::uuid
   AND ep.lifecycle_state<>'forgotten' AND ep.trust_state IN ('verified','corroborated')
   AND ep.disclosure_channel='explicit' AND ep.mention_policy='proactive_ok'))
 ), pages AS (
 DELETE FROM mental_models m USING invalid i WHERE i.decision='accepted'
 AND m.tenant_id=$1 AND m.scope_domain=i.scope AND m.topic_slug=i.slug
 ), drafts AS (
 UPDATE dream_proposals p SET codex_reason='', after_state='{"redacted":true,"reason":"summary_changed"}'::jsonb,
 decision=CASE WHEN p.decision='pending' THEN 'rejected' ELSE p.decision END
 FROM invalid i WHERE p.proposal_id=i.proposal_id
 )
 UPDATE dream_runs r SET unified_diff_md='[一项摘要已更正或遗忘，请查阅仍有效的提案]',rollback_snapshot=NULL
 WHERE r.tenant_id=$1 AND r.dream_run_id IN (SELECT dream_run_id FROM invalid)`, tenant, changed)
	return err
}
