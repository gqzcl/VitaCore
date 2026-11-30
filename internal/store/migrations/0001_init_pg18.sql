-- +goose Up
-- ============================================================================
-- VitaCore (pavo) PostgreSQL 18 Unified Schema (L0-L3 + Governance + Queue)
-- 融合两份研究报告精华，修复 upper_inf('infinity') 与 PG18 VIRTUAL tsvector 陷阱
-- ============================================================================

CREATE EXTENSION IF NOT EXISTS vector;       -- pgvector >= 0.8.0 (halfvec + iterative_scan)
CREATE EXTENSION IF NOT EXISTS btree_gist;   -- 双时态标量 + tstzrange 复合排他约束
CREATE EXTENSION IF NOT EXISTS pg_trgm;      -- 实体规范名与别名模糊召回
CREATE EXTENSION IF NOT EXISTS pgcrypto;     -- 加密与哈希辅助
-- 可选中文检索扩展（按部署 Profile 二选一，严禁同库同时安装 pg_search 与 vchord_bm25）：
-- CREATE EXTENSION IF NOT EXISTS pgroonga;
-- CREATE EXTENSION IF NOT EXISTS pg_search;

CREATE TYPE trust_state_enum AS ENUM (
    'candidate',
    'verified',
    'corroborated',
    'quarantined',
    'rejected'
);

CREATE TYPE source_trust_tier_enum AS ENUM (
    'user_explicit',
    'user_implicit',
    'assistant_derived',
    'external_tool_untrusted',
    'system_runtime'
);

CREATE TYPE lifecycle_state_enum AS ENUM (
    'active',
    'deprioritised',
    'archived',
    'forgotten'
);

CREATE TYPE mention_policy_enum AS ENUM (
    'proactive_ok',
    'implicit_only',
    'explicit_ask_only',
    'never_cross_domain'
);

CREATE TYPE disclosure_channel_enum AS ENUM (
    'explicit',
    'subconscious'
);

CREATE TYPE job_status_enum AS ENUM (
    'pending', 'leased', 'completed', 'failed', 'dead_letter'
);

-- ============================================================================
-- 2. L0 核心人格层（Git 只读投影快照、语料锚点、五大模型家族纠偏补丁）
-- ============================================================================
CREATE TABLE persona_revisions (
    revision_id        UUID PRIMARY KEY DEFAULT uuidv7(),
    tenant_id          TEXT NOT NULL DEFAULT 'default',
    persona_id         TEXT NOT NULL,
    git_commit_sha     TEXT NOT NULL,
    ir_schema_version  TEXT NOT NULL,
    ir_payload         JSONB NOT NULL,
    immutable_rules    JSONB NOT NULL,
    modes_config       JSONB NOT NULL,
    canonical_hash     TEXT NOT NULL,
    is_active          BOOLEAN NOT NULL DEFAULT false,
    synced_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, persona_id, git_commit_sha)
);

CREATE UNIQUE INDEX idx_persona_one_active
    ON persona_revisions (tenant_id, persona_id)
    WHERE is_active = true;

CREATE TABLE style_anchors (
    anchor_id          UUID PRIMARY KEY DEFAULT uuidv7(),
    tenant_id          TEXT NOT NULL DEFAULT 'default',
    persona_id         TEXT NOT NULL,
    git_source_id      TEXT,
    mode_tag           TEXT NOT NULL,
    topic_tags         TEXT[] NOT NULL DEFAULT '{}',
    is_static_prefix   BOOLEAN NOT NULL DEFAULT false,
    is_a_anchor_pair   BOOLEAN NOT NULL DEFAULT false,
    user_utterance     TEXT NOT NULL,
    assistant_exemplar TEXT NOT NULL,
    rationale_note     TEXT,
    quality_score      REAL NOT NULL DEFAULT 1.0 CHECK (quality_score BETWEEN 0.0 AND 1.0),
    is_active          BOOLEAN NOT NULL DEFAULT true,
    embedding_model    TEXT NOT NULL DEFAULT 'bge-m3',
    embedding_dim      SMALLINT NOT NULL DEFAULT 1024,
    embedding          halfvec,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, persona_id, git_source_id)
);

CREATE INDEX idx_style_anchors_hnsw_bgem3_1024
    ON style_anchors
    USING hnsw ((embedding::halfvec(1024)) halfvec_cosine_ops)
    WITH (m = 16, ef_construction = 64)
    WHERE embedding_model = 'bge-m3' AND embedding_dim = 1024 AND is_active = true;

