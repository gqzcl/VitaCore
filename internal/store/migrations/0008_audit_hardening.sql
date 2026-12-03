-- +goose Up
-- ============================================================================
-- VitaCore (pavo) Audit Hardening: Proxy Bypass Persistence & Dream Lineage
-- ============================================================================

CREATE TABLE IF NOT EXISTS proxy_bypass_fingerprints (
    tenant_id        TEXT NOT NULL DEFAULT 'default',
    session_id       TEXT NOT NULL,
    turn_fingerprint TEXT NOT NULL,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, session_id, turn_fingerprint)
);

CREATE INDEX IF NOT EXISTS idx_proxy_bypass_tenant_created
    ON proxy_bypass_fingerprints (tenant_id, created_at DESC);

ALTER TABLE mental_models
    ADD COLUMN IF NOT EXISTS evidence_session_ids TEXT[] NOT NULL DEFAULT '{}',
    ADD COLUMN IF NOT EXISTS evidence_turn_ids    UUID[] NOT NULL DEFAULT '{}';

ALTER TABLE dream_proposals
    ADD COLUMN IF NOT EXISTS evidence_session_ids TEXT[] NOT NULL DEFAULT '{}',
    ADD COLUMN IF NOT EXISTS evidence_turn_ids    UUID[] NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE dream_proposals
    DROP COLUMN IF EXISTS evidence_turn_ids,
    DROP COLUMN IF EXISTS evidence_session_ids;

ALTER TABLE mental_models
    DROP COLUMN IF EXISTS evidence_turn_ids,
    DROP COLUMN IF EXISTS evidence_session_ids;

DROP INDEX IF EXISTS idx_proxy_bypass_tenant_created;
DROP TABLE IF EXISTS proxy_bypass_fingerprints;
