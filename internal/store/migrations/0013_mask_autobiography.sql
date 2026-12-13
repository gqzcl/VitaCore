-- +goose Up
CREATE VIEW mask_autobiography_sources AS
SELECT s.space AS source_space, s.mask_id, s.owner_hash, n.*,
       sha256(convert_to(n.summary,'UTF8')) AS source_hash
FROM mask_spaces s
JOIN memory_chain_nodes n ON n.tenant_id=s.tenant_id
LEFT JOIN memory_episodes e ON e.tenant_id=s.tenant_id AND e.episode_id=n.id
LEFT JOIN experience_events v ON v.tenant_id=s.tenant_id AND v.event_id=n.id
WHERE starts_with(coalesce(e.source_session_id,v.source_session_id),
      'qq:' || s.mask_id || ':' || split_part(coalesce(e.source_session_id,v.source_session_id),':',3) || ':' || s.space || ':')
  AND split_part(coalesce(e.source_session_id,v.source_session_id),':',3) IN ('aurabot','hakimipara')
  AND n.scope_domain='personal_life' AND n.kind IN ('lesson','event','memory')
  AND NOT EXISTS (SELECT 1 FROM forgotten_sessions f WHERE f.tenant_id=s.tenant_id
      AND f.session_id=coalesce(e.source_session_id,v.source_session_id))
  AND NOT EXISTS (SELECT 1 FROM conversation_turns t WHERE t.tenant_id=s.tenant_id
      AND t.turn_id=ANY(coalesce(e.source_turn_ids,v.source_turn_ids))
      AND (t.erased_at IS NOT NULL OR t.session_kind<>'interactive'
        OR t.source_trust_tier IN ('system_runtime','external_tool_untrusted')))
  AND NOT EXISTS (SELECT 1 FROM memory_tombstones mt WHERE mt.tenant_id=s.tenant_id
      AND mt.scope_domain=n.scope_domain AND mt.rejected_claim<>''
      AND strpos(lower(n.summary),lower(mt.rejected_claim))>0);

-- +goose Down
DROP VIEW mask_autobiography_sources;
