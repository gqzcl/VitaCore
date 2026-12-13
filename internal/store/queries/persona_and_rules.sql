-- name: GetActivePersonaRevision :one
SELECT *
FROM persona_revisions
WHERE tenant_id = $1
  AND persona_id = $2
  AND is_active = true
LIMIT 1;

-- name: GetLatestActivePersonaRevision :one
SELECT *
FROM persona_revisions
WHERE tenant_id = $1
  AND is_active = true
ORDER BY synced_at DESC
LIMIT 1;

-- name: DeactivatePersonaRevisions :exec
UPDATE persona_revisions
SET is_active = false
WHERE tenant_id = $1
  AND persona_id = $2
  AND is_active = true;

-- name: UpsertPersonaRevision :one
INSERT INTO persona_revisions (
    tenant_id, persona_id, git_commit_sha, ir_schema_version,
    ir_payload, immutable_rules, modes_config, canonical_hash, is_active
) VALUES (
    $1, $2, $3, $4,
    $5, $6, $7, $8, $9
)
ON CONFLICT (tenant_id, persona_id, git_commit_sha) DO UPDATE SET
    ir_schema_version = EXCLUDED.ir_schema_version,
    ir_payload        = EXCLUDED.ir_payload,
    immutable_rules   = EXCLUDED.immutable_rules,
    modes_config      = EXCLUDED.modes_config,
    canonical_hash    = EXCLUDED.canonical_hash,
    is_active         = EXCLUDED.is_active,
    synced_at         = now()
RETURNING *;

-- name: UpsertStyleAnchor :one
INSERT INTO style_anchors (
    tenant_id, persona_id, git_source_id, mode_tag, topic_tags,
    is_static_prefix, is_a_anchor_pair, user_utterance, assistant_exemplar,
    rationale_note, quality_score, is_active, embedding_model, embedding_dim, embedding
) VALUES (
    $1, $2, $3, $4, $5,
    $6, $7, $8, $9,
    $10, $11, true, $12, $13, $14
)
ON CONFLICT (tenant_id, persona_id, git_source_id) DO UPDATE SET
    mode_tag           = EXCLUDED.mode_tag,
    topic_tags         = EXCLUDED.topic_tags,
    is_static_prefix   = EXCLUDED.is_static_prefix,
    is_a_anchor_pair   = EXCLUDED.is_a_anchor_pair,
    user_utterance     = EXCLUDED.user_utterance,
    assistant_exemplar = EXCLUDED.assistant_exemplar,
    rationale_note     = EXCLUDED.rationale_note,
    quality_score      = EXCLUDED.quality_score,
    is_active          = true
RETURNING *;

-- name: DeactivateMissingStyleAnchors :exec
UPDATE style_anchors
SET is_active = false
WHERE tenant_id = $1
  AND persona_id = $2
  AND is_active = true
  AND (git_source_id IS NULL OR NOT (git_source_id = ANY($3::TEXT[])));

-- name: ListActiveStyleAnchors :many
SELECT
    anchor_id, tenant_id, persona_id, git_source_id, mode_tag, topic_tags,
    is_static_prefix, is_a_anchor_pair, user_utterance, assistant_exemplar,
    rationale_note, quality_score, is_active, created_at
FROM style_anchors
WHERE tenant_id = $1
  AND persona_id = $2
  AND is_active = true
ORDER BY is_static_prefix DESC, quality_score DESC, anchor_id ASC;

-- name: UpsertModelCalibrationPatch :one
INSERT INTO model_calibration_patches (
    model_family, model_pattern, api_wire_format, prompt_syntax,
    thinking_config, sampling_guardrail, calibration_rules, cache_min_tokens, priority
) VALUES (
    $1, $2, $3, $4,
    $5, $6, $7, $8, $9
)
ON CONFLICT (model_family, model_pattern) DO UPDATE SET
    api_wire_format    = EXCLUDED.api_wire_format,
    prompt_syntax      = EXCLUDED.prompt_syntax,
    thinking_config    = EXCLUDED.thinking_config,
    sampling_guardrail = EXCLUDED.sampling_guardrail,
    calibration_rules  = EXCLUDED.calibration_rules,
    cache_min_tokens   = EXCLUDED.cache_min_tokens,
    priority           = EXCLUDED.priority,
    updated_at         = now()
RETURNING *;

-- name: ListModelCalibrationPatches :many
SELECT *
FROM model_calibration_patches
ORDER BY priority ASC, model_family ASC;

-- name: ListPinnedMentalModels :many
SELECT scope_domain, topic_slug, title, markdown_content
FROM mental_models
WHERE tenant_id = $1
  AND scope_domain = ANY($2::TEXT[])
  AND is_pinned_briefing = true
ORDER BY updated_at DESC
LIMIT 5;

-- name: CheckTombstoneByHash :one
SELECT tombstone_id, target_kind, reason
FROM memory_tombstones
WHERE tenant_id = $1
  AND scope_domain = $2
  AND canonical_key_hash = $3
LIMIT 1;

