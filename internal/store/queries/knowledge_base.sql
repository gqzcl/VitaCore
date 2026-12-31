-- name: ListKBCategories :many
SELECT
    c.category_id,
    c.tenant_id,
    c.slug,
    c.code_prefix,
    c.name,
    c.description,
    c.field_schema,
    c.agent_write_policy,
    c.next_seq,
    COUNT(r.record_id) FILTER (WHERE r.deleted_at IS NULL)::INT AS record_count,
    c.created_at,
    c.updated_at
FROM kb_categories c
LEFT JOIN kb_records r
  ON r.tenant_id = c.tenant_id
 AND r.category_slug = c.slug
 AND r.scope_domain <> ALL(COALESCE(sqlc.arg(exclude_scopes)::TEXT[], ARRAY[]::TEXT[]))
WHERE c.tenant_id = sqlc.arg(tenant_id)
GROUP BY c.category_id
ORDER BY c.code_prefix ASC, c.slug ASC;

-- name: GetKBCategoryBySlug :one
SELECT *
FROM kb_categories
WHERE tenant_id = $1
  AND slug = $2
LIMIT 1;

-- name: UpsertKBCategory :one
INSERT INTO kb_categories (
    tenant_id, slug, code_prefix, name, description, field_schema, agent_write_policy
) VALUES (
    $1, $2, $3, $4, $5, $6, $7
)
ON CONFLICT (tenant_id, slug) DO UPDATE SET
    code_prefix = CASE
        WHEN kb_categories.next_seq = 1 AND EXCLUDED.code_prefix <> ''
        THEN EXCLUDED.code_prefix
        ELSE kb_categories.code_prefix
    END,
    name               = EXCLUDED.name,
    description        = EXCLUDED.description,
    field_schema       = EXCLUDED.field_schema,
    agent_write_policy = EXCLUDED.agent_write_policy,
    updated_at         = now()
RETURNING *;

-- name: DeleteKBCategory :execrows
DELETE FROM kb_categories
WHERE tenant_id = $1
  AND slug = $2;

-- name: CountKBRecordsInCategory :one
SELECT COUNT(*)::INT AS record_count
FROM kb_records
WHERE tenant_id = $1
  AND category_slug = $2;

-- name: ListKBRecordsByCategoryForMigration :many
SELECT record_id, record_code
FROM kb_records
WHERE tenant_id = $1
  AND category_slug = $2
ORDER BY created_at ASC, record_code ASC
FOR UPDATE;

-- name: MigrateKBRecordCategoryAndCode :exec
UPDATE kb_records
SET
    category_slug = $3,
    record_code   = $4,
    updated_at    = now()
WHERE tenant_id = $1
  AND record_id = $2;

-- name: AllocateKBCategorySeq :one
UPDATE kb_categories
SET
    next_seq   = next_seq + 1,
    updated_at = now()
WHERE tenant_id = $1
  AND slug = $2
RETURNING code_prefix, (next_seq - 1)::INT AS allocated_seq;

-- name: ListKBTopTags :many
SELECT
    tag::TEXT AS tag,
    COUNT(*)::INT AS usage_count
FROM (
    SELECT unnest(tags) AS tag
    FROM kb_records
    WHERE tenant_id = sqlc.arg(tenant_id)
      AND scope_domain <> ALL(COALESCE(sqlc.arg(exclude_scopes)::TEXT[], ARRAY[]::TEXT[]))
      AND deleted_at IS NULL
      AND status <> 'archived'
) t
WHERE tag <> ''
GROUP BY tag
ORDER BY usage_count DESC, tag ASC
LIMIT sqlc.arg(max_tags);

-- name: InsertKBRecord :one
INSERT INTO kb_records (
    tenant_id, record_code, category_slug, title, summary, body_markdown,
    tags, status, scope_domain, source_actor, source_trust_tier,
    current_version, metadata, embedding_model, embedding_dim, embedding
) VALUES (
    $1, $2, $3, $4, $5, $6,
    $7, $8, $9, $10, $11,
    $12, $13, $14, $15, $16
)
RETURNING
    record_id, tenant_id, record_code, category_slug, title, summary, body_markdown,
    tags, status, scope_domain, source_actor, source_trust_tier,
    current_version, metadata, embedding_model, (embedding IS NOT NULL)::BOOLEAN AS has_embedding,
    created_at, updated_at, deleted_at;

