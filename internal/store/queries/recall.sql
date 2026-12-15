-- name: HybridRecall :many
WITH RECURSIVE
eligible_episodes AS NOT MATERIALIZED (
    SELECT e.* FROM memory_episodes e
    WHERE e.tenant_id = sqlc.arg(tenant_id) AND e.scope_domain = ANY(sqlc.arg(allowed_scopes)::TEXT[])
      AND e.trust_state IN ('verified', 'corroborated') AND e.lifecycle_state = 'active'
      AND (sqlc.narg(window_start)::TIMESTAMPTZ IS NULL OR
           (e.occurred_at >= sqlc.narg(window_start) AND e.occurred_at < sqlc.narg(window_end)::TIMESTAMPTZ))
),
eligible_facts AS NOT MATERIALIZED (
    SELECT g.* FROM kg_edges g
    WHERE g.tenant_id = sqlc.arg(tenant_id) AND g.scope_domain = ANY(sqlc.arg(allowed_scopes)::TEXT[])
      AND g.trust_state IN ('verified', 'corroborated') AND upper_inf(g.system_period)
      AND CASE WHEN sqlc.narg(window_start)::TIMESTAMPTZ IS NULL THEN g.valid_period @> sqlc.arg(as_of_ts)::TIMESTAMPTZ
               ELSE g.valid_period && tstzrange(sqlc.narg(window_start), sqlc.narg(window_end), '[)') END
),
hops AS (
    SELECT g.edge_id, g.src_entity_id AS origin, g.dst_entity_id, g.confidence, 1 AS depth
    FROM eligible_facts g WHERE g.src_entity_id = ANY(sqlc.arg(seed_entity_ids)::UUID[])
    UNION
    SELECT g.edge_id, h.origin, g.dst_entity_id, g.confidence, h.depth + 1
    FROM hops h JOIN eligible_facts g ON g.src_entity_id = h.dst_entity_id
    WHERE h.depth < 2 AND g.dst_entity_id IS DISTINCT FROM h.origin
),
graph_arm AS (
    SELECT edge_id, row_number() OVER (ORDER BY min(depth), confidence DESC, edge_id) AS rnk
    FROM hops GROUP BY edge_id, confidence
    ORDER BY min(depth), confidence DESC, edge_id LIMIT 20
),
episode_neighbors AS (
    SELECT e.episode_id, e.embedding::halfvec(1024) <=> sqlc.narg(q_vec)::halfvec(1024) AS distance
    FROM eligible_episodes e
    WHERE sqlc.narg(q_vec)::halfvec IS NOT NULL AND e.embedding IS NOT NULL
      AND e.embedding_model = sqlc.arg(embedding_model) AND e.embedding_dim = 1024
    ORDER BY distance LIMIT 30
),
fact_neighbors AS (
    SELECT g.edge_id, g.embedding::halfvec(1024) <=> sqlc.narg(q_vec)::halfvec(1024) AS distance
    FROM eligible_facts g
    WHERE sqlc.narg(q_vec)::halfvec IS NOT NULL AND g.embedding IS NOT NULL
      AND g.embedding_model = sqlc.arg(embedding_model) AND g.embedding_dim = 1024
    ORDER BY distance LIMIT 20
),
timeline AS (
    SELECT e.episode_id, row_number() OVER (ORDER BY e.occurred_at DESC, e.episode_id) AS rnk
    FROM eligible_episodes e WHERE sqlc.arg(overview)::BOOLEAN
    ORDER BY e.occurred_at DESC, e.episode_id LIMIT 30
),
arm_hits AS (
    SELECT 'episode'::TEXT AS kind, items.id, 'lexical'::TEXT AS arm, items.rnk
    FROM unnest(sqlc.arg(lex_episodes)::UUID[]) WITH ORDINALITY AS items(id, rnk)
    UNION ALL
    SELECT 'fact', items.id, 'lexical', items.rnk
    FROM unnest(sqlc.arg(lex_facts)::UUID[]) WITH ORDINALITY AS items(id, rnk)
    UNION ALL
    SELECT 'episode', episode_id, 'semantic', row_number() OVER (ORDER BY distance, episode_id) FROM episode_neighbors
    WHERE sqlc.arg(embedding_model)::text NOT ILIKE '%bge-m3%' OR distance <= 0.55
    UNION ALL
    SELECT 'fact', edge_id, 'semantic', row_number() OVER (ORDER BY distance, edge_id) FROM fact_neighbors
    WHERE sqlc.arg(embedding_model)::text NOT ILIKE '%bge-m3%' OR distance <= 0.55
    UNION ALL
    SELECT 'fact', edge_id, 'graph', rnk FROM graph_arm
    UNION ALL
    SELECT 'episode', episode_id, 'temporal', rnk FROM timeline
),
ranks AS (
    SELECT kind, id,
        COALESCE(min(rnk) FILTER (WHERE arm = 'lexical'), 0)::INT AS lexical_rank,
        COALESCE(min(rnk) FILTER (WHERE arm = 'semantic'), 0)::INT AS semantic_rank,
        COALESCE(min(rnk) FILTER (WHERE arm = 'graph'), 0)::INT AS graph_rank,
        COALESCE(min(rnk) FILTER (WHERE arm = 'temporal'), 0)::INT AS temporal_rank
    FROM arm_hits GROUP BY kind, id
)
SELECT e.episode_id AS item_id, (CASE WHEN e.thematic_scope='impression' THEN 'impression' ELSE 'episode' END)::TEXT AS item_kind, e.scope_domain, e.summary_text AS content,
       e.disclosure_channel, e.mention_policy, r.lexical_rank, r.semantic_rank, r.graph_rank, r.temporal_rank,
       e.occurred_at AS time_start, NULL::TIMESTAMPTZ AS time_end,
       e.source_session_id, e.source_trust_tier, COALESCE(e.thematic_scope='lesson', false)::BOOLEAN AS is_lesson,
       CASE WHEN e.thematic_scope='lesson' AND sqlc.narg(window_start)::timestamptz IS NULL
       THEN EXISTS (
          SELECT 1 FROM memory_links l JOIN eligible_episodes newer ON newer.episode_id=l.from_id
          WHERE l.tenant_id=e.tenant_id AND l.to_id=e.episode_id AND l.relation='corrects'
            AND newer.scope_domain=e.scope_domain AND newer.thematic_scope='lesson'
            AND newer.disclosure_channel='explicit' AND (newer.mention_policy='proactive_ok'
              OR (newer.mention_policy='explicit_ask_only' AND length(sqlc.arg(recall_topic)::text)>=2
                  AND strpos(lower(newer.summary_text),lower(sqlc.arg(recall_topic)::text))>0))
       ) ELSE false END::boolean AS has_correction,
       ((1.0 + 0.35 * e.importance_score) * CASE WHEN sqlc.narg(window_start)::TIMESTAMPTZ IS NOT NULL THEN 1.0
        ELSE EXP(-GREATEST(EXTRACT(EPOCH FROM (sqlc.arg(as_of_ts)::TIMESTAMPTZ - e.last_accessed_at)) / 86400.0, 0.0)
            / GREATEST(7.0 * (1.0 + 1.5 * LN(1.0 + e.recall_count) + 2.5 * e.importance_score + e.arousal_score)
            * POWER(0.5, e.contradiction_cnt), 1.0)) END)::DOUBLE PRECISION AS modulation
