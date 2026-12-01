-- name: HybridRecallBgeM3 :many
WITH RECURSIVE
params AS (
    SELECT
        sqlc.arg(tenant_id)::TEXT             AS tenant_id,
        sqlc.arg(allowed_scopes)::TEXT[]      AS allowed_scopes,
        sqlc.arg(q_text)::TEXT                AS q_text,
        sqlc.arg(seed_entity_ids)::UUID[]     AS seed_entity_ids,
        COALESCE(sqlc.narg(as_of_ts)::TIMESTAMPTZ, now()) AS as_of_ts
),
arm_vec AS (
    SELECT
        e.episode_id AS item_id,
        'episode'::TEXT AS item_kind,
        e.scope_domain,
        e.summary_text AS content,
        e.importance_score,
        e.arousal_score,
        e.recall_count,
        e.contradiction_cnt,
        e.last_accessed_at,
        e.disclosure_channel,
        e.mention_policy,
        ROW_NUMBER() OVER (ORDER BY (e.embedding::halfvec(1024)) <=> sqlc.arg(q_vec)::halfvec(1024)) AS rnk
    FROM memory_episodes e, params p
    WHERE e.tenant_id = p.tenant_id
      AND e.scope_domain = ANY(p.allowed_scopes)
      AND e.trust_state IN ('verified', 'corroborated')
      AND e.lifecycle_state = 'active'
      AND e.embedding IS NOT NULL
      AND e.embedding_model = sqlc.arg(embedding_model)::TEXT AND e.embedding_dim = 1024
    ORDER BY (e.embedding::halfvec(1024)) <=> sqlc.arg(q_vec)::halfvec(1024)
    LIMIT 30
),
arm_lex AS (
    SELECT
        e.episode_id AS item_id,
        'episode'::TEXT AS item_kind,
        e.scope_domain,
        e.summary_text AS content,
        e.importance_score,
        e.arousal_score,
        e.recall_count,
        e.contradiction_cnt,
        e.last_accessed_at,
        e.disclosure_channel,
        e.mention_policy,
        ROW_NUMBER() OVER (
            ORDER BY GREATEST(
                ts_rank_cd(e.fts_tsv, plainto_tsquery('simple', p.q_text)),
                similarity(e.summary_text, p.q_text),
                word_similarity(p.q_text, e.summary_text)
            ) DESC, e.occurred_at DESC
        ) AS rnk
    FROM memory_episodes e, params p
    WHERE e.tenant_id = p.tenant_id
      AND e.scope_domain = ANY(p.allowed_scopes)
      AND e.trust_state IN ('verified', 'corroborated')
      AND e.lifecycle_state = 'active'
      AND (
          e.fts_tsv @@ plainto_tsquery('simple', p.q_text)
          OR e.summary_text % p.q_text
          OR word_similarity(p.q_text, e.summary_text) >= 0.25
          OR (length(p.q_text) >= 2 AND e.summary_text ILIKE ('%' || p.q_text || '%'))
      )
    LIMIT 30
),
hops AS (
    SELECT
        g.edge_id, g.src_entity_id AS src_id, g.dst_entity_id AS dst_id, g.scope_domain, g.fact_sentence, g.confidence,
        g.disclosure_channel, g.mention_policy, 1 AS depth, ARRAY[g.src_entity_id] AS visited
    FROM kg_edges g, params p
    WHERE g.tenant_id = p.tenant_id
      AND g.scope_domain = ANY(p.allowed_scopes)
      AND g.src_entity_id = ANY(p.seed_entity_ids)
      AND g.trust_state IN ('verified', 'corroborated')
      AND g.valid_period @> p.as_of_ts
      AND upper_inf(g.system_period)
    UNION ALL
    SELECT
        g.edge_id, g.src_entity_id AS src_id, g.dst_entity_id AS dst_id, g.scope_domain, g.fact_sentence, (g.confidence * 0.8)::REAL AS confidence,
        g.disclosure_channel, g.mention_policy, h.depth + 1, h.visited || g.src_entity_id
    FROM hops h
    JOIN kg_edges g ON g.src_entity_id = h.dst_id
    CROSS JOIN params p
    WHERE h.depth < 2
      AND g.tenant_id = p.tenant_id
      AND g.scope_domain = ANY(p.allowed_scopes)
      AND g.trust_state IN ('verified', 'corroborated')
      AND g.valid_period @> p.as_of_ts
      AND upper_inf(g.system_period)
      AND NOT (g.dst_entity_id = ANY(h.visited))
),
graph_walk AS (
    SELECT
        edge_id AS item_id,
        'fact'::TEXT AS item_kind,
        scope_domain,
        fact_sentence AS content,
        confidence AS importance_score,
        0.0::REAL AS arousal_score,
        1 AS recall_count,
        0 AS contradiction_cnt,
        now() AS last_accessed_at,
        disclosure_channel,
        mention_policy,
        ROW_NUMBER() OVER (ORDER BY depth ASC, confidence DESC) AS rnk
    FROM hops
    LIMIT 20
),
arm_fact_vec AS (
    SELECT
        g.edge_id AS item_id,
        'fact'::TEXT AS item_kind,
        g.scope_domain,
        g.fact_sentence AS content,
        g.confidence AS importance_score,
        0.0::REAL AS arousal_score,
        g.proof_count AS recall_count,
        0 AS contradiction_cnt,
        now() AS last_accessed_at,
        g.disclosure_channel,
        g.mention_policy,
        ROW_NUMBER() OVER (ORDER BY (g.embedding::halfvec(1024)) <=> sqlc.arg(q_vec)::halfvec(1024)) AS rnk
    FROM kg_edges g, params p
    WHERE g.tenant_id = p.tenant_id
      AND g.scope_domain = ANY(p.allowed_scopes)
      AND g.trust_state IN ('verified', 'corroborated')
      AND g.valid_period @> p.as_of_ts
      AND upper_inf(g.system_period)
      AND g.embedding IS NOT NULL
      AND g.embedding_model = sqlc.arg(embedding_model)::TEXT AND g.embedding_dim = 1024
    ORDER BY (g.embedding::halfvec(1024)) <=> sqlc.arg(q_vec)::halfvec(1024)
    LIMIT 20
),
fused AS (
    SELECT
        item_id, item_kind, scope_domain, content, importance_score, arousal_score,
        recall_count, contradiction_cnt, last_accessed_at, disclosure_channel, mention_policy,
        SUM(rrf_part) AS rrf_score
    FROM (
        SELECT item_id, item_kind, scope_domain, content, importance_score, arousal_score, recall_count, contradiction_cnt, last_accessed_at, disclosure_channel, mention_policy,
               0.35 / (60.0 + rnk) AS rrf_part FROM arm_vec
        UNION ALL
        SELECT item_id, item_kind, scope_domain, content, importance_score, arousal_score, recall_count, contradiction_cnt, last_accessed_at, disclosure_channel, mention_policy,
               0.20 / (60.0 + rnk) AS rrf_part FROM arm_lex
        UNION ALL
        SELECT item_id, item_kind, scope_domain, content, importance_score, arousal_score, recall_count, contradiction_cnt, last_accessed_at, disclosure_channel, mention_policy,
               0.25 / (60.0 + rnk) AS rrf_part FROM graph_walk
        UNION ALL
        SELECT item_id, item_kind, scope_domain, content, importance_score, arousal_score, recall_count, contradiction_cnt, last_accessed_at, disclosure_channel, mention_policy,
               0.20 / (60.0 + rnk) AS rrf_part FROM arm_fact_vec
    ) s
    GROUP BY item_id, item_kind, scope_domain, content, importance_score, arousal_score, recall_count, contradiction_cnt, last_accessed_at, disclosure_channel, mention_policy
)
SELECT
    item_id,
    item_kind,
    scope_domain,
    content,
    disclosure_channel,
    mention_policy,
    (
        rrf_score
        * CASE
            WHEN item_kind = 'fact' THEN 1.0
            ELSE EXP(
                -GREATEST(EXTRACT(EPOCH FROM (now() - last_accessed_at)) / 86400.0, 0.0)
                / GREATEST(
                    7.0 * (1.0 + 1.5 * LN(1.0 + recall_count) + 2.5 * importance_score + 1.0 * arousal_score)
                    * POWER(0.5, contradiction_cnt),
                    1.0
                )
            )
          END
        * (1.0 + 0.35 * importance_score)
    )::DOUBLE PRECISION AS final_score
