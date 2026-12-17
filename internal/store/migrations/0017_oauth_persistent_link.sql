-- +goose Up
-- Existing grants keep their originally approved absolute deadline.
ALTER TABLE oauth_grants ADD COLUMN sliding_expiry boolean NOT NULL DEFAULT false;
CREATE TABLE oauth_overlap_access (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    grant_id uuid NOT NULL REFERENCES oauth_grants(id) ON DELETE CASCADE,
    access_hash text NOT NULL UNIQUE,
    access_until timestamptz NOT NULL
);
CREATE INDEX oauth_overlap_grant ON oauth_overlap_access(grant_id);
-- +goose Down
DROP TABLE oauth_overlap_access;
ALTER TABLE oauth_grants DROP COLUMN sliding_expiry;
