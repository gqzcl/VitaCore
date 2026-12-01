-- +goose Up
CREATE INDEX idx_episodes_hnsw_bgem3_int8_1024
    ON memory_episodes
    USING hnsw ((embedding::halfvec(1024)) halfvec_cosine_ops)
    WITH (m = 16, ef_construction = 128)
    WHERE embedding_model = 'bge-m3-int8' AND embedding_dim = 1024 AND lifecycle_state = 'active';

CREATE INDEX idx_edges_hnsw_bgem3_int8_1024
    ON kg_edges USING hnsw ((embedding::halfvec(1024)) halfvec_cosine_ops)
    WITH (m = 16, ef_construction = 128)
    WHERE embedding_model = 'bge-m3-int8' AND embedding_dim = 1024
      AND trust_state IN ('verified', 'corroborated') AND upper_inf(system_period);

CREATE INDEX idx_rules_hnsw_bgem3_int8_1024
    ON experience_rules USING hnsw ((embedding::halfvec(1024)) halfvec_cosine_ops)
    WITH (m = 16, ef_construction = 64)
    WHERE embedding_model = 'bge-m3-int8' AND embedding_dim = 1024
      AND trust_state IN ('verified', 'corroborated') AND superseded_by_id IS NULL;

CREATE INDEX idx_tombstones_hnsw_bgem3_int8_1024
    ON memory_tombstones USING hnsw ((embedding::halfvec(1024)) halfvec_cosine_ops)
    WHERE embedding_model = 'bge-m3-int8' AND embedding_dim = 1024;

-- +goose Down
DROP INDEX idx_tombstones_hnsw_bgem3_int8_1024;
DROP INDEX idx_rules_hnsw_bgem3_int8_1024;
DROP INDEX idx_edges_hnsw_bgem3_int8_1024;
DROP INDEX idx_episodes_hnsw_bgem3_int8_1024;