-- name: UpdateKBRecord :one
UPDATE kb_records
SET
    category_slug     = $3,
    title             = $4,
    summary           = $5,
    body_markdown     = $6,
    tags              = $7,
    status            = $8,
    scope_domain      = $9,
    source_actor      = $10,
    source_trust_tier = $11,
    current_version   = $12,
    metadata          = $13,
    embedding_model   = $14,
    embedding_dim     = $15,
    embedding         = $16,
    updated_at        = now()
WHERE tenant_id = $1
  AND record_id = $2
RETURNING
    record_id, tenant_id, record_code, category_slug, title, summary, body_markdown,
    tags, status, scope_domain, source_actor, source_trust_tier,
    current_version, metadata, embedding_model, (embedding IS NOT NULL)::BOOLEAN AS has_embedding,
    created_at, updated_at, deleted_at;

-- name: TouchKBRecordUpdatedAt :exec
UPDATE kb_records
SET updated_at = now()
WHERE tenant_id = $1
  AND record_id = $2;

-- name: SoftDeleteKBRecord :one
UPDATE kb_records
SET deleted_at = COALESCE(deleted_at, now())
WHERE tenant_id = $1
  AND record_id = $2
RETURNING
    record_id, tenant_id, record_code, category_slug, title, summary, body_markdown,
    tags, status, scope_domain, source_actor, source_trust_tier,
    current_version, metadata, embedding_model, (embedding IS NOT NULL)::BOOLEAN AS has_embedding,
    created_at, updated_at, deleted_at;

-- name: RestoreKBRecord :one
UPDATE kb_records
SET deleted_at = NULL,
    updated_at = now()
WHERE tenant_id = $1
  AND record_id = $2
RETURNING
    record_id, tenant_id, record_code, category_slug, title, summary, body_markdown,
    tags, status, scope_domain, source_actor, source_trust_tier,
    current_version, metadata, embedding_model, (embedding IS NOT NULL)::BOOLEAN AS has_embedding,
    created_at, updated_at, deleted_at;

-- name: HardDeleteKBRecord :execrows
DELETE FROM kb_records
WHERE tenant_id = $1
  AND record_id = $2;

-- name: GetKBRecordByID :one
SELECT
    record_id, tenant_id, record_code, category_slug, title, summary, body_markdown,
    tags, status, scope_domain, source_actor, source_trust_tier,
    current_version, metadata, embedding_model, (embedding IS NOT NULL)::BOOLEAN AS has_embedding,
    created_at, updated_at, deleted_at
FROM kb_records
WHERE tenant_id = $1
  AND record_id = $2
LIMIT 1;

-- name: GetKBRecordByCode :one
SELECT
    record_id, tenant_id, record_code, category_slug, title, summary, body_markdown,
    tags, status, scope_domain, source_actor, source_trust_tier,
    current_version, metadata, embedding_model, (embedding IS NOT NULL)::BOOLEAN AS has_embedding,
    created_at, updated_at, deleted_at
FROM kb_records
WHERE tenant_id = $1
  AND record_code = sqlc.arg(record_code)::TEXT
LIMIT 1;

-- name: GetKBRecordByIDForUpdate :one
SELECT
    record_id, tenant_id, record_code, category_slug, title, summary, body_markdown,
    tags, status, scope_domain, source_actor, source_trust_tier,
    current_version, metadata, embedding_model, (embedding IS NOT NULL)::BOOLEAN AS has_embedding,
    created_at, updated_at, deleted_at
FROM kb_records
WHERE tenant_id = $1
  AND record_id = $2
LIMIT 1
FOR UPDATE;

