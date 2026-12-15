-- name: UpsertEntityAlias :exec
INSERT INTO kg_entity_aliases (
    tenant_id, scope_domain, alias_name, entity_id, confidence
) VALUES (
    $1, $2, $3, $4, $5
)
ON CONFLICT (tenant_id, scope_domain, alias_name) DO UPDATE SET
    entity_id  = EXCLUDED.entity_id,
    confidence = GREATEST(kg_entity_aliases.confidence, EXCLUDED.confidence);

-- name: ResolveEntityByAlias :one
SELECT e.entity_id, e.canonical_name, e.entity_type, e.scope_domain, a.confidence
FROM kg_entity_aliases a
JOIN kg_entities e ON e.entity_id = a.entity_id
WHERE a.tenant_id = $1
  AND a.scope_domain = $2
  AND lower(a.alias_name) = lower($3::TEXT)
LIMIT 1;

-- name: ListEntityAliases :many
SELECT alias_name, confidence, created_at
FROM kg_entity_aliases
WHERE tenant_id = $1
  AND entity_id = $2
ORDER BY confidence DESC, alias_name ASC;

-- name: UpsertEntityCooccurrence :exec
INSERT INTO kg_entity_cooccurrences (
    tenant_id, scope_domain, entity_id_1, entity_id_2, cooccurrence_count, last_cooccurred_at
) VALUES (
    $1,
    $2,
    LEAST(sqlc.arg(entity_a)::UUID, sqlc.arg(entity_b)::UUID),
    GREATEST(sqlc.arg(entity_a)::UUID, sqlc.arg(entity_b)::UUID),
    1,
    now()
)
ON CONFLICT (tenant_id, scope_domain, entity_id_1, entity_id_2) DO UPDATE SET
    cooccurrence_count = kg_entity_cooccurrences.cooccurrence_count + 1,
    last_cooccurred_at = now();

-- name: ListCooccurringEntities :many
SELECT
    CASE WHEN c.entity_id_1 = $2 THEN c.entity_id_2 ELSE c.entity_id_1 END AS peer_entity_id,
    e.canonical_name,
    e.entity_type,
    c.cooccurrence_count,
    c.last_cooccurred_at
FROM kg_entity_cooccurrences c
JOIN kg_entities e
  ON e.entity_id = CASE WHEN c.entity_id_1 = $2 THEN c.entity_id_2 ELSE c.entity_id_1 END
WHERE c.tenant_id = $1
  AND (c.entity_id_1 = $2 OR c.entity_id_2 = $2)
ORDER BY c.cooccurrence_count DESC, c.last_cooccurred_at DESC
LIMIT $3;

-- name: FindCandidateEntitiesByTrgmOrVec :many
SELECT
    e.entity_id,
    e.scope_domain,
    e.entity_type,
    e.canonical_name,
    e.mention_count,
    GREATEST(
        similarity(e.canonical_name, sqlc.arg(q_text)::TEXT),
        word_similarity(sqlc.arg(q_text)::TEXT, e.canonical_name)
    )::DOUBLE PRECISION AS trgm_score,
    CASE
        WHEN sqlc.narg(q_vec)::halfvec(1024) IS NOT NULL
         AND e.embedding IS NOT NULL
         AND e.embedding_model = sqlc.arg(embedding_model)::TEXT
         AND e.embedding_dim = 1024
        THEN (1.0 - ((e.embedding::halfvec(1024)) <=> sqlc.narg(q_vec)::halfvec(1024)))::DOUBLE PRECISION
        ELSE 0.0::DOUBLE PRECISION
    END AS vec_score
FROM kg_entities e
WHERE e.tenant_id = sqlc.arg(tenant_id)
  AND e.scope_domain = ANY(sqlc.arg(allowed_scopes)::TEXT[])
  AND (
      e.canonical_name % sqlc.arg(q_text)::TEXT
      OR e.canonical_name ILIKE ('%' || sqlc.arg(q_text)::TEXT || '%')
      OR (
          sqlc.narg(q_vec)::halfvec(1024) IS NOT NULL
          AND e.embedding IS NOT NULL
          AND e.embedding_model = sqlc.arg(embedding_model)::TEXT
          AND e.embedding_dim = 1024
      )
  )
ORDER BY (GREATEST(similarity(e.canonical_name, sqlc.arg(q_text)::TEXT), word_similarity(sqlc.arg(q_text)::TEXT, e.canonical_name)) * 0.5 +
          CASE
              WHEN sqlc.narg(q_vec)::halfvec(1024) IS NOT NULL
               AND e.embedding IS NOT NULL
               AND e.embedding_model = sqlc.arg(embedding_model)::TEXT
               AND e.embedding_dim = 1024
              THEN (1.0 - ((e.embedding::halfvec(1024)) <=> sqlc.narg(q_vec)::halfvec(1024))) * 0.5
              ELSE 0.0
          END) DESC
