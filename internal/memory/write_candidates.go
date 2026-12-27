package memory

import (
	"context"
	"strings"
	"time"

	"github.com/vitacore/vitacore/internal/insight"
)

// Post-commit, best effort only. Never expose text, silent material, or
// superseded lessons. Bound both the candidate set and time spent reading.
func (s *Service) lessonCandidates(ctx context.Context, tenant, scope, id, summary string, at time.Time) []string {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Millisecond)
	defer cancel()
	rows, err := s.pool.Query(ctx, `SELECT e.episode_id::text,e.summary_text,e.occurred_at
 FROM memory_episodes e WHERE e.tenant_id=$1 AND e.scope_domain=$2 AND e.episode_id<>$3::uuid
 AND e.thematic_scope='lesson' AND e.lifecycle_state='active' AND e.trust_state IN ('verified','corroborated')
 AND e.disclosure_channel='explicit' AND e.mention_policy='proactive_ok'
 AND NOT EXISTS (SELECT FROM memory_links l WHERE l.tenant_id=e.tenant_id AND l.to_id=e.episode_id AND l.relation='corrects')
 ORDER BY e.occurred_at DESC,e.episode_id LIMIT 24`, tenant, scope, id)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var old, body string
		var date time.Time
		if rows.Scan(&old, &body, &date) != nil {
			return nil
		}
		if similarLesson(summary, body, at, date) {
			ids = append(ids, old)
			if len(ids) == 3 {
				break
			}
		}
	}
	if rows.Err() != nil {
		return nil
	}
	return ids
}

func similarLesson(a, b string, at, bt time.Time) bool {
	if strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b)) {
		return true
	}
	return len(insight.Clusters([]insight.Moment{
		{Source: insight.Source{Text: a}, At: at}, {Source: insight.Source{Text: b}, At: bt},
	}, 2)) == 1
}