FROM fused
ORDER BY final_score DESC
LIMIT sqlc.arg(max_results)::INT;

-- name: HybridRecallLexical :many
WITH RECURSIVE
params AS (
    SELECT
        sqlc.arg(tenant_id)::TEXT             AS tenant_id,
        sqlc.arg(allowed_scopes)::TEXT[]      AS allowed_scopes,
        sqlc.arg(q_text)::TEXT                AS q_text,
        sqlc.arg(seed_entity_ids)::UUID[]     AS seed_entity_ids,
        COALESCE(sqlc.narg(as_of_ts)::TIMESTAMPTZ, now()) AS as_of_ts
),
arm_lex AS (
    SELECT
        e.episode_id AS item_id,
        'episode'::TEXT AS item_kind,
        e.scope_domain,
        e.summary_text AS content,
        e.importance_score,
        e.arousal_score,
        e.recall_count,
        e.contradiction_cnt,
        e.last_accessed_at,
        e.disclosure_channel,
        e.mention_policy,
        ROW_NUMBER() OVER (
            ORDER BY GREATEST(
                ts_rank_cd(e.fts_tsv, plainto_tsquery('simple', p.q_text)),
                similarity(e.summary_text, p.q_text),
                word_similarity(p.q_text, e.summary_text)
            ) DESC, e.importance_score DESC, e.occurred_at DESC
        ) AS rnk
    FROM memory_episodes e, params p
    WHERE e.tenant_id = p.tenant_id
      AND e.scope_domain = ANY(p.allowed_scopes)
      AND e.trust_state IN ('verified', 'corroborated')
      AND e.lifecycle_state = 'active'
      AND (
          p.q_text = ''
          OR e.fts_tsv @@ plainto_tsquery('simple', p.q_text)
          OR e.summary_text % p.q_text
          OR word_similarity(p.q_text, e.summary_text) >= 0.2
          OR (length(p.q_text) >= 2 AND e.summary_text ILIKE ('%' || p.q_text || '%'))
      )
    LIMIT 30
),
hops AS (
    SELECT
        g.edge_id, g.src_entity_id AS src_id, g.dst_entity_id AS dst_id, g.scope_domain, g.fact_sentence, g.confidence,
        g.disclosure_channel, g.mention_policy, 1 AS depth, ARRAY[g.src_entity_id] AS visited
    FROM kg_edges g, params p
    WHERE g.tenant_id = p.tenant_id
      AND g.scope_domain = ANY(p.allowed_scopes)
      AND g.src_entity_id = ANY(p.seed_entity_ids)
      AND g.trust_state IN ('verified', 'corroborated')
      AND g.valid_period @> p.as_of_ts
      AND upper_inf(g.system_period)
    UNION ALL
    SELECT
        g.edge_id, g.src_entity_id AS src_id, g.dst_entity_id AS dst_id, g.scope_domain, g.fact_sentence, (g.confidence * 0.8)::REAL AS confidence,
        g.disclosure_channel, g.mention_policy, h.depth + 1, h.visited || g.src_entity_id
    FROM hops h
    JOIN kg_edges g ON g.src_entity_id = h.dst_id
    CROSS JOIN params p
    WHERE h.depth < 2
      AND g.tenant_id = p.tenant_id
      AND g.scope_domain = ANY(p.allowed_scopes)
      AND g.trust_state IN ('verified', 'corroborated')
      AND g.valid_period @> p.as_of_ts
      AND upper_inf(g.system_period)
      AND NOT (g.dst_entity_id = ANY(h.visited))
),
graph_walk AS (
    SELECT
        edge_id AS item_id,
        'fact'::TEXT AS item_kind,
        scope_domain,
        fact_sentence AS content,
        confidence AS importance_score,
        0.0::REAL AS arousal_score,
        1 AS recall_count,
        0 AS contradiction_cnt,
        now() AS last_accessed_at,
        disclosure_channel,
        mention_policy,
        ROW_NUMBER() OVER (ORDER BY depth ASC, confidence DESC) AS rnk
    FROM hops
    LIMIT 20
),
arm_fact_lex AS (
    SELECT
        g.edge_id AS item_id,
        'fact'::TEXT AS item_kind,
        g.scope_domain,
        g.fact_sentence AS content,
        g.confidence AS importance_score,
        0.0::REAL AS arousal_score,
        g.proof_count AS recall_count,
        0 AS contradiction_cnt,
        now() AS last_accessed_at,
        g.disclosure_channel,
        g.mention_policy,
        ROW_NUMBER() OVER (
            ORDER BY GREATEST(
                ts_rank_cd(g.fts_tsv, plainto_tsquery('simple', p.q_text)),
                similarity(g.fact_sentence, p.q_text),
                word_similarity(p.q_text, g.fact_sentence)
            ) DESC, g.confidence DESC
        ) AS rnk
    FROM kg_edges g, params p
    WHERE g.tenant_id = p.tenant_id
      AND g.scope_domain = ANY(p.allowed_scopes)
      AND g.trust_state IN ('verified', 'corroborated')
      AND g.valid_period @> p.as_of_ts
      AND upper_inf(g.system_period)
      AND (
          p.q_text = ''
          OR g.fts_tsv @@ plainto_tsquery('simple', p.q_text)
          OR g.fact_sentence % p.q_text
          OR word_similarity(p.q_text, g.fact_sentence) >= 0.2
          OR (length(p.q_text) >= 2 AND g.fact_sentence ILIKE ('%' || p.q_text || '%'))
      )
    LIMIT 20
),
fused AS (
    SELECT
        item_id, item_kind, scope_domain, content, importance_score, arousal_score,
        recall_count, contradiction_cnt, last_accessed_at, disclosure_channel, mention_policy,
        SUM(rrf_part) AS rrf_score
    FROM (
        SELECT item_id, item_kind, scope_domain, content, importance_score, arousal_score, recall_count, contradiction_cnt, last_accessed_at, disclosure_channel, mention_policy,
               0.45 / (60.0 + rnk) AS rrf_part FROM arm_lex
        UNION ALL
        SELECT item_id, item_kind, scope_domain, content, importance_score, arousal_score, recall_count, contradiction_cnt, last_accessed_at, disclosure_channel, mention_policy,
               0.30 / (60.0 + rnk) AS rrf_part FROM graph_walk
        UNION ALL
        SELECT item_id, item_kind, scope_domain, content, importance_score, arousal_score, recall_count, contradiction_cnt, last_accessed_at, disclosure_channel, mention_policy,
               0.25 / (60.0 + rnk) AS rrf_part FROM arm_fact_lex
    ) s
    GROUP BY item_id, item_kind, scope_domain, content, importance_score, arousal_score, recall_count, contradiction_cnt, last_accessed_at, disclosure_channel, mention_policy
)
SELECT
    item_id,
    item_kind,
    scope_domain,
    content,
    disclosure_channel,
    mention_policy,
    (
        rrf_score
        * CASE
            WHEN item_kind = 'fact' THEN 1.0
            ELSE EXP(
                -GREATEST(EXTRACT(EPOCH FROM (now() - last_accessed_at)) / 86400.0, 0.0)
                / GREATEST(
                    7.0 * (1.0 + 1.5 * LN(1.0 + recall_count) + 2.5 * importance_score + 1.0 * arousal_score)
                    * POWER(0.5, contradiction_cnt),
                    1.0
                )
            )
          END
        * (1.0 + 0.35 * importance_score)
    )::DOUBLE PRECISION AS final_score