LIMIT sqlc.arg(max_results)::INT;

-- name: GetEntityByID :one
SELECT *
FROM kg_entities
WHERE tenant_id = $1
  AND entity_id = $2
LIMIT 1;

-- name: ListCandidateEdges :many
SELECT
    g.edge_id, g.scope_domain, g.src_entity_id, s.canonical_name AS src_name,
    g.predicate, g.dst_entity_id, COALESCE(d.canonical_name, '')::TEXT AS dst_name,
    COALESCE(g.literal_value, '')::TEXT AS literal_value, g.fact_sentence, g.is_exclusive,
    lower(g.valid_period)::TIMESTAMPTZ AS valid_from,
    upper(g.valid_period)::TIMESTAMPTZ AS valid_to,
    upper_inf(g.valid_period) AS valid_upper_inf,
    lower(g.system_period)::TIMESTAMPTZ AS system_from,
    g.source_session_id, g.source_turn_ids, g.source_trust_tier, g.trust_state,
    g.confidence, g.conflict_flag, g.stance_delta, g.created_at
FROM kg_edges g
JOIN kg_entities s ON s.entity_id = g.src_entity_id
LEFT JOIN kg_entities d ON d.entity_id = g.dst_entity_id
WHERE g.tenant_id = $1
  AND upper_inf(g.system_period)
  AND (
      sqlc.arg(include_quarantined)::BOOLEAN AND g.trust_state IN ('candidate', 'quarantined')
      OR (NOT sqlc.arg(include_quarantined)::BOOLEAN AND g.trust_state = 'candidate')
  )
  AND (cardinality(sqlc.arg(allowed_scopes)::TEXT[]) = 0 OR g.scope_domain = ANY(sqlc.arg(allowed_scopes)::TEXT[]))
ORDER BY g.conflict_flag DESC, g.created_at DESC
LIMIT sqlc.arg(max_results)::INT;

-- name: GetEdgeByID :one
SELECT *
FROM kg_edges
WHERE tenant_id = $1
  AND edge_id = $2
LIMIT 1;

-- name: PromoteCandidateEdge :one
UPDATE kg_edges
SET
    trust_state  = sqlc.arg(target_trust_state)::trust_state_enum,
    conflict_flag = false
WHERE tenant_id = $1
  AND edge_id = $2
  AND upper_inf(system_period)
RETURNING *;

-- name: RejectCandidateEdge :execrows
UPDATE kg_edges
SET
    trust_state   = 'rejected',
    system_period = tstzrange(lower(system_period), now(), '[)')
WHERE tenant_id = $1
  AND edge_id = $2
  AND trust_state <> 'rejected';

-- name: QueryGraphNeighborhood :many
WITH RECURSIVE
params AS (
    SELECT
        sqlc.arg(tenant_id)::TEXT             AS tenant_id,
        sqlc.arg(allowed_scopes)::TEXT[]      AS allowed_scopes,
        sqlc.arg(seed_entity_ids)::UUID[]     AS seed_entity_ids,
        GREATEST(1, LEAST(sqlc.arg(max_depth)::INT, 3)) AS max_depth,
        COALESCE(sqlc.narg(as_of_ts)::TIMESTAMPTZ, now()) AS as_of_ts
),
hops AS (
    SELECT
        g.edge_id, g.scope_domain, g.src_entity_id, g.predicate, g.dst_entity_id,
        g.literal_value, g.fact_sentence, g.is_exclusive, g.valid_period, g.system_period,
        g.source_session_id, g.source_turn_ids, g.source_trust_tier, g.trust_state,
        g.confidence, g.conflict_flag, g.stance_delta,
        1 AS depth,
        ARRAY[g.src_entity_id] AS visited
    FROM kg_edges g, params p
    WHERE g.tenant_id = p.tenant_id
      AND g.scope_domain = ANY(p.allowed_scopes)
      AND (g.src_entity_id = ANY(p.seed_entity_ids) OR g.dst_entity_id = ANY(p.seed_entity_ids)
        OR (length(sqlc.arg(fact_query)::text) >= 2 AND (
          strpos(lower(g.fact_sentence), lower(sqlc.arg(fact_query))) > 0
          OR strpos(lower(g.literal_value), lower(sqlc.arg(fact_query))) > 0)))
      AND g.trust_state IN ('verified', 'corroborated')
      AND g.valid_period @> p.as_of_ts
      AND upper_inf(g.system_period)
    UNION ALL
    SELECT
        g.edge_id, g.scope_domain, g.src_entity_id, g.predicate, g.dst_entity_id,
        g.literal_value, g.fact_sentence, g.is_exclusive, g.valid_period, g.system_period,
        g.source_session_id, g.source_turn_ids, g.source_trust_tier, g.trust_state,
        (g.confidence * 0.85)::REAL AS confidence, g.conflict_flag, g.stance_delta,
        h.depth + 1 AS depth,
        h.visited || g.src_entity_id
    FROM hops h
    JOIN kg_edges g ON (g.src_entity_id = h.dst_entity_id OR g.dst_entity_id = h.src_entity_id)
    CROSS JOIN params p
    WHERE h.depth < p.max_depth
      AND g.tenant_id = p.tenant_id
      AND g.scope_domain = ANY(p.allowed_scopes)
      AND g.trust_state IN ('verified', 'corroborated')
      AND g.valid_period @> p.as_of_ts
      AND upper_inf(g.system_period)
      AND NOT (g.src_entity_id = ANY(h.visited))
      AND (g.dst_entity_id IS NULL OR NOT (g.dst_entity_id = ANY(h.visited)))
)
SELECT DISTINCT ON (h.edge_id)
    h.edge_id, h.scope_domain, h.src_entity_id, s.canonical_name AS src_name, s.entity_type AS src_type,
    h.predicate, h.dst_entity_id, COALESCE(d.canonical_name, '')::TEXT AS dst_name, COALESCE(d.entity_type, '')::TEXT AS dst_type,
    COALESCE(h.literal_value, '')::TEXT AS literal_value, h.fact_sentence, h.is_exclusive,
    lower(h.valid_period)::TIMESTAMPTZ AS valid_from,
    upper(h.valid_period)::TIMESTAMPTZ AS valid_to,
    upper_inf(h.valid_period) AS valid_upper_inf,
    lower(h.system_period)::TIMESTAMPTZ AS system_from,
    h.source_session_id, h.source_turn_ids, h.source_trust_tier, h.trust_state,
    h.confidence, h.conflict_flag, COALESCE(h.stance_delta, '')::TEXT AS stance_delta, h.depth