FROM ranks r JOIN eligible_episodes e ON r.kind = 'episode' AND r.id = e.episode_id
UNION ALL
SELECT g.edge_id, 'fact'::TEXT, g.scope_domain, g.fact_sentence,
       g.disclosure_channel, g.mention_policy, r.lexical_rank, r.semantic_rank, r.graph_rank, r.temporal_rank,
       lower(g.valid_period), upper(g.valid_period), g.source_session_id, g.source_trust_tier, false, false,
       (1.0 + 0.35 * g.confidence)::DOUBLE PRECISION
FROM ranks r JOIN eligible_facts g ON r.kind = 'fact' AND r.id = g.edge_id;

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

-- name: RecallArchiveRefs :many
-- Current reading suggestions only. Never traverse private memories to expand the query.
WITH matches AS (
 SELECT k.record_code, k.title, k.scope_domain, k.current_version, k.updated_at,
 CASE WHEN lower(k.record_code) = lower(sqlc.arg(topic)::text) THEN 4
      WHEN strpos(lower(k.title), lower(sqlc.arg(topic)::text)) > 0 THEN 3
      WHEN EXISTS (SELECT FROM unnest(k.tags) AS t(tag)
                   WHERE length(t.tag) >= 2 AND strpos(lower(sqlc.arg(topic)::text), lower(t.tag)) > 0) THEN 2
      WHEN strpos(lower(k.summary), lower(sqlc.arg(topic)::text)) > 0 THEN 1
      ELSE 0 END AS priority,
 CASE WHEN sqlc.narg(q_vec)::halfvec IS NOT NULL AND k.embedding IS NOT NULL
           AND k.embedding_model=sqlc.arg(embedding_model) AND k.embedding_dim=1024
      THEN k.embedding::halfvec(1024) <=> sqlc.narg(q_vec)::halfvec(1024)
      ELSE 2.0 END AS distance
 FROM kb_records k
 WHERE k.tenant_id=sqlc.arg(tenant_id) AND k.scope_domain=ANY(sqlc.arg(allowed_scopes)::text[])
 AND k.status='active' AND k.deleted_at IS NULL
), ranked AS (
 SELECT matches.*,row_number() OVER (ORDER BY distance,record_code) AS pos,
        lead(distance,1,2.0::float8) OVER (ORDER BY distance,record_code) AS runner_up
 FROM matches
)
SELECT record_code, title, scope_domain, current_version, (priority=0)::boolean AS semantic FROM ranked
WHERE priority > 0 OR (pos=1 AND distance<=0.42 AND (distance<=0.32 OR runner_up-distance>=0.04)) ORDER BY priority DESC, distance, updated_at DESC, record_code LIMIT 3;