CREATE TABLE model_calibration_patches (
    patch_id           UUID PRIMARY KEY DEFAULT uuidv7(),
    model_family       TEXT NOT NULL,
    model_pattern      TEXT NOT NULL,
    api_wire_format    TEXT NOT NULL,
    prompt_syntax      TEXT NOT NULL,
    thinking_config    JSONB NOT NULL,
    sampling_guardrail JSONB NOT NULL,
    calibration_rules  JSONB NOT NULL,
    cache_min_tokens   INT NOT NULL DEFAULT 1024,
    priority           INT NOT NULL DEFAULT 100,
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (model_family, model_pattern)
);

-- ============================================================================
-- 3. L2 不可变原始对话证据 (Evidence) 与情景记忆流 (Episodes)
-- ============================================================================
CREATE TABLE conversation_turns (
    turn_id            UUID PRIMARY KEY DEFAULT uuidv7(),
    tenant_id          TEXT NOT NULL DEFAULT 'default',
    session_id         TEXT NOT NULL,
    session_kind       TEXT NOT NULL DEFAULT 'interactive'
                       CHECK (session_kind IN ('interactive', 'cron', 'heartbeat', 'subagent')),
    scope_domain       TEXT NOT NULL DEFAULT 'general',
    channel            TEXT NOT NULL,
    role               TEXT NOT NULL CHECK (role IN ('user', 'assistant', 'tool')),
    model_family       TEXT,
    model_id           TEXT,
    persona_commit_sha TEXT,
    clean_content      TEXT NOT NULL,
    content_encrypted  BYTEA,
    reasoning_summary  TEXT,
    one_sentence_sum   TEXT,
    tool_calls_json    JSONB,
    source_trust_tier  source_trust_tier_enum NOT NULL DEFAULT 'user_explicit',
    turn_chain_hash    TEXT NOT NULL,
    token_count        INT NOT NULL DEFAULT 0,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    erased_at          TIMESTAMPTZ,
    UNIQUE (tenant_id, turn_chain_hash)
);

CREATE INDEX idx_turns_session_time
    ON conversation_turns (tenant_id, session_id, created_at DESC);

