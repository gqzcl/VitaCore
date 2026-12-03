-- name: CreateDreamRun :one
INSERT INTO dream_runs (
    tenant_id, watermark_from, watermark_to, status
) VALUES (
    $1, $2, $3, 'running'
)
RETURNING *;

-- name: GetDreamRunByID :one
SELECT *
FROM dream_runs
WHERE tenant_id = $1
  AND dream_run_id = $2
LIMIT 1;

-- name: GetLatestDreamRun :one
SELECT *
FROM dream_runs
WHERE tenant_id = $1
ORDER BY started_at DESC
LIMIT 1;

-- name: GetLatestDreamDiary :one
SELECT dream_run_id, status, watermark_from, watermark_to, COALESCE(narrative_diary, '')::TEXT AS narrative_diary, started_at, decided_at
FROM dream_runs
WHERE tenant_id = $1
  AND narrative_diary IS NOT NULL
ORDER BY started_at DESC
LIMIT 1;

-- name: UpdateDreamRunStaged :exec
UPDATE dream_runs
SET
    status          = 'staged',
    narrative_diary = $3,
    unified_diff_md = $4
WHERE tenant_id = $1
  AND dream_run_id = $2;

-- name: UpdateDreamRunDecision :exec
UPDATE dream_runs
SET
    status            = $3,
    rollback_snapshot = $4,
    decided_at        = now()
WHERE tenant_id = $1
  AND dream_run_id = $2;

-- name: MarkDreamRunRolledBack :exec
UPDATE dream_runs
SET
    status     = 'rolled_back',
    decided_at = now()
WHERE tenant_id = $1
  AND dream_run_id = $2;

-- name: InsertDreamProposal :one
INSERT INTO dream_proposals (
    dream_run_id, operation_hash, phase, action_type, risk_level,
    target_table, target_id, before_state, after_state, evidence_quotes, decision,
    evidence_session_ids, evidence_turn_ids
) VALUES (
    $1, $2, $3, $4, $5,
    $6, $7, $8, $9, $10, $11,
    COALESCE(sqlc.arg(evidence_session_ids)::TEXT[], '{}'), COALESCE(sqlc.arg(evidence_turn_ids)::UUID[], '{}')
)
ON CONFLICT (dream_run_id, operation_hash) DO UPDATE SET
    after_state          = EXCLUDED.after_state,
    evidence_quotes      = EXCLUDED.evidence_quotes,
    evidence_session_ids = EXCLUDED.evidence_session_ids,
    evidence_turn_ids    = EXCLUDED.evidence_turn_ids
RETURNING *;

-- name: ListDreamProposalsByRun :many
SELECT *
FROM dream_proposals
WHERE dream_run_id = $1
ORDER BY
    CASE phase WHEN 'light' THEN 1 WHEN 'rem' THEN 2 ELSE 3 END ASC,
    proposal_id ASC;

-- name: UpdateDreamProposalDecision :exec
UPDATE dream_proposals
SET decision = $3
WHERE dream_run_id = $1
  AND proposal_id = $2;

-- name: ListInteractiveEpisodesForDream :many
SELECT e.*
FROM memory_episodes e
WHERE e.tenant_id = $1
  AND e.occurred_at >= $2
  AND e.occurred_at <= $3
  AND e.lifecycle_state <> 'forgotten'
  AND NOT EXISTS (
      SELECT 1 FROM forgotten_sessions fs
      WHERE fs.tenant_id = e.tenant_id AND fs.session_id = e.source_session_id
  )
  AND (
      cardinality(e.source_turn_ids) = 0
      OR EXISTS (
          SELECT 1 FROM conversation_turns t
          WHERE t.tenant_id = e.tenant_id
            AND t.turn_id = ANY(e.source_turn_ids)
            AND t.session_kind = 'interactive'
            AND t.erased_at IS NULL
      )
  )
ORDER BY e.occurred_at ASC;

