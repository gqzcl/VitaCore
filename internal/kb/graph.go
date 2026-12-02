package kb

import (
	"context"
	"errors"
	"math"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

func (s *Service) GetLinkGraph(ctx context.Context, req core.KBGraphRequest) (core.KBGraphResult, error) {
	tenant := s.tenant(req.TenantID)
	result := core.KBGraphResult{TenantID: tenant, Nodes: []core.KBGraphNode{}, Edges: []core.KBGraphEdge{}}
	if req.ActiveMode == core.ModeIncognito {
		return result, nil
	}
	if s.pool == nil {
		return core.KBGraphResult{}, errDBUnavailable
	}

	category := strings.ToLower(strings.TrimSpace(req.CategorySlug))
	excluded := excludedKBScopes(req.ActiveMode, req.HasWorkTools)
	maxNodes := req.MaxNodes
	if maxNodes <= 0 {
		maxNodes = 100
	}
	maxNodes = min(maxNodes, math.MaxInt32)
	ref := strings.TrimSpace(req.CenterCode)

	err := s.withReadSnapshot(ctx, func(_ pgx.Tx, q *sqlcgen.Queries) error {
		var center uuid.UUID
		if ref != "" {
			row, err := resolveRecordReadOnly(ctx, q, tenant, ref)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			if slices.Contains(excluded, row.ScopeDomain) || category != "" && category != row.CategorySlug {
				return nil
			}
			center = row.RecordID
		}
		params := sqlcgen.ListKBRecordsForGraphParams{
			TenantID: tenant, CategorySlug: category, ExcludeScopes: excluded, MaxNodes: int32(maxNodes),
		}
		if center != uuid.Nil {
			// Apply the output limit after traversal. An older neighbor may
			// lie outside the most recently updated records in the category.
			params.MaxNodes = math.MaxInt32
		}
		rows, err := q.ListKBRecordsForGraph(ctx, params)
		if err != nil {
			return err
		}
		nodes := make(map[uuid.UUID]sqlcgen.ListKBRecordsForGraphRow, len(rows))
		ids := make([]uuid.UUID, 0, len(rows))
		for _, row := range rows {
			nodes[row.RecordID] = row
			if center == uuid.Nil {
				ids = append(ids, row.RecordID)
			}
		}
		if center != uuid.Nil {
			ids, err = graphNeighborhood(ctx, q, tenant, center, nodes, maxNodes)
			if err != nil {
				return err
			}
		}
		if len(ids) == 0 {
			return nil
		}
		included := make(map[uuid.UUID]bool, len(ids))
		for _, id := range ids {
			node := nodes[id]
			included[id] = true
			result.Nodes = append(result.Nodes, core.KBGraphNode{
				RecordID: id.String(), RecordCode: node.RecordCode, CategorySlug: node.CategorySlug,
				Title: node.Title, Status: node.Status, ScopeDomain: node.ScopeDomain,
			})
		}
		links, err := q.ListKBLinksForRecords(ctx, sqlcgen.ListKBLinksForRecordsParams{TenantID: tenant, Column2: ids})
		if err != nil {
			return err
		}
		for _, link := range links {
			if included[link.SrcRecordID] && included[link.DstRecordID] {
				result.Edges = append(result.Edges, core.KBGraphEdge{
					LinkID: link.LinkID.String(), SrcCode: link.SrcCode, DstCode: link.DstCode,
					RelationType: link.RelationType, Note: link.Note,
				})
			}
		}
		return nil
	})
	if err != nil {
		return core.KBGraphResult{}, err
	}
	return result, nil
}

func graphNeighborhood(ctx context.Context, q *sqlcgen.Queries, tenant string, center uuid.UUID, eligible map[uuid.UUID]sqlcgen.ListKBRecordsForGraphRow, limit int) ([]uuid.UUID, error) {
	if _, ok := eligible[center]; !ok {
		return nil, nil
	}
	ids := []uuid.UUID{center}
	seen := map[uuid.UUID]bool{center: true}
	frontier := ids
	for hop := 0; hop < 2 && len(frontier) > 0 && len(ids) < limit; hop++ {
		links, err := q.ListKBLinksForRecords(ctx, sqlcgen.ListKBLinksForRecordsParams{TenantID: tenant, Column2: frontier})
		if err != nil {
			return nil, err
		}
		start := len(ids)
		for _, link := range links {
			for _, id := range [...]uuid.UUID{link.SrcRecordID, link.DstRecordID} {
				if _, ok := eligible[id]; ok && !seen[id] {
					seen[id] = true
					ids = append(ids, id)
				}
			}
			if len(ids) >= limit {
				return ids[:limit], nil
			}
		}
		frontier = ids[start:]
	}
	return ids, nil
}

func (s *Service) withReadSnapshot(ctx context.Context, read func(pgx.Tx, *sqlcgen.Queries) error) error {
	return pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{
		IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly,
	}, func(tx pgx.Tx) error {
		return read(tx, sqlcgen.New(tx))
	})
}