CREATE TABLE memory_episodes (
    episode_id         UUID PRIMARY KEY DEFAULT uuidv7(),
    tenant_id          TEXT NOT NULL DEFAULT 'default',
    scope_domain       TEXT NOT NULL DEFAULT 'general',
    thematic_scope     TEXT NOT NULL,
    summary_text       TEXT NOT NULL,
    source_session_id  TEXT NOT NULL,
    source_turn_ids    UUID[] NOT NULL,
    occurred_at        TIMESTAMPTZ NOT NULL,
    source_trust_tier  source_trust_tier_enum NOT NULL,
    trust_state        trust_state_enum NOT NULL DEFAULT 'verified',
    lifecycle_state    lifecycle_state_enum NOT NULL DEFAULT 'active',
    disclosure_channel disclosure_channel_enum NOT NULL DEFAULT 'explicit',
    mention_policy     mention_policy_enum NOT NULL DEFAULT 'proactive_ok',
    importance_score   REAL NOT NULL DEFAULT 0.5 CHECK (importance_score BETWEEN 0.0 AND 1.0),
    arousal_score      REAL NOT NULL DEFAULT 0.1 CHECK (arousal_score BETWEEN 0.0 AND 1.0),
    recall_count       INT NOT NULL DEFAULT 0,
    unique_query_count INT NOT NULL DEFAULT 0,
    contradiction_cnt  INT NOT NULL DEFAULT 0,
    retention_score    REAL NOT NULL DEFAULT 1.0,
    is_pinned          BOOLEAN NOT NULL DEFAULT false,
    last_accessed_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    fts_tsv            TSVECTOR GENERATED ALWAYS AS (to_tsvector('simple', summary_text)) STORED,
    embedding_model    TEXT NOT NULL DEFAULT 'bge-m3',
    embedding_dim      SMALLINT NOT NULL DEFAULT 1024,
    embedding          halfvec,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_episodes_scope_active
    ON memory_episodes (tenant_id, scope_domain, trust_state, occurred_at DESC)
    WHERE lifecycle_state = 'active';

CREATE INDEX idx_episodes_session
    ON memory_episodes (tenant_id, source_session_id);

CREATE INDEX idx_episodes_hnsw_bgem3_1024
    ON memory_episodes
    USING hnsw ((embedding::halfvec(1024)) halfvec_cosine_ops)
    WITH (m = 16, ef_construction = 128)
    WHERE embedding_model = 'bge-m3' AND embedding_dim = 1024 AND lifecycle_state = 'active';

CREATE INDEX idx_episodes_fts_gin ON memory_episodes USING gin (fts_tsv);
CREATE INDEX idx_episodes_trgm ON memory_episodes USING gin (summary_text gin_trgm_ops);

-- ============================================================================
-- 4. L1 双时态语义图谱（实体 + 别名 + 共现矩阵 + 双时态边 + 活体心智模型）
-- ============================================================================
CREATE TABLE kg_predicate_registry (
    predicate          TEXT PRIMARY KEY,
    is_exclusive       BOOLEAN NOT NULL DEFAULT false,
    default_policy     mention_policy_enum NOT NULL DEFAULT 'proactive_ok',
    description        TEXT
);

INSERT INTO kg_predicate_registry (predicate, is_exclusive, default_policy, description) VALUES
    ('lives_in',        true,  'implicit_only',      '当前常驻城市/地区'),
    ('works_at',        true,  'proactive_ok',       '当前任职组织'),
    ('primary_lang',    true,  'proactive_ok',       '当前主力开发语言'),
    ('prefers_editor',  true,  'proactive_ok',       '首选编辑器/IDE'),
    ('uses_tech',       false, 'proactive_ok',       '使用过的技术栈/组件'),
    ('works_on',        false, 'proactive_ok',       '参与或负责的项目'),
    ('knows_person',    false, 'explicit_ask_only',  '人际关系联结'),
    ('prefers_style',   false, 'implicit_only',      '沟通或审美偏好'),
    ('dislikes',        false, 'implicit_only',      '明确排斥的事物/方式'),
    ('decided_on',      false, 'proactive_ok',       '关键技术或个人决策')
ON CONFLICT (predicate) DO NOTHING;

CREATE TABLE kg_entities (
    entity_id          UUID PRIMARY KEY DEFAULT uuidv7(),
    tenant_id          TEXT NOT NULL DEFAULT 'default',
    scope_domain       TEXT NOT NULL DEFAULT 'general',
    entity_type        TEXT NOT NULL,
    canonical_name     TEXT NOT NULL,
    summary_text       TEXT,
    mention_count      INT NOT NULL DEFAULT 1,
    first_seen_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    embedding_model    TEXT NOT NULL DEFAULT 'bge-m3',
    embedding_dim      SMALLINT NOT NULL DEFAULT 1024,
    embedding          halfvec,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX idx_entities_unique_canonical
    ON kg_entities (tenant_id, scope_domain, entity_type, lower(canonical_name));
CREATE INDEX idx_entities_name_trgm ON kg_entities USING gin (canonical_name gin_trgm_ops);
CREATE INDEX idx_entities_hnsw_bgem3_1024
    ON kg_entities USING hnsw ((embedding::halfvec(1024)) halfvec_cosine_ops)
    WITH (m = 16, ef_construction = 64)
    WHERE embedding_model = 'bge-m3' AND embedding_dim = 1024;

CREATE TABLE kg_entity_aliases (
    tenant_id          TEXT NOT NULL DEFAULT 'default',
    scope_domain       TEXT NOT NULL DEFAULT 'general',
    alias_name         TEXT NOT NULL,
    entity_id          UUID NOT NULL REFERENCES kg_entities(entity_id) ON DELETE CASCADE,
    confidence         REAL NOT NULL DEFAULT 1.0,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, scope_domain, alias_name)
);

CREATE INDEX idx_entity_aliases_trgm ON kg_entity_aliases USING gin (alias_name gin_trgm_ops);

CREATE TABLE kg_entity_cooccurrences (
    tenant_id          TEXT NOT NULL DEFAULT 'default',
    scope_domain       TEXT NOT NULL DEFAULT 'general',
    entity_id_1        UUID NOT NULL REFERENCES kg_entities(entity_id) ON DELETE CASCADE,
    entity_id_2        UUID NOT NULL REFERENCES kg_entities(entity_id) ON DELETE CASCADE,
    cooccurrence_count INT NOT NULL DEFAULT 1,
    last_cooccurred_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, scope_domain, entity_id_1, entity_id_2),
    CHECK (entity_id_1 < entity_id_2)
);

