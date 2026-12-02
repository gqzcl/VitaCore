-- +goose Up
-- ============================================================================
-- VitaCore (pavo) Knowledge Archive v2 Enhancements
-- - Dynamic category field_schema & agent_write_policy
-- - Soft delete (deleted_at) & metadata JSONB GIN index
-- - Timeline append log (kb_record_entries)
-- - Agent write proposals queue (kb_write_proposals)
-- - Archive code redirect aliases (kb_code_aliases)
-- ============================================================================

ALTER TABLE kb_categories
    ADD COLUMN IF NOT EXISTS field_schema JSONB NOT NULL DEFAULT '[]'::jsonb,
    ADD COLUMN IF NOT EXISTS agent_write_policy TEXT NOT NULL DEFAULT 'direct'
        CHECK (agent_write_policy IN ('direct', 'pending_review'));

UPDATE kb_categories
SET field_schema = CASE slug
    WHEN 'tech' THEN '[
        {"key":"component","label":"组件 / 模块","type":"text","placeholder":"例如 pgvector / mcp"},
        {"key":"environment","label":"环境","type":"enum","options":["prod","staging","dev","local"]},
        {"key":"severity","label":"重要度","type":"enum","options":["P0","P1","P2","P3"]},
        {"key":"conclusion","label":"核心结论","type":"text","placeholder":"一句话根因或定论"}
    ]'::jsonb
    WHEN 'projects' THEN '[
        {"key":"stage","label":"项目阶段","type":"enum","options":["planning","active","paused","completed"]},
        {"key":"owner","label":"负责人","type":"text","placeholder":"例如 gqzcl"},
        {"key":"repo_url","label":"仓库地址","type":"url","placeholder":"https://github.com/..."}
    ]'::jsonb
    WHEN 'sop' THEN '[
        {"key":"target_system","label":"目标系统","type":"text","placeholder":"例如 vitacore-pg18"},
        {"key":"risk_level","label":"操作风险","type":"enum","options":["low","medium","high"]},
        {"key":"verify_cmd","label":"验证命令","type":"text","placeholder":"make test"}
    ]'::jsonb
    WHEN 'events' THEN '[
        {"key":"occurred_date","label":"发生日期","type":"date"},
        {"key":"participants","label":"参与方","type":"text"},
        {"key":"outcome","label":"结果 / 决议","type":"text"}
    ]'::jsonb
    WHEN 'people' THEN '[
        {"key":"role","label":"身份 / 角色","type":"text"},
        {"key":"relationship","label":"关系","type":"text"},
        {"key":"contact","label":"联系方式","type":"text"}
    ]'::jsonb
    ELSE '[]'::jsonb
END
WHERE tenant_id = 'default'
  AND field_schema = '[]'::jsonb;

ALTER TABLE kb_records
    ADD COLUMN IF NOT EXISTS deleted_at TIMESTAMPTZ;

CREATE INDEX IF NOT EXISTS idx_kb_records_deleted
    ON kb_records (tenant_id, deleted_at DESC)
    WHERE deleted_at IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_kb_records_metadata_gin
    ON kb_records USING gin (metadata jsonb_path_ops);

CREATE TABLE IF NOT EXISTS kb_record_entries (
    entry_id          UUID PRIMARY KEY DEFAULT uuidv7(),
    tenant_id         TEXT NOT NULL DEFAULT 'default',
    record_id         UUID NOT NULL REFERENCES kb_records(record_id) ON DELETE CASCADE,
    entry_kind        TEXT NOT NULL DEFAULT 'log'
                      CHECK (entry_kind IN ('log', 'note', 'milestone', 'incident')),
    entry_text        TEXT NOT NULL,
    author_actor      TEXT NOT NULL DEFAULT 'user',
    source_trust_tier source_trust_tier_enum NOT NULL DEFAULT 'user_explicit',
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_kb_entries_record_time
    ON kb_record_entries (tenant_id, record_id, created_at ASC);

CREATE TABLE IF NOT EXISTS kb_write_proposals (
    proposal_id        UUID PRIMARY KEY DEFAULT uuidv7(),
    tenant_id          TEXT NOT NULL DEFAULT 'default',
    action_type        TEXT NOT NULL CHECK (action_type IN ('create', 'update', 'append')),
    target_record_id   UUID REFERENCES kb_records(record_id) ON DELETE CASCADE,
    target_record_code TEXT NOT NULL DEFAULT '',
    category_slug      TEXT NOT NULL,
    proposed_payload   JSONB NOT NULL,
    change_note        TEXT NOT NULL DEFAULT '',
    proposer_actor     TEXT NOT NULL DEFAULT 'agent',
    source_trust_tier  source_trust_tier_enum NOT NULL DEFAULT 'assistant_derived',
    status             TEXT NOT NULL DEFAULT 'pending'
                       CHECK (status IN ('pending', 'approved', 'rejected')),
    review_note        TEXT NOT NULL DEFAULT '',
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    decided_at         TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_kb_proposals_tenant_status
    ON kb_write_proposals (tenant_id, status, created_at DESC);

CREATE TABLE IF NOT EXISTS kb_code_aliases (
    tenant_id  TEXT NOT NULL DEFAULT 'default',
    old_code   TEXT NOT NULL,
    record_id  UUID NOT NULL REFERENCES kb_records(record_id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, old_code)
);

CREATE INDEX IF NOT EXISTS idx_kb_code_aliases_record
    ON kb_code_aliases (tenant_id, record_id);

-- +goose Down
DROP INDEX IF EXISTS idx_kb_code_aliases_record;
DROP TABLE IF EXISTS kb_code_aliases;
DROP INDEX IF EXISTS idx_kb_proposals_tenant_status;
DROP TABLE IF EXISTS kb_write_proposals;
DROP INDEX IF EXISTS idx_kb_entries_record_time;
DROP TABLE IF EXISTS kb_record_entries;
DROP INDEX IF EXISTS idx_kb_records_metadata_gin;
DROP INDEX IF EXISTS idx_kb_records_deleted;
ALTER TABLE kb_records DROP COLUMN IF EXISTS deleted_at;
ALTER TABLE kb_categories DROP COLUMN IF EXISTS agent_write_policy;
ALTER TABLE kb_categories DROP COLUMN IF EXISTS field_schema;
