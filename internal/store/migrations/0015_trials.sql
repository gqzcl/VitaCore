-- +goose Up
CREATE TABLE practice_trials (
 trial_id uuid PRIMARY KEY DEFAULT uuidv7(), tenant_id text NOT NULL, scope_domain text NOT NULL,
 occasion text NOT NULL CHECK(occasion IN ('resume','decision','finish','correction')),
 method text NOT NULL CHECK(method IN ('check_context','verify_result','seek_exception','review_impression','find_thread')),
 status text NOT NULL CHECK(status IN ('trying','kept','dropped')),
 revision int NOT NULL DEFAULT 1, round_no int NOT NULL DEFAULT 1,
 started_at timestamptz NOT NULL DEFAULT now(), ends_at timestamptz NOT NULL,
 updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX practice_active_method ON practice_trials(tenant_id,scope_domain,occasion,method) WHERE status<>'dropped';
CREATE TABLE practice_feedback (
 trial_id uuid NOT NULL REFERENCES practice_trials ON DELETE CASCADE,
 round_no int NOT NULL, episode_id uuid NOT NULL REFERENCES memory_episodes ON DELETE CASCADE,
 result text NOT NULL CHECK(result IN ('helpful','mixed','unhelpful')),
 content_hash bytea NOT NULL, PRIMARY KEY(trial_id,episode_id)
);
-- +goose Down
DROP TABLE practice_feedback;
DROP TABLE practice_trials;