-- name: ArchiveReviewHints :many
-- Count independent, still-visible material. Never persist a second copy of a source.
WITH visible AS NOT MATERIALIZED (
 SELECT e.episode_id AS source_id,e.scope_domain,e.summary_text AS body,e.created_at AS recorded,
        e.occurred_at AS happened, ''::text AS basis,
        e.source_session_id AS session_key,coalesce(e.thematic_scope='lesson',false) AS lesson
 FROM memory_episodes e
 WHERE e.tenant_id=sqlc.arg(tenant_id) AND e.scope_domain=ANY(sqlc.arg(allowed_scopes)::text[])
 AND e.trust_state IN ('verified','corroborated') AND e.lifecycle_state='active' AND e.thematic_scope<>'impression'
 AND e.disclosure_channel='explicit' AND (e.mention_policy='proactive_ok' OR
  (e.mention_policy='explicit_ask_only' AND length(sqlc.arg(topic)::text)>=2
   AND strpos(lower(e.summary_text),lower(sqlc.arg(topic)::text))>0))
), recent AS MATERIALIZED (
 SELECT a.* FROM visible a
 WHERE (sqlc.arg(topic)::text='' OR strpos(lower(a.body),lower(sqlc.arg(topic)::text))>0)
 AND (NOT a.lesson OR NOT EXISTS (
   SELECT 1 FROM memory_links l JOIN visible b ON b.source_id=l.from_id
   WHERE l.tenant_id=sqlc.arg(tenant_id) AND l.relation='corrects' AND l.to_id=a.source_id
   AND b.scope_domain=a.scope_domain AND b.lesson))
 UNION ALL
 SELECT v.event_id,v.scope_domain,v.process_text,v.recorded_at,v.occurred_at,v.time_basis,v.source_session_id,false
 FROM experience_events v WHERE v.tenant_id=sqlc.arg(tenant_id)
 AND v.scope_domain=ANY(sqlc.arg(allowed_scopes)::text[]) AND length(sqlc.arg(topic)::text)>=2
 AND strpos(lower(v.process_text),lower(sqlc.arg(topic)::text))>0
 ORDER BY recorded DESC,source_id LIMIT 160
), grouped_sources AS (
 SELECT recent.*, CASE WHEN session_key ~* '^codex:[a-z0-9_-]{1,100}:[a-z0-9_-]{1,100}$'
 THEN 'codex:' || split_part(session_key,':',2) ELSE session_key END AS conversation
 FROM recent
), matched AS MATERIALIZED (
 SELECT k.record_code,k.current_version,k.updated_at,r.*,
 row_number() OVER (PARTITION BY k.record_code,r.body ORDER BY r.lesson DESC,r.recorded DESC,r.source_id) AS duplicate_rank
 FROM kb_records k JOIN grouped_sources r ON r.scope_domain=k.scope_domain AND r.recorded>k.updated_at
WHERE k.tenant_id=sqlc.arg(tenant_id) AND k.status='active' AND k.deleted_at IS NULL
 AND r.session_key<>''
 AND EXISTS (SELECT 1 FROM unnest(k.tags) AS tag(value)
  WHERE length(tag.value)>=2 AND strpos(lower(r.body),lower(tag.value))>0
  AND ((sqlc.arg(topic)::text='' AND strpos(lower(k.title),lower(tag.value))>0)
       OR strpos(lower(sqlc.arg(topic)::text),lower(tag.value))>0))
), eligible_reviews AS (
 SELECT m.record_code, count(DISTINCT m.conversation)::int AS sessions, bool_or(m.lesson)::boolean AS has_lesson
 FROM matched m
 GROUP BY m.record_code
 HAVING bool_or(m.lesson) OR (count(DISTINCT m.conversation)>=2 AND count(*) FILTER (WHERE m.duplicate_rank=1)>=2)
), review_order AS (
 SELECT e.*, row_number() OVER (ORDER BY e.has_lesson DESC,e.sessions DESC,e.record_code) AS position_no,
 count(*) OVER () AS total_reviews FROM eligible_reviews e
), candidates AS (
 -- Preserve the strongest two; rotate the remaining slot daily on untargeted reads.
 SELECT record_code,sessions,has_lesson FROM review_order
 WHERE position_no<=2 OR position_no=3+CASE WHEN sqlc.arg(topic)::text=''
 THEN (CAST(sqlc.arg(review_day) AS date) - DATE '2000-01-01') % greatest(total_reviews-2,1) ELSE 0 END
), samples AS (
 SELECT m.*, c.sessions,c.has_lesson,
 row_number() OVER (PARTITION BY m.record_code ORDER BY m.lesson DESC,m.recorded DESC,m.source_id) AS sample_rank
 FROM candidates c JOIN matched m USING(record_code) WHERE m.duplicate_rank=1
)
SELECT record_code,current_version,scope_domain,sessions,has_lesson,source_id::text AS sample_id,
       recorded::timestamptz AS recorded_at,happened::timestamptz AS occurred_at,
       (happened<updated_at)::boolean AS predates_version,basis::text AS time_basis,
       (CASE WHEN lesson THEN 'lesson' WHEN basis<>'' THEN 'event' ELSE 'memory' END)::text AS source_kind,
       (CASE WHEN length(body)>180 THEN left(body,180)||'…' ELSE body END)::text AS excerpt
FROM samples WHERE sample_rank<=3
ORDER BY has_lesson DESC,sessions DESC,record_code,sample_rank;