-- name: CheckTombstoneByVectorBgeM3 :one
SELECT
    tombstone_id, target_kind, reason,
    (1.0 - ((embedding::halfvec(1024)) <=> sqlc.arg(q_vec)::halfvec(1024)))::DOUBLE PRECISION AS similarity
FROM memory_tombstones
WHERE tenant_id = sqlc.arg(tenant_id)
  AND scope_domain = sqlc.arg(scope_domain)
  AND embedding IS NOT NULL
  AND embedding_model = sqlc.arg(embedding_model)::TEXT
  AND embedding_dim = 1024
  AND (1.0 - ((embedding::halfvec(1024)) <=> sqlc.arg(q_vec)::halfvec(1024))) >= sqlc.arg(threshold)::DOUBLE PRECISION
ORDER BY (embedding::halfvec(1024)) <=> sqlc.arg(q_vec)::halfvec(1024)
LIMIT 1;

-- name: InsertTombstone :one
INSERT INTO memory_tombstones (
    tenant_id, scope_domain, target_kind, canonical_key_hash,
    rejected_claim, reason, embedding_model, embedding_dim, embedding
) VALUES (
    $1, $2, $3, $4,
    $5, $6, $7, $8, $9
)
ON CONFLICT (tenant_id, scope_domain, canonical_key_hash) DO UPDATE SET
    rejected_claim  = EXCLUDED.rejected_claim,
    reason          = EXCLUDED.reason,
    embedding_model = CASE WHEN EXCLUDED.embedding IS NULL THEN memory_tombstones.embedding_model ELSE EXCLUDED.embedding_model END,
    embedding_dim   = CASE WHEN EXCLUDED.embedding IS NULL THEN memory_tombstones.embedding_dim ELSE EXCLUDED.embedding_dim END,
    embedding       = COALESCE(EXCLUDED.embedding, memory_tombstones.embedding)
RETURNING tombstone_id;

-- name: SearchGraveyardBgeM3 :many
SELECT
    rule_id, title, trigger_condition, guidance_body, action_boundary,
    abandoned_approach, failure_reason, effort_burned, working_alternative,
    scope_domain,
    (1.0 - ((embedding::halfvec(1024)) <=> sqlc.arg(q_vec)::halfvec(1024)))::DOUBLE PRECISION AS similarity
FROM experience_rules
WHERE tenant_id = sqlc.arg(tenant_id)
  AND scope_domain = ANY(sqlc.arg(allowed_scopes)::TEXT[])
  AND rule_kind = 'graveyard'
  AND trust_state IN ('verified', 'corroborated')
  AND superseded_by_id IS NULL
  AND embedding IS NOT NULL
  AND embedding_model = sqlc.arg(embedding_model)::TEXT AND embedding_dim = 1024
ORDER BY (embedding::halfvec(1024)) <=> sqlc.arg(q_vec)::halfvec(1024)
LIMIT sqlc.arg(max_results)::INT;

-- name: SearchGraveyardLexical :many
SELECT
    rule_id, title, trigger_condition, guidance_body, action_boundary,
    abandoned_approach, failure_reason, effort_burned, working_alternative,
    scope_domain,
    GREATEST(
        ts_rank_cd(fts_tsv, plainto_tsquery('simple', sqlc.arg(q_text)::TEXT)),
        similarity(title || ' ' || trigger_condition || ' ' || guidance_body, sqlc.arg(q_text)::TEXT),
        word_similarity(sqlc.arg(q_text)::TEXT, title || ' ' || trigger_condition || ' ' || guidance_body)
    )::DOUBLE PRECISION AS similarity
FROM experience_rules
WHERE tenant_id = sqlc.arg(tenant_id)
  AND scope_domain = ANY(sqlc.arg(allowed_scopes)::TEXT[])
  AND rule_kind = 'graveyard'
  AND trust_state IN ('verified', 'corroborated')
  AND superseded_by_id IS NULL
  AND (
      sqlc.arg(q_text)::TEXT = ''
      OR fts_tsv @@ plainto_tsquery('simple', sqlc.arg(q_text)::TEXT)
      OR (title || ' ' || trigger_condition || ' ' || guidance_body) % sqlc.arg(q_text)::TEXT
      OR word_similarity(sqlc.arg(q_text)::TEXT, title || ' ' || trigger_condition || ' ' || guidance_body) >= 0.2
      OR (title || ' ' || trigger_condition || ' ' || guidance_body) ILIKE ('%' || sqlc.arg(q_text)::TEXT || '%')
  )
ORDER BY similarity DESC, recurrence_sessions DESC, created_at DESC
LIMIT sqlc.arg(max_results)::INT;

-- name: IsSessionForgotten :one
SELECT EXISTS (
    SELECT 1 FROM forgotten_sessions
    WHERE tenant_id = $1 AND session_id = $2
) AS is_forgotten;

-- name: InsertForgottenSession :exec
INSERT INTO forgotten_sessions (tenant_id, session_id, reason)
VALUES ($1, $2, $3)
ON CONFLICT (tenant_id, session_id) DO UPDATE SET
    reason       = EXCLUDED.reason,
    forgotten_at = now();
