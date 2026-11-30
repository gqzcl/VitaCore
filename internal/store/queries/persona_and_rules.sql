-- name: GetActivePersonaRevision :one
SELECT *
FROM persona_revisions
WHERE tenant_id = $1
  AND persona_id = $2
  AND is_active = true
LIMIT 1;

-- name: CheckTombstoneByHash :one
SELECT tombstone_id, target_kind, reason
FROM memory_tombstones
WHERE tenant_id = $1
  AND scope_domain = $2
  AND canonical_key_hash = $3
LIMIT 1;

-- name: SearchGraveyardBgeM3 :many
SELECT
    rule_id, title, trigger_condition, guidance_body, action_boundary,
    abandoned_approach, failure_reason, effort_burned, working_alternative,
    (1.0 - ((embedding::halfvec(1024)) <=> sqlc.arg(q_vec)::halfvec(1024)))::DOUBLE PRECISION AS similarity
FROM experience_rules
WHERE tenant_id = sqlc.arg(tenant_id)
  AND scope_domain = ANY(sqlc.arg(allowed_scopes)::TEXT[])
  AND rule_kind = 'graveyard'
  AND trust_state IN ('verified', 'corroborated')
  AND superseded_by_id IS NULL
  AND embedding_model = 'bge-m3' AND embedding_dim = 1024
ORDER BY (embedding::halfvec(1024)) <=> sqlc.arg(q_vec)::halfvec(1024)
LIMIT sqlc.arg(max_results)::INT;

-- name: IsSessionForgotten :one
SELECT EXISTS (
    SELECT 1 FROM forgotten_sessions
    WHERE tenant_id = $1 AND session_id = $2
) AS is_forgotten;
