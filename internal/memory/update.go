package memory

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/pgvector/pgvector-go"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/store"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

func (s *Service) UpdateMemory(ctx context.Context, in core.MemoryUpdateInput) (core.MemoryUpdateResult, error) {
	return s.updateMemory(ctx, in, "", nil)
}

// UpdateFact restricts the administrator's edge endpoint to L1 targets.
func (s *Service) UpdateFact(ctx context.Context, in core.MemoryUpdateInput) (core.MemoryUpdateResult, error) {
	return s.updateMemory(ctx, in, "fact", nil)
}

func (s *Service) updateMemory(ctx context.Context, in core.MemoryUpdateInput, kind string, finish func(pgx.Tx, core.MemoryUpdateResult) error) (core.MemoryUpdateResult, error) {
	if s.pool == nil {
		return core.MemoryUpdateResult{}, errMemoryDB
	}
	id, err := uuid.Parse(strings.TrimSpace(in.MemoryID))
	if err != nil || id == uuid.Nil {
		return core.MemoryUpdateResult{}, errors.New("invalid memory UUID")
	}
	newContent, redacted := s.Defense.clean(in.NewContent)
	newContent = readNames(ctx, s.pool, s.tenant(in.TenantID)).encode(strings.TrimSpace(newContent))
	if !HasStandaloneContent(newContent) {
		return core.MemoryUpdateResult{}, errors.New("new_content requires a self-contained summary")
	}
	reason, _ := s.Defense.clean(in.Reason)
	reason = strings.TrimSpace(reason)
	objectVal, _ := s.Defense.clean(in.ObjectValue)
	objectVal = strings.TrimSpace(objectVal)
	objectType, _ := s.Defense.clean(in.ObjectEntityType)
	objectType = strings.TrimSpace(objectType)

	tier := trustedTier(in.TrustTier)
	if in.TrustTier != "" && string(in.TrustTier) != string(tier) {
		return core.MemoryUpdateResult{}, errors.New("unknown update trust tier")
	}
	if tier == sqlcgen.SourceTrustTierEnumExternalToolUntrusted || tier == sqlcgen.SourceTrustTierEnumSystemRuntime {
		return core.MemoryUpdateResult{}, errors.New("untrusted tool or runtime sources cannot directly update verified memories")
	}
	if in.DisclosureChannel != "" && in.DisclosureChannel != core.ChannelExplicit && in.DisclosureChannel != core.ChannelSubconscious {
		return core.MemoryUpdateResult{}, errors.New("disclosure_channel must be explicit or subconscious")
	}

	model := embeddingSpace(s.embedder)
	vector := s.embed(ctx, newContent)
	var objVector *pgvector.HalfVector
	if objectVal != "" {
		objName, _ := extractEntityAlias(objectVal)
		objVector = s.embed(ctx, objName)
	}

	tenant := s.tenant(in.TenantID)
	var result core.MemoryUpdateResult
	var expectedLiteral pgtype.Text
	var expectedDst pgtype.UUID
	apply := func(tx pgx.Tx, q *sqlcgen.Queries) error {
		if err := lockMemoryWrites(ctx, tx, tenant); err != nil {
			return err
		}

		// 1. Try updating an existing L2 episode in place.
		var epScope, epChannel, epState string
		var epImportance, epArousal float32
		err := tx.QueryRow(ctx, `SELECT scope_domain, disclosure_channel::text, importance_score, arousal_score, trust_state::text
			FROM memory_episodes
			WHERE tenant_id = $1 AND episode_id = $2 AND lifecycle_state <> 'forgotten'
			FOR UPDATE`, tenant, id).Scan(&epScope, &epChannel, &epImportance, &epArousal, &epState)
		if err == nil {
			if kind == "fact" {
				return pgx.ErrNoRows
			}
			if epState == "quarantined" && in.TrustTier != core.TrustUserExplicit {
				return errors.New("quarantined memory requires administrator review")
			}
			targetScope := epScope
			if strings.TrimSpace(in.ScopeDomain) != "" {
				targetScope = scopeDomain(in.ScopeDomain)
			}
			if err := checkAllowedScope(in.AllowedScopes, epScope, targetScope); err != nil {
				return err
			}
			blocked, tombstoneReason, err := checkTombstone(ctx, tx, q, tenant, targetScope, newContent, model, vector)
			if err != nil {
				return err
			}
			if blocked {
				result = core.MemoryUpdateResult{
					MemoryID:           id.String(),
					Kind:               "episode",
					TrustState:         "blocked",
					RedactedSecrets:    redacted,
					BlockedByTombstone: true,
					TombstoneReason:    tombstoneReason,
				}
				return nil
			}
			channel := epChannel
			if in.DisclosureChannel != "" {
				channel = string(disclosure(in.DisclosureChannel))
			}
			imp := epImportance
			if in.ImportanceScore != nil {
				imp = boundedScore(*in.ImportanceScore)
			}
			aro := epArousal
			if in.ArousalScore != nil {
				aro = boundedScore(*in.ArousalScore)
			}
			if _, err := tx.Exec(ctx, `UPDATE memory_episodes
				SET summary_text = $3,
					scope_domain = $4,
					disclosure_channel = $5::disclosure_channel_enum,
					importance_score = $6,
					arousal_score = $7,
					trust_state = 'verified',
					lifecycle_state = 'active',
					contradiction_cnt = contradiction_cnt + 1,
					last_accessed_at = now(),
					embedding_model = $8,
					embedding_dim = $9,
					embedding = $10
				WHERE tenant_id = $1 AND episode_id = $2`,
				tenant, id, newContent, targetScope, channel, imp, aro, model, embeddingDim, vector); err != nil {
				return fmt.Errorf("update episode: %w", err)
			}
			result = core.MemoryUpdateResult{
				MemoryID:        id.String(),
				Kind:            "episode",
				TrustState:      string(sqlcgen.TrustStateEnumVerified),
				RedactedSecrets: redacted,
			}
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}

		if kind == "episode" {
			return pgx.ErrNoRows
		}

		// 2. Otherwise look up an active L1 kg_edge and supersede it bitemporally.
		var oldEdge struct {
			EdgeID        uuid.UUID
			ScopeDomain   string
			SrcEntityID   uuid.UUID
			Predicate     string
			DstEntityID   pgtype.UUID
			LiteralValue  pgtype.Text
			IsExclusive   bool
			TrustState    sqlcgen.TrustStateEnum
			ValidPeriod   pgtype.Range[pgtype.Timestamptz]
			SystemPeriod  pgtype.Range[pgtype.Timestamptz]
			SourceSession string
			SourceTurnIDs []uuid.UUID
			Channel       sqlcgen.DisclosureChannelEnum
			MentionPolicy sqlcgen.MentionPolicyEnum
			Confidence    float32
		}
		err = tx.QueryRow(ctx, `SELECT edge_id, scope_domain, src_entity_id, predicate, dst_entity_id, literal_value,
				is_exclusive, trust_state, valid_period, system_period, source_session_id, source_turn_ids,
				disclosure_channel, mention_policy, confidence
			FROM kg_edges
			WHERE tenant_id = $1 AND edge_id = $2 AND upper_inf(system_period) AND superseded_by_edge_id IS NULL AND trust_state <> 'rejected'
			FOR UPDATE`, tenant, id).Scan(
			&oldEdge.EdgeID, &oldEdge.ScopeDomain, &oldEdge.SrcEntityID, &oldEdge.Predicate,
			&oldEdge.DstEntityID, &oldEdge.LiteralValue, &oldEdge.IsExclusive, &oldEdge.TrustState,
			&oldEdge.ValidPeriod, &oldEdge.SystemPeriod, &oldEdge.SourceSession, &oldEdge.SourceTurnIDs,
			&oldEdge.Channel, &oldEdge.MentionPolicy, &oldEdge.Confidence,
		)
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("memory ID not found or already superseded: %w", pgx.ErrNoRows)
		}
		if err != nil {
			return err
		}

		if oldEdge.TrustState == sqlcgen.TrustStateEnumQuarantined && in.TrustTier != core.TrustUserExplicit {
			return errors.New("quarantined memory requires administrator review")
		}
		targetScope := oldEdge.ScopeDomain
		if strings.TrimSpace(in.ScopeDomain) != "" {
			targetScope = scopeDomain(in.ScopeDomain)
		}
		if err := checkAllowedScope(in.AllowedScopes, oldEdge.ScopeDomain, targetScope); err != nil {
			return err
		}

		blocked, tombstoneReason, err := checkTombstone(ctx, tx, q, tenant, targetScope, newContent, model, vector)
		if err != nil {
			return err
		}
		if !blocked && objectVal != "" {
			var srcName string
			if err := tx.QueryRow(ctx, `SELECT canonical_name FROM kg_entities WHERE tenant_id = $1 AND entity_id = $2`,
				tenant, oldEdge.SrcEntityID).Scan(&srcName); err != nil {
				return err
			}
			if srcName != "" {
				blocked, tombstoneReason, err = checkTombstone(ctx, tx, q, tenant, targetScope, srcName+" "+oldEdge.Predicate+" "+objectVal, "", nil)
				if err != nil {
					return err
				}
			}
		}
		if blocked {
			result = core.MemoryUpdateResult{
				MemoryID:           id.String(),
				Kind:               "fact",
				TrustState:         "blocked",
				RedactedSecrets:    redacted,
				BlockedByTombstone: true,
				TombstoneReason:    tombstoneReason,
			}
			return nil
		}

		var clockNow time.Time
		if err := tx.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&clockNow); err != nil {
			return err
		}
		validFrom := optionalTimestamp(in.ValidFrom)
		if !validFrom.Valid {
			validFrom = timestamp(clockNow)
		}
		validTo := optionalTimestamp(in.ValidTo)
		if validTo.Valid && !validTo.Time.After(validFrom.Time) {
			return errors.New("fact validity must end after it starts")
		}

		dstID := oldEdge.DstEntityID
		literalVal := oldEdge.LiteralValue
		if objectVal != "" {
			useEntity := oldEdge.DstEntityID.Valid
			if in.IsObjectEntity != nil {
				useEntity = *in.IsObjectEntity
			}
			if _, alias := extractEntityAlias(objectVal); useEntity || alias != "" {
				kind := objectType
				if kind == "" {
					kind = "entity"
				}
				objName, _ := extractEntityAlias(objectVal)
				vectors := map[string]*pgvector.HalfVector{newContent: vector, objName: objVector}
				if _, err := tx.Exec(ctx, "SET LOCAL hnsw.iterative_scan = relaxed_order; SET LOCAL hnsw.max_scan_tuples = 20000; SET LOCAL plan_cache_mode = force_custom_plan;"); err != nil {
					return err
				}
				epCtx := sqlcgen.InsertMemoryEpisodeParams{
					TenantID: tenant, ScopeDomain: targetScope, EmbeddingModel: model, EmbeddingDim: embeddingDim,
				}
				resolvedID, err := resolveFactEntity(ctx, q, epCtx, objectVal, kind, vectors, []uuid.UUID{oldEdge.SrcEntityID}, false)
				if err != nil {
					return err
				}
				dstID = pgtype.UUID{Bytes: resolvedID, Valid: true}
				literalVal = pgtype.Text{}
			} else {
				dstID = pgtype.UUID{}
				literalVal = optionalText(objectVal)
			}
		}

		type supersedeTarget struct {
			EdgeID       uuid.UUID
			TrustState   sqlcgen.TrustStateEnum
			ValidPeriod  pgtype.Range[pgtype.Timestamptz]
			SystemPeriod pgtype.Range[pgtype.Timestamptz]
		}
		targets := []supersedeTarget{{
			EdgeID: oldEdge.EdgeID, TrustState: oldEdge.TrustState, ValidPeriod: oldEdge.ValidPeriod, SystemPeriod: oldEdge.SystemPeriod,
		}}
		seen := map[uuid.UUID]bool{oldEdge.EdgeID: true}
		if oldEdge.IsExclusive {
			overlaps, err := exclusiveOverlaps(ctx, q, tenant, targetScope, oldEdge.SrcEntityID, oldEdge.Predicate, validFrom, validTo)
			if err != nil {
				return err
			}
			for _, ov := range overlaps {
				if seen[ov.EdgeID] {
					continue
				}
				seen[ov.EdgeID] = true
				var sysPeriod pgtype.Range[pgtype.Timestamptz]
				var st sqlcgen.TrustStateEnum
				if err := tx.QueryRow(ctx, `SELECT trust_state, system_period FROM kg_edges WHERE tenant_id = $1 AND edge_id = $2 FOR UPDATE`,
					tenant, ov.EdgeID).Scan(&st, &sysPeriod); err != nil {
					return err
				}
				targets = append(targets, supersedeTarget{
					EdgeID: ov.EdgeID, TrustState: st, ValidPeriod: ov.ValidPeriod, SystemPeriod: sysPeriod,
				})
			}
		}

		closedAt := clockNow
		for _, t := range targets {
			if t.SystemPeriod.Lower.Valid && !closedAt.After(t.SystemPeriod.Lower.Time) {
				closedAt = t.SystemPeriod.Lower.Time.Add(time.Microsecond)
			}
		}

		for _, t := range targets {
			isVerified := t.TrustState == sqlcgen.TrustStateEnumVerified || t.TrustState == sqlcgen.TrustStateEnumCorroborated
			if oldEdge.IsExclusive && isVerified && t.ValidPeriod.Lower.Valid && t.ValidPeriod.Lower.Time.Before(validFrom.Time) {
				if t.ValidPeriod.Upper.Valid && !t.ValidPeriod.Upper.Time.After(validFrom.Time) {
					continue
				}
				if err := q.TruncateEdgeValidPeriod(ctx, sqlcgen.TruncateEdgeValidPeriodParams{
					TenantID: tenant, EdgeID: t.EdgeID, EndTs: validFrom,
				}); err != nil {
					return err
				}
			} else {
				if _, err := tx.Exec(ctx, `UPDATE kg_edges
					SET system_period = tstzrange(lower(system_period), $3::timestamptz, '[)')
					WHERE tenant_id = $1 AND edge_id = $2 AND upper_inf(system_period)`,
					tenant, t.EdgeID, closedAt); err != nil {
					return err
				}
			}
		}

		channel := oldEdge.Channel
		if in.DisclosureChannel != "" {
			channel = disclosure(in.DisclosureChannel)
		}
		expectedLiteral, expectedDst = literalVal, dstID
		var newEdgeID uuid.UUID
		if err := tx.QueryRow(ctx, `INSERT INTO kg_edges (
				tenant_id, scope_domain, src_entity_id, predicate, dst_entity_id,
				literal_value, fact_sentence, is_exclusive, valid_period, system_period,
				stance_delta, source_session_id, source_turn_ids, source_trust_tier,
				trust_state, disclosure_channel, mention_policy, confidence, conflict_flag,
				embedding_model, embedding_dim, embedding
			) VALUES (
				$1, $2, $3, $4, $5,
				$6, $7, $8,
				tstzrange($9::timestamptz, $10::timestamptz, '[)'),
				tstzrange($11::timestamptz, NULL, '[)'),
				$12, $13, $14, $15,
				'verified', $16, $17, $18, false,
				$19, $20, $21
			) RETURNING edge_id`,
			tenant, targetScope, oldEdge.SrcEntityID, oldEdge.Predicate, dstID,
			literalVal, newContent, oldEdge.IsExclusive,
			validFrom, validTo, closedAt,
			optionalText(reason), oldEdge.SourceSession, oldEdge.SourceTurnIDs, tier,
			channel, oldEdge.MentionPolicy, oldEdge.Confidence,
			model, embeddingDim, vector,
		).Scan(&newEdgeID); err != nil {
			return fmt.Errorf("insert superseding edge: %w", err)
		}

		for _, t := range targets {
			if err := q.SetEdgeSupersededBy(ctx, sqlcgen.SetEdgeSupersededByParams{
				TenantID: tenant, EdgeID: t.EdgeID, SupersededByEdgeID: pgtype.UUID{Bytes: newEdgeID, Valid: true},
			}); err != nil {
				return err
			}
		}

		var superseded []uuid.UUID
		for _, target := range targets {
			superseded = append(superseded, target.EdgeID)
		}
		if err := invalidateReflections(ctx, tx, tenant, superseded); err != nil {
			return err
		}
		result = core.MemoryUpdateResult{
			MemoryID:        newEdgeID.String(),
			PreviousID:      oldEdge.EdgeID.String(),
			Kind:            "fact",
			TrustState:      string(sqlcgen.TrustStateEnumVerified),
			SupersededCount: len(targets),
			RedactedSecrets: redacted,
		}
		return nil
	}
	err = store.WithTx(ctx, s.pool, func(tx pgx.Tx, q *sqlcgen.Queries) error {
		if err := apply(tx, q); err != nil {
			return err
		}
		if result.Kind == "episode" && !result.BlockedByTombstone {
			if err := invalidateReflections(ctx, tx, tenant, []uuid.UUID{id}); err != nil {
				return err
			}
		}
		// Check the actual write and lineage before allowing commit. This does
		// not assert that semantic retrieval will rank the new version.
		if !result.BlockedByTombstone {
			var verified bool
			var err error
			if result.Kind == "fact" {
				err = tx.QueryRow(ctx, `SELECT EXISTS (
                  SELECT 1 FROM kg_edges old JOIN kg_edges fresh ON fresh.tenant_id=old.tenant_id AND fresh.edge_id=old.superseded_by_edge_id
                  WHERE old.tenant_id=$1 AND old.edge_id=$2 AND fresh.edge_id=$3 AND fresh.fact_sentence=$4 AND fresh.literal_value IS NOT DISTINCT FROM $5 AND fresh.dst_entity_id IS NOT DISTINCT FROM $6
                  AND fresh.trust_state='verified' AND upper_inf(fresh.system_period) AND fresh.superseded_by_edge_id IS NULL)`, tenant, id, uuid.MustParse(result.MemoryID), newContent, expectedLiteral, expectedDst).Scan(&verified)
			} else {
				err = tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM memory_episodes WHERE tenant_id=$1 AND episode_id=$2 AND summary_text=$3 AND trust_state='verified' AND lifecycle_state='active')`, tenant, id, newContent).Scan(&verified)
			}
			if err != nil {
				return err
			}
			if !verified {
				return errors.New("memory correction readback mismatch")
			}
		}
		if finish != nil {
			return finish(tx, result)
		}
		return nil
	})
	if err != nil {
		return core.MemoryUpdateResult{}, err
	}
	return result, nil
}

func checkAllowedScope(allowed []string, scopes ...string) error {
	if allowed == nil {
		return nil
	}
	for _, sc := range scopes {
		if sc != "" && !slices.Contains(allowed, sc) {
			return fmt.Errorf("memory scope %q is outside the active mode boundaries", sc)
		}
	}
	return nil
}
