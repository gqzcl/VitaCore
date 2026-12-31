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
	return s.forget(ctx, "", req)
}

func (s *Service) forget(ctx context.Context, expectedKind string, req core.ForgetRequest) (core.ForgetResult, error) {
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
   UNION ALL SELECT scope_domain,process_text,'episode' FROM experience_events WHERE tenant_id=$1 AND event_id=$2
			UNION ALL SELECT scope_domain, fact_sentence, 'fact' FROM kg_edges
			WHERE tenant_id = $1 AND edge_id = $2 LIMIT 1`, tenant, id).Scan(&scope, &claim, &kind)
		if err != nil {
			return core.ForgetResult{}, fmt.Errorf("resolve memory ID: %w", err)
		}
		if expectedKind != "" && expectedKind != kind {
			return core.ForgetResult{}, pgx.ErrNoRows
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
	names := readNames(ctx, s.pool, tenant)
	canonical := names.encode(claim)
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
		if err := removeEvents(ctx, tx, tenant, scope, "", claim, id); err != nil {
			return err
		}
		if canonical != claim {
			// Keep legacy claims effective on newly templated summaries.
			if id == uuid.Nil {
				literal := strings.NewReplacer("\\", "\\\\", "%", "\\%", "_", "\\_").Replace(canonical)
				n, err := q.ForgetEpisodesByClaim(ctx, sqlcgen.ForgetEpisodesByClaimParams{TenantID: tenant, ScopeDomain: scope, Column3: literal})
				if err != nil {
					return err
				}
				result.EpisodesForgotten += n
				n, err = q.RejectEdgesByClaim(ctx, sqlcgen.RejectEdgesByClaimParams{TenantID: tenant, ScopeDomain: scope, Column3: literal})
				if err != nil {
					return err
				}
				result.EdgesRejected += n
				if err := removeEvents(ctx, tx, tenant, scope, "", canonical, id); err != nil {
					return err
				}
			}
			alt := tombstone
			alt.CanonicalKeyHash = canonicalHash(canonical)
			alt.RejectedClaim = canonical
			if _, err := q.InsertTombstone(ctx, alt); err != nil {
				return err
			}
		}
		if err := invalidateReflections(ctx, tx, tenant, nil); err != nil {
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
		if _, err := tx.Exec(ctx, `UPDATE kb_write_proposals SET status='rejected',proposed_payload='{}'::jsonb,decided_at=now(),review_note='来源会话已遗忘'
    WHERE tenant_id=$1 AND proposer_actor='vitacore-capture' AND status='pending' AND proposed_payload->'metadata'->>'capture_session'=$2`, tenant, session); err != nil {
			return err
		}
		if err := removeEvents(ctx, tx, tenant, "", session, "", uuid.Nil); err != nil {
			return err
		}
		if err := forgetSessionDerivations(ctx, tx, tenant, session, &result); err != nil {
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

func forgetSessionDerivations(ctx context.Context, tx pgx.Tx, tenant, session string, result *core.ForgetResult) error {
	var turnIDs, episodeIDs, edgeIDs []uuid.UUID
	err := tx.QueryRow(ctx, `WITH source AS (
		SELECT ARRAY(SELECT turn_id FROM conversation_turns WHERE tenant_id = $1 AND session_id = $2) AS turn_ids
	)
	SELECT turn_ids,
		ARRAY(SELECT episode_id FROM memory_episodes WHERE tenant_id = $1
			AND (source_session_id = $2 OR source_turn_ids && source.turn_ids)),
		ARRAY(SELECT edge_id FROM kg_edges WHERE tenant_id = $1
			AND (source_session_id = $2 OR source_turn_ids && source.turn_ids))
	FROM source`, tenant, session).Scan(&turnIDs, &episodeIDs, &edgeIDs)
	if err != nil {
		return fmt.Errorf("collect forgotten session lineage: %w", err)
	}

	rows, err := tx.Query(ctx, `DELETE FROM mental_models WHERE tenant_id = $1
		AND ($2 = ANY(evidence_session_ids) OR evidence_turn_ids && $3::uuid[] OR source_edge_ids && $4::uuid[])
		RETURNING model_page_id`, tenant, session, turnIDs, edgeIDs)
	if err != nil {
		return fmt.Errorf("delete session-derived mental models: %w", err)
	}
	modelIDs, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return fmt.Errorf("collect deleted mental model IDs: %w", err)
	}
	result.ModelsDeleted = int64(len(modelIDs))
	if err := invalidateReflections(ctx, tx, tenant, append(episodeIDs, edgeIDs...)); err != nil {
		return err
	}

	rows, err = tx.Query(ctx, `UPDATE dream_proposals p
		SET codex_reason = '', evidence_quotes = '[]'::jsonb, before_state = NULL,
			after_state = '{"redacted":true,"reason":"session_forgotten"}'::jsonb,
			evidence_session_ids = '{}', evidence_turn_ids = '{}',
			decision = CASE WHEN p.decision = 'pending' THEN 'rejected' ELSE p.decision END
		FROM dream_runs r WHERE r.dream_run_id = p.dream_run_id AND r.tenant_id = $1
		AND ($2 = ANY(p.evidence_session_ids) OR p.evidence_turn_ids && $3::uuid[]
			OR (p.target_table = 'memory_episodes' AND p.target_id = ANY($4::uuid[]))
			OR (p.target_table = 'kg_edges' AND p.target_id = ANY($5::uuid[]))
			OR (p.target_table = 'mental_models' AND p.target_id = ANY($6::uuid[])))
		RETURNING p.dream_run_id`, tenant, session, turnIDs, episodeIDs, edgeIDs, modelIDs)
	if err != nil {
		return fmt.Errorf("redact session-derived dream proposals: %w", err)
	}
	runIDs, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return fmt.Errorf("collect redacted dream run IDs: %w", err)
	}
	result.DreamProposalsRedacted = int64(len(runIDs))
	if len(runIDs) == 0 {
		return nil
	}
	// Multiple proposals can reference the same run. ANY updates each run once.
	_, err = tx.Exec(ctx, `UPDATE dream_runs
		SET unified_diff_md = '[REDACTED: source session forgotten]',
			narrative_diary = CASE WHEN narrative_diary IS NOT NULL THEN '[REDACTED: source session forgotten]' ELSE NULL END,
			rollback_snapshot = NULL,
			status = CASE WHEN status = 'staged' THEN 'discarded' ELSE status END,
			decided_at = CASE WHEN status = 'staged' THEN COALESCE(decided_at, now()) ELSE decided_at END
		WHERE tenant_id = $1 AND dream_run_id = ANY($2::uuid[])`, tenant, runIDs)
	if err != nil {
		return fmt.Errorf("sanitize session-derived dream runs: %w", err)
	}
	return nil
}

func removeEvents(ctx context.Context, tx pgx.Tx, tenant, scope, session, claim string, id uuid.UUID) error {
	_, err := tx.Exec(ctx, `WITH removed AS (DELETE FROM experience_events WHERE tenant_id=$1 AND
 (($3<>'' AND source_session_id=$3) OR (scope_domain=$2 AND (event_id=$5 OR ($5='00000000-0000-0000-0000-000000000000'::uuid AND $4<>'' AND strpos(lower(process_text),lower($4))>0)))) RETURNING event_id)
 DELETE FROM memory_links WHERE tenant_id=$1 AND (from_id IN (SELECT event_id FROM removed) OR to_id IN (SELECT event_id FROM removed) OR from_id=$5 OR to_id=$5)`, tenant, scope, session, claim, id)
	return err
}
