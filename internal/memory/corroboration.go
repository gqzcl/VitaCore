package memory

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vitacore/vitacore/internal/insight"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

func cleanProofTier(tier sqlcgen.SourceTrustTierEnum) bool {
	return tier != sqlcgen.SourceTrustTierEnumExternalToolUntrusted && tier != sqlcgen.SourceTrustTierEnumSystemRuntime
}

func corroborateFact(ctx context.Context, tx pgx.Tx, q *sqlcgen.Queries, edge sqlcgen.InsertKGEdgeParams) (uuid.UUID, error) {
	existing, err := q.FindCorroboratingEdge(ctx, sqlcgen.FindCorroboratingEdgeParams{
		TenantID: edge.TenantID, ScopeDomain: edge.ScopeDomain, SrcEntityID: edge.SrcEntityID,
		Predicate: edge.Predicate, DstEntityID: edge.DstEntityID, LiteralValue: edge.LiteralValue,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, nil
	}
	if err != nil {
		return uuid.Nil, err
	}
	// A truncated historical claim cannot corroborate a disjoint validity interval.
	var eligible, supported bool
	err = tx.QueryRow(ctx, `SELECT source_session_id <> ''
			AND source_trust_tier NOT IN ('external_tool_untrusted','system_runtime')
			AND valid_period && tstzrange($3, $4, '[)'),
		EXISTS (SELECT 1 FROM conversation_turns t
			WHERE t.tenant_id = $1 AND t.turn_id = ANY(e.source_turn_ids) AND t.session_id = $5)
		OR EXISTS (SELECT 1 FROM kg_edges proof WHERE proof.tenant_id = $1
			AND proof.superseded_by_edge_id = e.edge_id AND proof.source_session_id = $5
			AND proof.trust_state = 'candidate' AND NOT upper_inf(proof.system_period)
			AND proof.src_entity_id = e.src_entity_id AND proof.predicate = e.predicate
			AND proof.dst_entity_id IS NOT DISTINCT FROM e.dst_entity_id
			AND lower(proof.literal_value) IS NOT DISTINCT FROM lower(e.literal_value))
		FROM kg_edges e WHERE tenant_id = $1 AND edge_id = $2`,
		edge.TenantID, existing.EdgeID, edge.ValidFrom, edge.ValidTo, edge.SourceSessionID).Scan(&eligible, &supported)
	if err != nil || !eligible {
		return uuid.Nil, err
	}
	if existing.SourceSessionID == edge.SourceSessionID {
		return uuid.Nil, nil
	}
	if insight.SessionKey(existing.SourceSessionID) == insight.SessionKey(edge.SourceSessionID) {
		return existing.EdgeID, nil
	}
	if supported {
		return existing.EdgeID, nil
	}
	state := existing.TrustState
	if state == sqlcgen.TrustStateEnumCandidate && existing.ProofCount >= 1 {
		conflict := existing.ConflictFlag
		if existing.IsExclusive {
			overlaps, err := exclusiveOverlaps(ctx, q, edge.TenantID, edge.ScopeDomain, edge.SrcEntityID,
				edge.Predicate, existing.ValidPeriod.Lower, existing.ValidPeriod.Upper)
			if err != nil {
				return uuid.Nil, err
			}
			conflict = len(overlaps) > 0
			if conflict != existing.ConflictFlag {
				if _, err := tx.Exec(ctx, `UPDATE kg_edges SET conflict_flag = $3 WHERE tenant_id = $1 AND edge_id = $2`,
					edge.TenantID, existing.EdgeID, conflict); err != nil {
					return uuid.Nil, err
				}
			}
		}
		if !conflict {
			state = sqlcgen.TrustStateEnumCorroborated
		}
	}
	// Direct insights have no source turn. Preserve their session as a merged
	// candidate edge so subsequent reports from that session cannot add proof.
	var turnID uuid.UUID
	if len(edge.SourceTurnIds) > 0 {
		turnID = edge.SourceTurnIds[0]
	} else {
		edge.TrustState = sqlcgen.TrustStateEnumCandidate
		proofID, err := q.InsertKGEdge(ctx, edge)
		if err != nil {
			return uuid.Nil, err
		}
		if _, err := tx.Exec(ctx, `UPDATE kg_edges
			SET system_period = tstzrange(lower(system_period), clock_timestamp(), '[)'), superseded_by_edge_id = $3
			WHERE tenant_id = $1 AND edge_id = $2`, edge.TenantID, proofID, existing.EdgeID); err != nil {
			return uuid.Nil, err
		}
	}
	result, err := q.IncrementEdgeProof(ctx, sqlcgen.IncrementEdgeProofParams{
		TenantID: edge.TenantID, EdgeID: existing.EdgeID, NewTrustState: state, NewTurnID: turnID,
	})
	if err != nil {
		return uuid.Nil, err
	}
	// The generated update accepts one non-null UUID. Preserve every real
	// source turn and remove the placeholder used for a turnless insight.
	if turnID == uuid.Nil || len(edge.SourceTurnIds) > 1 {
		_, err = tx.Exec(ctx, `UPDATE kg_edges
			SET source_turn_ids = ARRAY(SELECT DISTINCT id FROM unnest(source_turn_ids || $3::uuid[]) AS evidence(id) WHERE id <> $4)
			WHERE tenant_id = $1 AND edge_id = $2`, edge.TenantID, existing.EdgeID, edge.SourceTurnIds, uuid.Nil)
	}
	return result.EdgeID, err
}
