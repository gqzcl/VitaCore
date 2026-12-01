-- name: InsertMemoryEpisode :one
INSERT INTO memory_episodes (
    tenant_id, scope_domain, thematic_scope, summary_text,
    source_session_id, source_turn_ids, occurred_at,
    source_trust_tier, trust_state, lifecycle_state,
    disclosure_channel, mention_policy, importance_score, arousal_score,
    embedding_model, embedding_dim, embedding
) VALUES (
    $1, $2, $3, $4,
    $5, $6, $7,
    $8, $9, 'active',
    $10, $11, $12, $13,
    $14, $15, $16
)
RETURNING episode_id;

-- name: ForgetEpisodeByID :execrows
UPDATE memory_episodes
SET lifecycle_state = 'forgotten'
WHERE tenant_id = $1
  AND episode_id = $2
  AND lifecycle_state <> 'forgotten';

-- name: ForgetEpisodesBySession :execrows
UPDATE memory_episodes
SET lifecycle_state = 'forgotten'
WHERE tenant_id = $1
  AND source_session_id = $2
  AND lifecycle_state <> 'forgotten';

-- name: ForgetEpisodesByClaim :execrows
UPDATE memory_episodes
SET lifecycle_state = 'forgotten'
WHERE tenant_id = $1
  AND scope_domain = $2
  AND summary_text ILIKE ('%' || $3::TEXT || '%')
  AND lifecycle_state <> 'forgotten';

-- name: GetPredicateInfo :one
SELECT predicate, is_exclusive, default_policy, description
FROM kg_predicate_registry
WHERE predicate = $1
LIMIT 1;

-- name: UpsertEntity :one
INSERT INTO kg_entities (
    tenant_id, scope_domain, entity_type, canonical_name, summary_text,
    embedding_model, embedding_dim, embedding
) VALUES (
    $1, $2, $3, $4, $5,
    $6, $7, $8
)
ON CONFLICT (tenant_id, scope_domain, entity_type, lower(canonical_name)) DO UPDATE SET
    mention_count = kg_entities.mention_count + 1,
    last_seen_at  = now(),
    updated_at    = now(),
    summary_text  = COALESCE(EXCLUDED.summary_text, kg_entities.summary_text)
RETURNING entity_id;

-- name: InsertKGEdge :one
INSERT INTO kg_edges (
    tenant_id, scope_domain, src_entity_id, predicate, dst_entity_id,
    literal_value, fact_sentence, is_exclusive, valid_period, system_period,
    stance_delta, source_session_id, source_turn_ids, source_trust_tier,
    trust_state, disclosure_channel, mention_policy, confidence, conflict_flag,
    embedding_model, embedding_dim, embedding
) VALUES (
    $1, $2, $3, $4, $5,
    $6, $7, $8,
    tstzrange(COALESCE(sqlc.narg(valid_from)::TIMESTAMPTZ, now()), sqlc.narg(valid_to)::TIMESTAMPTZ, '[)'),
    tstzrange(now(), NULL, '[)'),
    $9, $10, $11, $12,
    $13, $14, $15, $16, $17,
    $18, $19, $20
)
RETURNING edge_id;

-- name: FindActiveExclusiveEdges :many
SELECT edge_id, valid_period, fact_sentence
FROM kg_edges
WHERE tenant_id = $1
  AND scope_domain = $2
  AND src_entity_id = $3
  AND predicate = $4
  AND is_exclusive = true
  AND trust_state IN ('verified', 'corroborated')
  AND upper_inf(system_period)
  AND valid_period && tstzrange(sqlc.arg(new_valid_from)::TIMESTAMPTZ, sqlc.narg(new_valid_to)::TIMESTAMPTZ, '[)')
ORDER BY created_at DESC;

-- name: TruncateEdgeValidPeriod :exec
UPDATE kg_edges
SET valid_period = tstzrange(lower(valid_period), sqlc.arg(end_ts)::TIMESTAMPTZ, '[)')
WHERE tenant_id = $1
  AND edge_id = $2
  AND lower(valid_period) < sqlc.arg(end_ts)::TIMESTAMPTZ;

-- name: CloseEdgeSystemPeriod :exec
UPDATE kg_edges
SET system_period = tstzrange(lower(system_period), now(), '[)')
WHERE tenant_id = $1
  AND edge_id = $2
  AND upper_inf(system_period);

