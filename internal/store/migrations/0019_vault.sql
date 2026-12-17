-- +goose Up
CREATE TABLE vaults (
 id uuid PRIMARY KEY DEFAULT uuidv7(),
 tenant_id text NOT NULL UNIQUE,
 salt bytea NOT NULL,
 verifier bytea NOT NULL,
 wrapped bytea NOT NULL,
 recovery bytea NOT NULL,
 ciphertext bytea NOT NULL,
 aliases text[] NOT NULL DEFAULT '{}',
 revision bigint NOT NULL DEFAULT 1
);
CREATE TABLE vault_requests (
 id uuid PRIMARY KEY DEFAULT uuidv7(),
 tenant_id text NOT NULL,
 ticket text NOT NULL UNIQUE,
 purpose text NOT NULL,
 alias text NOT NULL,
 status text NOT NULL DEFAULT 'pending',
 expires_at timestamptz NOT NULL DEFAULT now()+interval '10 minutes'
);
CREATE INDEX vault_request_expiry ON vault_requests(expires_at);
CREATE TABLE vault_events (
 id uuid PRIMARY KEY DEFAULT uuidv7(),
 tenant_id text NOT NULL,
 action text NOT NULL,
 client text NOT NULL,
 item text NOT NULL,
 occurred_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX vault_recent ON vault_events(tenant_id, occurred_at DESC);
-- +goose Down
DROP TABLE vault_events, vault_requests, vaults;