CREATE TABLE kg_edges (
    edge_id               UUID PRIMARY KEY DEFAULT uuidv7(),
    tenant_id             TEXT NOT NULL DEFAULT 'default',
    scope_domain          TEXT NOT NULL DEFAULT 'general',
    src_entity_id         UUID NOT NULL REFERENCES kg_entities(entity_id),
    predicate             TEXT NOT NULL REFERENCES kg_predicate_registry(predicate),
    dst_entity_id         UUID REFERENCES kg_entities(entity_id),
    literal_value         TEXT,
    fact_sentence         TEXT NOT NULL,
    is_exclusive          BOOLEAN NOT NULL DEFAULT false,
    valid_period          TSTZRANGE NOT NULL DEFAULT tstzrange(now(), NULL, '[)')
                          CHECK (NOT isempty(valid_period)),
    system_period         TSTZRANGE NOT NULL DEFAULT tstzrange(now(), NULL, '[)')
                          CHECK (NOT isempty(system_period)),
    superseded_by_edge_id UUID REFERENCES kg_edges(edge_id),
    stance_delta          TEXT,
    source_session_id     TEXT NOT NULL,
    source_turn_ids       UUID[] NOT NULL,
    source_trust_tier     source_trust_tier_enum NOT NULL,
    trust_state           trust_state_enum NOT NULL DEFAULT 'candidate',
    disclosure_channel    disclosure_channel_enum NOT NULL DEFAULT 'explicit',
    mention_policy        mention_policy_enum NOT NULL DEFAULT 'proactive_ok',
    confidence            REAL NOT NULL DEFAULT 0.7 CHECK (confidence BETWEEN 0.0 AND 1.0),
    proof_count           INT NOT NULL DEFAULT 1,
    conflict_flag         BOOLEAN NOT NULL DEFAULT false,
    fts_tsv               TSVECTOR GENERATED ALWAYS AS (to_tsvector('simple', fact_sentence)) STORED,
    embedding_model       TEXT NOT NULL DEFAULT 'bge-m3',
    embedding_dim         SMALLINT NOT NULL DEFAULT 1024,
    embedding             halfvec,
    created_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (dst_entity_id IS NOT NULL OR literal_value IS NOT NULL),
    CONSTRAINT excl_kg_edges_bitemporal_exclusive
        EXCLUDE USING gist (
            tenant_id     WITH =,
            scope_domain  WITH =,
            src_entity_id WITH =,
            predicate     WITH =,
            valid_period  WITH &&,
            system_period WITH &&
        )
        WHERE (trust_state IN ('verified', 'corroborated') AND is_exclusive = true)
);

CREATE INDEX idx_edges_src_traverse
    ON kg_edges (tenant_id, scope_domain, src_entity_id, predicate)
    INCLUDE (dst_entity_id, fact_sentence, valid_period, confidence, mention_policy, disclosure_channel)
    WHERE trust_state IN ('verified', 'corroborated') AND upper_inf(system_period);

CREATE INDEX idx_edges_dst_traverse
    ON kg_edges (tenant_id, scope_domain, dst_entity_id)
    INCLUDE (src_entity_id, predicate, fact_sentence, valid_period)
    WHERE trust_state IN ('verified', 'corroborated') AND upper_inf(system_period);

CREATE INDEX idx_edges_session ON kg_edges (tenant_id, source_session_id);
CREATE INDEX idx_edges_time_gist ON kg_edges USING gist (valid_period, system_period);
CREATE INDEX idx_edges_fts_gin ON kg_edges USING gin (fts_tsv);
CREATE INDEX idx_edges_hnsw_bgem3_1024
    ON kg_edges USING hnsw ((embedding::halfvec(1024)) halfvec_cosine_ops)
    WITH (m = 16, ef_construction = 128)
    WHERE embedding_model = 'bge-m3' AND embedding_dim = 1024
      AND trust_state IN ('verified', 'corroborated') AND upper_inf(system_period);

CREATE TABLE mental_models (
    model_page_id      UUID PRIMARY KEY DEFAULT uuidv7(),
    tenant_id          TEXT NOT NULL DEFAULT 'default',
    scope_domain       TEXT NOT NULL DEFAULT 'general',
    topic_slug         TEXT NOT NULL,
    title              TEXT NOT NULL,
    markdown_content   TEXT NOT NULL,
    source_edge_ids    UUID[] NOT NULL DEFAULT '{}',
    evidence_count     INT NOT NULL DEFAULT 0,
    watermark_ts       TIMESTAMPTZ NOT NULL DEFAULT now(),
    version_no         INT NOT NULL DEFAULT 1,
    is_pinned_briefing BOOLEAN NOT NULL DEFAULT false,
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, scope_domain, topic_slug)
);

