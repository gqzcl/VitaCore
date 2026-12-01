package dream

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

func promoteEdge(ctx context.Context, tx pgx.Tx, q *sqlcgen.Queries, tenant string, id uuid.UUID, change edgeChange, staged json.RawMessage) ([]rowSnapshot, error) {
	snapshot := rowSnapshot{Key: rowKey{Table: edgesTable, ID: id}}
	var conflict, exclusive bool
	var scope, predicate string
	var source uuid.UUID
	var from, to pgtype.Timestamptz
	var period pgtype.Range[pgtype.Timestamptz]
	err := tx.QueryRow(ctx, `SELECT conflict_flag, is_exclusive, scope_domain, src_entity_id, predicate,
		lower(valid_period), upper(valid_period), valid_period, to_jsonb(e) FROM kg_edges e
		WHERE tenant_id = $1 AND edge_id = $2 AND upper_inf(system_period) AND trust_state = 'candidate'
		FOR UPDATE`, tenant, id).Scan(&conflict, &exclusive, &scope, &source, &predicate, &from, &to, &period, &snapshot.Before)
	if err != nil {
		return nil, err
	}
	if conflict {
		return nil, fmt.Errorf("cannot promote an edge flagged as conflicting")
	}
	if !bytes.Equal(snapshot.Before, staged) {
		return nil, fmt.Errorf("target changed since staging")
	}
	if scope != change.Evidence.Scope {
		return nil, fmt.Errorf("edge and evidence scopes differ")
	}
	if err := checkEvidence(ctx, tx, tenant, change.Evidence); err != nil {
		return nil, err
	}
	var superseded []rowSnapshot
	var promotedAt pgtype.Timestamptz
	if exclusive {
		superseded, promotedAt, err = supersedeExclusiveEdges(ctx, tx, q, id, sqlcgen.FindActiveExclusiveEdgesParams{
			TenantID: tenant, ScopeDomain: scope, SrcEntityID: source, Predicate: predicate,
			NewValidFrom: from, NewValidTo: to,
		}, period)
		if err != nil {
			return nil, err
		}
	}
	// Exclusive edges start verified system time at promotion, after any
	// previous edge closed at the same instant.
	_, err = tx.Exec(ctx, `UPDATE kg_edges SET trust_state = 'verified',
		system_period = CASE WHEN $3::timestamptz IS NULL THEN system_period ELSE tstzrange($3, NULL, '[)') END
		WHERE tenant_id = $1 AND edge_id = $2`, tenant, id, promotedAt)
	if err != nil {
		return nil, err
	}
	snapshot.After, err = readRow(ctx, tx, tenant, snapshot.Key, false)
	return append(superseded, snapshot), err
}

func supersedeExclusiveEdges(ctx context.Context, tx pgx.Tx, q *sqlcgen.Queries, id uuid.UUID,
	params sqlcgen.FindActiveExclusiveEdgesParams, period pgtype.Range[pgtype.Timestamptz],
) ([]rowSnapshot, pgtype.Timestamptz, error) {
	var promotedAt pgtype.Timestamptz
	if period.LowerType == pgtype.Exclusive || period.UpperType == pgtype.Inclusive {
		return nil, promotedAt, fmt.Errorf("exclusive edge requires a half-open valid period")
	}
	overlaps, err := q.FindActiveExclusiveEdges(ctx, params)
	if err != nil {
		return nil, promotedAt, err
	}
	if err := tx.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&promotedAt); err != nil {
		return nil, promotedAt, err
	}
	tenant, from := params.TenantID, params.NewValidFrom

	snapshots := make([]rowSnapshot, 0, len(overlaps))
	for _, old := range overlaps {
		snap := rowSnapshot{Key: rowKey{Table: edgesTable, ID: old.EdgeID}}
		snap.Before, err = readRow(ctx, tx, tenant, snap.Key, true)
		if err != nil {
			return nil, promotedAt, err
		}
		switch {
		case from.Valid && old.ValidPeriod.LowerType == pgtype.Inclusive && old.ValidPeriod.Lower.Time.Before(from.Time):
			err = q.TruncateEdgeValidPeriod(ctx, sqlcgen.TruncateEdgeValidPeriodParams{
				TenantID: tenant, EdgeID: old.EdgeID, EndTs: from,
			})
		case from.Valid && (old.ValidPeriod.LowerType == pgtype.Unbounded || old.ValidPeriod.Lower.Time.Before(from.Time)):
			// Preserve nonstandard lower bounds on historical rows.
			_, err = tx.Exec(ctx, `UPDATE kg_edges
				SET valid_period = tstzrange(lower(valid_period), $3, CASE WHEN lower_inc(valid_period) THEN '[)' ELSE '()' END)
				WHERE tenant_id = $1 AND edge_id = $2`, tenant, old.EdgeID, from)
		default:
			_, err = tx.Exec(ctx, `UPDATE kg_edges
				SET system_period = tstzrange(lower(system_period), $3, '[)')
				WHERE tenant_id = $1 AND edge_id = $2 AND upper_inf(system_period)`, tenant, old.EdgeID, promotedAt)
		}
		if err != nil {
			return nil, promotedAt, err
		}
		if err := q.SetEdgeSupersededBy(ctx, sqlcgen.SetEdgeSupersededByParams{
			TenantID: tenant, EdgeID: old.EdgeID, SupersededByEdgeID: pgtype.UUID{Bytes: id, Valid: true},
		}); err != nil {
			return nil, promotedAt, err
		}
		snap.After, err = readRow(ctx, tx, tenant, snap.Key, false)
		if err != nil {
			return nil, promotedAt, err
		}
		snapshots = append(snapshots, snap)
	}
	return snapshots, promotedAt, nil
}