-- name: UpsertKBCodeAlias :exec
INSERT INTO kb_code_aliases (tenant_id, old_code, record_id)
VALUES ($1, upper($2), $3)
ON CONFLICT (tenant_id, old_code) DO UPDATE SET
    record_id = EXCLUDED.record_id;

-- name: GetKBRecordByAlias :one
SELECT
    r.record_id, r.tenant_id, r.record_code, r.category_slug, r.title, r.summary, r.body_markdown,
    r.tags, r.status, r.scope_domain, r.source_actor, r.source_trust_tier,
    r.current_version, r.metadata, r.embedding_model, (r.embedding IS NOT NULL)::BOOLEAN AS has_embedding,
    r.created_at, r.updated_at, r.deleted_at,
    a.old_code AS alias_code
FROM kb_code_aliases a
JOIN kb_records r ON r.record_id = a.record_id AND r.tenant_id = a.tenant_id
WHERE a.tenant_id = $1
  AND a.old_code = sqlc.arg(old_code)::TEXT
LIMIT 1;

-- name: ListKBCodeAliasesForRecord :many
SELECT old_code
FROM kb_code_aliases
WHERE tenant_id = $1
  AND record_id = $2
ORDER BY created_at ASC, old_code ASC;

-- name: BrowseKBRecords :many
SELECT
    r.record_id, r.tenant_id, r.record_code, r.category_slug, r.title, r.summary, r.body_markdown,
    r.tags, r.status, r.scope_domain, r.source_actor, r.source_trust_tier,
    r.current_version, r.metadata, r.embedding_model, (r.embedding IS NOT NULL)::BOOLEAN AS has_embedding,
    r.created_at, r.updated_at, r.deleted_at,
    COUNT(*) OVER()::INT AS total_count
FROM kb_records r
WHERE r.tenant_id = sqlc.arg(tenant_id)::TEXT
  AND (
      (sqlc.arg(deleted_mode)::TEXT = 'only_deleted' AND r.deleted_at IS NOT NULL)
      OR (sqlc.arg(deleted_mode)::TEXT = 'all')
      OR (sqlc.arg(deleted_mode)::TEXT IN ('', 'active') AND r.deleted_at IS NULL)
  )
  AND (sqlc.arg(category_slug)::TEXT = '' OR r.category_slug = ANY(string_to_array(sqlc.arg(category_slug)::TEXT, ',')))
  AND (sqlc.arg(status)::TEXT = '' OR r.status = ANY(string_to_array(sqlc.arg(status)::TEXT, ',')))
  AND (sqlc.arg(scope_domain)::TEXT = '' OR r.scope_domain = ANY(string_to_array(sqlc.arg(scope_domain)::TEXT, ',')))
  AND (cardinality(sqlc.arg(exclude_scopes)::TEXT[]) = 0 OR NOT (r.scope_domain = ANY(sqlc.arg(exclude_scopes)::TEXT[])))
  AND (cardinality(sqlc.arg(filter_tags)::TEXT[]) = 0 OR r.tags @> sqlc.arg(filter_tags)::TEXT[])
  AND (
      sqlc.arg(metadata_filter)::JSONB = '{}'::jsonb
      OR NOT EXISTS (
          SELECT 1
          FROM jsonb_each_text(sqlc.arg(metadata_filter)::JSONB) AS mf(k, v)
          WHERE NOT (r.metadata ? mf.k)
             OR jsonb_typeof(r.metadata -> mf.k) NOT IN ('string', 'number', 'boolean')
             OR (r.metadata ->> mf.k) IS DISTINCT FROM mf.v
      )
  )
  AND (sqlc.narg(updated_after)::TIMESTAMPTZ IS NULL OR r.updated_at >= sqlc.narg(updated_after)::TIMESTAMPTZ)
  AND (sqlc.narg(updated_before)::TIMESTAMPTZ IS NULL OR r.updated_at <= sqlc.narg(updated_before)::TIMESTAMPTZ)