-- ============================================================================
-- 5. L3 经验规则库、死胡同墓地 (Graveyard) 与防复活墓碑体系
-- ============================================================================
CREATE TABLE experience_rules (
    rule_id              UUID PRIMARY KEY DEFAULT uuidv7(),
    tenant_id            TEXT NOT NULL DEFAULT 'default',
    scope_domain         TEXT NOT NULL DEFAULT 'general',
    rule_kind            TEXT NOT NULL CHECK (rule_kind IN ('rule', 'judgment', 'graveyard')),
    title                TEXT NOT NULL,
    trigger_condition    TEXT NOT NULL,
    guidance_body        TEXT NOT NULL,
    action_boundary      JSONB NOT NULL DEFAULT '{}'::jsonb,
    abandoned_approach   TEXT,
    failure_reason       TEXT,
    effort_burned        SMALLINT CHECK (effort_burned BETWEEN 1 AND 5),
    working_alternative  TEXT,
    recurrence_sessions  INT NOT NULL DEFAULT 1,
    is_user_blessed      BOOLEAN NOT NULL DEFAULT false,
    trust_state          trust_state_enum NOT NULL DEFAULT 'candidate',
    evidence_session_ids TEXT[] NOT NULL DEFAULT '{}',
    evidence_turn_ids    UUID[] NOT NULL DEFAULT '{}',
    superseded_by_id     UUID REFERENCES experience_rules(rule_id),
    fts_tsv              TSVECTOR GENERATED ALWAYS AS (
                             to_tsvector('simple', title || ' ' || trigger_condition || ' ' || guidance_body)
                         ) STORED,
    embedding_model      TEXT NOT NULL DEFAULT 'bge-m3',
    embedding_dim        SMALLINT NOT NULL DEFAULT 1024,
    embedding            halfvec,
    approved_at          TIMESTAMPTZ,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (
        rule_kind <> 'graveyard'
        OR (abandoned_approach IS NOT NULL AND failure_reason IS NOT NULL AND working_alternative IS NOT NULL)
    )
);

CREATE INDEX idx_rules_fts_gin ON experience_rules USING gin (fts_tsv);
CREATE INDEX idx_rules_hnsw_bgem3_1024
    ON experience_rules USING hnsw ((embedding::halfvec(1024)) halfvec_cosine_ops)
    WITH (m = 16, ef_construction = 64)
    WHERE embedding_model = 'bge-m3' AND embedding_dim = 1024
      AND trust_state IN ('verified', 'corroborated') AND superseded_by_id IS NULL;

CREATE TABLE memory_tombstones (
    tombstone_id       UUID PRIMARY KEY DEFAULT uuidv7(),
    tenant_id          TEXT NOT NULL DEFAULT 'default',
    scope_domain       TEXT NOT NULL DEFAULT 'general',
    target_kind        TEXT NOT NULL CHECK (target_kind IN ('fact', 'episode', 'rule', 'rtbf_subject')),
    canonical_key_hash TEXT NOT NULL,
    rejected_claim     TEXT NOT NULL,
    reason             TEXT NOT NULL,
    embedding_model    TEXT,
    embedding_dim      SMALLINT,
    embedding          halfvec,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, scope_domain, canonical_key_hash)
);

CREATE INDEX idx_tombstones_hnsw_bgem3_1024
    ON memory_tombstones USING hnsw ((embedding::halfvec(1024)) halfvec_cosine_ops)
    WHERE embedding_model = 'bge-m3' AND embedding_dim = 1024;

CREATE TABLE forgotten_sessions (
    tenant_id          TEXT NOT NULL DEFAULT 'default',
    session_id         TEXT NOT NULL,
    reason             TEXT NOT NULL DEFAULT 'user_requested',
    forgotten_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, session_id)
);

-- ============================================================================
-- 6. 异步事务队列、离线“做梦”审阅与全链路审计表
-- ============================================================================
CREATE TABLE memory_jobs (
    job_id             UUID PRIMARY KEY DEFAULT uuidv7(),
    tenant_id          TEXT NOT NULL DEFAULT 'default',
    job_type           TEXT NOT NULL,
    idempotency_key    TEXT NOT NULL,
    payload            JSONB NOT NULL,
    priority           SMALLINT NOT NULL DEFAULT 50,
    status             job_status_enum NOT NULL DEFAULT 'pending',
    attempt_count      SMALLINT NOT NULL DEFAULT 0,
    max_attempts       SMALLINT NOT NULL DEFAULT 5,
    fencing_token      BIGINT NOT NULL DEFAULT 0,
    lease_expires_at   TIMESTAMPTZ,
    run_after          TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_error         TEXT,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    completed_at       TIMESTAMPTZ,
    UNIQUE (tenant_id, idempotency_key)
) WITH (
    fillfactor = 70,
    autovacuum_vacuum_scale_factor = 0.02,
    autovacuum_analyze_scale_factor = 0.02
);

