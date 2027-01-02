-- +goose Up
-- Exactly two endpoints of distinct kinds. Titles and evidence stay at source.
CREATE TABLE growth_links (
    link_id uuid PRIMARY KEY DEFAULT uuidv7(),
    tenant_id text NOT NULL,
    model_id uuid REFERENCES mental_models(model_page_id) ON DELETE CASCADE,
    rule_id uuid REFERENCES experience_rules(rule_id) ON DELETE CASCADE,
    lesson_id uuid REFERENCES memory_episodes(episode_id) ON DELETE CASCADE,
    trial_id uuid REFERENCES practice_trials(trial_id) ON DELETE CASCADE,
    habit text CHECK (habit IN ('continuity','evidence','curation')),
    created_at timestamptz NOT NULL DEFAULT now(),
    CHECK (num_nonnulls(model_id, rule_id, lesson_id, trial_id, habit) = 2),
    UNIQUE NULLS NOT DISTINCT (tenant_id,model_id,rule_id,lesson_id,trial_id,habit)
);
CREATE INDEX growth_rule ON growth_links(tenant_id,rule_id) WHERE rule_id IS NOT NULL;
CREATE INDEX growth_lesson ON growth_links(tenant_id,lesson_id) WHERE lesson_id IS NOT NULL;
CREATE INDEX growth_trial ON growth_links(tenant_id,trial_id) WHERE trial_id IS NOT NULL;

-- +goose Down
DROP TABLE growth_links;