ORDER BY
    CASE WHEN sqlc.arg(sort_by)::TEXT = 'code_asc' THEN r.record_code END ASC,
    CASE WHEN sqlc.arg(sort_by)::TEXT = 'created_desc' THEN r.created_at END DESC,
    r.updated_at DESC,
    r.record_id DESC
LIMIT sqlc.arg(page_limit)::INT
OFFSET sqlc.arg(page_offset)::INT;

-- name: SearchKBRecordsLexical :many
SELECT
    r.record_id, r.tenant_id, r.record_code, r.category_slug, r.title, r.summary, r.body_markdown,
    r.tags, r.status, r.scope_domain, r.source_actor, r.source_trust_tier,
    r.current_version, r.metadata, r.embedding_model, (r.embedding IS NOT NULL)::BOOLEAN AS has_embedding,
    r.created_at, r.updated_at, r.deleted_at,
    GREATEST(
        CASE WHEN r.record_code = sqlc.arg(q_code)::TEXT THEN 10.0 ELSE 0.0 END,
        ts_rank_cd(r.fts_tsv, plainto_tsquery('simple', sqlc.arg(q_text)::TEXT)),
        similarity(r.title, sqlc.arg(q_text)::TEXT) * 1.4,
        word_similarity(sqlc.arg(q_text)::TEXT, r.title) * 1.2,
        word_similarity(sqlc.arg(q_text)::TEXT, r.summary) * 1.1,
        word_similarity(sqlc.arg(q_text)::TEXT, r.body_markdown),
        CASE WHEN r.summary ILIKE ('%' || sqlc.arg(q_text)::TEXT || '%') THEN 0.55 ELSE 0.0 END,
        CASE WHEN r.body_markdown ILIKE ('%' || sqlc.arg(q_text)::TEXT || '%') THEN 0.40 ELSE 0.0 END
    )::DOUBLE PRECISION AS lex_score
FROM kb_records r
WHERE r.tenant_id = sqlc.arg(tenant_id)::TEXT
  AND (
      (sqlc.arg(deleted_mode)::TEXT = 'only_deleted' AND r.deleted_at IS NOT NULL)
      OR (sqlc.arg(deleted_mode)::TEXT = 'all')
      OR (sqlc.arg(deleted_mode)::TEXT IN ('', 'active') AND r.deleted_at IS NULL)
  )
  AND (sqlc.arg(category_slug)::TEXT = '' OR r.category_slug = ANY(string_to_array(sqlc.arg(category_slug)::TEXT, ',')))
  AND (sqlc.arg(status)::TEXT = '' OR r.status = ANY(string_to_array(sqlc.arg(status)::TEXT, ',')))
  AND (sqlc.arg(scope_domain)::TEXT = '' OR r.scope_domain = ANY(string_to_array(sqlc.arg(scope_domain)::TEXT, ',')))
  AND (cardinality(sqlc.arg(exclude_scopes)::TEXT[]) = 0 OR NOT (r.scope_domain = ANY(sqlc.arg(exclude_scopes)::TEXT[])))
  AND (cardinality(sqlc.arg(filter_tags)::TEXT[]) = 0 OR r.tags @> sqlc.arg(filter_tags)::TEXT[])
  AND (
      sqlc.arg(metadata_filter)::JSONB = '{}'::jsonb
      OR NOT EXISTS (
          SELECT 1
          FROM jsonb_each_text(sqlc.arg(metadata_filter)::JSONB) AS mf(k, v)
          WHERE NOT (r.metadata ? mf.k)
             OR jsonb_typeof(r.metadata -> mf.k) NOT IN ('string', 'number', 'boolean')
             OR (r.metadata ->> mf.k) IS DISTINCT FROM mf.v
      )
  )
  AND (sqlc.narg(updated_after)::TIMESTAMPTZ IS NULL OR r.updated_at >= sqlc.narg(updated_after)::TIMESTAMPTZ)
  AND (sqlc.narg(updated_before)::TIMESTAMPTZ IS NULL OR r.updated_at <= sqlc.narg(updated_before)::TIMESTAMPTZ)
  AND (
      r.record_code = sqlc.arg(q_code)::TEXT
      OR r.fts_tsv @@ plainto_tsquery('simple', sqlc.arg(q_text)::TEXT)
      OR r.title % sqlc.arg(q_text)::TEXT
      OR sqlc.arg(q_text)::TEXT <% r.title
      OR sqlc.arg(q_text)::TEXT <% r.summary
      OR sqlc.arg(q_text)::TEXT <% r.body_markdown
      OR r.tags @> ARRAY[sqlc.arg(q_lower)::TEXT]
      OR (length(sqlc.arg(q_text)::TEXT) >= 2 AND (
          r.record_code ILIKE ('%' || sqlc.arg(q_text)::TEXT || '%')
          OR r.title ILIKE ('%' || sqlc.arg(q_text)::TEXT || '%')
          OR r.summary ILIKE ('%' || sqlc.arg(q_text)::TEXT || '%')
          OR r.body_markdown ILIKE ('%' || sqlc.arg(q_text)::TEXT || '%')
      ))
  )