-- name: ListInteractiveTurnsForDream :many
SELECT t.*
FROM conversation_turns t
WHERE t.tenant_id = $1
  AND t.created_at >= $2
  AND t.created_at <= $3
  AND t.session_kind = 'interactive'
  AND t.erased_at IS NULL
  AND NOT EXISTS (
      SELECT 1 FROM forgotten_sessions fs
      WHERE fs.tenant_id = t.tenant_id AND fs.session_id = t.session_id
  )
ORDER BY t.created_at ASC;

-- name: ListActiveEpisodesForForgetting :many
SELECT *
FROM memory_episodes
WHERE tenant_id = $1
  AND lifecycle_state IN ('active', 'deprioritised')
ORDER BY last_accessed_at ASC;

-- name: UpdateEpisodeLifecycleAndRetention :exec
UPDATE memory_episodes
SET
    lifecycle_state = $3,
    retention_score = $4
WHERE tenant_id = $1
  AND episode_id = $2;

-- name: UpsertMentalModel :one
INSERT INTO mental_models (
    tenant_id, scope_domain, topic_slug, title, markdown_content,
    source_edge_ids, evidence_count, watermark_ts, version_no, is_pinned_briefing,
    evidence_session_ids, evidence_turn_ids
) VALUES (
    $1, $2, $3, $4, $5,
    $6, $7, $8, 1, $9,
    COALESCE(sqlc.arg(evidence_session_ids)::TEXT[], '{}'), COALESCE(sqlc.arg(evidence_turn_ids)::UUID[], '{}')
)
ON CONFLICT (tenant_id, scope_domain, topic_slug) DO UPDATE SET
    title                = EXCLUDED.title,
    markdown_content     = EXCLUDED.markdown_content,
    source_edge_ids      = EXCLUDED.source_edge_ids,
    evidence_count       = EXCLUDED.evidence_count,
    watermark_ts         = EXCLUDED.watermark_ts,
    version_no           = mental_models.version_no + 1,
    is_pinned_briefing   = EXCLUDED.is_pinned_briefing,
    evidence_session_ids = EXCLUDED.evidence_session_ids,
    evidence_turn_ids    = EXCLUDED.evidence_turn_ids,
    updated_at           = now()
RETURNING *;

-- name: DeleteMentalModelByID :exec
DELETE FROM mental_models
WHERE tenant_id = $1
  AND model_page_id = $2;

-- name: DeleteExperienceRuleByID :exec
DELETE FROM experience_rules
WHERE tenant_id = $1
  AND rule_id = $2;

-- name: RestoreExperienceRuleState :exec
UPDATE experience_rules
SET
    trust_state    = $3,
    approved_at    = $4,
    is_user_blessed = $5
WHERE tenant_id = $1
  AND rule_id = $2;

-- name: RestoreEpisodeState :exec
UPDATE memory_episodes
SET
    lifecycle_state = $3,
    retention_score = $4
WHERE tenant_id = $1
  AND episode_id = $2;

-- name: RestoreEdgeState :exec
UPDATE kg_edges
SET
    trust_state   = $3,
    conflict_flag = $4,
    system_period = tstzrange(lower(system_period), NULL, '[)')
WHERE tenant_id = $1
  AND edge_id = $2;

-- name: ListExistingRulesForDream :many
SELECT
    rule_id, scope_domain, rule_kind, title, guidance_body,
    COALESCE(abandoned_approach, '')::TEXT AS abandoned_approach,
    COALESCE(failure_reason, '')::TEXT AS failure_reason,
    is_user_blessed, trust_state
FROM experience_rules
WHERE tenant_id = $1
  AND superseded_by_id IS NULL
ORDER BY is_user_blessed DESC, rule_id ASC;

-- name: ListMentalModelsForDream :many
SELECT *
FROM mental_models
WHERE tenant_id = $1
ORDER BY updated_at DESC;
