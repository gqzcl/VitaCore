-- +goose Up
CREATE TABLE oauth_owner (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    realm text NOT NULL UNIQUE,
    username text NOT NULL,
    salt bytea NOT NULL,
    password_hash bytea NOT NULL
);
-- +goose Down
DROP TABLE oauth_owner;
