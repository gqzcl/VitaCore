-- +goose Up
CREATE TABLE oauth_clients (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    realm text NOT NULL,
    client_id text NOT NULL UNIQUE,
    auth_method text NOT NULL,
    secret_hash text NOT NULL,
    redirects text[] NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX oauth_clients_created ON oauth_clients(created_at);

CREATE TABLE oauth_pins (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    realm text NOT NULL,
    pin_hash text NOT NULL UNIQUE,
    expires_at timestamptz NOT NULL DEFAULT now() + interval '10 minutes'
);

CREATE TABLE oauth_grants (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    client_id text NOT NULL REFERENCES oauth_clients(client_id) ON DELETE CASCADE,
    redirect_uri text NOT NULL,
    challenge text NOT NULL,
    code_hash text UNIQUE,
    access_hash text UNIQUE,
    refresh_hash text UNIQUE,
    access_until timestamptz,
    expires_at timestamptz NOT NULL DEFAULT now() + interval '90 seconds'
);
CREATE INDEX oauth_grants_client ON oauth_grants(client_id);
CREATE INDEX oauth_grants_expiry ON oauth_grants(expires_at);

CREATE TABLE oauth_spent_refresh (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    grant_id uuid NOT NULL REFERENCES oauth_grants(id) ON DELETE CASCADE,
    token_hash text NOT NULL UNIQUE
);
CREATE INDEX oauth_spent_grant ON oauth_spent_refresh(grant_id);

-- +goose Down
DROP TABLE oauth_spent_refresh, oauth_grants, oauth_pins, oauth_clients;