FROM hops h
JOIN kg_entities s ON s.entity_id = h.src_entity_id
LEFT JOIN kg_entities d ON d.entity_id = h.dst_entity_id
ORDER BY h.edge_id, h.depth ASC, h.confidence DESC
LIMIT sqlc.arg(max_results)::INT;

-- name: InsertMemoryEditProposal :one
INSERT INTO memory_edit_proposals (
    tenant_id, scope_domain, target_table, target_id,
    proposed_change, reason, source_trust_tier, status
) VALUES (
    $1, $2, $3, $4,
    $5, $6, $7, 'pending'
)
RETURNING proposal_id, status, created_at;

-- name: ListPendingEditProposals :many
SELECT *
FROM memory_edit_proposals
WHERE tenant_id = $1
  AND status = 'pending'
ORDER BY created_at DESC
LIMIT $2;

-- name: ListTopVerifiedFacts :many
SELECT
    g.edge_id, g.scope_domain, g.predicate, g.fact_sentence,
    g.confidence, g.disclosure_channel, g.mention_policy
FROM kg_edges g
WHERE g.tenant_id = $1
  AND g.scope_domain = ANY($2::TEXT[])
  AND g.trust_state IN ('verified', 'corroborated')
  AND g.valid_period @> now()
  AND upper_inf(g.system_period)
  AND g.disclosure_channel='explicit' AND g.mention_policy='proactive_ok'
ORDER BY g.confidence DESC, g.proof_count DESC, g.created_at DESC
LIMIT $3;

-- name: ListActiveGraveyardRules :many
SELECT
    rule_id, scope_domain, title, trigger_condition, guidance_body,
    action_boundary, abandoned_approach, failure_reason, effort_burned,
    working_alternative, recurrence_sessions, approved_at, created_at
FROM experience_rules
WHERE tenant_id = $1
  AND scope_domain = ANY($2::TEXT[])
  AND rule_kind = 'graveyard'
  AND trust_state IN ('verified', 'corroborated')
  AND superseded_by_id IS NULL
ORDER BY recurrence_sessions DESC, created_at DESC
LIMIT $3;

-- name: GetMentalModelBySlug :one
SELECT *
FROM mental_models
WHERE tenant_id = $1
  AND scope_domain = ANY($2::TEXT[])
  AND topic_slug = $3
ORDER BY updated_at DESC
LIMIT 1;

-- name: ListMentalModelsByScopes :many
SELECT *
FROM mental_models
WHERE tenant_id = $1
  AND scope_domain = ANY($2::TEXT[])
ORDER BY is_pinned_briefing DESC, updated_at DESC
LIMIT $3;

-- name: ListEpisodesNeedingEmbedding :many
SELECT episode_id, summary_text, embedding_model
FROM memory_episodes
WHERE tenant_id = $1
  AND lifecycle_state <> 'forgotten'
  AND (embedding IS NULL OR embedding_model <> sqlc.arg(target_model)::TEXT OR embedding_dim <> 1024)
  AND (sqlc.arg(source_model)::TEXT = '' OR embedding_model = sqlc.arg(source_model)::TEXT)
