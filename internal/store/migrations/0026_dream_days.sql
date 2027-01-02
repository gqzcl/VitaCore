-- +goose Up
CREATE TABLE dream_days (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    dream_run_id uuid NOT NULL UNIQUE REFERENCES dream_runs(dream_run_id) ON DELETE CASCADE,
    tenant_id text NOT NULL,
    day date NOT NULL,
    turns integer NOT NULL,
    sessions integer NOT NULL,
    episodes integer NOT NULL,
    focus jsonb NOT NULL CHECK (jsonb_typeof(focus)='object')
);
CREATE INDEX dream_days_recent ON dream_days (tenant_id, day DESC);

-- +goose Down
DROP TABLE dream_days;
