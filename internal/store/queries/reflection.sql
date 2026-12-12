-- name: ReflectionEvidence :many
WITH anchors AS (
    SELECT episode_id, source_session_id, scope_domain, occurred_at
    FROM memory_episodes ep
    WHERE ep.tenant_id=sqlc.arg(tenant_id) AND ep.scope_domain=ANY(sqlc.arg(scopes)::text[])
      AND ep.episode_id=ANY(sqlc.arg(anchors)::uuid[]) AND ep.source_session_id <> ''
),
subjects AS (
    SELECT src_entity_id, dst_entity_id, predicate, scope_domain
    FROM kg_edges edge
    WHERE edge.tenant_id=sqlc.arg(tenant_id) AND edge.scope_domain=ANY(sqlc.arg(scopes)::text[])
      AND edge.edge_id=ANY(sqlc.arg(anchors)::uuid[])
),
pool AS (
    SELECT e.episode_id AS id, 'episode'::text AS kind, e.scope_domain, e.summary_text AS content,
           e.source_session_id, e.source_trust_tier, e.mention_policy,
           e.occurred_at AS event_time, NULL::timestamptz AS valid_to,
           ''::text AS subject, ''::text AS predicate, ''::text AS object_key, false AS is_exclusive,
           EXISTS(SELECT 1 FROM anchors a WHERE a.source_session_id=e.source_session_id
              AND a.scope_domain=e.scope_domain AND e.occurred_at BETWEEN a.occurred_at - interval '24 hours'
                  AND a.occurred_at + interval '24 hours') AS neighbor,
           false AS contested
    FROM memory_episodes e
    WHERE e.tenant_id=sqlc.arg(tenant_id) AND e.scope_domain=ANY(sqlc.arg(scopes)::text[])
      AND e.trust_state IN ('verified','corroborated') AND e.lifecycle_state IN ('active','deprioritised')
      AND e.disclosure_channel='explicit' AND e.mention_policy IN ('proactive_ok','explicit_ask_only')
      AND e.source_trust_tier NOT IN ('external_tool_untrusted','system_runtime')
      AND (sqlc.narg(window_start)::timestamptz IS NULL OR
           (e.occurred_at >= sqlc.narg(window_start) AND e.occurred_at < sqlc.narg(window_end)::timestamptz))
    UNION ALL
    SELECT g.edge_id, 'fact', g.scope_domain, g.fact_sentence, g.source_session_id, g.source_trust_tier,
           g.mention_policy, lower(g.valid_period), upper(g.valid_period),
           g.src_entity_id::text, g.predicate, COALESCE(g.dst_entity_id::text,lower(g.literal_value)), g.is_exclusive,
           EXISTS(SELECT 1 FROM subjects s WHERE s.scope_domain=g.scope_domain AND (
               (s.src_entity_id=g.src_entity_id AND s.predicate=g.predicate)
               OR (NOT sqlc.arg(history)::boolean AND
                   (g.src_entity_id=s.dst_entity_id OR g.dst_entity_id=s.src_entity_id)))),
           g.conflict_flag OR (g.is_exclusive AND EXISTS(
               SELECT 1 FROM kg_edges c WHERE c.tenant_id=g.tenant_id AND c.scope_domain=g.scope_domain
               AND c.src_entity_id=g.src_entity_id AND c.predicate=g.predicate AND c.trust_state='candidate'
               AND c.conflict_flag AND c.valid_period && g.valid_period AND upper_inf(c.system_period)
               AND c.disclosure_channel='explicit' AND c.mention_policy='proactive_ok'
               AND c.source_trust_tier NOT IN ('external_tool_untrusted','system_runtime')))
    FROM kg_edges g
    WHERE g.tenant_id=sqlc.arg(tenant_id) AND g.scope_domain=ANY(sqlc.arg(scopes)::text[])
      AND g.trust_state IN ('verified','corroborated') AND upper_inf(g.system_period)
      AND g.disclosure_channel='explicit' AND g.mention_policy IN ('proactive_ok','explicit_ask_only')
      AND g.source_trust_tier NOT IN ('external_tool_untrusted','system_runtime')
      AND CASE WHEN sqlc.narg(window_start)::timestamptz IS NOT NULL
          THEN g.valid_period && tstzrange(sqlc.narg(window_start), sqlc.narg(window_end), '[)')
          WHEN sqlc.arg(history)::boolean THEN lower(g.valid_period) <= now() AND EXISTS(
            SELECT 1 FROM subjects s WHERE s.src_entity_id=g.src_entity_id
            AND s.scope_domain=g.scope_domain AND s.predicate=g.predicate)
          ELSE g.valid_period @> now() END
)
SELECT p.id, p.kind, p.scope_domain, p.content, p.source_session_id, p.source_trust_tier, p.mention_policy,
       p.event_time, p.valid_to, p.subject, p.predicate, p.object_key, p.is_exclusive, p.contested::boolean AS contested
FROM pool p
WHERE NOT (p.id=ANY(sqlc.arg(excluded)::uuid[]))
  AND length(p.content) BETWEEN 1 AND 1200
  AND (p.neighbor OR EXISTS (SELECT 1 FROM unnest(sqlc.arg(terms)::text[]) WITH ORDINALITY AS t(term,idx)
        WHERE ((sqlc.arg(term_scopes)::text[])[t.idx]='' OR (sqlc.arg(term_scopes)::text[])[t.idx]=p.scope_domain)
          AND strpos(lower(p.content),lower(t.term)) > 0))
ORDER BY p.neighbor DESC, p.event_time DESC, p.id
LIMIT sqlc.arg(max_results)::int;