ORDER BY lex_score DESC, r.updated_at DESC
LIMIT sqlc.arg(max_results)::INT;

-- name: SearchKBRecordsSemantic :many
SELECT
    r.record_id, r.tenant_id, r.record_code, r.category_slug, r.title, r.summary, r.body_markdown,
    r.tags, r.status, r.scope_domain, r.source_actor, r.source_trust_tier,
    r.current_version, r.metadata, r.embedding_model, (r.embedding IS NOT NULL)::BOOLEAN AS has_embedding,
    r.created_at, r.updated_at, r.deleted_at,
    (1.0 - ((r.embedding::halfvec(1024)) <=> sqlc.arg(q_vec)::halfvec(1024)))::DOUBLE PRECISION AS vec_score
FROM kb_records r
WHERE r.tenant_id = sqlc.arg(tenant_id)::TEXT
  AND (
      (sqlc.arg(deleted_mode)::TEXT = 'only_deleted' AND r.deleted_at IS NOT NULL)
      OR (sqlc.arg(deleted_mode)::TEXT = 'all')
      OR (sqlc.arg(deleted_mode)::TEXT IN ('', 'active') AND r.deleted_at IS NULL)
  )
  AND (sqlc.arg(category_slug)::TEXT = '' OR r.category_slug = ANY(string_to_array(sqlc.arg(category_slug)::TEXT, ',')))
  AND (sqlc.arg(status)::TEXT = '' OR r.status = ANY(string_to_array(sqlc.arg(status)::TEXT, ',')))
  AND (sqlc.arg(scope_domain)::TEXT = '' OR r.scope_domain = ANY(string_to_array(sqlc.arg(scope_domain)::TEXT, ',')))
  AND (cardinality(sqlc.arg(exclude_scopes)::TEXT[]) = 0 OR NOT (r.scope_domain = ANY(sqlc.arg(exclude_scopes)::TEXT[])))
  AND (cardinality(sqlc.arg(filter_tags)::TEXT[]) = 0 OR r.tags @> sqlc.arg(filter_tags)::TEXT[])
  AND (
      sqlc.arg(metadata_filter)::JSONB = '{}'::jsonb
      OR NOT EXISTS (
          SELECT 1
          FROM jsonb_each_text(sqlc.arg(metadata_filter)::JSONB) AS mf(k, v)
          WHERE NOT (r.metadata ? mf.k)
             OR jsonb_typeof(r.metadata -> mf.k) NOT IN ('string', 'number', 'boolean')
             OR (r.metadata ->> mf.k) IS DISTINCT FROM mf.v
      )
  )
  AND (sqlc.narg(updated_after)::TIMESTAMPTZ IS NULL OR r.updated_at >= sqlc.narg(updated_after)::TIMESTAMPTZ)
  AND (sqlc.narg(updated_before)::TIMESTAMPTZ IS NULL OR r.updated_at <= sqlc.narg(updated_before)::TIMESTAMPTZ)
  AND r.status <> 'archived'
  AND r.embedding IS NOT NULL
  AND r.embedding_model = sqlc.arg(embedding_model)::TEXT
  AND r.embedding_dim = 1024
