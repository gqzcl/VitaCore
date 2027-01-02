package memory

import (
	"cmp"
	"context"
	"errors"
	"slices"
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

type TimelineCursor struct {
	OccurredAt time.Time `json:"occurred_at"`
	ID         string    `json:"id"`
}

func ValidTimelineKinds(kinds string) bool {
	if kinds == "" {
		return true
	}
	for _, k := range strings.Split(kinds, ",") {
		switch k {
		case "event", "memory", "lesson", "fact", "rule":
		default:
			return false
		}
	}
	return true
}

type AdminTimelineFilter struct {
	Scopes []string
	Query  string
	Anchor string
	Kind   string // "", "event", "memory", "lesson", "fact", "rule"
	Order  string // "desc" (default) or "asc"
	Limit  int    // default 20, clamped 1..50
	Cursor *TimelineCursor
}

type AdminTimelinePage struct {
	Nodes      []Node          `json:"nodes"`
	Links      []Link          `json:"links"`
	Total      int             `json:"total"`
	HasMore    bool            `json:"has_more"`
	NextCursor *TimelineCursor `json:"next_cursor,omitempty"`
	Order      string          `json:"order"`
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
 SELECT id FROM visible WHERE CASE WHEN $4<>'' THEN id=nullif($4,'')::uuid
 WHEN $3<>'' THEN (strpos(lower(summary),lower($3))>0 OR strpos(lower(summary),lower($9))>0) ELSE kind='event' END
 ORDER BY occurred_at DESC,id LIMIT $5
 ), walk(id,depth) AS (
 SELECT id,0 FROM seeds UNION
 SELECT v.id,w.depth+1 FROM walk w JOIN memory_links l ON l.tenant_id=$1 AND (l.from_id=w.id OR l.to_id=w.id)
 JOIN visible v ON v.id=CASE WHEN l.from_id=w.id THEN l.to_id ELSE l.from_id END WHERE NOT $10 AND w.depth<2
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

func (s *Service) ReadAdminTimeline(ctx context.Context, filter AdminTimelineFilter) (AdminTimelinePage, error) {
	order := strings.ToLower(strings.TrimSpace(filter.Order))
	if order == "" {
		order = "desc"
	}
	if order != "desc" && order != "asc" {
		return AdminTimelinePage{}, errors.New("order must be desc or asc")
	}
	kind := strings.ToLower(strings.TrimSpace(filter.Kind))
	if !ValidTimelineKinds(kind) {
		return AdminTimelinePage{}, errors.New("invalid timeline kind")
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > 50 {
		limit = 50
	}
	out := AdminTimelinePage{Nodes: []Node{}, Links: []Link{}, Order: order}
	if len(filter.Scopes) == 0 {
		return out, nil
	}
	if s.pool == nil {
		return out, errMemoryDB
	}
	anchor := strings.TrimSpace(filter.Anchor)
	if anchor != "" {
		if _, err := uuid.Parse(anchor); err != nil {
			return out, errors.New("invalid anchor_id")
		}
		tl, err := s.ReadTimeline(ctx, filter.Scopes, "", anchor, 30, true, nil, false)
		if err != nil {
			return out, err
		}
		if order == "desc" {
			slices.SortFunc(tl.Nodes, func(a, b Node) int {
				if c := b.OccurredAt.Compare(a.OccurredAt); c != 0 {
					return c
				}
				return cmp.Compare(b.ID, a.ID)
			})
		}
		out.Nodes = tl.Nodes
		out.Links = tl.Links
		out.Total = len(tl.Nodes)
		return out, nil
	}

	query, _ := s.clean(strings.TrimSpace(filter.Query))
	if len(query) > 512 {
		return out, errors.New("invalid query")
	}
	var cursorAt time.Time
	var cursorID uuid.UUID
	hasCursor := false
	if filter.Cursor != nil {
		if filter.Cursor.OccurredAt.IsZero() {
			return out, errors.New("invalid cursor")
		}
		parsedID, err := uuid.Parse(strings.TrimSpace(filter.Cursor.ID))
		if err != nil {
			return out, errors.New("invalid cursor")
		}
		cursorAt = filter.Cursor.OccurredAt
		cursorID = parsedID
		hasCursor = true
	}

	query, window := resolveRecallTime(query, core.RecallRequest{}, time.Now())
	if !window.Valid() {
		return out, errors.New("invalid time window or query")
	}
	var lo, hi *time.Time
	if window != nil {
		lo, hi = &window.Start, &window.End
	}
	tenant := s.tenant("")

	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead})
	if err != nil {
		return out, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	names, err := ReadParticipants(ctx, sqlcgen.New(tx), tenant)
	if err != nil {
		return out, err
	}
	canonQuery := names.canonicalQuery(query, filter.Scopes)

	if err := tx.QueryRow(ctx, `SELECT count(*) FROM memory_chain_nodes n
		WHERE n.tenant_id = $1
			AND n.scope_domain = ANY($2::text[])
			AND ($3 = '' OR n.kind = ANY(string_to_array($3, ',')))
			AND ($4 = '' OR strpos(lower(n.summary), lower($4)) > 0 OR strpos(lower(n.summary), lower($5)) > 0)
			AND ($6::timestamptz IS NULL OR (n.occurred_at >= $6 AND n.occurred_at < $7))`,
		tenant, filter.Scopes, kind, query, canonQuery, lo, hi,
	).Scan(&out.Total); err != nil {
		return out, err
	}

	var rows pgx.Rows
	switch {
	case order == "desc" && hasCursor:
		rows, err = tx.Query(ctx, `SELECT n.id, n.kind, n.scope_domain, n.summary, n.occurred_at, n.recorded_at, coalesce(e.time_basis, '')
			FROM memory_chain_nodes n
			LEFT JOIN experience_events e ON e.tenant_id = $1 AND e.event_id = n.id
			WHERE n.tenant_id = $1
				AND n.scope_domain = ANY($2::text[])
				AND ($3 = '' OR n.kind = ANY(string_to_array($3, ',')))
				AND ($4 = '' OR strpos(lower(n.summary), lower($4)) > 0 OR strpos(lower(n.summary), lower($5)) > 0)
				AND ($6::timestamptz IS NULL OR (n.occurred_at >= $6 AND n.occurred_at < $7))
				AND (n.occurred_at, n.id) < ($8, $9::uuid)
			ORDER BY n.occurred_at DESC, n.id DESC
			LIMIT $10`,
			tenant, filter.Scopes, kind, query, canonQuery, lo, hi, cursorAt, cursorID, limit+1,
		)
	case order == "desc" && !hasCursor:
		rows, err = tx.Query(ctx, `SELECT n.id, n.kind, n.scope_domain, n.summary, n.occurred_at, n.recorded_at, coalesce(e.time_basis, '')
			FROM memory_chain_nodes n
			LEFT JOIN experience_events e ON e.tenant_id = $1 AND e.event_id = n.id
			WHERE n.tenant_id = $1
				AND n.scope_domain = ANY($2::text[])
				AND ($3 = '' OR n.kind = ANY(string_to_array($3, ',')))
				AND ($4 = '' OR strpos(lower(n.summary), lower($4)) > 0 OR strpos(lower(n.summary), lower($5)) > 0)
				AND ($6::timestamptz IS NULL OR (n.occurred_at >= $6 AND n.occurred_at < $7))
			ORDER BY n.occurred_at DESC, n.id DESC
			LIMIT $8`,
			tenant, filter.Scopes, kind, query, canonQuery, lo, hi, limit+1,
		)
	case order == "asc" && hasCursor:
		rows, err = tx.Query(ctx, `SELECT n.id, n.kind, n.scope_domain, n.summary, n.occurred_at, n.recorded_at, coalesce(e.time_basis, '')
			FROM memory_chain_nodes n
			LEFT JOIN experience_events e ON e.tenant_id = $1 AND e.event_id = n.id
			WHERE n.tenant_id = $1
				AND n.scope_domain = ANY($2::text[])
				AND ($3 = '' OR n.kind = ANY(string_to_array($3, ',')))
				AND ($4 = '' OR strpos(lower(n.summary), lower($4)) > 0 OR strpos(lower(n.summary), lower($5)) > 0)
				AND ($6::timestamptz IS NULL OR (n.occurred_at >= $6 AND n.occurred_at < $7))
				AND (n.occurred_at, n.id) > ($8, $9::uuid)
			ORDER BY n.occurred_at ASC, n.id ASC
			LIMIT $10`,
			tenant, filter.Scopes, kind, query, canonQuery, lo, hi, cursorAt, cursorID, limit+1,
		)
	default:
		rows, err = tx.Query(ctx, `SELECT n.id, n.kind, n.scope_domain, n.summary, n.occurred_at, n.recorded_at, coalesce(e.time_basis, '')
			FROM memory_chain_nodes n
			LEFT JOIN experience_events e ON e.tenant_id = $1 AND e.event_id = n.id
			WHERE n.tenant_id = $1
				AND n.scope_domain = ANY($2::text[])
				AND ($3 = '' OR n.kind = ANY(string_to_array($3, ',')))
				AND ($4 = '' OR strpos(lower(n.summary), lower($4)) > 0 OR strpos(lower(n.summary), lower($5)) > 0)
				AND ($6::timestamptz IS NULL OR (n.occurred_at >= $6 AND n.occurred_at < $7))
			ORDER BY n.occurred_at ASC, n.id ASC
			LIMIT $8`,
			tenant, filter.Scopes, kind, query, canonQuery, lo, hi, limit+1,
		)
	}
	if err != nil {
		return out, err
	}
	defer rows.Close()

	ids := make([]uuid.UUID, 0, limit+1)
	for rows.Next() {
		var n Node
		var id uuid.UUID
		if err := rows.Scan(&id, &n.Kind, &n.Scope, &n.Summary, &n.OccurredAt, &n.RecordedAt, &n.Basis); err != nil {
			return out, err
		}
		n.ID = id.String()
		n.Summary = names.render(n.Summary, n.Scope)
		out.Nodes = append(out.Nodes, n)
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	rows.Close()

	if len(out.Nodes) > limit {
		out.HasMore = true
		out.Nodes = out.Nodes[:limit]
		ids = ids[:limit]
		last := out.Nodes[limit-1]
		out.NextCursor = &TimelineCursor{OccurredAt: last.OccurredAt, ID: last.ID}
	}

	if len(ids) > 0 {
		lrows, err := tx.Query(ctx, `SELECT l.from_id, l.to_id, l.relation
			FROM memory_links l
			JOIN memory_chain_nodes nf ON nf.tenant_id = $1 AND nf.id = l.from_id AND nf.scope_domain = ANY($2::text[])
			JOIN memory_chain_nodes nt ON nt.tenant_id = $1 AND nt.id = l.to_id AND nt.scope_domain = ANY($2::text[])
			WHERE l.tenant_id = $1
				AND (l.from_id = ANY($3::uuid[]) OR l.to_id = ANY($3::uuid[]))
			ORDER BY l.created_at DESC, l.from_id, l.to_id, l.relation`,
			tenant, filter.Scopes, ids,
		)
		if err != nil {
			return out, err
		}
		defer lrows.Close()
		for lrows.Next() {
			var fromID, toID uuid.UUID
			var rel string
			if err := lrows.Scan(&fromID, &toID, &rel); err != nil {
				return out, err
			}
			out.Links = append(out.Links, Link{From: fromID.String(), To: toID.String(), Relation: rel})
		}
		if err := lrows.Err(); err != nil {
			return out, err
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
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM memory_chain_nodes x JOIN memory_chain_nodes y USING(tenant_id)
 WHERE x.tenant_id=$1 AND x.id=$2 AND y.id=$3 AND x.scope_domain=ANY($4::text[]) AND y.scope_domain=ANY($4::text[])
 AND CASE WHEN $5='continues' THEN x.kind='event' AND y.kind='event' AND x.occurred_at>=y.occurred_at
 WHEN $5 IN ('supports','challenges') THEN x.kind='event' AND y.kind='lesson'
 ELSE true END)`, tenant, a, b, scopes, link.Relation).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return errors.New("both endpoints must be active in the selected tags with valid kinds and chronology")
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

func saveEvent(ctx context.Context, tx pgx.Tx, p jobPayload, body string, at time.Time, basis, policy string) (uuid.UUID, error) {
	var id uuid.UUID
	if p.TurnIDs == nil {
		p.TurnIDs = []uuid.UUID{}
	}
	err := tx.QueryRow(ctx, `INSERT INTO experience_events(tenant_id,scope_domain,source_session_id,source_turn_ids,process_text,occurred_at,time_basis,mention_policy)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT DO NOTHING RETURNING event_id`, p.TenantID, p.Scope, p.SessionID, p.TurnIDs, body, at, basis, policy).Scan(&id)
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