CREATE INDEX idx_jobs_dequeue
    ON memory_jobs (priority ASC, run_after ASC)
    WHERE status = 'pending';

CREATE INDEX idx_jobs_reaper
    ON memory_jobs (lease_expires_at ASC)
    WHERE status = 'leased';

CREATE TABLE dream_runs (
    dream_run_id       UUID PRIMARY KEY DEFAULT uuidv7(),
    tenant_id          TEXT NOT NULL DEFAULT 'default',
    watermark_from     TIMESTAMPTZ NOT NULL,
    watermark_to       TIMESTAMPTZ NOT NULL,
    status             TEXT NOT NULL CHECK (status IN ('running', 'staged', 'applied', 'partial_applied', 'discarded', 'rolled_back')),
    narrative_diary    TEXT,
    unified_diff_md    TEXT,
    rollback_snapshot  JSONB,
    started_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    decided_at         TIMESTAMPTZ
);

CREATE TABLE dream_proposals (
    proposal_id        UUID PRIMARY KEY DEFAULT uuidv7(),
    dream_run_id       UUID NOT NULL REFERENCES dream_runs(dream_run_id) ON DELETE CASCADE,
    operation_hash     TEXT NOT NULL,
    phase              TEXT NOT NULL CHECK (phase IN ('light', 'rem', 'deep')),
    action_type        TEXT NOT NULL,
    risk_level         TEXT NOT NULL CHECK (risk_level IN ('low_auto', 'high_review')),
    target_table       TEXT NOT NULL,
    target_id          UUID,
    before_state       JSONB,
    after_state        JSONB NOT NULL,
    evidence_quotes    JSONB NOT NULL,
    decision           TEXT NOT NULL DEFAULT 'pending'
                       CHECK (decision IN ('pending', 'accepted', 'rejected', 'auto_applied')),
    UNIQUE (dream_run_id, operation_hash)
);

CREATE TABLE retrieval_audit_logs (
    audit_id           UUID PRIMARY KEY DEFAULT uuidv7(),
    tenant_id          TEXT NOT NULL DEFAULT 'default',
    request_id         TEXT NOT NULL,
    access_track       TEXT NOT NULL CHECK (access_track IN ('mcp', 'openai_proxy', 'anthropic_proxy')),
    target_model       TEXT,
    persona_commit_sha TEXT,
    active_mode        TEXT,
    scope_domains      TEXT[] NOT NULL,
    included_ids       JSONB NOT NULL,
    omitted_summary    JSONB NOT NULL,
    prefix_cache_key   TEXT,
    cache_read_tokens  INT,
    cache_write_tokens INT,
    latency_ms         INT NOT NULL,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE IF EXISTS retrieval_audit_logs;
DROP TABLE IF EXISTS dream_proposals;
DROP TABLE IF EXISTS dream_runs;
DROP TABLE IF EXISTS memory_jobs;
DROP TABLE IF EXISTS forgotten_sessions;
DROP TABLE IF EXISTS memory_tombstones;
DROP TABLE IF EXISTS experience_rules;
DROP TABLE IF EXISTS mental_models;
DROP TABLE IF EXISTS kg_edges;
DROP TABLE IF EXISTS kg_entity_cooccurrences;
DROP TABLE IF EXISTS kg_entity_aliases;
DROP TABLE IF EXISTS kg_entities;
DROP TABLE IF EXISTS kg_predicate_registry;
DROP TABLE IF EXISTS memory_episodes;
DROP TABLE IF EXISTS conversation_turns;
DROP TABLE IF EXISTS model_calibration_patches;
DROP TABLE IF EXISTS style_anchors;
DROP TABLE IF EXISTS persona_revisions;
DROP TYPE IF EXISTS job_status_enum;
DROP TYPE IF EXISTS disclosure_channel_enum;
DROP TYPE IF EXISTS mention_policy_enum;
DROP TYPE IF EXISTS lifecycle_state_enum;
DROP TYPE IF EXISTS source_trust_tier_enum;
DROP TYPE IF EXISTS trust_state_enum;