ORDER BY (r.embedding::halfvec(1024)) <=> sqlc.arg(q_vec)::halfvec(1024)
LIMIT sqlc.arg(max_results)::INT;

-- name: InsertKBRecordVersion :one
INSERT INTO kb_record_versions (
    tenant_id, record_id, version_no, category_slug, title, summary, body_markdown,
    tags, status, scope_domain, metadata, change_note, editor_actor,
    source_trust_tier, rolled_back_from_version
) VALUES (
    $1, $2, $3, $4, $5, $6, $7,
    $8, $9, $10, $11, $12, $13,
    $14, $15
)
RETURNING *;

-- name: ListKBRecordVersions :many
SELECT *
FROM kb_record_versions
WHERE tenant_id = $1
  AND record_id = $2
ORDER BY version_no DESC;

-- name: GetKBRecordVersion :one
SELECT *
FROM kb_record_versions
WHERE tenant_id = $1
  AND record_id = $2
  AND version_no = $3
LIMIT 1;

-- name: InsertKBRecordEntry :one
INSERT INTO kb_record_entries (
    tenant_id, record_id, entry_kind, entry_text, author_actor, source_trust_tier
) VALUES (
    $1, $2, $3, $4, $5, $6
)
RETURNING *;

-- name: ListKBRecordEntries :many
SELECT *
FROM kb_record_entries
WHERE tenant_id = $1
  AND record_id = $2
ORDER BY created_at ASC, entry_id ASC;

-- name: InsertKBWriteProposal :one
INSERT INTO kb_write_proposals (
    tenant_id, action_type, target_record_id, target_record_code, category_slug,
    proposed_payload, change_note, proposer_actor, source_trust_tier
) VALUES (
    $1, $2, $3, $4, $5,
    $6, $7, $8, $9
)
RETURNING *;

-- name: ListKBWriteProposals :many
SELECT p.*
FROM kb_write_proposals p
WHERE p.tenant_id = sqlc.arg(tenant_id)::TEXT
  AND (sqlc.arg(status)::TEXT = '' OR p.status = ANY(string_to_array(sqlc.arg(status)::TEXT, ',')))
  AND (sqlc.narg(before_id)::UUID IS NULL OR (p.created_at, p.proposal_id) < (
      SELECT prev.created_at, prev.proposal_id FROM kb_write_proposals prev
      WHERE prev.tenant_id = p.tenant_id AND prev.proposal_id = sqlc.narg(before_id)::UUID
  ))
  AND (sqlc.arg(keyword)::TEXT = '' OR strpos(lower(concat_ws(' ',
      p.target_record_code, p.change_note, p.review_note, p.proposer_actor,
      p.proposed_payload->>'title', p.proposed_payload->>'summary',
      p.proposed_payload->>'body_markdown', p.proposed_payload->>'entry_text',
      p.proposed_payload->>'record_code', p.proposed_payload->>'src_code',
      p.proposed_payload->>'dst_code', p.proposed_payload->>'note'
  )), lower(sqlc.arg(keyword)::TEXT)) > 0)
ORDER BY p.created_at DESC, p.proposal_id DESC
LIMIT sqlc.arg(page_limit)::INT;

-- name: GetKBWriteProposalByIDForUpdate :one
SELECT *
FROM kb_write_proposals
WHERE tenant_id = $1
  AND proposal_id = $2
LIMIT 1
FOR UPDATE;

-- name: UpdateKBWriteProposalDecision :one
UPDATE kb_write_proposals
SET
    status      = $3,
    review_note = $4,
    decided_at  = now()
WHERE tenant_id = $1
  AND proposal_id = $2
RETURNING *;

-- name: UpsertKBRecordLink :one
INSERT INTO kb_record_links (
    tenant_id, src_record_id, dst_record_id, relation_type, note
) VALUES (
    $1, $2, $3, $4, $5
)
ON CONFLICT (tenant_id, src_record_id, dst_record_id, relation_type) DO UPDATE SET
    note = EXCLUDED.note
