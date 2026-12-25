-- +goose Up
ALTER TABLE dream_tasks ADD COLUMN daily_date date;
CREATE UNIQUE INDEX dream_tasks_daily ON dream_tasks(tenant_id,daily_date) WHERE daily_date IS NOT NULL;
-- +goose Down
DROP INDEX dream_tasks_daily;
ALTER TABLE dream_tasks DROP COLUMN daily_date;
