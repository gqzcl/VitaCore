package memory

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/insight"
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
	rows, err := s.pool.Query(ctx, `WITH night AS MATERIALIZED (
 SELECT d.focus,r.watermark_to AS cutoff FROM dream_days d JOIN dream_runs r USING(tenant_id,dream_run_id)
 WHERE d.tenant_id=$1 AND r.status IN ('staged','applied','partial_applied') AND r.watermark_to BETWEEN now()-interval '7 days' AND now()
 ORDER BY d.day DESC,r.started_at DESC LIMIT 1
 ), eligible AS NOT MATERIALIZED (
 SELECT episode_id,source_session_id,scope_domain,summary_text,occurred_at,importance_score,
 CASE thematic_scope WHEN 'impression' THEN 'impression' WHEN 'lesson' THEN 'lesson' ELSE 'memory' END AS kind
 FROM memory_episodes WHERE tenant_id=$1 AND scope_domain=ANY($2::text[])
 AND lifecycle_state='active' AND trust_state IN ('verified','corroborated')
 AND disclosure_channel='explicit' AND mention_policy='proactive_ok'
 AND occurred_at <= now()
 UNION ALL
 SELECT event_id,source_session_id,scope_domain,process_text,occurred_at,0::real,'event'
 FROM experience_events v WHERE tenant_id=$1 AND scope_domain=ANY($2::text[])
 AND mention_policy='proactive_ok' AND occurred_at BETWEEN now()-interval '7 days' AND now()
 AND NOT EXISTS (SELECT FROM memory_links l WHERE l.tenant_id=v.tenant_id AND l.to_id=v.event_id AND l.relation='derived_from')
 AND NOT EXISTS (SELECT FROM forgotten_sessions f WHERE f.tenant_id=v.tenant_id AND f.session_id=v.source_session_id)
 ), ranked AS (
 SELECT e.*,CASE WHEN night.focus ? e.episode_id::text THEN
 CASE WHEN night.focus->e.episode_id::text->>'digest'=encode(sha256(convert_to(e.summary_text,'UTF8')),'hex')
 THEN night.focus->e.episode_id::text->>'kind' ELSE '' END ELSE '' END AS focus,
 coalesce(e.occurred_at>=night.cutoff,false) AS fresh,CASE WHEN kind='impression' THEN 'impression' WHEN occurred_at>=now()-interval '7 days' THEN 'hot' ELSE 'warm' END AS tier,
 row_number() OVER (PARTITION BY scope_domain,summary_text ORDER BY occurred_at DESC,episode_id) AS duplicate_no
 FROM eligible e LEFT JOIN night ON true WHERE ((kind='impression' AND occurred_at>=now()-interval '90 days') OR occurred_at>=now()-interval '30 days') AND NOT EXISTS (
 SELECT FROM memory_links l JOIN eligible n ON n.episode_id=l.from_id WHERE l.tenant_id=$1 AND l.to_id=e.episode_id AND l.relation='corrects' AND e.scope_domain=n.scope_domain AND e.kind=n.kind)
 ), diverse AS (
 SELECT *, row_number() OVER (PARTITION BY tier, CASE WHEN source_session_id ~ '^codex:[a-zA-Z0-9_-]+:[a-zA-Z0-9_-]+$' THEN split_part(source_session_id,':',2) ELSE coalesce(nullif(source_session_id,''),episode_id::text) END
 ORDER BY occurred_at DESC,episode_id) AS same_session,
 ($3::text<>'' AND strpos(lower(summary_text),lower($3))>0) AS matches
 FROM ranked WHERE duplicate_no=1
 ), picks AS (
 SELECT *,row_number() OVER(PARTITION BY tier ORDER BY matches DESC, CASE WHEN tier='hot' THEN same_session END,
 CASE WHEN tier='hot' THEN fresh END DESC,
 CASE WHEN tier='hot' THEN CASE focus WHEN '' THEN 0 WHEN 'recent' THEN 1 ELSE 2 END END DESC, CASE WHEN tier='warm' THEN importance_score END DESC,occurred_at DESC,episode_id) AS pos FROM diverse)
 SELECT episode_id::text,scope_domain,kind,tier,summary_text,occurred_at,source_session_id,matches,focus FROM picks WHERE pos<=12 ORDER BY tier,pos`, tenant, scopes, strings.TrimSpace(topic))
	if err != nil {
		return out, err
	}
	defer rows.Close()
	var candidates []recentCandidate
	for rows.Next() {
		var m recentCandidate
		if err := rows.Scan(&m.ID, &m.Scope, &m.Kind, &m.Tier, &m.Summary, &m.Occurred, &m.session, &m.match, &m.Focus); err != nil {
			return out, err
		}
		m.Occurred = m.Occurred.Local()

		summary := compactSpace(names.render(m.Summary, m.Scope))
		m.Summary = summary
		candidates = append(candidates, m)
	}
	out = selectContinuity(candidates, seen)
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
	// Keep short, complete outcome/follow-up sentences even when a long
	// log follows them. Never splice two fragments into one assertion.
	var middle []string
	room := 112
	for _, line := range strings.Split(text, "。") {
		if !resultCue.MatchString(line) && !nextCue.MatchString(line) {
			continue
		}
		if strings.Contains(string(r[:112]), line) || strings.Contains(string(r[len(r)-124:]), line) {
			continue
		}
		cost := len([]rune(line)) + 1
		if cost <= room {
			middle = append(middle, line)
			room -= cost
		}
	}
	if len(middle) > 0 {
		return string(r[:112]) + "〔中略〕" + strings.Join(middle, "。") + "。〔中略〕" + string(r[len(r)-124:])
	}
	return string(r[:166]) + "〔中略〕" + string(r[len(r)-190:])
}

