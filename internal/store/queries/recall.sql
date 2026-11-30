-- name: HybridRecallBgeM3 :many
WITH
params AS (
    SELECT
        sqlc.arg(tenant_id)::TEXT             AS tenant_id,
        sqlc.arg(allowed_scopes)::TEXT[]      AS allowed_scopes,
        sqlc.arg(q_vec)::halfvec(1024)        AS q_vec,
        sqlc.arg(q_text)::TEXT                AS q_text,
        sqlc.arg(seed_entity_ids)::UUID[]     AS seed_entity_ids,
        COALESCE(sqlc.narg(as_of_ts)::TIMESTAMPTZ, now()) AS as_of_ts
),
arm_vec AS (
    SELECT
        e.episode_id AS item_id,
        'episode'::TEXT AS item_kind,
        e.summary_text AS content,
        e.importance_score,
        e.arousal_score,
        e.recall_count,
        e.contradiction_cnt,
        e.last_accessed_at,
        e.disclosure_channel,
        e.mention_policy,
        ROW_NUMBER() OVER (ORDER BY (e.embedding::halfvec(1024)) <=> p.q_vec) AS rnk
    FROM memory_episodes e, params p
    WHERE e.tenant_id = p.tenant_id
      AND e.scope_domain = ANY(p.allowed_scopes)
      AND e.trust_state IN ('verified', 'corroborated')
      AND e.lifecycle_state = 'active'
      AND e.embedding_model = 'bge-m3' AND e.embedding_dim = 1024
    ORDER BY (e.embedding::halfvec(1024)) <=> p.q_vec
    LIMIT 30
),
arm_lex AS (
    SELECT
        e.episode_id AS item_id,
        'episode'::TEXT AS item_kind,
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
                similarity(e.summary_text, p.q_text)
            ) DESC
        ) AS rnk
    FROM memory_episodes e, params p
    WHERE e.tenant_id = p.tenant_id
      AND e.scope_domain = ANY(p.allowed_scopes)
      AND e.trust_state IN ('verified', 'corroborated')
      AND e.lifecycle_state = 'active'
      AND (
          e.fts_tsv @@ plainto_tsquery('simple', p.q_text)
          OR e.summary_text % p.q_text
      )
    LIMIT 30
),
graph_walk AS (
    WITH RECURSIVE hops(edge_id, src_id, dst_id, fact_sentence, confidence, disclosure_channel, mention_policy, depth, visited) AS (
        SELECT
            g.edge_id, g.src_entity_id, g.dst_entity_id, g.fact_sentence, g.confidence,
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
            g.edge_id, g.src_entity_id, g.dst_entity_id, g.fact_sentence, g.confidence * 0.8,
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
    )
    SELECT
        edge_id AS item_id,
        'fact'::TEXT AS item_kind,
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
        g.fact_sentence AS content,
        g.confidence AS importance_score,
        0.0::REAL AS arousal_score,
        g.proof_count AS recall_count,
        0 AS contradiction_cnt,
        now() AS last_accessed_at,
        g.disclosure_channel,
        g.mention_policy,
        ROW_NUMBER() OVER (ORDER BY (g.embedding::halfvec(1024)) <=> p.q_vec) AS rnk
    FROM kg_edges g, params p
    WHERE g.tenant_id = p.tenant_id
      AND g.scope_domain = ANY(p.allowed_scopes)
      AND g.trust_state IN ('verified', 'corroborated')
      AND g.valid_period @> p.as_of_ts
      AND upper_inf(g.system_period)
      AND g.embedding_model = 'bge-m3' AND g.embedding_dim = 1024
    ORDER BY (g.embedding::halfvec(1024)) <=> p.q_vec
    LIMIT 20
),
fused AS (
    SELECT
        item_id, item_kind, content, importance_score, arousal_score,
        recall_count, contradiction_cnt, last_accessed_at, disclosure_channel, mention_policy,
        SUM(rrf_part) AS rrf_score
    FROM (
        SELECT item_id, item_kind, content, importance_score, arousal_score, recall_count, contradiction_cnt, last_accessed_at, disclosure_channel, mention_policy,
               0.35 / (60.0 + rnk) AS rrf_part FROM arm_vec
        UNION ALL
        SELECT item_id, item_kind, content, importance_score, arousal_score, recall_count, contradiction_cnt, last_accessed_at, disclosure_channel, mention_policy,
               0.20 / (60.0 + rnk) AS rrf_part FROM arm_lex
        UNION ALL
        SELECT item_id, item_kind, content, importance_score, arousal_score, recall_count, contradiction_cnt, last_accessed_at, disclosure_channel, mention_policy,
               0.25 / (60.0 + rnk) AS rrf_part FROM graph_walk
        UNION ALL
        SELECT item_id, item_kind, content, importance_score, arousal_score, recall_count, contradiction_cnt, last_accessed_at, disclosure_channel, mention_policy,
               0.20 / (60.0 + rnk) AS rrf_part FROM arm_fact_vec
    ) s
    GROUP BY item_id, item_kind, content, importance_score, arousal_score, recall_count, contradiction_cnt, last_accessed_at, disclosure_channel, mention_policy
)
SELECT
    item_id,
    item_kind,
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
