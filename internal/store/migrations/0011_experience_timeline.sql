-- +goose Up
CREATE TABLE experience_events (
 event_id uuid PRIMARY KEY DEFAULT uuidv7(),
 tenant_id text NOT NULL, scope_domain text NOT NULL,
 source_session_id text NOT NULL, source_turn_ids uuid[] NOT NULL,
 process_text text NOT NULL CHECK (btrim(process_text)<>''),
 occurred_at timestamptz NOT NULL, recorded_at timestamptz NOT NULL DEFAULT now(),
 time_basis text NOT NULL CHECK(time_basis IN ('recorded','period','explicit'))
);
CREATE UNIQUE INDEX experience_source_key ON experience_events(tenant_id,source_turn_ids) WHERE cardinality(source_turn_ids)>0;
CREATE UNIQUE INDEX experience_round_key ON experience_events(tenant_id,scope_domain,source_session_id) WHERE source_session_id LIKE 'codex:%:%';
CREATE INDEX experience_timeline_idx ON experience_events(tenant_id,scope_domain,occurred_at DESC);
CREATE INDEX experience_session_idx ON experience_events(tenant_id,source_session_id);
CREATE TABLE memory_links (
 tenant_id text NOT NULL, from_id uuid NOT NULL, to_id uuid NOT NULL,
 relation text NOT NULL CHECK (relation IN ('derived_from','related','corrects','reported_cause')),
 created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(tenant_id,from_id,to_id,relation), CHECK(from_id<>to_id)
);
CREATE INDEX memory_links_reverse ON memory_links(tenant_id,to_id);
CREATE VIEW memory_chain_nodes AS
 SELECT tenant_id,event_id AS id,'event'::text AS kind,scope_domain,process_text AS summary,occurred_at,recorded_at,'explicit_ask_only'::text AS policy
 FROM experience_events
 UNION ALL SELECT tenant_id,episode_id,CASE WHEN thematic_scope='lesson' THEN 'lesson' ELSE 'memory' END,
 scope_domain,summary_text,occurred_at,created_at,mention_policy::text FROM memory_episodes
 WHERE lifecycle_state IN ('active','deprioritised') AND trust_state IN ('verified','corroborated') AND disclosure_channel='explicit' AND mention_policy IN ('explicit_ask_only','proactive_ok')
 UNION ALL SELECT tenant_id,edge_id,'fact',scope_domain,fact_sentence,coalesce(lower(valid_period),created_at),created_at,mention_policy::text FROM kg_edges
 WHERE upper_inf(system_period) AND valid_period @> now() AND trust_state IN ('verified','corroborated') AND disclosure_channel='explicit' AND mention_policy IN ('explicit_ask_only','proactive_ok')
 UNION ALL SELECT tenant_id,rule_id,'rule',scope_domain,concat_ws(' · ',title,trigger_condition,guidance_body),created_at,created_at,'proactive_ok'
 FROM experience_rules WHERE trust_state IN ('verified','corroborated') AND superseded_by_id IS NULL AND rule_kind<>'graveyard';
-- +goose Down
DROP VIEW memory_chain_nodes;
DROP TABLE memory_links;
DROP TABLE experience_events;