FROM fused
ORDER BY final_score DESC
LIMIT sqlc.arg(max_results)::INT;

-- name: FindSeedEntitiesByText :many
SELECT entity_id
FROM (
    SELECT e.entity_id, GREATEST(similarity(e.canonical_name, $3::TEXT), word_similarity($3::TEXT, e.canonical_name)) AS sim
    FROM kg_entities e
    WHERE e.tenant_id = $1
      AND e.scope_domain = ANY($2::TEXT[])
      AND ($3::TEXT <> '' AND (e.canonical_name % $3::TEXT OR e.canonical_name ILIKE ('%' || $3::TEXT || '%') OR $3::TEXT ILIKE ('%' || e.canonical_name || '%')))
    UNION
    SELECT a.entity_id, GREATEST(similarity(a.alias_name, $3::TEXT), word_similarity($3::TEXT, a.alias_name)) AS sim
    FROM kg_entity_aliases a
    WHERE a.tenant_id = $1
      AND a.scope_domain = ANY($2::TEXT[])
      AND ($3::TEXT <> '' AND (a.alias_name % $3::TEXT OR a.alias_name ILIKE ('%' || $3::TEXT || '%') OR $3::TEXT ILIKE ('%' || a.alias_name || '%')))
) matched
ORDER BY sim DESC
LIMIT 10;