RETURNING *;

-- name: DeleteKBRecordLink :execrows
DELETE FROM kb_record_links
WHERE tenant_id = $1
  AND src_record_id = $2
  AND dst_record_id = $3
  AND (sqlc.arg(relation_type)::TEXT = '' OR relation_type = sqlc.arg(relation_type)::TEXT);

-- name: ListKBOutgoingLinks :many
SELECT
    l.link_id,
    l.relation_type,
    l.note,
    l.created_at,
    r.record_id AS peer_record_id,
    r.record_code AS peer_record_code,
    r.title AS peer_title,
    r.category_slug AS peer_category_slug,
    r.status AS peer_status
FROM kb_record_links l
JOIN kb_records r ON r.record_id = l.dst_record_id
WHERE l.tenant_id = $1
  AND l.src_record_id = $2
  AND r.deleted_at IS NULL
  AND (cardinality(sqlc.arg(exclude_scopes)::TEXT[]) = 0 OR NOT (r.scope_domain = ANY(sqlc.arg(exclude_scopes)::TEXT[])))
ORDER BY l.created_at DESC;

-- name: ListKBIncomingLinks :many
SELECT
    l.link_id,
    l.relation_type,
    l.note,
    l.created_at,
    r.record_id AS peer_record_id,
    r.record_code AS peer_record_code,
    r.title AS peer_title,
    r.category_slug AS peer_category_slug,
    r.status AS peer_status
FROM kb_record_links l
JOIN kb_records r ON r.record_id = l.src_record_id
WHERE l.tenant_id = $1
  AND l.dst_record_id = $2
  AND r.deleted_at IS NULL
  AND (cardinality(sqlc.arg(exclude_scopes)::TEXT[]) = 0 OR NOT (r.scope_domain = ANY(sqlc.arg(exclude_scopes)::TEXT[])))
ORDER BY l.created_at DESC;

-- name: ListKBRecordsForGraph :many
SELECT
    r.record_id, r.record_code, r.category_slug, r.title, r.status, r.scope_domain
FROM kb_records r
WHERE r.tenant_id = sqlc.arg(tenant_id)::TEXT
  AND r.deleted_at IS NULL
  AND (sqlc.arg(category_slug)::TEXT = '' OR r.category_slug = ANY(string_to_array(sqlc.arg(category_slug)::TEXT, ',')))
  AND (cardinality(sqlc.arg(exclude_scopes)::TEXT[]) = 0 OR NOT (r.scope_domain = ANY(sqlc.arg(exclude_scopes)::TEXT[])))
ORDER BY r.updated_at DESC
LIMIT sqlc.arg(max_nodes)::INT;

-- name: ListKBGraphNeighborhood :many
WITH RECURSIVE walk(record_id, depth) AS (
    SELECT r0.record_id, 0 AS depth
    FROM kb_records r0
    WHERE r0.tenant_id = sqlc.arg(tenant_id)::TEXT
      AND r0.record_id = sqlc.arg(center_id)::UUID
      AND r0.deleted_at IS NULL
      AND (sqlc.arg(category_slug)::TEXT = '' OR r0.category_slug = ANY(string_to_array(sqlc.arg(category_slug)::TEXT, ',')))
      AND (cardinality(sqlc.arg(exclude_scopes)::TEXT[]) = 0 OR NOT (r0.scope_domain = ANY(sqlc.arg(exclude_scopes)::TEXT[])))
    UNION
    SELECT
        CASE WHEN l.src_record_id = w.record_id THEN l.dst_record_id ELSE l.src_record_id END AS record_id,
        w.depth + 1 AS depth
    FROM walk w
    JOIN kb_record_links l
      ON l.tenant_id = sqlc.arg(tenant_id)::TEXT
     AND (l.src_record_id = w.record_id OR l.dst_record_id = w.record_id)
    JOIN kb_records rn
      ON rn.tenant_id = sqlc.arg(tenant_id)::TEXT
     AND rn.record_id = CASE WHEN l.src_record_id = w.record_id THEN l.dst_record_id ELSE l.src_record_id END
     AND rn.deleted_at IS NULL
     AND (sqlc.arg(category_slug)::TEXT = '' OR rn.category_slug = ANY(string_to_array(sqlc.arg(category_slug)::TEXT, ',')))
     AND (cardinality(sqlc.arg(exclude_scopes)::TEXT[]) = 0 OR NOT (rn.scope_domain = ANY(sqlc.arg(exclude_scopes)::TEXT[])))
    WHERE w.depth < sqlc.arg(max_depth)::INT
),
ranked AS (
    SELECT record_id, MIN(depth) AS min_depth
    FROM walk
    GROUP BY record_id
)
SELECT
    r.record_id, r.record_code, r.category_slug, r.title, r.status, r.scope_domain
