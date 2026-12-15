package memory

import (
	"context"
	"strings"
	"time"

	"github.com/vitacore/vitacore/internal/core"
)

// Compute tiers at read time. Opening a session neither refreshes a memory nor
// copies a forgotten item into a second store. Impressions stay separate.
func (s *Service) continuity(ctx context.Context, tenant string, scopes []string, names Participants) (core.Continuity, error) {
	var out core.Continuity
	ctx, cancel := context.WithTimeout(ctx, 45*time.Millisecond)
	defer cancel()
	rows, err := s.pool.Query(ctx, `WITH eligible AS NOT MATERIALIZED (
 SELECT episode_id,scope_domain,summary_text,occurred_at,importance_score,
 CASE thematic_scope WHEN 'impression' THEN 'impression' WHEN 'lesson' THEN 'lesson' ELSE 'memory' END AS kind
 FROM memory_episodes WHERE tenant_id=$1 AND scope_domain=ANY($2::text[])
 AND lifecycle_state='active' AND trust_state IN ('verified','corroborated')
 AND disclosure_channel='explicit' AND mention_policy='proactive_ok'
 AND occurred_at <= now()
 ), ranked AS (
 SELECT e.*,CASE WHEN kind='impression' THEN 'impression' WHEN occurred_at>=now()-interval '7 days' THEN 'hot' ELSE 'warm' END AS tier,
 row_number() OVER (PARTITION BY scope_domain,summary_text ORDER BY occurred_at DESC,episode_id) AS duplicate_no
 FROM eligible e WHERE ((kind='impression' AND occurred_at>=now()-interval '90 days') OR occurred_at>=now()-interval '30 days') AND NOT EXISTS (
 SELECT FROM memory_links l JOIN eligible n ON n.episode_id=l.from_id WHERE l.tenant_id=$1 AND l.to_id=e.episode_id AND l.relation='corrects' AND e.scope_domain=n.scope_domain AND e.kind=n.kind)
 ), picks AS (
 SELECT *,row_number() OVER(PARTITION BY tier ORDER BY CASE WHEN tier='warm' THEN importance_score END DESC,occurred_at DESC,episode_id) AS pos FROM ranked WHERE duplicate_no=1)
 SELECT episode_id::text,scope_domain,kind,tier,summary_text,occurred_at FROM picks WHERE pos<=CASE tier WHEN 'hot' THEN 3 WHEN 'warm' THEN 1 ELSE 2 END ORDER BY tier,pos`, tenant, scopes)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var m core.BriefMemory
		if err := rows.Scan(&m.ID, &m.Scope, &m.Kind, &m.Tier, &m.Summary, &m.Occurred); err != nil {
			return out, err
		}
		m.Occurred = m.Occurred.Local()
		text := []rune(strings.Join(strings.Fields(names.render(m.Summary, m.Scope)), " "))
		if len(text) > 150 {
			text = append(text[:149], '…')
		}
		m.Summary = string(text)
		if m.Kind == "impression" {
			out.Impressions = append(out.Impressions, m)
		} else {
			out.Recent = append(out.Recent, m)
		}
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	out.Trials, err = readTrials(ctx, s.pool, tenant, scopes, "")
	return out, err
}
