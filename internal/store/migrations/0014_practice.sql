-- +goose Up
-- Only reviewed method identifiers cross into the prompt. No free-form instructions.
CREATE TABLE practice_settings (
 tenant_id text NOT NULL,
 habit text NOT NULL CHECK (habit IN ('continuity','evidence','curation')),
 intensity text NOT NULL CHECK (intensity IN ('off','brief','guided')),
 revision integer NOT NULL DEFAULT 1,
 updated_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY (tenant_id,habit)
);
ALTER TABLE memory_links DROP CONSTRAINT memory_links_relation_check,
 ADD CONSTRAINT memory_links_relation_check CHECK (relation IN ('derived_from','related','corrects','reported_cause','continues','supports','challenges'));
CREATE UNIQUE INDEX practice_one_result ON memory_links(tenant_id,from_id,to_id) WHERE relation IN ('supports','challenges');
-- +goose Down
DROP INDEX practice_one_result;
DELETE FROM memory_links WHERE relation IN ('continues','supports','challenges');
ALTER TABLE memory_links DROP CONSTRAINT memory_links_relation_check,
 ADD CONSTRAINT memory_links_relation_check CHECK (relation IN ('derived_from','related','corrects','reported_cause'));
DROP TABLE practice_settings;
