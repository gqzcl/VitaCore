-- name: CreateLibraryItem :one
INSERT INTO library_items (tenant_id,data,manifest,search_text,editor)
VALUES ($1,$2,$3,$4,$5) RETURNING id,code,version;

-- name: UpdateLibraryItem :one
UPDATE library_items SET data=$3, manifest=$4, search_text=$5, editor=$6, trashed=$7,
version=version+1,updated_at=clock_timestamp()
WHERE tenant_id=$1 AND code=$2 AND version=$8 RETURNING id,code,version;

-- name: RecordLibraryVersion :exec
INSERT INTO library_versions(item_id,version,data,manifest,trashed,editor,updated_at)
SELECT id,version,data,manifest,trashed,editor,updated_at FROM library_items WHERE library_items.id=$1;

-- name: LibraryItemAt :one
SELECT i.code,v.version,
 CASE WHEN v.data->>'kind' IN ('link','script') THEN v.data || '{"kind":"other"}'::jsonb
 ELSE v.data END::jsonb AS data,v.manifest,v.trashed,v.editor,v.updated_at
FROM library_items i JOIN library_versions v ON i.id=v.item_id
WHERE i.tenant_id=$1 AND i.code=$2 AND v.version=coalesce(nullif(sqlc.arg(revision)::int,0),i.version);

-- name: LibraryHistory :many
SELECT v.version, v.editor,v.updated_at,v.trashed,(v.data->>'title')::text AS title
FROM library_versions v JOIN library_items i ON v.item_id=i.id
WHERE i.tenant_id=$1 AND i.code=$2 ORDER BY v.version DESC LIMIT 30 OFFSET $3;

-- name: SearchLibrary :many
SELECT code,version,updated_at,trashed,
 jsonb_build_object('title',data->>'title','kind',CASE WHEN data->>'kind' IN ('link','script') THEN 'other' ELSE data->>'kind' END,'tags',data->'tags',
 'collections',data->'collections','processing_status',data->>'processing_status',
 'summary',left(data->>'summary',180),'file_count',jsonb_array_length(manifest))::jsonb AS data
FROM library_items
WHERE tenant_id=$1 AND trashed=$2 AND (data @> sqlc.arg(filters)::jsonb OR
 (sqlc.arg(filters)::jsonb->>'kind'='other' AND data->>'kind' IN ('link','script')
  AND data @> (sqlc.arg(filters)::jsonb - 'kind')))
AND (sqlc.arg(pattern)::text='' OR search_text ILIKE sqlc.arg(pattern) OR code ILIKE sqlc.arg(pattern))
ORDER BY updated_at DESC,code LIMIT sqlc.arg(page_size) OFFSET sqlc.arg(page_start);

-- name: LibraryCollections :many
SELECT DISTINCT jsonb_array_elements_text(data->'collections')::text AS name
FROM library_items WHERE tenant_id=$1 AND NOT trashed ORDER BY name LIMIT 100 OFFSET $2;

-- name: AddLibraryBlob :exec
INSERT INTO library_blobs(tenant_id,digest,content) VALUES ($1,$2,$3) ON CONFLICT DO NOTHING;

-- name: GetLibraryBlob :one
SELECT content FROM library_blobs WHERE tenant_id=$1 AND digest=$2;
