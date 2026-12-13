-- +goose Up
CREATE TABLE mask_spaces (
    id UUID PRIMARY KEY DEFAULT uuidv7(),
    tenant_id TEXT NOT NULL,
    mask_id TEXT NOT NULL,
    owner_hash TEXT NOT NULL,
    space TEXT NOT NULL UNIQUE,
    UNIQUE (tenant_id, mask_id, owner_hash)
);

CREATE TABLE mask_lessons (
    id UUID PRIMARY KEY DEFAULT uuidv7(),
    space TEXT NOT NULL REFERENCES mask_spaces(space),
    dream_run_id UUID NOT NULL REFERENCES dream_runs(dream_run_id) ON DELETE CASCADE,
    node_id UUID NOT NULL,
    source_hash BYTEA NOT NULL,
    status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','approved','rejected')),
    lesson TEXT NOT NULL DEFAULT '',
    UNIQUE (space, node_id, dream_run_id)
);

CREATE VIEW mask_sources AS
SELECT s.tenant_id AS root_id, s.mask_id, s.owner_hash, n.*,
       sha256(convert_to(n.summary,'UTF8')) AS source_hash
FROM mask_spaces s
JOIN memory_chain_nodes n ON n.tenant_id=s.space
LEFT JOIN memory_episodes e ON e.tenant_id=s.space AND e.episode_id=n.id
LEFT JOIN experience_events v ON v.tenant_id=s.space AND v.event_id=n.id
WHERE n.scope_domain='personal_life' AND n.kind IN ('lesson','event','memory')
  AND NOT EXISTS (SELECT 1 FROM forgotten_sessions f WHERE f.tenant_id=s.space
      AND f.session_id=coalesce(e.source_session_id,v.source_session_id))
  AND NOT EXISTS (SELECT 1 FROM conversation_turns t WHERE t.tenant_id=s.space
      AND t.turn_id=ANY(coalesce(e.source_turn_ids,v.source_turn_ids))
      AND (t.erased_at IS NOT NULL OR t.session_kind<>'interactive'
        OR t.source_trust_tier IN ('system_runtime','external_tool_untrusted')))
  AND NOT EXISTS (SELECT 1 FROM memory_tombstones mt WHERE mt.tenant_id=s.space
      AND mt.scope_domain=n.scope_domain AND mt.rejected_claim<>''
      AND strpos(lower(n.summary),lower(mt.rejected_claim))>0);

-- +goose Down
DROP VIEW mask_sources;
DROP TABLE mask_lessons;
DROP TABLE mask_spaces;
