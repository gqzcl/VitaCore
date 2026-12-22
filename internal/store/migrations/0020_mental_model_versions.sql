-- +goose Up
CREATE TABLE mental_model_versions (
    revision_id UUID PRIMARY KEY DEFAULT uuidv7(),
    model_page_id UUID NOT NULL REFERENCES mental_models(model_page_id) ON DELETE CASCADE,
    version_no INT NOT NULL,
    title TEXT NOT NULL,
    markdown_content TEXT NOT NULL,
    is_pinned_briefing BOOLEAN NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    origin TEXT NOT NULL CHECK (origin IN ('dream','admin','prior')),
    dream_run_id UUID REFERENCES dream_runs(dream_run_id) ON DELETE SET NULL,
    UNIQUE(model_page_id,version_no)
);
CREATE INDEX mental_model_versions_run ON mental_model_versions(dream_run_id) WHERE dream_run_id IS NOT NULL;

-- Only actual applied snapshots for still-live pages, never drafts matched by slug.
INSERT INTO mental_model_versions(model_page_id,version_no,title,markdown_content,is_pinned_briefing,updated_at,origin,dream_run_id)
SELECT m.model_page_id,(v->>'version_no')::int,v->>'title',v->>'markdown_content',
       (v->>'is_pinned_briefing')::boolean,(v->>'updated_at')::timestamptz,'dream',r.dream_run_id
FROM dream_runs r
CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(r.rollback_snapshot)='array' THEN r.rollback_snapshot ELSE '[]'::jsonb END) s
CROSS JOIN LATERAL (SELECT s->'after' AS v) a
JOIN mental_models m ON m.model_page_id::text=v->>'model_page_id'
WHERE r.status IN ('applied','partial_applied') AND r.tenant_id=m.tenant_id AND m.scope_domain=v->>'scope_domain'
  AND (v->>'version_no')::int <= m.version_no
ON CONFLICT DO NOTHING;

-- +goose Down
DROP TABLE mental_model_versions;
