-- +goose Up
CREATE SEQUENCE library_seq;
CREATE TABLE library_items (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    tenant_id text NOT NULL,
    code text NOT NULL DEFAULT ('LIB-' || to_char(nextval('library_seq'),'FM9999999999999990000')),
    version integer NOT NULL DEFAULT 1,
    data jsonb NOT NULL,
    manifest jsonb NOT NULL DEFAULT '[]',
    search_text text NOT NULL,
    trashed boolean NOT NULL DEFAULT false,
    editor text NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, code)
);
CREATE INDEX library_recent ON library_items(tenant_id,trashed,updated_at DESC,code);
CREATE INDEX library_search ON library_items USING gin(search_text gin_trgm_ops);
CREATE INDEX library_topics ON library_items USING gin(data jsonb_path_ops);

-- An immutable revision references a file manifest, never a copy of the bytes.
CREATE TABLE library_versions (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    item_id uuid NOT NULL REFERENCES library_items(id) ON DELETE CASCADE,
    version integer NOT NULL,
    data jsonb NOT NULL,
    manifest jsonb NOT NULL,
    trashed boolean NOT NULL,
    editor text NOT NULL,
    updated_at timestamptz NOT NULL,
    UNIQUE(item_id,version)
);
CREATE TABLE library_blobs (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    tenant_id text NOT NULL,
    digest text NOT NULL,
    content bytea NOT NULL CHECK (octet_length(content)<=131072),
    UNIQUE(tenant_id,digest)
);

-- +goose Down
DROP TABLE library_versions, library_items, library_blobs;
DROP SEQUENCE library_seq;