ORDER BY created_at ASC
LIMIT sqlc.arg(batch_limit)::INT;

-- name: UpdateEpisodeEmbedding :execrows
UPDATE memory_episodes
SET
    embedding_model = $3,
    embedding_dim   = $4,
    embedding       = $5
WHERE tenant_id = $1
  AND episode_id = $2;

-- name: ListEdgesNeedingEmbedding :many
SELECT edge_id, fact_sentence, embedding_model
FROM kg_edges
WHERE tenant_id = $1
  AND upper_inf(system_period)
  AND trust_state <> 'rejected'
  AND (embedding IS NULL OR embedding_model <> sqlc.arg(target_model)::TEXT OR embedding_dim <> 1024)
  AND (sqlc.arg(source_model)::TEXT = '' OR embedding_model = sqlc.arg(source_model)::TEXT)
ORDER BY created_at ASC
LIMIT sqlc.arg(batch_limit)::INT;

-- name: UpdateEdgeEmbedding :execrows
UPDATE kg_edges
SET
    embedding_model = $3,
    embedding_dim   = $4,
    embedding       = $5
WHERE tenant_id = $1
  AND edge_id = $2;

-- name: ListRulesNeedingEmbedding :many
SELECT rule_id, (title || ' ' || trigger_condition || ' ' || guidance_body)::TEXT AS embed_text, embedding_model
FROM experience_rules
WHERE tenant_id = $1
  AND superseded_by_id IS NULL
  AND trust_state <> 'rejected'
  AND (embedding IS NULL OR embedding_model <> sqlc.arg(target_model)::TEXT OR embedding_dim <> 1024)
  AND (sqlc.arg(source_model)::TEXT = '' OR embedding_model = sqlc.arg(source_model)::TEXT)
ORDER BY created_at ASC
LIMIT sqlc.arg(batch_limit)::INT;

-- name: UpdateRuleEmbedding :execrows
UPDATE experience_rules
SET
    embedding_model = $3,
    embedding_dim   = $4,
    embedding       = $5
WHERE tenant_id = $1
  AND rule_id = $2;

-- name: ListTombstonesNeedingEmbedding :many
SELECT tombstone_id, rejected_claim, COALESCE(embedding_model, '')::TEXT AS embedding_model
FROM memory_tombstones
WHERE tenant_id = $1
  AND (embedding IS NULL OR COALESCE(embedding_model, '') <> sqlc.arg(target_model)::TEXT OR COALESCE(embedding_dim, 0) <> 1024)
  AND (sqlc.arg(source_model)::TEXT = '' OR COALESCE(embedding_model, '') = sqlc.arg(source_model)::TEXT)
ORDER BY created_at ASC
LIMIT sqlc.arg(batch_limit)::INT;

-- name: UpdateTombstoneEmbedding :execrows
UPDATE memory_tombstones
SET
    embedding_model = $3,
    embedding_dim   = $4,
    embedding       = $5
WHERE tenant_id = $1
  AND tombstone_id = $2;

-- name: ListEntitiesNeedingEmbedding :many
SELECT entity_id, canonical_name, embedding_model
FROM kg_entities
WHERE tenant_id = $1
  AND (embedding IS NULL OR embedding_model <> sqlc.arg(target_model)::TEXT OR embedding_dim <> 1024)
  AND (sqlc.arg(source_model)::TEXT = '' OR embedding_model = sqlc.arg(source_model)::TEXT)
ORDER BY created_at ASC
LIMIT sqlc.arg(batch_limit)::INT;

-- name: UpdateEntityEmbedding :execrows
UPDATE kg_entities
SET
    embedding_model = $3,
    embedding_dim   = $4,
    embedding       = $5,
    updated_at      = now()
WHERE tenant_id = $1
  AND entity_id = $2;

-- name: ListStyleAnchorsNeedingEmbedding :many
SELECT anchor_id, (user_utterance || ' ' || assistant_exemplar)::TEXT AS embed_text, embedding_model
FROM style_anchors
WHERE tenant_id = $1
  AND is_active = true
  AND (embedding IS NULL OR embedding_model <> sqlc.arg(target_model)::TEXT OR embedding_dim <> 1024)
  AND (sqlc.arg(source_model)::TEXT = '' OR embedding_model = sqlc.arg(source_model)::TEXT)
ORDER BY created_at ASC
LIMIT sqlc.arg(batch_limit)::INT;

-- name: UpdateStyleAnchorEmbedding :execrows
UPDATE style_anchors
SET
    embedding_model = $3,
    embedding_dim   = $4,
    embedding       = $5
WHERE tenant_id = $1
  AND anchor_id = $2;
