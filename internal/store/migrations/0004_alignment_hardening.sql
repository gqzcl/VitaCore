-- +goose Up
-- ============================================================================
-- VitaCore (pavo) Phase 2/3 Alignment Hardening & Query Indexes
-- ============================================================================

CREATE INDEX IF NOT EXISTS idx_retrieval_audit_tenant_time
    ON retrieval_audit_logs (tenant_id, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_retrieval_audit_request_id
    ON retrieval_audit_logs (tenant_id, request_id);

CREATE INDEX IF NOT EXISTS idx_tombstones_tenant_scope_time
    ON memory_tombstones (tenant_id, scope_domain, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_mental_models_tenant_scope_updated
    ON mental_models (tenant_id, scope_domain, updated_at DESC);

-- +goose Down
DROP INDEX IF EXISTS idx_mental_models_tenant_scope_updated;
DROP INDEX IF EXISTS idx_tombstones_tenant_scope_time;
DROP INDEX IF EXISTS idx_retrieval_audit_request_id;
DROP INDEX IF EXISTS idx_retrieval_audit_tenant_time;