FROM ranked rk
JOIN kb_records r
  ON r.tenant_id = sqlc.arg(tenant_id)::TEXT
 AND r.record_id = rk.record_id
ORDER BY rk.min_depth ASC, r.updated_at DESC, r.record_id DESC
LIMIT sqlc.arg(max_nodes)::INT;

-- name: ListKBLinksForRecords :many
SELECT
    l.link_id,
    l.src_record_id,
    src.record_code AS src_code,
    l.dst_record_id,
    dst.record_code AS dst_code,
    l.relation_type,
    l.note
FROM kb_record_links l
JOIN kb_records src ON src.record_id = l.src_record_id AND src.deleted_at IS NULL
JOIN kb_records dst ON dst.record_id = l.dst_record_id AND dst.deleted_at IS NULL
WHERE l.tenant_id = $1
  AND (l.src_record_id = ANY($2::UUID[]) OR l.dst_record_id = ANY($2::UUID[]))
ORDER BY l.created_at DESC;

-- name: ListAllKBRecordsForExport :many
SELECT
    r.record_id, r.tenant_id, r.record_code, r.category_slug, r.title, r.summary, r.body_markdown,
    r.tags, r.status, r.scope_domain, r.source_actor, r.source_trust_tier,
    r.current_version, r.metadata, r.embedding_model, (r.embedding IS NOT NULL)::BOOLEAN AS has_embedding,
    r.created_at, r.updated_at, r.deleted_at
FROM kb_records r
WHERE r.tenant_id = sqlc.arg(tenant_id)::TEXT
  AND (sqlc.arg(include_deleted)::BOOLEAN OR r.deleted_at IS NULL)
  AND (sqlc.arg(category_slug)::TEXT = '' OR r.category_slug = ANY(string_to_array(sqlc.arg(category_slug)::TEXT, ',')))
  AND (sqlc.arg(status)::TEXT = '' OR r.status = ANY(string_to_array(sqlc.arg(status)::TEXT, ',')))
  AND (cardinality(sqlc.arg(exclude_scopes)::TEXT[]) = 0 OR NOT (r.scope_domain = ANY(sqlc.arg(exclude_scopes)::TEXT[])))
ORDER BY r.record_code ASC;

-- name: ListKBRecordsNeedingEmbedding :many
SELECT
    record_id,
    (record_code || E'\n' || title || E'\n' || summary || E'\n' || body_markdown)::TEXT AS embed_text,
    embedding_model
FROM kb_records
WHERE tenant_id = $1
  AND deleted_at IS NULL
  AND status <> 'archived'
  AND (embedding IS NULL OR embedding_model <> sqlc.arg(target_model)::TEXT OR embedding_dim <> 1024)
  AND (sqlc.arg(source_model)::TEXT = '' OR embedding_model = sqlc.arg(source_model)::TEXT)
ORDER BY created_at ASC
LIMIT sqlc.arg(batch_limit)::INT;

-- name: UpdateKBRecordEmbedding :execrows
UPDATE kb_records
SET
    embedding_model = $3,
    embedding_dim   = $4,
    embedding       = $5
WHERE tenant_id = $1
  AND record_id = $2;