-- name: TouchRecalledEpisodes :exec
UPDATE memory_episodes
SET
    recall_count     = recall_count + 1,
    last_accessed_at = now()
WHERE tenant_id = $1
  AND episode_id = ANY($2::UUID[]);

-- name: InsertRetrievalAuditLog :exec
INSERT INTO retrieval_audit_logs (
    tenant_id, request_id, access_track, target_model, persona_commit_sha,
    active_mode, scope_domains, included_ids, omitted_summary, prefix_cache_key, latency_ms
) VALUES (
    $1, $2, $3, $4, $5,
    $6, $7, $8, $9, $10, $11
);

-- name: UpdateRetrievalAuditCacheTokens :exec
UPDATE retrieval_audit_logs
SET
    cache_read_tokens  = COALESCE(sqlc.narg(cache_read_tokens)::INT, cache_read_tokens),
    cache_write_tokens = COALESCE(sqlc.narg(cache_write_tokens)::INT, cache_write_tokens)
WHERE tenant_id = $1
  AND request_id = $2;

-- name: SearchRelevantMentalModels :many
SELECT model_page_id, scope_domain, topic_slug, title, markdown_content, updated_at
FROM mental_models
WHERE tenant_id = $1
  AND scope_domain = ANY($2::TEXT[])
  AND is_pinned_briefing = false
  AND $3::TEXT <> ''
  AND (
      topic_slug ILIKE ('%' || $3::TEXT || '%')
      OR title ILIKE ('%' || $3::TEXT || '%')
      OR markdown_content ILIKE ('%' || $3::TEXT || '%')
  )
