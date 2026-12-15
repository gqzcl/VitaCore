package memory

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/store"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

type Node struct {
	Supports   int       `json:"supporting_events,omitempty"`
	Challenges int       `json:"challenging_events,omitempty"`
	ID         string    `json:"id"`
	Kind       string    `json:"kind"`
	Scope      string    `json:"scope"`
	Summary    string    `json:"summary"`
	OccurredAt time.Time `json:"occurred_at"`
	RecordedAt time.Time `json:"recorded_at"`
	Basis      string    `json:"time_basis,omitempty"`
}
type Link = core.MemoryLink

type Timeline struct {
	Archives []core.ArchiveRef `json:"archives,omitempty"`
	Nodes    []Node            `json:"nodes"`
	Links    []Link            `json:"links"`
}

// Keep links directional but support bounded traversal in either direction.
// Never expand a hidden node and filter the entire graph before traversing.
func (s *Service) Timeline(ctx context.Context, scopes []string, query, anchor string, limit int, admin bool, window *core.RecallWindow) (Timeline, error) {
	return s.ReadTimeline(ctx, scopes, query, anchor, limit, admin, window, false)
}

func (s *Service) ReadTimeline(ctx context.Context, scopes []string, query, anchor string, limit int, admin bool, window *core.RecallWindow, eventsOnly bool) (Timeline, error) {
	out := Timeline{Nodes: []Node{}, Links: []Link{}}
	if len(scopes) == 0 {
		return out, nil
	}
	if s.pool == nil {
		return out, errMemoryDB
	}
	if limit <= 0 || limit > 60 {
		limit = 30
	}
	query, _ = s.clean(strings.TrimSpace(query))
	if len(query) > 512 || !window.Valid() {
		return out, errors.New("invalid time window or query")
	}
	if anchor != "" {
		if _, err := uuid.Parse(anchor); err != nil {
			return out, err
		}
	}
	if window == nil {
		query, window = resolveRecallTime(query, core.RecallRequest{}, time.Now())
	}
	var lo, hi *time.Time
	if window != nil {
		lo, hi = &window.Start, &window.End
	}
	tenant := s.tenant("")
	names := readNames(ctx, s.pool, tenant)
	rows, err := s.pool.Query(ctx, `WITH RECURSIVE visible AS NOT MATERIALIZED (
 SELECT * FROM memory_chain_nodes WHERE tenant_id=$1 AND scope_domain=ANY($2::text[])
 AND (NOT $10::boolean OR kind='event')
 AND ($6 OR policy='proactive_ok' OR (length($3)>=2 AND (strpos(lower(summary),lower($3))>0 OR strpos(lower(summary),lower($9))>0))
 OR (kind='event' AND ($7::timestamptz IS NOT NULL OR $4<>'')))
 AND ($7::timestamptz IS NULL OR (occurred_at >= $7 AND occurred_at<$8))
 ), seeds AS (
 SELECT id,scope_domain FROM visible WHERE CASE WHEN $4<>'' THEN id=nullif($4,'')::uuid
 WHEN $3<>'' THEN (strpos(lower(summary),lower($3))>0 OR strpos(lower(summary),lower($9))>0) ELSE kind='event' END
 ORDER BY occurred_at DESC,id LIMIT $5
 ), walk(id,scope_domain,depth) AS (
 SELECT id,scope_domain,0 FROM seeds UNION
 SELECT v.id,v.scope_domain,w.depth+1 FROM walk w JOIN memory_links l ON l.tenant_id=$1 AND (l.from_id=w.id OR l.to_id=w.id)
 JOIN visible v ON v.id=CASE WHEN l.from_id=w.id THEN l.to_id ELSE l.from_id END AND v.scope_domain=w.scope_domain WHERE NOT $10 AND w.depth<2
 ), chosen AS (
 SELECT id,min(depth) depth FROM walk GROUP BY id
 ), result AS (
 SELECT v.*,c.depth FROM chosen c JOIN visible v USING(id) ORDER BY c.depth,v.occurred_at DESC,v.id LIMIT 100
 )
 SELECT r.id,r.kind,r.scope_domain,r.summary,r.occurred_at,r.recorded_at,coalesce(e.time_basis,''),coalesce((SELECT jsonb_agg(jsonb_build_object('from',l.from_id,'to',l.to_id,'relation',l.relation))
 FROM memory_links l JOIN result t ON t.id=l.to_id WHERE NOT $10 AND l.tenant_id=$1 AND l.from_id=r.id),'[]')
 FROM result r LEFT JOIN experience_events e ON e.tenant_id=$1 AND e.event_id=r.id ORDER BY r.occurred_at,r.id`, tenant, scopes, query, anchor, limit, admin, lo, hi, names.canonicalQuery(query, scopes), eventsOnly)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var n Node
		var id uuid.UUID
		var links []Link
		if err := rows.Scan(&id, &n.Kind, &n.Scope, &n.Summary, &n.OccurredAt, &n.RecordedAt, &n.Basis, &links); err != nil {
			return out, err
		}
		n.ID = id.String()
		n.Summary = names.render(n.Summary, n.Scope)
		out.Nodes = append(out.Nodes, n)
		out.Links = append(out.Links, links...)
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	// Count only evidence visible in this particular result, never hidden or out-of-window events.
	for i := range out.Nodes {
		n := &out.Nodes[i]
		if n.Kind != "lesson" {
			continue
		}
		for _, l := range out.Links {
			if l.To != n.ID {
				continue
			}
			switch l.Relation {
			case "supports":
				n.Supports++
			case "challenges":
				n.Challenges++
			}
		}
	}
	// Only an explicitly selected and visible anchor can suggest current reading.
	if anchor != "" && !eventsOnly && window == nil {
		for _, n := range out.Nodes {
			if n.ID != anchor {
				continue
			}
			topic := []rune(n.Summary)
			req := core.RecallRequest{TenantID: tenant, QueryText: string(topic[:min(160, len(topic))]), IncludeArchives: true}
			out.Archives, _, _ = s.archiveRefs(ctx, req, []string{n.Scope}, nil)
			break
		}
	}
	return out, nil
}

