package kb

import (
	"context"
	"errors"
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
	maxNodes = min(maxNodes, 500)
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
		type graphNode struct {
			id                                   uuid.UUID
			code, category, title, status, scope string
		}
		nodes := make(map[uuid.UUID]graphNode)
		ids := make([]uuid.UUID, 0, maxNodes)
		if center != uuid.Nil {
			rows, err := q.ListKBGraphNeighborhood(ctx, sqlcgen.ListKBGraphNeighborhoodParams{
				TenantID: tenant, CenterID: center, CategorySlug: category, ExcludeScopes: excluded,
				MaxDepth: 2, MaxNodes: int32(maxNodes),
			})
			if err != nil {
				return err
			}
			for _, row := range rows {
				nodes[row.RecordID] = graphNode{row.RecordID, row.RecordCode, row.CategorySlug, row.Title, row.Status, row.ScopeDomain}
				ids = append(ids, row.RecordID)
			}
		} else {
			rows, err := q.ListKBRecordsForGraph(ctx, sqlcgen.ListKBRecordsForGraphParams{
				TenantID: tenant, CategorySlug: category, ExcludeScopes: excluded, MaxNodes: int32(maxNodes),
			})
			if err != nil {
				return err
			}
			for _, row := range rows {
				nodes[row.RecordID] = graphNode{row.RecordID, row.RecordCode, row.CategorySlug, row.Title, row.Status, row.ScopeDomain}
				ids = append(ids, row.RecordID)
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
				RecordID: id.String(), RecordCode: node.code, CategorySlug: node.category,
				Title: node.title, Status: node.status, ScopeDomain: node.scope,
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

func (s *Service) withReadSnapshot(ctx context.Context, read func(pgx.Tx, *sqlcgen.Queries) error) error {
	return pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{
		IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly,
	}, func(tx pgx.Tx) error {
		return read(tx, sqlcgen.New(tx))
	})
}
