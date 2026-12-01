-- +goose Up
-- ============================================================================
-- VitaCore (pavo) Phase 2 & Phase 3 Governance, Reembed & Dream Indexes
-- ============================================================================

-- 1. Complete bge-m3-int8 1024-dim partial HNSW indexes for entities & style anchors
CREATE INDEX IF NOT EXISTS idx_entities_hnsw_bgem3_int8_1024
    ON kg_entities USING hnsw ((embedding::halfvec(1024)) halfvec_cosine_ops)
    WITH (m = 16, ef_construction = 64)
    WHERE embedding_model = 'bge-m3-int8' AND embedding_dim = 1024;

CREATE INDEX IF NOT EXISTS idx_style_anchors_hnsw_bgem3_int8_1024
    ON style_anchors USING hnsw ((embedding::halfvec(1024)) halfvec_cosine_ops)
    WITH (m = 16, ef_construction = 64)
    WHERE embedding_model = 'bge-m3-int8' AND embedding_dim = 1024 AND is_active = true;

-- 2. Governance & Dream Engine operational indexes
CREATE INDEX IF NOT EXISTS idx_episodes_ebbinghaus
    ON memory_episodes (tenant_id, lifecycle_state, last_accessed_at)
    WHERE lifecycle_state IN ('active', 'deprioritised');

CREATE INDEX IF NOT EXISTS idx_edges_candidate_review
    ON kg_edges (tenant_id, trust_state, conflict_flag, created_at DESC)
    WHERE upper_inf(system_period);

CREATE INDEX IF NOT EXISTS idx_dream_runs_tenant_time
    ON dream_runs (tenant_id, started_at DESC);

-- 3. Controlled memory edit proposals staging table (for MCP propose_memory_edit)
CREATE TABLE IF NOT EXISTS memory_edit_proposals (
    proposal_id       UUID PRIMARY KEY DEFAULT uuidv7(),
    tenant_id         TEXT NOT NULL DEFAULT 'default',
    scope_domain      TEXT NOT NULL DEFAULT 'general',
    target_table      TEXT NOT NULL,
    target_id         UUID,
    proposed_change   JSONB NOT NULL,
    reason            TEXT NOT NULL,
    source_trust_tier source_trust_tier_enum NOT NULL,
    status            TEXT NOT NULL DEFAULT 'pending'
                      CHECK (status IN ('pending', 'accepted', 'rejected')),
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    decided_at        TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_edit_proposals_tenant_status
    ON memory_edit_proposals (tenant_id, status, created_at DESC);

-- +goose Down
DROP INDEX IF EXISTS idx_edit_proposals_tenant_status;
DROP TABLE IF EXISTS memory_edit_proposals;
DROP INDEX IF EXISTS idx_dream_runs_tenant_time;
DROP INDEX IF EXISTS idx_edges_candidate_review;
DROP INDEX IF EXISTS idx_episodes_ebbinghaus;
DROP INDEX IF EXISTS idx_style_anchors_hnsw_bgem3_int8_1024;
DROP INDEX IF EXISTS idx_entities_hnsw_bgem3_int8_1024;
