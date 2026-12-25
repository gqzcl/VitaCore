-- +goose Up
CREATE TABLE dream_tasks (
    task_id uuid PRIMARY KEY DEFAULT uuidv7(),
    tenant_id text NOT NULL,
    turn_ids uuid[] NOT NULL CHECK (cardinality(turn_ids) BETWEEN 1 AND 5),
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL DEFAULT now() + interval '24 hours',
    lease_id uuid,
    lease_until timestamptz,
    source_digest bytea,
    result_digest bytea,
    dream_run_id uuid UNIQUE REFERENCES dream_runs(dream_run_id) ON DELETE SET NULL,
    submitted_at timestamptz,
    CHECK ((lease_id IS NULL) = (lease_until IS NULL)),
    CHECK ((submitted_at IS NULL) = (result_digest IS NULL))
);
-- +goose Down
DROP TABLE dream_tasks;
