-- +goose Up
ALTER TABLE experience_events ADD COLUMN mention_policy text NOT NULL DEFAULT 'explicit_ask_only'
 CHECK (mention_policy IN ('proactive_ok','explicit_ask_only'));
CREATE OR REPLACE VIEW memory_chain_nodes AS
 SELECT tenant_id,event_id AS id,'event'::text AS kind,scope_domain,process_text AS summary,occurred_at,recorded_at,mention_policy AS policy
 FROM experience_events
 UNION ALL SELECT tenant_id,episode_id,CASE WHEN thematic_scope='lesson' THEN 'lesson' ELSE 'memory' END,
 scope_domain,summary_text,occurred_at,created_at,mention_policy::text FROM memory_episodes
 WHERE lifecycle_state IN ('active','deprioritised') AND trust_state IN ('verified','corroborated') AND disclosure_channel='explicit' AND mention_policy IN ('explicit_ask_only','proactive_ok')
 UNION ALL SELECT tenant_id,edge_id,'fact',scope_domain,fact_sentence,coalesce(lower(valid_period),created_at),created_at,mention_policy::text FROM kg_edges
 WHERE upper_inf(system_period) AND valid_period @> now() AND trust_state IN ('verified','corroborated') AND disclosure_channel='explicit' AND mention_policy IN ('explicit_ask_only','proactive_ok')
 UNION ALL SELECT tenant_id,rule_id,'rule',scope_domain,concat_ws(' · ',title,trigger_condition,guidance_body),created_at,created_at,'proactive_ok'
 FROM experience_rules WHERE trust_state IN ('verified','corroborated') AND superseded_by_id IS NULL AND rule_kind<>'graveyard';
-- +goose Down
CREATE OR REPLACE VIEW memory_chain_nodes AS
 SELECT tenant_id,event_id AS id,'event'::text AS kind,scope_domain,process_text AS summary,occurred_at,recorded_at,'explicit_ask_only'::text AS policy
 FROM experience_events
 UNION ALL SELECT tenant_id,episode_id,CASE WHEN thematic_scope='lesson' THEN 'lesson' ELSE 'memory' END,
 scope_domain,summary_text,occurred_at,created_at,mention_policy::text FROM memory_episodes
 WHERE lifecycle_state IN ('active','deprioritised') AND trust_state IN ('verified','corroborated') AND disclosure_channel='explicit' AND mention_policy IN ('explicit_ask_only','proactive_ok')
 UNION ALL SELECT tenant_id,edge_id,'fact',scope_domain,fact_sentence,coalesce(lower(valid_period),created_at),created_at,mention_policy::text FROM kg_edges
 WHERE upper_inf(system_period) AND valid_period @> now() AND trust_state IN ('verified','corroborated') AND disclosure_channel='explicit' AND mention_policy IN ('explicit_ask_only','proactive_ok')
 UNION ALL SELECT tenant_id,rule_id,'rule',scope_domain,concat_ws(' · ',title,trigger_condition,guidance_body),created_at,created_at,'proactive_ok'
 FROM experience_rules WHERE trust_state IN ('verified','corroborated') AND superseded_by_id IS NULL AND rule_kind<>'graveyard';
ALTER TABLE experience_events DROP COLUMN mention_policy;