-- name: SetEdgeSupersededBy :exec
UPDATE kg_edges
SET superseded_by_edge_id = $3
WHERE tenant_id = $1
  AND edge_id = $2;

-- name: QueryEdgesAsOf :many
SELECT
    edge_id, src_entity_id, predicate, dst_entity_id, literal_value,
    fact_sentence, is_exclusive, valid_period, system_period,
    upper_inf(valid_period) AS valid_upper_inf,
    upper_inf(system_period) AS system_upper_inf,
    superseded_by_edge_id, trust_state, conflict_flag
FROM kg_edges
WHERE tenant_id = $1
  AND scope_domain = $2
  AND src_entity_id = $3
  AND predicate = $4
  AND trust_state IN ('verified', 'corroborated')
  AND valid_period @> sqlc.arg(as_of_ts)::TIMESTAMPTZ
  AND upper_inf(system_period)
ORDER BY created_at DESC;

-- name: RejectEdgeByID :execrows
UPDATE kg_edges
SET trust_state = 'rejected'
WHERE tenant_id = $1
  AND edge_id = $2
  AND trust_state <> 'rejected';

-- name: RejectEdgesBySession :execrows
UPDATE kg_edges
SET trust_state = 'rejected'
WHERE tenant_id = $1
  AND source_session_id = $2
  AND trust_state <> 'rejected';

-- name: RejectEdgesByClaim :execrows
UPDATE kg_edges
SET trust_state = 'rejected'
WHERE tenant_id = $1
  AND scope_domain = $2
  AND fact_sentence ILIKE ('%' || $3::TEXT || '%')
  AND trust_state <> 'rejected';

-- name: QuarantineRulesBySession :execrows
UPDATE experience_rules
SET trust_state = 'quarantined'
WHERE tenant_id = $1
  AND $2::TEXT = ANY(evidence_session_ids)
  AND trust_state <> 'quarantined';

-- name: InsertExperienceRule :one
INSERT INTO experience_rules (
    tenant_id, scope_domain, rule_kind, title, trigger_condition, guidance_body,
    action_boundary, abandoned_approach, failure_reason, effort_burned, working_alternative,
    recurrence_sessions, is_user_blessed, trust_state, evidence_session_ids, evidence_turn_ids,
    embedding_model, embedding_dim, embedding
) VALUES (
    $1, $2, $3, $4, $5, $6,
    $7, $8, $9, $10, $11,
    $12, $13, $14, $15, $16,
    $17, $18, $19
)
RETURNING rule_id;

-- name: FindCorroboratingEdge :one
SELECT edge_id, proof_count, trust_state, is_exclusive, conflict_flag, valid_period, source_session_id, source_turn_ids
FROM kg_edges
WHERE tenant_id = $1
  AND scope_domain = $2
  AND src_entity_id = $3
  AND predicate = $4
  AND (
      (sqlc.narg(dst_entity_id)::UUID IS NULL AND dst_entity_id IS NULL AND lower(COALESCE(literal_value, '')) = lower(COALESCE(sqlc.narg(literal_value)::TEXT, '')))
      OR (sqlc.narg(dst_entity_id)::UUID IS NOT NULL AND dst_entity_id = sqlc.narg(dst_entity_id)::UUID)
  )
  AND upper_inf(system_period)
  AND trust_state IN ('candidate', 'verified', 'corroborated')
ORDER BY created_at ASC
LIMIT 1;

-- name: IncrementEdgeProof :one
UPDATE kg_edges
SET
    proof_count = kg_edges.proof_count + 1,
    trust_state = sqlc.arg(new_trust_state)::trust_state_enum,
    confidence  = LEAST(1.0::REAL, kg_edges.confidence + 0.08::REAL),
    source_turn_ids = CASE
        WHEN sqlc.arg(new_turn_id)::UUID = ANY(kg_edges.source_turn_ids) THEN kg_edges.source_turn_ids
        ELSE array_append(kg_edges.source_turn_ids, sqlc.arg(new_turn_id)::UUID)
    END
WHERE tenant_id = sqlc.arg(tenant_id)
  AND edge_id = sqlc.arg(edge_id)
RETURNING edge_id, proof_count, trust_state;

-- name: ListActiveTombstoneClaims :many
SELECT tombstone_id, rejected_claim, reason
FROM memory_tombstones
WHERE tenant_id = $1
  AND scope_domain = $2
  AND rejected_claim <> ''
ORDER BY created_at DESC;
