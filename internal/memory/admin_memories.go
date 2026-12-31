package memory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/pgvector/pgvector-go"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/store"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

var ErrMemoryChanged = errors.New("memory changed; refresh before retrying")
var ErrMemoryBlocked = errors.New("update blocked by a tombstone")

func (s *Service) ListAdminMemories(ctx context.Context, filter core.AdminMemoriesFilter) (core.AdminMemoriesSnapshot, error) {
	tenant := s.tenant(filter.TenantID)
	out := core.AdminMemoriesSnapshot{
		TenantID:          tenant,
		Episodes:          []core.MemoryEpisodeRecord{},
		Edges:             []core.GraphEdgeDetail{},
		CandidateFacts:    []core.CandidateFact{},
		CandidateEpisodes: []core.MemoryEpisodeRecord{},
		EditProposals:     []core.MemoryEditProposalRecord{},
	}
	if s.pool == nil {
		return out, errMemoryDB
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	// Paged views fetch one more record to discover a next page without a
	// second full text scan. Detail reads never include unrelated records.
	pageSize := limit
	snapshot := filter.View == ""
	if snapshot {
		filter.Kind, filter.ID, filter.ProposalStatus, filter.Offset = "", "", "", 0
	} else if filter.View == "detail" {
		if _, err := uuid.Parse(filter.ID); err != nil {
			return out, err
		}
		limit = 1
	} else {
		limit++
	}
	scopeFilter := strings.ToLower(strings.TrimSpace(filter.Scope))
	trustFilter := strings.ToLower(strings.TrimSpace(filter.TrustState))
	queryFilter := strings.TrimSpace(filter.Query)

	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead})
	if err != nil {
		return core.AdminMemoriesSnapshot{}, fmt.Errorf("begin readonly tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := sqlcgen.New(tx)
	names, err := ReadParticipants(ctx, q, tenant)
	if err != nil {
		return out, err
	}

	if err := tx.QueryRow(ctx, `SELECT
				(SELECT count(*) FROM memory_episodes WHERE tenant_id = $1 AND lifecycle_state <> 'forgotten'),
				(SELECT count(*) FROM kg_edges WHERE tenant_id = $1 AND upper_inf(system_period) AND trust_state <> 'rejected'),
				(SELECT count(*) FROM kg_edges WHERE tenant_id = $1 AND upper_inf(system_period) AND trust_state = 'candidate'),
				(SELECT count(*) FROM memory_episodes WHERE tenant_id = $1 AND lifecycle_state <> 'forgotten' AND trust_state = 'candidate'),
				(SELECT count(*) FROM memory_edit_proposals WHERE tenant_id = $1 AND status = 'pending'),
				(SELECT count(*) FROM kg_edges WHERE tenant_id = $1 AND upper_inf(system_period) AND trust_state = 'quarantined')
					+ (SELECT count(*) FROM memory_episodes WHERE tenant_id = $1 AND lifecycle_state <> 'forgotten' AND trust_state = 'quarantined')`,
		tenant).Scan(
		&out.Counts.EpisodesTotal,
		&out.Counts.EdgesTotal,
		&out.Counts.PendingEdges,
		&out.Counts.PendingEpisodes,
		&out.Counts.PendingProposals,
		&out.Counts.QuarantinedTotal,
	); err != nil {
		return core.AdminMemoriesSnapshot{}, err
	}

	if filter.View == "routing" || (snapshot && limit > 1 && queryFilter == "" && trustFilter == "") {
		routeLimit := limit
		if snapshot {
			routeLimit = min(limit, 40)
		}
		out.Routing, err = listRouting(ctx, tx, tenant, scopeFilter, filter.Kind, routeLimit, filter.Offset)
		if err != nil {
			return out, err
		}
	}
	if snapshot || filter.View == "episodes" || filter.View == "detail" {
		epRows, err := tx.Query(ctx, `SELECT episode_id, scope_domain, thematic_scope, summary_text, source_session_id,
			occurred_at, source_trust_tier::text, trust_state::text, lifecycle_state::text,
			disclosure_channel::text, mention_policy::text, importance_score, arousal_score,
			recall_count, contradiction_cnt, is_pinned, created_at, last_accessed_at
		FROM memory_episodes
		WHERE tenant_id = $1
			AND lifecycle_state <> 'forgotten'
			AND ($11='' OR EXISTS (
				SELECT FROM practice_trials t
				WHERE t.trial_id = NULLIF($11,'')::uuid AND t.tenant_id = memory_episodes.tenant_id
					AND t.scope_domain = memory_episodes.scope_domain AND t.status='trying' AND t.ends_at > now()
					AND memory_episodes.occurred_at BETWEEN t.started_at AND now() AND memory_episodes.created_at >= t.started_at
					AND lifecycle_state='active' AND trust_state IN ('verified','corroborated')
					AND disclosure_channel='explicit' AND mention_policy='proactive_ok' AND thematic_scope IN ('memory','lesson')
					AND NOT EXISTS (SELECT FROM practice_feedback f WHERE f.trial_id=t.trial_id AND f.episode_id=memory_episodes.episode_id)
			))
			AND ($7='' OR disclosure_channel::text = ANY(string_to_array($7, ',')))
			AND ($8='' OR episode_id = NULLIF($8,'')::uuid)
			AND ($9='' OR thematic_scope = ANY(string_to_array($9, ',')) OR ('pinned'=ANY(string_to_array($9, ',')) AND is_pinned))
			AND ($2 = '' OR scope_domain = ANY(string_to_array($2, ',')))
			AND ($3 = '' OR trust_state::text = ANY(string_to_array($3, ',')))
			AND ($4 = '' OR strpos(lower(summary_text), lower($4)) > 0 OR strpos(lower(summary_text),lower($6))>0 OR strpos(lower(thematic_scope), lower($4)) > 0)
		ORDER BY created_at DESC, episode_id DESC
		LIMIT $5 OFFSET $10`, tenant, scopeFilter, trustFilter, queryFilter, limit, names.canonicalQuery(queryFilter, strings.Split(scopeFilter, ",")), filter.Channel, filter.ID, filter.Kind, filter.Offset, filter.TrialID)
		if err != nil {
			return core.AdminMemoriesSnapshot{}, err
		}
		out.Episodes, err = scanEpisodeRecords(epRows)
		epRows.Close()
		if err != nil {
			return core.AdminMemoriesSnapshot{}, err
		}

	}
	if snapshot || filter.View == "edges" || filter.View == "detail" {
		edgeRows, err := tx.Query(ctx, `SELECT g.edge_id, g.scope_domain, g.src_entity_id, src.canonical_name,
			g.predicate, g.dst_entity_id, COALESCE(dst.canonical_name, ''), COALESCE(g.literal_value, ''),
			g.fact_sentence, g.is_exclusive, lower(g.valid_period), upper(g.valid_period), upper_inf(g.valid_period),
			lower(g.system_period), g.superseded_by_edge_id IS NOT NULL, g.source_session_id, g.source_turn_ids, g.source_trust_tier::text,
			g.trust_state::text, g.confidence, g.conflict_flag, COALESCE(g.stance_delta, ''),g.disclosure_channel::text,g.mention_policy::text
		FROM kg_edges g
		JOIN kg_entities src ON src.entity_id = g.src_entity_id AND src.tenant_id = g.tenant_id
		LEFT JOIN kg_entities dst ON dst.entity_id = g.dst_entity_id AND dst.tenant_id = g.tenant_id
		WHERE g.tenant_id = $1
			AND upper_inf(g.system_period)
			AND g.trust_state <> 'rejected'
			AND ($7='' OR g.edge_id=NULLIF($7,'')::uuid)
			AND ($8='' OR g.predicate = ANY(string_to_array($8, ',')))
			AND ($6='' OR g.disclosure_channel::text = ANY(string_to_array($6, ','))) AND ($2 = '' OR g.scope_domain = ANY(string_to_array($2, ',')))
			AND ($3 = '' OR g.trust_state::text = ANY(string_to_array($3, ',')))
			AND ($4 = '' OR strpos(lower(g.fact_sentence), lower($4)) > 0
				OR strpos(lower(src.canonical_name), lower($4)) > 0
				OR strpos(lower(COALESCE(dst.canonical_name, g.literal_value, '')), lower($4)) > 0)
		ORDER BY g.created_at DESC, g.edge_id DESC
		LIMIT $5 OFFSET $9`, tenant, scopeFilter, trustFilter, queryFilter, limit, filter.Channel, filter.ID, filter.Kind, filter.Offset)
		if err != nil {
			return core.AdminMemoriesSnapshot{}, err
		}
		var turnIDs []uuid.UUID
		var turnLists [][]uuid.UUID
		for edgeRows.Next() {
			var detail core.GraphEdgeDetail
			var eID, srcID uuid.UUID
			var dstID pgtype.UUID
			var vFrom, vTo, sFrom pgtype.Timestamptz
			var srcTurns []uuid.UUID
			if err := edgeRows.Scan(
				&eID, &detail.ScopeDomain, &srcID, &detail.SrcName,
				&detail.Predicate, &dstID, &detail.DstName, &detail.LiteralValue,
				&detail.FactSentence, &detail.IsExclusive, &vFrom, &vTo, &detail.ValidUpperInf,
				&sFrom, &detail.Superseded, &detail.SourceSessionID, &srcTurns, &detail.SourceTrustTier,
				&detail.TrustState, &detail.Confidence, &detail.ConflictFlag, &detail.StanceDelta, &detail.DisclosureChannel, &detail.MentionPolicy,
			); err != nil {
				edgeRows.Close()
				return core.AdminMemoriesSnapshot{}, err
			}
			detail.EdgeID = eID.String()
			detail.SrcEntityID = srcID.String()
			detail.DstEntityID = nullableUUID(dstID)
			detail.ValidFrom = vFrom.Time
			detail.ValidTo = timePointer(vTo)
			detail.SystemFrom = sFrom.Time
			out.Edges = append(out.Edges, detail)
			turnLists = append(turnLists, srcTurns)
			turnIDs = append(turnIDs, srcTurns...)
		}
		if err := edgeRows.Err(); err != nil {
			edgeRows.Close()
			return core.AdminMemoriesSnapshot{}, err
		}
		edgeRows.Close()
		quotes, err := sourceTurns(ctx, q, tenant, turnIDs)
		if err != nil {
			return core.AdminMemoriesSnapshot{}, err
		}
		for i := range out.Edges {
			attachQuotes(&out.Edges[i], turnLists[i], quotes)
		}

		if filter.View == "detail" && len(out.Edges) == 1 {
			edge := out.Edges[0]
			if edge.TrustState == "candidate" || edge.TrustState == "quarantined" {
				from := pgtype.Timestamptz{Time: edge.ValidFrom, Valid: true}
				var to pgtype.Timestamptz
				if edge.ValidTo != nil {
					to = pgtype.Timestamptz{Time: *edge.ValidTo, Valid: true}
				}
				candidate, err := candidateDetails(ctx, q, tenant, edge, uuid.MustParse(edge.SrcEntityID), from, to)
				if err != nil {
					return out, err
				}
				out.CandidateFacts = append(out.CandidateFacts, candidate)
			}
		}
	}
	if snapshot {
		candEpRows, err := tx.Query(ctx, `SELECT episode_id, scope_domain, thematic_scope, summary_text, source_session_id,
			occurred_at, source_trust_tier::text, trust_state::text, lifecycle_state::text,
			disclosure_channel::text, mention_policy::text, importance_score, arousal_score,
			recall_count, contradiction_cnt, is_pinned, created_at, last_accessed_at
		FROM memory_episodes
		WHERE tenant_id = $1
			AND lifecycle_state <> 'forgotten'
			AND (trust_state = 'candidate' OR ($2 AND trust_state = 'quarantined'))
			AND ($3 = '' OR scope_domain = ANY(string_to_array($3, ',')))
		ORDER BY created_at DESC, episode_id DESC
		LIMIT $4`, tenant, filter.IncludeQuarantined, scopeFilter, limit)
		if err != nil {
			return core.AdminMemoriesSnapshot{}, err
		}
		out.CandidateEpisodes, err = scanEpisodeRecords(candEpRows)
		candEpRows.Close()
		if err != nil {
			return core.AdminMemoriesSnapshot{}, err
		}

		scopes := strings.Split(scopeFilter, ",")
		if scopeFilter == "" {
			if err := tx.QueryRow(ctx, `SELECT ARRAY(SELECT DISTINCT scope_domain FROM kg_edges WHERE tenant_id=$1 AND upper_inf(system_period) AND trust_state IN ('candidate','quarantined'))`, tenant).Scan(&scopes); err != nil {
				return core.AdminMemoriesSnapshot{}, err
			}
		}
		out.CandidateFacts, err = listCandidateFacts(ctx, q, tenant, scopes, filter.IncludeQuarantined, int32(limit))
		if err != nil {
			return core.AdminMemoriesSnapshot{}, err
		}
	}
	if snapshot || filter.View == "proposals" {
		proposalQuery := queryFilter
		if snapshot {
			proposalQuery = ""
		}
		propRows, err := tx.Query(ctx, `SELECT proposal_id, scope_domain, target_table, target_id,
			proposed_change, reason, source_trust_tier::text, status, created_at, decided_at
		FROM memory_edit_proposals
		WHERE tenant_id = $1
			AND ($2 = '' OR scope_domain = ANY(string_to_array($2, ',')))
			AND ($4='' OR status = ANY(string_to_array($4, ',')))
			AND ($5='' OR strpos(lower(reason),lower($5))>0 OR strpos(lower(proposed_change::text),lower($5))>0)
		ORDER BY (status = 'pending') DESC, created_at DESC, proposal_id DESC
		LIMIT $3 OFFSET $6`, tenant, scopeFilter, limit, filter.ProposalStatus, proposalQuery, filter.Offset)
		if err != nil {
			return core.AdminMemoriesSnapshot{}, err
		}
		for propRows.Next() {
			var rec core.MemoryEditProposalRecord
			var pID uuid.UUID
			var targetID pgtype.UUID
			var decidedAt pgtype.Timestamptz
			if err := propRows.Scan(
				&pID, &rec.ScopeDomain, &rec.TargetTable, &targetID,
				&rec.ProposedChange, &rec.Reason, &rec.SourceTrustTier, &rec.Status,
				&rec.CreatedAt, &decidedAt,
			); err != nil {
				propRows.Close()
				return core.AdminMemoriesSnapshot{}, err
			}
			rec.ProposalID = pID.String()
			rec.TargetID = nullableUUID(targetID)
			rec.DecidedAt = timePointer(decidedAt)
			out.EditProposals = append(out.EditProposals, rec)
		}
		if err := propRows.Err(); err != nil {
			propRows.Close()
			return core.AdminMemoriesSnapshot{}, err
		}
		propRows.Close()
	}
	if !snapshot {
		switch {
		case len(out.Episodes) > pageSize:
			out.HasMore, out.Episodes = true, out.Episodes[:pageSize]
		case len(out.Edges) > pageSize:
			out.HasMore, out.Edges = true, out.Edges[:pageSize]
		case len(out.EditProposals) > pageSize:
			out.HasMore, out.EditProposals = true, out.EditProposals[:pageSize]
		case len(out.Routing) > pageSize:
			out.HasMore, out.Routing = true, out.Routing[:pageSize]
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return core.AdminMemoriesSnapshot{}, err
	}
	for _, list := range [][]core.MemoryEpisodeRecord{out.Episodes, out.CandidateEpisodes} {
		for i := range list {
			names.episode(&list[i])
		}
	}
	for i := range out.Edges {
		names.edge(&out.Edges[i])
	}
	for i := range out.CandidateFacts {
		names.edge(&out.CandidateFacts[i].GraphEdgeDetail)
		for j := range out.CandidateFacts[i].ConflictingEdges {
			names.edge(&out.CandidateFacts[i].ConflictingEdges[j])
		}
	}
	return out, nil
}

func scanEpisodeRecords(rows pgx.Rows) ([]core.MemoryEpisodeRecord, error) {
	items := []core.MemoryEpisodeRecord{}
	for rows.Next() {
		var rec core.MemoryEpisodeRecord
		var id uuid.UUID
		if err := rows.Scan(
			&id, &rec.ScopeDomain, &rec.ThematicScope, &rec.SummaryText, &rec.SourceSessionID,
			&rec.OccurredAt, &rec.SourceTrustTier, &rec.TrustState, &rec.LifecycleState,
			&rec.DisclosureChannel, &rec.MentionPolicy, &rec.ImportanceScore, &rec.ArousalScore,
			&rec.RecallCount, &rec.ContradictionCnt, &rec.IsPinned, &rec.CreatedAt, &rec.LastAccessedAt,
		); err != nil {
			return nil, err
		}
		rec.EpisodeID = id.String()
		items = append(items, rec)
	}
	return items, rows.Err()
}

func (s *Service) AdminUpdateEpisode(ctx context.Context, req core.AdminEpisodeUpdateRequest) (core.MemoryEpisodeRecord, error) {
	if s.pool == nil {
		return core.MemoryEpisodeRecord{}, errMemoryDB
	}
	id, err := uuid.Parse(strings.TrimSpace(req.EpisodeID))
	if err != nil || id == uuid.Nil {
		return core.MemoryEpisodeRecord{}, errors.New("invalid episode_id")
	}
	action := strings.ToLower(strings.TrimSpace(req.Action))
	if action == "" {
		action = "update"
	}
	switch action {
	case "update", "approve", "reject":
	default:
		return core.MemoryEpisodeRecord{}, errors.New("action must be update, approve, or reject")
	}
	tenant := s.tenant(req.TenantID)

	if action == "reject" {
		reason, _ := s.Defense.clean(req.Reason)
		if strings.TrimSpace(reason) == "" {
			reason = "admin rejected episode"
		}
		if req.CreateTombstone {
			if _, err := s.forget(ctx, "episode", core.ForgetRequest{
				TenantID: tenant, MemoryID: id.String(), Reason: reason,
			}); err != nil {
				return core.MemoryEpisodeRecord{}, err
			}
		} else {
			err := store.WithTx(ctx, s.pool, func(tx pgx.Tx, _ *sqlcgen.Queries) error {
				if err := lockMemoryWrites(ctx, tx, tenant); err != nil {
					return err
				}
				tag, err := tx.Exec(ctx, `UPDATE memory_episodes
					SET trust_state = 'rejected', lifecycle_state = 'forgotten'
					WHERE tenant_id = $1 AND episode_id = $2`, tenant, id)
				if err != nil {
					return err
				}
				if tag.RowsAffected() == 0 {
					return pgx.ErrNoRows
				}
				return invalidateReflections(ctx, tx, tenant, []uuid.UUID{id})
			})
			if err != nil {
				return core.MemoryEpisodeRecord{}, err
			}
		}
		return core.MemoryEpisodeRecord{EpisodeID: id.String(), TrustState: "rejected", LifecycleState: "forgotten"}, nil
	}

	// Load current summary before embedding if approving or partially updating.
	var currentSummary, currentScope, currentChannel, version string
	var currentImp, currentAro float32
	var currentPinned, hasEmbedding bool
	err = s.pool.QueryRow(ctx, `SELECT summary_text, scope_domain, disclosure_channel::text,
			importance_score, arousal_score, is_pinned, embedding IS NOT NULL, xmin::text
		FROM memory_episodes
		WHERE tenant_id = $1 AND episode_id = $2 AND lifecycle_state <> 'forgotten'`,
		tenant, id).Scan(&currentSummary, &currentScope, &currentChannel, &currentImp, &currentAro, &currentPinned, &hasEmbedding, &version)
	if errors.Is(err, pgx.ErrNoRows) {
		return core.MemoryEpisodeRecord{}, pgx.ErrNoRows
	}
	if err != nil {
		return core.MemoryEpisodeRecord{}, err
	}

	summary := currentSummary
	if req.SummaryText != "" {
		summary, _ = s.Defense.clean(req.SummaryText)
		summary = readNames(ctx, s.pool, tenant).encode(strings.TrimSpace(summary))
		if summary == "" {
			return core.MemoryEpisodeRecord{}, errors.New("summary_text cannot be blank")
		}
	}
	scope := currentScope
	if strings.TrimSpace(req.ScopeDomain) != "" {
		scope = scopeDomain(req.ScopeDomain)
	}
	channel := currentChannel
	if req.DisclosureChannel != "" {
		ch := core.DisclosureChannel(req.DisclosureChannel)
		if ch != core.ChannelExplicit && ch != core.ChannelSubconscious {
			return core.MemoryEpisodeRecord{}, errors.New("disclosure_channel must be explicit or subconscious")
		}
		channel = string(ch)
	}
	imp := currentImp
	if req.ImportanceScore != nil {
		imp = boundedScore(*req.ImportanceScore)
	}
	aro := currentAro
	if req.ArousalScore != nil {
		aro = boundedScore(*req.ArousalScore)
	}
	pinned := currentPinned
	if req.IsPinned != nil {
		pinned = *req.IsPinned
	}

	model := embeddingSpace(s.embedder)
	var vector *pgvector.HalfVector
	if summary != currentSummary || !hasEmbedding {
		vector = s.embed(ctx, summary)
	}

	var rec core.MemoryEpisodeRecord
	err = store.WithTx(ctx, s.pool, func(tx pgx.Tx, _ *sqlcgen.Queries) error {
		if err := lockMemoryWrites(ctx, tx, tenant); err != nil {
			return err
		}
		if summary != currentSummary || scope != currentScope || action == "approve" {
			blocked, _, err := checkTombstone(ctx, tx, sqlcgen.New(tx), tenant, scope, summary, model, vector)
			if err != nil {
				return err
			}
			if blocked {
				return ErrMemoryBlocked
			}
		}
		var outID uuid.UUID
		var row pgx.Row
		if summary != currentSummary || vector != nil {
			row = tx.QueryRow(ctx, `UPDATE memory_episodes
				SET summary_text = $3,
					scope_domain = $4,
					disclosure_channel = $5::disclosure_channel_enum,
					importance_score = $6,
					arousal_score = $7,
					is_pinned = $8,
					trust_state = 'verified',
					lifecycle_state = 'active',
					last_accessed_at = now(),
					embedding_model = $9,
					embedding_dim = $10,
					embedding = $11
				WHERE tenant_id = $1 AND episode_id = $2 AND xmin::text = $12
				RETURNING episode_id, scope_domain, thematic_scope, summary_text, source_session_id,
					occurred_at, source_trust_tier::text, trust_state::text, lifecycle_state::text,
					disclosure_channel::text, mention_policy::text, importance_score, arousal_score,
					recall_count, contradiction_cnt, is_pinned, created_at, last_accessed_at`,
				tenant, id, summary, scope, channel, imp, aro, pinned, model, embeddingDim, vector, version)
		} else {
			row = tx.QueryRow(ctx, `UPDATE memory_episodes
				SET summary_text = $3,
					scope_domain = $4,
					disclosure_channel = $5::disclosure_channel_enum,
					importance_score = $6,
					arousal_score = $7,
					is_pinned = $8,
					trust_state = 'verified',
					lifecycle_state = 'active',
					last_accessed_at = now()
				WHERE tenant_id = $1 AND episode_id = $2 AND xmin::text = $9
				RETURNING episode_id, scope_domain, thematic_scope, summary_text, source_session_id,
					occurred_at, source_trust_tier::text, trust_state::text, lifecycle_state::text,
					disclosure_channel::text, mention_policy::text, importance_score, arousal_score,
					recall_count, contradiction_cnt, is_pinned, created_at, last_accessed_at`,
				tenant, id, summary, scope, channel, imp, aro, pinned, version)
		}
		if err := row.Scan(
			&outID, &rec.ScopeDomain, &rec.ThematicScope, &rec.SummaryText, &rec.SourceSessionID,
			&rec.OccurredAt, &rec.SourceTrustTier, &rec.TrustState, &rec.LifecycleState,
			&rec.DisclosureChannel, &rec.MentionPolicy, &rec.ImportanceScore, &rec.ArousalScore,
			&rec.RecallCount, &rec.ContradictionCnt, &rec.IsPinned, &rec.CreatedAt, &rec.LastAccessedAt,
		); err != nil {
			return err
		}
		if summary != currentSummary || scope != currentScope || channel != currentChannel {
			return invalidateReflections(ctx, tx, tenant, []uuid.UUID{id})
		}
		return nil
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return core.MemoryEpisodeRecord{}, ErrMemoryChanged
	}
	if err != nil {
		return core.MemoryEpisodeRecord{}, err
	}
	rec.EpisodeID = id.String()
	readNames(ctx, s.pool, tenant).episode(&rec)
	return rec, nil
}

func (s *Service) AdminDeleteEpisode(ctx context.Context, tenantID, episodeID string, createTombstone bool, reason string) (core.ForgetResult, error) {
	if s.pool == nil {
		return core.ForgetResult{}, errMemoryDB
	}
	id, err := uuid.Parse(strings.TrimSpace(episodeID))
	if err != nil || id == uuid.Nil {
		return core.ForgetResult{}, errors.New("invalid episode_id")
	}
	tenant := s.tenant(tenantID)
	if createTombstone {
		if strings.TrimSpace(reason) == "" {
			reason = "admin deleted episode"
		}
		return s.forget(ctx, "episode", core.ForgetRequest{TenantID: tenant, MemoryID: id.String(), Reason: reason})
	}
	var affected int64
	err = store.WithTx(ctx, s.pool, func(tx pgx.Tx, q *sqlcgen.Queries) error {
		if err := lockMemoryWrites(ctx, tx, tenant); err != nil {
			return err
		}
		affected, err = q.ForgetEpisodeByID(ctx, sqlcgen.ForgetEpisodeByIDParams{TenantID: tenant, EpisodeID: id})
		if err != nil || affected == 0 {
			return err
		}
		return invalidateReflections(ctx, tx, tenant, []uuid.UUID{id})
	})
	if err != nil {
		return core.ForgetResult{}, err
	}
	if affected == 0 {
		return core.ForgetResult{}, pgx.ErrNoRows
	}
	return core.ForgetResult{EpisodesForgotten: affected}, nil
}

func (s *Service) AdminReviewEditProposal(ctx context.Context, tenantID, proposalID, action string) (core.MemoryEditProposalRecord, error) {
	if s.pool == nil {
		return core.MemoryEditProposalRecord{}, errMemoryDB
	}
	id, err := uuid.Parse(strings.TrimSpace(proposalID))
	if err != nil || id == uuid.Nil {
		return core.MemoryEditProposalRecord{}, errors.New("invalid proposal_id")
	}
	action = strings.ToLower(strings.TrimSpace(action))
	if action != "approve" && action != "reject" {
		return core.MemoryEditProposalRecord{}, errors.New("action must be approve or reject")
	}
	tenant := s.tenant(tenantID)

	var prop core.MemoryEditProposalRecord
	var targetUUID pgtype.UUID
	err = s.pool.QueryRow(ctx, `SELECT proposal_id, scope_domain, target_table, target_id,
			proposed_change, reason, source_trust_tier::text, status, created_at
		FROM memory_edit_proposals
		WHERE tenant_id = $1 AND proposal_id = $2`, tenant, id).Scan(
		&id, &prop.ScopeDomain, &prop.TargetTable, &targetUUID,
		&prop.ProposedChange, &prop.Reason, &prop.SourceTrustTier, &prop.Status, &prop.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return core.MemoryEditProposalRecord{}, pgx.ErrNoRows
	}
	if err != nil {
		return core.MemoryEditProposalRecord{}, err
	}
	prop.ProposalID = id.String()
	prop.TargetID = nullableUUID(targetUUID)
	if prop.Status != "pending" {
		return core.MemoryEditProposalRecord{}, fmt.Errorf("%w: proposal is already %s", ErrMemoryChanged, prop.Status)
	}

	decide := func(tx pgx.Tx, status string) error {
		var decided pgtype.Timestamptz
		err := tx.QueryRow(ctx, `UPDATE memory_edit_proposals SET status=$3,decided_at=now()
     WHERE tenant_id=$1 AND proposal_id=$2 AND status='pending' RETURNING status,decided_at`, tenant, id, status).Scan(&prop.Status, &decided)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrMemoryChanged
		}
		prop.DecidedAt = timePointer(decided)
		return err
	}
	if action == "approve" && prop.TargetTable == "mental_models" && prop.Reason == reflectionReason && !targetUUID.Valid {
		err = store.WithTx(ctx, s.pool, func(tx pgx.Tx, _ *sqlcgen.Queries) error {
			if err := lockMemoryWrites(ctx, tx, tenant); err != nil {
				return err
			}
			if err := decide(tx, "accepted"); err != nil {
				return err
			}
			return s.applyReflection(ctx, tx, tenant, prop)
		})
	} else if action == "approve" {
		kinds := map[string]string{"memory_episodes": "episode", "kg_edges": "fact"}
		kind := kinds[prop.TargetTable]
		var change map[string]any
		if kind == "" || !targetUUID.Valid || json.Unmarshal(prop.ProposedChange, &change) != nil {
			return core.MemoryEditProposalRecord{}, errors.New("proposal has no applicable memory update")
		}
		_, err = s.updateMemory(ctx, core.MemoryUpdateInput{
			TenantID: tenant, MemoryID: prop.TargetID,
			NewContent: firstStringField(change, "summary_text", "summary", "fact_sentence", "content"),
			Reason:     prop.Reason, ObjectValue: firstStringField(change, "object_value"),
			TrustTier: core.TrustUserExplicit,
		}, kind, func(tx pgx.Tx, r core.MemoryUpdateResult) error {
			if r.BlockedByTombstone {
				return ErrMemoryBlocked
			}
			return decide(tx, "accepted")
		})
	} else {
		err = store.WithTx(ctx, s.pool, func(tx pgx.Tx, _ *sqlcgen.Queries) error { return decide(tx, "rejected") })
	}
	if err != nil {
		return core.MemoryEditProposalRecord{}, err
	}
	return prop, nil
}

func firstStringField(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
