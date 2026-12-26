package memory

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vitacore/vitacore/internal/core"
)

// The agent selects the detail of a method, never executable prompt text.
var methods = map[string][2]string{
	"continuity": {"重拾旧事时，沿时间线找上次停在哪里。", "确认是同一件事的延续时，用 link_memory 的 continues 从后一次经历连回前一次。时间相邻不足为据。"},
	"evidence":   {"复用经验时，留意这次的条件和结果，尤其是反例。", "有实际验证才把经历用 supports 或 challenges 连到经验。遇到反例先查适用条件，确认修正后再用 corrects。"},
	"curation":   {"有合适的空当，从整理提示挑一份档案复核，不打断眼前的事。", "用 memory_briefing 查主题，读正文和来源。只合并有增量的结论，按版本写回并复读。"},
}

func practice(key, level string, rev int) core.Practice {
	p := core.Practice{Habit: key, Intensity: level, Revision: rev}
	if m, ok := methods[key]; ok && (level == "brief" || level == "guided") {
		p.Prompt = m[0]
		if level == "guided" {
			p.Prompt += m[1]
		}
	}
	return p
}

func (s *Service) practices(ctx context.Context, tenant string) ([]core.Practice, error) {
	rows, err := s.pool.Query(ctx, `SELECT habit,intensity,revision FROM practice_settings WHERE tenant_id=$1 ORDER BY habit`, tenant)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []core.Practice
	for rows.Next() {
		var k, v string
		var rev int
		if err := rows.Scan(&k, &v, &rev); err != nil {
			return nil, err
		}
		out = append(out, practice(k, v, rev))
	}
	return out, rows.Err()
}

func (s *Service) SetPractice(ctx context.Context, key, level string, expected int) (core.Practice, error) {
	var rev int
	if s.pool == nil {
		return core.Practice{}, errMemoryDB
	}
	if _, ok := methods[key]; !ok || (level != "brief" && level != "guided" && level != "off") || expected < 0 {
		return core.Practice{}, errors.New("invalid habit, intensity or revision")
	}
	tenant := s.tenant("")
	var err error
	if expected == 0 {
		err = s.pool.QueryRow(ctx, `INSERT INTO practice_settings(tenant_id,habit,intensity) VALUES ($1,$2,$3) ON CONFLICT DO NOTHING RETURNING revision`, tenant, key, level).Scan(&rev)
	} else {
		err = s.pool.QueryRow(ctx, `UPDATE practice_settings SET intensity=$3,revision=revision+1,updated_at=now() WHERE tenant_id=$1 AND habit=$2 AND revision=$4 RETURNING revision`, tenant, key, level, expected).Scan(&rev)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return core.Practice{}, errors.New("habit changed; reread memory_briefing before editing")
	}
	if err != nil {
		return core.Practice{}, err
	}
	return practice(key, level, rev), nil
}

// Link only items which have already passed disclosure and budget checks.
func (r *PGTRetriever) attachPracticeLinks(ctx context.Context, req core.RecallRequest, p *core.RecallPacket) {
	if req.Automatic || req.AccessTrack != "mcp" || req.TimeWindow != nil || req.AsOfTime != nil || req.QueryText == "" {
		return
	}
	if d, ok := ctx.Deadline(); ok && time.Until(d) < 25*time.Millisecond {
		return
	}
	var targets []uuid.UUID
	for _, item := range p.ExplicitFacts {
		if item.Kind != "event" && item.Kind != "episode" && item.Kind != "fact" {
			continue
		}
		id, err := uuid.Parse(item.ID)
		if err != nil {
			continue
		}
		targets = append(targets, id)
	}
	if len(targets) < 2 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Millisecond)
	defer cancel()
	rows, err := r.pool.Query(ctx, `SELECT from_id::text,to_id::text,relation FROM memory_links WHERE tenant_id=$1 AND from_id=ANY($2::uuid[]) AND to_id=ANY($2::uuid[])
 AND relation IN ('continues','supports','challenges','derived_from','corrects','reported_cause')
 ORDER BY (relation='corrects') DESC,(relation='challenges') DESC,(relation='derived_from') ASC,
 created_at DESC,from_id,to_id LIMIT 4`, req.TenantID, targets)
	if err != nil {
		p.OmittedDiagnostics["practice_links_unavailable"] = 1
		return
	}
	defer rows.Close()
	for rows.Next() {
		var l core.MemoryLink
		if err := rows.Scan(&l.From, &l.To, &l.Relation); err != nil {
			p.OmittedDiagnostics["practice_links_unavailable"] = 1
			return
		}
		line := l.Reference(p.ExplicitFacts)
		if line == "" {
			continue
		}
		cost := core.EstimateTokens(line)
		if len(p.PracticeLinks) == 0 {
			cost += 3 * len(p.ExplicitFacts)
		}
		if p.IncludedTokens+cost > recallBudget(req.BudgetTokens) {
			break
		}
		p.PracticeLinks = append(p.PracticeLinks, l)
		p.IncludedTokens += cost
	}
	if rows.Err() != nil {
		p.OmittedDiagnostics["practice_links_unavailable"] = 1
	}
}