type recentCandidate struct {
	core.BriefMemory
	session string
	match   bool
	round   int
}

func selectContinuity(candidates []recentCandidate, seen map[string]bool) core.Continuity {
	var input []recentCandidate
	for _, m := range candidates {
		key := m.Scope + "\x00" + m.Summary
		if m.Kind == "impression" {
			key = "impression:" + key
		}
		if m.Summary == "" || seen[key] {
			continue
		}
		seen[key] = true
		input = append(input, m)
	}
	var out core.Continuity
	limits := map[string]int{"hot": 3, "warm": 1, "impression": 2}
	counts := map[string]int{}
	for i, m := range input {
		if m.Tier != "hot" || m.session == "" {
			continue
		}
		session := insight.SessionKey(m.session)
		input[i].round = counts[session]
		counts[session]++
	}
	slices.SortStableFunc(input, func(a, b recentCandidate) int {
		if a.Tier != b.Tier {
			return strings.Compare(a.Tier, b.Tier)
		}
		if a.match != b.match {
			if a.match {
				return -1
			}
			return 1
		}
		return a.round - b.round
	})
	var moments []insight.Moment
	for _, m := range input {
		if limits[m.Tier] == 0 {
			continue
		}
		limits[m.Tier]--
		if m.Kind != "impression" {
			stream, _ := QQStream(m.session)
			moments = append(moments, insight.Moment{Stream: stream, Source: insight.Source{ID: m.ID, Scope: m.Scope, Session: m.session, Text: m.Summary}, At: m.Occurred, Lesson: m.Kind == "lesson"})
		}
		if m.Tier == "hot" {
			m.Reviewed = m.Focus != ""
			switch {
			case m.Kind == "lesson":
				m.Focus = "经验"
			case m.Focus == "mood":
				m.Focus = "心境线索"
			case m.Focus == "change":
				m.Focus = "认知变化"
			case m.Focus == "follow_up" || (nextCue.MatchString(m.Summary) && !resultCue.MatchString(m.Summary)):
				m.Focus = "后续待核实"
			default:
				m.Focus = "近期进展"
			}
		} else {
			m.Focus = ""
		}
		m.Summary = briefSummary(m.Summary)
		if m.Kind == "impression" {
			out.Impressions = append(out.Impressions, m.BriefMemory)
		} else {
			out.Recent = append(out.Recent, m.BriefMemory)
		}
	}
	out.Timeline = insight.Thread(moments)
	return out
}