ORDER BY evidence_count DESC, updated_at DESC
LIMIT $4;

-- name: SearchActiveRulesBgeM3 :many
SELECT
    rule_id, scope_domain, title, trigger_condition, guidance_body,
    (1.0 - ((embedding::halfvec(1024)) <=> sqlc.arg(q_vec)::halfvec(1024)))::DOUBLE PRECISION AS similarity
FROM experience_rules
WHERE tenant_id = sqlc.arg(tenant_id)
  AND scope_domain = ANY(sqlc.arg(allowed_scopes)::TEXT[])
  AND rule_kind IN ('rule', 'judgment')
  AND trust_state IN ('verified', 'corroborated')
  AND superseded_by_id IS NULL
  AND embedding IS NOT NULL
  AND embedding_model = sqlc.arg(embedding_model)::TEXT AND embedding_dim = 1024
ORDER BY (embedding::halfvec(1024)) <=> sqlc.arg(q_vec)::halfvec(1024)
LIMIT sqlc.arg(max_results)::INT;

-- name: SearchActiveRulesLexical :many
SELECT
    rule_id, scope_domain, title, trigger_condition, guidance_body,
    GREATEST(
        ts_rank_cd(fts_tsv, plainto_tsquery('simple', sqlc.arg(q_text)::TEXT)),
        similarity(title || ' ' || trigger_condition || ' ' || guidance_body, sqlc.arg(q_text)::TEXT),
        word_similarity(sqlc.arg(q_text)::TEXT, title || ' ' || trigger_condition || ' ' || guidance_body)
    )::DOUBLE PRECISION AS similarity
FROM experience_rules
WHERE tenant_id = sqlc.arg(tenant_id)
  AND scope_domain = ANY(sqlc.arg(allowed_scopes)::TEXT[])
  AND rule_kind IN ('rule', 'judgment')
  AND trust_state IN ('verified', 'corroborated')
  AND superseded_by_id IS NULL
  AND sqlc.arg(q_text)::TEXT <> ''
  AND (
      fts_tsv @@ plainto_tsquery('simple', sqlc.arg(q_text)::TEXT)
      OR (title || ' ' || trigger_condition || ' ' || guidance_body) % sqlc.arg(q_text)::TEXT
      OR word_similarity(sqlc.arg(q_text)::TEXT, title || ' ' || trigger_condition || ' ' || guidance_body) >= 0.2
      OR (length(sqlc.arg(q_text)::TEXT) >= 2 AND (title || ' ' || trigger_condition || ' ' || guidance_body) ILIKE ('%' || sqlc.arg(q_text)::TEXT || '%'))
  )
ORDER BY similarity DESC, recurrence_sessions DESC, created_at DESC
LIMIT sqlc.arg(max_results)::INT;
