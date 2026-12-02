-- +goose Up
-- ============================================================================
-- VitaCore (pavo) Knowledge Archive (kb) Schema
-- ============================================================================

CREATE TABLE kb_categories (
    category_id  UUID PRIMARY KEY DEFAULT uuidv7(),
    tenant_id    TEXT NOT NULL DEFAULT 'default',
    slug         TEXT NOT NULL,
    code_prefix  TEXT NOT NULL,
    name         TEXT NOT NULL,
    description  TEXT NOT NULL DEFAULT '',
    next_seq     INT NOT NULL DEFAULT 1 CHECK (next_seq >= 1),
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, slug),
    UNIQUE (tenant_id, code_prefix)
);

INSERT INTO kb_categories (tenant_id, slug, code_prefix, name, description) VALUES
    ('default', 'tech',     'TECH', '技术资料', '架构设计、踩坑总结、技术笔记与工具手册'),
    ('default', 'projects', 'PROJ', '项目档案', '项目背景、里程碑、关键决策与复盘记录'),
    ('default', 'sop',      'SOP',  '操作规程', '标准流程、指令清单、部署与排障手册'),
    ('default', 'events',   'EVNT', '事件记录', '重要事件、会议纪要与时间线记录'),
    ('default', 'people',   'PERS', '人物档案', '联系人、协作者、角色背景与沟通备忘'),
    ('default', 'notes',    'NOTE', '通用笔记', '灵感想法、读书摘录与其他未归类档案')
ON CONFLICT (tenant_id, slug) DO NOTHING;

CREATE TABLE kb_records (
    record_id         UUID PRIMARY KEY DEFAULT uuidv7(),
    tenant_id         TEXT NOT NULL DEFAULT 'default',
    record_code       TEXT NOT NULL,
    category_slug     TEXT NOT NULL,
    title             TEXT NOT NULL,
    summary           TEXT NOT NULL DEFAULT '',
    body_markdown     TEXT NOT NULL,
    tags              TEXT[] NOT NULL DEFAULT '{}',
    status            TEXT NOT NULL DEFAULT 'active'
                      CHECK (status IN ('draft', 'active', 'archived', 'deprecated')),
    scope_domain      TEXT NOT NULL DEFAULT 'knowledge',
    source_actor      TEXT NOT NULL DEFAULT 'user',
    source_trust_tier source_trust_tier_enum NOT NULL DEFAULT 'user_explicit',
    current_version   INT NOT NULL DEFAULT 1 CHECK (current_version >= 1),
    metadata          JSONB NOT NULL DEFAULT '{}'::jsonb,
    fts_tsv           TSVECTOR GENERATED ALWAYS AS (
                          to_tsvector('simple', record_code || ' ' || title || ' ' || summary || ' ' || body_markdown)
                      ) STORED,
    embedding_model   TEXT NOT NULL DEFAULT 'bge-m3-int8',
    embedding_dim     SMALLINT NOT NULL DEFAULT 1024,
    embedding         halfvec,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, record_code),
    FOREIGN KEY (tenant_id, category_slug)
        REFERENCES kb_categories (tenant_id, slug)
        ON UPDATE CASCADE
);

CREATE INDEX idx_kb_records_cat_status_updated
    ON kb_records (tenant_id, category_slug, status, updated_at DESC);

CREATE INDEX idx_kb_records_scope_updated
    ON kb_records (tenant_id, scope_domain, updated_at DESC);

CREATE INDEX idx_kb_records_tags_gin
    ON kb_records USING gin (tags);

CREATE INDEX idx_kb_records_fts_gin
    ON kb_records USING gin (fts_tsv);

CREATE INDEX idx_kb_records_title_trgm
    ON kb_records USING gin (title gin_trgm_ops);

CREATE INDEX idx_kb_records_body_trgm
    ON kb_records USING gin (body_markdown gin_trgm_ops);

CREATE INDEX idx_kb_records_hnsw_bgem3_1024
    ON kb_records USING hnsw ((embedding::halfvec(1024)) halfvec_cosine_ops)
    WITH (m = 16, ef_construction = 128)
    WHERE embedding_model = 'bge-m3' AND embedding_dim = 1024 AND status <> 'archived';

CREATE INDEX idx_kb_records_hnsw_bgem3_int8_1024
    ON kb_records USING hnsw ((embedding::halfvec(1024)) halfvec_cosine_ops)
    WITH (m = 16, ef_construction = 128)
    WHERE embedding_model = 'bge-m3-int8' AND embedding_dim = 1024 AND status <> 'archived';

CREATE TABLE kb_record_versions (
    version_id               UUID PRIMARY KEY DEFAULT uuidv7(),
    tenant_id                TEXT NOT NULL DEFAULT 'default',
    record_id                UUID NOT NULL REFERENCES kb_records(record_id) ON DELETE CASCADE,
    version_no               INT NOT NULL CHECK (version_no >= 1),
    category_slug            TEXT NOT NULL,
    title                    TEXT NOT NULL,
    summary                  TEXT NOT NULL DEFAULT '',
    body_markdown            TEXT NOT NULL,
    tags                     TEXT[] NOT NULL DEFAULT '{}',
    status                   TEXT NOT NULL,
    scope_domain             TEXT NOT NULL,
    metadata                 JSONB NOT NULL DEFAULT '{}'::jsonb,
    change_note              TEXT NOT NULL DEFAULT '',
    editor_actor             TEXT NOT NULL DEFAULT 'user',
    source_trust_tier        source_trust_tier_enum NOT NULL,
    rolled_back_from_version INT,
    created_at               TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (record_id, version_no)
);

CREATE INDEX idx_kb_versions_record_ver
    ON kb_record_versions (tenant_id, record_id, version_no DESC);

CREATE TABLE kb_record_links (
    link_id       UUID PRIMARY KEY DEFAULT uuidv7(),
    tenant_id     TEXT NOT NULL DEFAULT 'default',
    src_record_id UUID NOT NULL REFERENCES kb_records(record_id) ON DELETE CASCADE,
    dst_record_id UUID NOT NULL REFERENCES kb_records(record_id) ON DELETE CASCADE,
    relation_type TEXT NOT NULL DEFAULT 'related',
    note          TEXT NOT NULL DEFAULT '',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (src_record_id <> dst_record_id),
    UNIQUE (tenant_id, src_record_id, dst_record_id, relation_type)
);

CREATE INDEX idx_kb_links_src
    ON kb_record_links (tenant_id, src_record_id);

CREATE INDEX idx_kb_links_dst
    ON kb_record_links (tenant_id, dst_record_id);

-- +goose Down
DROP TABLE IF EXISTS kb_record_links;
DROP TABLE IF EXISTS kb_record_versions;
DROP TABLE IF EXISTS kb_records;
DROP TABLE IF EXISTS kb_categories;