func (s *Service) LinkMemory(ctx context.Context, scopes []string, link Link) error {
	if s.pool == nil {
		return errMemoryDB
	}
	a, err := uuid.Parse(link.From)
	if err != nil {
		return err
	}
	b, err := uuid.Parse(link.To)
	if err != nil || a == b {
		return errors.New("two different IDs required")
	}
	switch link.Relation {
	case "derived_from", "related", "corrects", "reported_cause", "continues", "supports", "challenges":
	default:
		return errors.New("invalid relation")
	}
	tenant := s.tenant("")
	return store.WithTx(ctx, s.pool, func(tx pgx.Tx, _ *sqlcgen.Queries) error {
		if err := lockMemoryWrites(ctx, tx, tenant); err != nil {
			return err
		}
		var ok bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM memory_chain_nodes x JOIN memory_chain_nodes y USING(tenant_id,scope_domain)
 WHERE x.tenant_id=$1 AND x.id=$2 AND y.id=$3 AND x.scope_domain=ANY($4::text[])
 AND CASE WHEN $5='continues' THEN x.kind='event' AND y.kind='event' AND x.occurred_at>=y.occurred_at
 WHEN $5 IN ('supports','challenges') THEN x.kind='event' AND y.kind='lesson'
 ELSE true END)`, tenant, a, b, scopes, link.Relation).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return errors.New("both endpoints must be active in the same allowed scope with valid kinds and chronology")
		}
		if link.Relation == "continues" {
			// Equal timestamps are common for coarse dates. Reject cycles even on ties.
			var cycle bool
			if err := tx.QueryRow(ctx, `WITH RECURSIVE prior(id) AS (SELECT $2::uuid UNION SELECT l.to_id FROM prior p JOIN memory_links l ON l.tenant_id=$1 AND l.from_id=p.id AND l.relation='continues') SELECT EXISTS(SELECT FROM prior WHERE id=$3)`, tenant, b, a).Scan(&cycle); err != nil {
				return err
			}
			if cycle {
				return errors.New("continuation would create a cycle")
			}
		}
		_, err = tx.Exec(ctx, `INSERT INTO memory_links(tenant_id,from_id,to_id,relation) VALUES($1,$2,$3,$4) ON CONFLICT (tenant_id,from_id,to_id,relation) DO NOTHING`, tenant, a, b, link.Relation)
		return err
	})
}

func saveEvent(ctx context.Context, tx pgx.Tx, p jobPayload, body string, at time.Time, basis string) (uuid.UUID, error) {
	var id uuid.UUID
	if p.TurnIDs == nil {
		p.TurnIDs = []uuid.UUID{}
	}
	err := tx.QueryRow(ctx, `INSERT INTO experience_events(tenant_id,scope_domain,source_session_id,source_turn_ids,process_text,occurred_at,time_basis)
 VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT DO NOTHING RETURNING event_id`, p.TenantID, p.Scope, p.SessionID, p.TurnIDs, body, at, basis).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		err = tx.QueryRow(ctx, `SELECT event_id FROM experience_events WHERE tenant_id=$1 AND scope_domain=$2 AND source_session_id=$3 AND (source_turn_ids=$4 OR source_session_id LIKE 'codex:%:%') LIMIT 1`, p.TenantID, p.Scope, p.SessionID, p.TurnIDs).Scan(&id)
	}
	if err != nil {
		return id, err
	}
	if strings.HasPrefix(p.SessionID, "codex:") && strings.Count(p.SessionID, ":") == 2 {
		_, err = tx.Exec(ctx, `INSERT INTO memory_links(tenant_id,from_id,to_id,relation) SELECT tenant_id,episode_id,$4,'related' FROM memory_episodes WHERE tenant_id=$1 AND scope_domain=$2 AND source_session_id=$3 AND lifecycle_state='active' AND cardinality(source_turn_ids)=0 ON CONFLICT DO NOTHING`, p.TenantID, p.Scope, p.SessionID, id)
	}
	return id, err
}
