package memory

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/store"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

func (s *Service) Forget(ctx context.Context, req core.ForgetRequest) (core.ForgetResult, error) {
	if s.pool == nil {
		return core.ForgetResult{}, errors.New("memory database is unavailable")
	}
	tenant := s.tenant(req.TenantID)
	reason, _ := s.Defense.clean(req.Reason)
	if reason == "" {
		reason = "forgotten"
	}
	if req.SessionID != "" {
		return s.forgetSession(ctx, tenant, req.SessionID, reason)
	}

	scope, kind := scopeDomain(req.ScopeDomain), "fact"
	claim, _ := s.Defense.clean(req.Claim)
	claim = strings.TrimSpace(claim)
	var id uuid.UUID
	if req.MemoryID != "" {
		var err error
		id, err = uuid.Parse(req.MemoryID)
		if err != nil || id == uuid.Nil {
			return core.ForgetResult{}, errors.New("invalid memory UUID")
		}
		err = s.pool.QueryRow(ctx, `SELECT scope_domain, summary_text, 'episode' FROM memory_episodes
			WHERE tenant_id = $1 AND episode_id = $2
			UNION ALL SELECT scope_domain, fact_sentence, 'fact' FROM kg_edges
			WHERE tenant_id = $1 AND edge_id = $2 LIMIT 1`, tenant, id).Scan(&scope, &claim, &kind)
		if err != nil {
			return core.ForgetResult{}, fmt.Errorf("resolve memory ID: %w", err)
		}
		claim, _ = s.Defense.clean(claim)
		claim = strings.TrimSpace(claim)
		if req.ScopeDomain != "" && scopeDomain(req.ScopeDomain) != scope {
			return core.ForgetResult{}, errors.New("memory is outside the requested scope")
		}
	}
	if claim == "" && id == uuid.Nil {
		return core.ForgetResult{}, errors.New("a session ID, memory ID or claim is required")
	}
	vector := s.embed(ctx, claim)
	tombstone := sqlcgen.InsertTombstoneParams{
		TenantID: tenant, ScopeDomain: scope, TargetKind: kind, CanonicalKeyHash: canonicalHash(claim),
		RejectedClaim: claim, Reason: reason, Embedding: vector,
	}
	if vector != nil {
		tombstone.EmbeddingModel = optionalText(embeddingSpace(s.embedder))
		tombstone.EmbeddingDim = pgtype.Int2{Int16: embeddingDim, Valid: true}
	}

	var result core.ForgetResult
	err := store.WithTx(ctx, s.pool, func(tx pgx.Tx, q *sqlcgen.Queries) error {
		if err := lockMemoryWrites(ctx, tx, tenant); err != nil {
			return err
		}
		var err error
		switch {
		case id == uuid.Nil:
			// The generated queries surround a LIKE expression with wildcards.
			literal := strings.NewReplacer("\\", "\\\\", "%", "\\%", "_", "\\_").Replace(claim)
			result.EpisodesForgotten, err = q.ForgetEpisodesByClaim(ctx, sqlcgen.ForgetEpisodesByClaimParams{TenantID: tenant, ScopeDomain: scope, Column3: literal})
			if err == nil {
				result.EdgesRejected, err = q.RejectEdgesByClaim(ctx, sqlcgen.RejectEdgesByClaimParams{TenantID: tenant, ScopeDomain: scope, Column3: literal})
			}
		case kind == "episode":
			result.EpisodesForgotten, err = q.ForgetEpisodeByID(ctx, sqlcgen.ForgetEpisodeByIDParams{TenantID: tenant, EpisodeID: id})
		default:
			result.EdgesRejected, err = q.RejectEdgeByID(ctx, sqlcgen.RejectEdgeByIDParams{TenantID: tenant, EdgeID: id})
		}
		if err != nil {
			return err
		}
		tombstoneID, err := q.InsertTombstone(ctx, tombstone)
		if err == nil {
			result.TombstoneID = tombstoneID.String()
		}
		return err
	})
	if err != nil {
		return core.ForgetResult{}, err
	}
	return result, nil
}

func (s *Service) forgetSession(ctx context.Context, tenant, session, reason string) (core.ForgetResult, error) {
	var result core.ForgetResult
	err := store.WithTx(ctx, s.pool, func(tx pgx.Tx, q *sqlcgen.Queries) error {
		if err := lockMemoryWrites(ctx, tx, tenant); err != nil {
			return err
		}
		if err := q.InsertForgottenSession(ctx, sqlcgen.InsertForgottenSessionParams{TenantID: tenant, SessionID: session, Reason: reason}); err != nil {
			return err
		}
		var err error
		result.EpisodesForgotten, err = q.ForgetEpisodesBySession(ctx, sqlcgen.ForgetEpisodesBySessionParams{TenantID: tenant, SourceSessionID: session})
		if err != nil {
			return err
		}
		result.EdgesRejected, err = q.RejectEdgesBySession(ctx, sqlcgen.RejectEdgesBySessionParams{TenantID: tenant, SourceSessionID: session})
		if err != nil {
			return err
		}
		// Corroborated edges can also derive from turns or merged insights
		// whose session differs from the edge's original source session.
		tag, err := tx.Exec(ctx, `UPDATE kg_edges e SET trust_state = 'rejected'
			WHERE e.tenant_id = $1 AND e.trust_state <> 'rejected'
			AND (EXISTS (SELECT 1 FROM conversation_turns t WHERE t.tenant_id = $1
				AND t.session_id = $2 AND t.turn_id = ANY(e.source_turn_ids))
			OR EXISTS (SELECT 1 FROM kg_edges proof WHERE proof.tenant_id = $1
				AND proof.source_session_id = $2 AND proof.superseded_by_edge_id = e.edge_id
				AND proof.trust_state = 'rejected' AND NOT upper_inf(proof.system_period)
				AND proof.src_entity_id = e.src_entity_id AND proof.predicate = e.predicate
				AND proof.dst_entity_id IS NOT DISTINCT FROM e.dst_entity_id
				AND lower(proof.literal_value) IS NOT DISTINCT FROM lower(e.literal_value)))`, tenant, session)
		if err != nil {
			return err
		}
		result.EdgesRejected += tag.RowsAffected()
		result.RulesQuarantined, err = q.QuarantineRulesBySession(ctx, sqlcgen.QuarantineRulesBySessionParams{TenantID: tenant, Column2: session})
		if err != nil {
			return err
		}
		result.JobsCancelled, err = q.CancelJobsBySession(ctx, sqlcgen.CancelJobsBySessionParams{TenantID: tenant, SessionID: session})
		if err != nil {
			return err
		}
		result.TurnsErased, err = q.EraseTurnsBySession(ctx, sqlcgen.EraseTurnsBySessionParams{TenantID: tenant, SessionID: session})
		return err
	})
	if err != nil {
		return core.ForgetResult{}, err
	}
	result.SessionForgotten = true
	return result, nil
}
