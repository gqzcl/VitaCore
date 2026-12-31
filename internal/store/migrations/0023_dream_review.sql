-- +goose Up
ALTER TABLE dream_proposals
    ADD COLUMN codex_reason text NOT NULL DEFAULT '' CHECK (char_length(codex_reason) <= 261),
    ADD COLUMN prior_rejection_at timestamptz;

-- +goose Down
ALTER TABLE dream_proposals DROP COLUMN prior_rejection_at, DROP COLUMN codex_reason;
