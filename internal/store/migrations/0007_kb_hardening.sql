-- +goose Up
-- ============================================================================
-- VitaCore (pavo) Knowledge Archive Hardening & Index Optimization
-- - Remove personal handle example from seeded category field_schema
-- - Expand kb_write_proposals.action_type for full safety-valve coverage
-- - Enforce uppercase archive codes & aliases so unique/PK indexes stay active
-- - Add reverse link & summary trigram indexes
-- ============================================================================

UPDATE kb_categories
SET field_schema = replace(field_schema::text, '例如 ' || 'gqzcl', '例如 负责人')::jsonb,
    updated_at   = now()
WHERE field_schema::text LIKE ('%例如 ' || 'gqzcl%');

ALTER TABLE kb_write_proposals
    DROP CONSTRAINT IF EXISTS kb_write_proposals_action_type_check,
    ADD CONSTRAINT kb_write_proposals_action_type_check
        CHECK (action_type IN ('create', 'update', 'append', 'rollback', 'delete', 'link'));

UPDATE kb_records
SET record_code = upper(record_code)
WHERE record_code <> upper(record_code);

UPDATE kb_code_aliases
SET old_code = upper(old_code)
WHERE old_code <> upper(old_code);

ALTER TABLE kb_records
    DROP CONSTRAINT IF EXISTS kb_records_record_code_upper_check,
    ADD CONSTRAINT kb_records_record_code_upper_check
        CHECK (record_code = upper(record_code));

ALTER TABLE kb_code_aliases
    DROP CONSTRAINT IF EXISTS kb_code_aliases_old_code_upper_check,
    ADD CONSTRAINT kb_code_aliases_old_code_upper_check
        CHECK (old_code = upper(old_code));

CREATE INDEX IF NOT EXISTS idx_kb_links_dst
    ON kb_record_links (tenant_id, dst_record_id);

CREATE INDEX IF NOT EXISTS idx_kb_records_summary_trgm
    ON kb_records USING gin (summary gin_trgm_ops);

-- +goose Down
DROP INDEX IF EXISTS idx_kb_records_summary_trgm;
DROP INDEX IF EXISTS idx_kb_links_dst;
ALTER TABLE kb_code_aliases DROP CONSTRAINT IF EXISTS kb_code_aliases_old_code_upper_check;
ALTER TABLE kb_records DROP CONSTRAINT IF EXISTS kb_records_record_code_upper_check;
ALTER TABLE kb_write_proposals
    DROP CONSTRAINT IF EXISTS kb_write_proposals_action_type_check,
    ADD CONSTRAINT kb_write_proposals_action_type_check
        CHECK (action_type IN ('create', 'update', 'append'));
