package memory

import (
	"context"
	"strings"
	"time"

	"github.com/vitacore/vitacore/internal/core"
)

// Compute tiers at read time. Opening a session neither refreshes a memory nor
// copies a forgotten item into a second store. Impressions stay separate.
func (s *Service) continuity(ctx context.Context, tenant string, scopes []string, names Participants, topic string, facts []core.MemoryItem) (core.Continuity, error) {
	var out core.Continuity
	ctx, cancel := context.WithTimeout(ctx, 45*time.Millisecond)
	defer cancel()
	seen := make(map[string]bool)
	for _, f := range facts {
		seen[f.ScopeDomain+"\x00"+compactSpace(f.Content)] = true
	}
	rows, err := s.pool.Query(ctx, `WITH eligible AS NOT MATERIALIZED (
 SELECT episode_id,source_session_id,scope_domain,summary_text,occurred_at,importance_score,
 CASE thematic_scope WHEN 'impression' THEN 'impression' WHEN 'lesson' THEN 'lesson' ELSE 'memory' END AS kind
 FROM memory_episodes WHERE tenant_id=$1 AND scope_domain=ANY($2::text[])
 AND lifecycle_state='active' AND trust_state IN ('verified','corroborated')
 AND disclosure_channel='explicit' AND mention_policy='proactive_ok'
 AND occurred_at <= now()
 ), ranked AS (
 SELECT e.*,CASE WHEN kind='impression' THEN 'impression' WHEN occurred_at>=now()-interval '7 days' THEN 'hot' ELSE 'warm' END AS tier,
 row_number() OVER (PARTITION BY scope_domain,summary_text ORDER BY occurred_at DESC,episode_id) AS duplicate_no
 FROM eligible e WHERE ((kind='impression' AND occurred_at>=now()-interval '90 days') OR occurred_at>=now()-interval '30 days') AND NOT EXISTS (
 SELECT FROM memory_links l JOIN eligible n ON n.episode_id=l.from_id WHERE l.tenant_id=$1 AND l.to_id=e.episode_id AND l.relation='corrects' AND e.kind=n.kind)
 ), diverse AS (
 SELECT *, row_number() OVER (PARTITION BY tier, coalesce(nullif(source_session_id,''),episode_id::text)
 ORDER BY occurred_at DESC,episode_id) AS same_session,
 ($3::text<>'' AND strpos(lower(summary_text),lower($3))>0) AS matches
 FROM ranked WHERE duplicate_no=1
 ), picks AS (
 SELECT *,row_number() OVER(PARTITION BY tier ORDER BY matches DESC, CASE WHEN tier='hot' THEN same_session END, CASE WHEN tier='warm' THEN importance_score END DESC,occurred_at DESC,episode_id) AS pos FROM diverse)
 SELECT episode_id::text,scope_domain,kind,tier,summary_text,occurred_at FROM picks WHERE pos<=12 ORDER BY tier,pos`, tenant, scopes, strings.TrimSpace(topic))
	if err != nil {
		return out, err
	}
	defer rows.Close()
	limits := map[string]int{"hot": 3, "warm": 1, "impression": 2}
	for rows.Next() {
		var m core.BriefMemory
		if err := rows.Scan(&m.ID, &m.Scope, &m.Kind, &m.Tier, &m.Summary, &m.Occurred); err != nil {
			return out, err
		}
		m.Occurred = m.Occurred.Local()
		if limits[m.Tier] == 0 {
			continue
		}
		summary := compactSpace(names.render(m.Summary, m.Scope))
		key := m.Scope + "\x00" + summary
		if m.Kind == "impression" {
			key = "impression:" + key
		}
		if summary == "" || seen[key] {
			continue
		}
		seen[key] = true
		limits[m.Tier]--
		m.Summary = briefSummary(summary)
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

func compactSpace(text string) string { return strings.Join(strings.Fields(text), " ") }

// Preserve both the subject and the outcome. Never join fragments as a quote.
func briefSummary(text string) string {
	r := []rune(text)
	if len(r) <= 360 {
		return text
	}
	return string(r[:166]) + "〔中略〕" + string(r[len(r)-190:])
}
