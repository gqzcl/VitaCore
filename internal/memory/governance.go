package memory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/store"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

var _ core.GovernanceService = (*Service)(nil)

func governanceLimit(limit, fallback int) int32 {
	if limit <= 0 {
		limit = fallback
	}
	return int32(min(limit, 100))
}

func (s *Service) QueryGraph(ctx context.Context, req core.GraphQueryRequest) (core.GraphQueryResult, error) {
	var result core.GraphQueryResult
	scopes := core.ResolveEffectiveScopes(req.AllowedScopes, req.ActiveMode, req.HasWorkTools)
	query, _ := s.clean(req.QueryText)
	query = strings.TrimSpace(query)
	if len(scopes) == 0 || query == "" {
		return result, nil
	}
	if s.pool == nil {
		return result, errMemoryDB
	}
	tenant := s.tenant(req.TenantID)
	model, vector := embeddingSpace(s.embedder), s.embed(ctx, query)
	maxDepth := req.MaxDepth
	if maxDepth <= 0 {
		maxDepth = 2
	}
	err := store.WithReadOnlyIterativeScanTx(ctx, s.pool, func(q *sqlcgen.Queries) error {
		var seeds []uuid.UUID
		for _, scope := range scopes {
			id, err := aliasEntity(ctx, q, tenant, scope, query)
			if err != nil {
				return err
			}
			if id != uuid.Nil {
				addEntity(&seeds, id)
			}
		}
		if len(seeds) == 0 {
			textSeeds, err := q.FindSeedEntitiesByText(ctx, sqlcgen.FindSeedEntitiesByTextParams{TenantID: tenant, Column2: scopes, Column3: query})
			if err != nil {
				return err
			}
			for _, id := range textSeeds {
				addEntity(&seeds, id)
			}
			fuzzy, err := entityCandidates(ctx, q, tenant, scopes, query, model, vector)
			if err != nil {
				return err
			}
			for _, row := range fuzzy {
				if len(seeds) >= 10 {
					break
				}
				if row.TrgmScore >= 0.45 || row.VecScore >= 0.85 {
					addEntity(&seeds, row.EntityID)
				}
			}
		}
		// Validate seed and cooccurrence scopes before including their names.
		visibleSeeds := make([]uuid.UUID, 0, len(seeds))
		for _, id := range seeds {
			entity, err := q.GetEntityByID(ctx, sqlcgen.GetEntityByIDParams{TenantID: tenant, EntityID: id})
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			if !slices.Contains(scopes, entity.ScopeDomain) {
				continue
			}
			visibleSeeds = append(visibleSeeds, id)
			node := core.GraphNode{EntityID: id.String(), ScopeDomain: entity.ScopeDomain,
				EntityType: entity.EntityType, Canonical: entity.CanonicalName, MentionCount: entity.MentionCount}
			aliases, err := q.ListEntityAliases(ctx, sqlcgen.ListEntityAliasesParams{TenantID: tenant, EntityID: id})
			if err != nil {
				return err
			}
			for _, alias := range aliases {
				node.Aliases = append(node.Aliases, alias.AliasName)
			}
			result.SeedEntities = append(result.SeedEntities, node)
			peers, err := cooccurring(ctx, q, tenant, id)
			if err != nil {
				return err
			}
			for _, peer := range peers {
				if slices.Contains(result.Cooccurring, peer.CanonicalName) {
					continue
				}
				related, err := q.GetEntityByID(ctx, sqlcgen.GetEntityByIDParams{TenantID: tenant, EntityID: peerUUID(peer.PeerEntityID)})
				if errors.Is(err, pgx.ErrNoRows) {
					continue
				}
				if err != nil {
					return err
				}
				if related.ScopeDomain == entity.ScopeDomain {
					result.Cooccurring = append(result.Cooccurring, related.CanonicalName)
				}
			}
		}
		if len(visibleSeeds) == 0 {
			return nil
		}
		edges, err := q.QueryGraphNeighborhood(ctx, sqlcgen.QueryGraphNeighborhoodParams{
			TenantID: tenant, AllowedScopes: scopes, SeedEntityIds: visibleSeeds, MaxDepth: int32(min(maxDepth, 3)),
			MaxResults: governanceLimit(req.MaxResults, 40), AsOfTs: optionalTimestamp(req.AsOfTime),
		})
		if err != nil {
			return err
		}
		var turnIDs []uuid.UUID
		sources := make([][]uuid.UUID, 0, len(edges))
		for _, edge := range edges {
			detail := core.GraphEdgeDetail{
				EdgeID: edge.EdgeID.String(), ScopeDomain: edge.ScopeDomain, SrcEntityID: edge.SrcEntityID.String(),
				SrcName: edge.SrcName, Predicate: edge.Predicate, DstEntityID: nullableUUID(edge.DstEntityID), DstName: edge.DstName,
				LiteralValue: edge.LiteralValue, FactSentence: edge.FactSentence, IsExclusive: edge.IsExclusive,
				ValidFrom: edge.ValidFrom.Time, ValidTo: timePointer(edge.ValidTo), ValidUpperInf: edge.ValidUpperInf, SystemFrom: edge.SystemFrom.Time,
				SourceSessionID: edge.SourceSessionID, SourceTrustTier: string(edge.SourceTrustTier), TrustState: string(edge.TrustState),
				Confidence: edge.Confidence, ConflictFlag: edge.ConflictFlag, StanceDelta: edge.StanceDelta, Depth: int(edge.Depth),
			}
			sources = append(sources, edge.SourceTurnIds)
			turnIDs = append(turnIDs, edge.SourceTurnIds...)
			result.Edges = append(result.Edges, detail)
		}
		quotes, err := sourceTurns(ctx, q, tenant, turnIDs)
		if err != nil {
			return err
		}
		for i := range result.Edges {
			attachQuotes(&result.Edges[i], sources[i], quotes)
		}
		return nil
	})
	if err != nil {
		return core.GraphQueryResult{}, err
	}
	return result, nil
}

func nullableUUID(id pgtype.UUID) string {
	if id.Valid {
		return uuid.UUID(id.Bytes).String()
	}
	return ""
}

func timePointer(value pgtype.Timestamptz) *time.Time {
	if value.Valid {
		return &value.Time
	}
	return nil
}

func sourceTurns(ctx context.Context, q *sqlcgen.Queries, tenant string, ids []uuid.UUID) (map[uuid.UUID]sqlcgen.ConversationTurn, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := q.GetTurnsByIDs(ctx, sqlcgen.GetTurnsByIDsParams{TenantID: tenant, Column2: ids})
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]sqlcgen.ConversationTurn, len(rows))
	for _, row := range rows {
		out[row.TurnID] = row
	}
	return out, nil
}

func attachQuotes(detail *core.GraphEdgeDetail, ids []uuid.UUID, turns map[uuid.UUID]sqlcgen.ConversationTurn) {
	for _, id := range ids {
		detail.SourceTurnIDs = append(detail.SourceTurnIDs, id.String())
		if turn, ok := turns[id]; ok && turn.ScopeDomain == detail.ScopeDomain && turn.SessionID == detail.SourceSessionID {
			detail.SourceQuotes = append(detail.SourceQuotes, turn.CleanContent)
		}
	}
}

func exclusiveOverlaps(ctx context.Context, q *sqlcgen.Queries, tenant, scope string, src uuid.UUID, predicate string, from, to pgtype.Timestamptz) ([]sqlcgen.FindActiveExclusiveEdgesRow, error) {
	return q.FindActiveExclusiveEdges(ctx, sqlcgen.FindActiveExclusiveEdgesParams{
		TenantID: tenant, ScopeDomain: scope, SrcEntityID: src, Predicate: predicate, NewValidFrom: from, NewValidTo: to,
	})
}

func (s *Service) ListCandidateFacts(ctx context.Context, tenantID string, scopes []string, includeQuarantined bool, limit int) ([]core.CandidateFact, error) {
	scopes = core.ResolveEffectiveScopes(scopes, "", false)
	if len(scopes) == 0 {
		return nil, nil
	}
	if s.pool == nil {
		return nil, errMemoryDB
	}
	tenant := s.tenant(tenantID)
	var out []core.CandidateFact
	err := store.WithReadOnlyIterativeScanTx(ctx, s.pool, func(q *sqlcgen.Queries) error {
		var err error
		out, err = listCandidateFacts(ctx, q, tenant, scopes, includeQuarantined, governanceLimit(limit, 30))
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func listCandidateFacts(ctx context.Context, q *sqlcgen.Queries, tenant string, scopes []string, includeQuarantined bool, limit int32) ([]core.CandidateFact, error) {
	out := []core.CandidateFact{}
	rows, err := q.ListCandidateEdges(ctx, sqlcgen.ListCandidateEdgesParams{
		TenantID: tenant, AllowedScopes: scopes, IncludeQuarantined: includeQuarantined, MaxResults: limit,
	})
	if err != nil {
		return nil, err
	}
	var turns []uuid.UUID
	for _, row := range rows {
		turns = append(turns, row.SourceTurnIds...)
	}
	quotes, err := sourceTurns(ctx, q, tenant, turns)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		detail := core.GraphEdgeDetail{
			EdgeID: row.EdgeID.String(), ScopeDomain: row.ScopeDomain, SrcEntityID: row.SrcEntityID.String(),
			SrcName: row.SrcName, Predicate: row.Predicate, DstEntityID: nullableUUID(row.DstEntityID), DstName: row.DstName,
			LiteralValue: row.LiteralValue, FactSentence: row.FactSentence, IsExclusive: row.IsExclusive,
			ValidFrom: row.ValidFrom.Time, ValidTo: timePointer(row.ValidTo), ValidUpperInf: row.ValidUpperInf, SystemFrom: row.SystemFrom.Time,
			SourceSessionID: row.SourceSessionID, SourceTrustTier: string(row.SourceTrustTier), TrustState: string(row.TrustState),
			Confidence: row.Confidence, ConflictFlag: row.ConflictFlag, StanceDelta: row.StanceDelta.String,
		}
		attachQuotes(&detail, row.SourceTurnIds, quotes)
		candidate := core.CandidateFact{GraphEdgeDetail: detail}
		if row.IsExclusive {
			overlaps, err := exclusiveOverlaps(ctx, q, tenant, row.ScopeDomain, row.SrcEntityID, row.Predicate, row.ValidFrom, row.ValidTo)
			if err != nil {
				return nil, err
			}
			for _, overlap := range overlaps {
				conflict, err := conflictDetail(ctx, q, tenant, row.SrcName, overlap.EdgeID)
				if err != nil {
					return nil, err
				}
				candidate.ConflictingEdges = append(candidate.ConflictingEdges, conflict)
			}
		}
		out = append(out, candidate)
	}
	return out, nil
}

func conflictDetail(ctx context.Context, q *sqlcgen.Queries, tenant, srcName string, id uuid.UUID) (core.GraphEdgeDetail, error) {
	edge, err := q.GetEdgeByID(ctx, sqlcgen.GetEdgeByIDParams{TenantID: tenant, EdgeID: id})
	if err != nil {
		return core.GraphEdgeDetail{}, err
	}
	item := core.GraphEdgeDetail{
		EdgeID: id.String(), ScopeDomain: edge.ScopeDomain, SrcEntityID: edge.SrcEntityID.String(),
		SrcName: srcName, Predicate: edge.Predicate, DstEntityID: nullableUUID(edge.DstEntityID),
		LiteralValue: edge.LiteralValue.String, FactSentence: edge.FactSentence, IsExclusive: edge.IsExclusive,
		ValidFrom: edge.ValidPeriod.Lower.Time, ValidTo: timePointer(edge.ValidPeriod.Upper), ValidUpperInf: edge.ValidPeriod.UpperType == pgtype.Unbounded,
		SystemFrom: edge.SystemPeriod.Lower.Time, SourceSessionID: edge.SourceSessionID,
		SourceTrustTier: string(edge.SourceTrustTier), TrustState: string(edge.TrustState), ConflictFlag: edge.ConflictFlag,
		Confidence: edge.Confidence, StanceDelta: edge.StanceDelta.String,
	}
	if edge.DstEntityID.Valid {
		dst, err := q.GetEntityByID(ctx, sqlcgen.GetEntityByIDParams{TenantID: tenant, EntityID: edge.DstEntityID.Bytes})
		if err != nil {
			return core.GraphEdgeDetail{}, err
		}
		item.DstName = dst.CanonicalName
	}
	quotes, err := sourceTurns(ctx, q, tenant, edge.SourceTurnIds)
	attachQuotes(&item, edge.SourceTurnIds, quotes)
	return item, err
}

func (s *Service) ReviewCandidateFact(ctx context.Context, req core.FactReviewRequest) (core.FactReviewResult, error) {
	return s.reviewFact(ctx, req, false)
}

func (s *Service) AdminReviewFact(ctx context.Context, req core.FactReviewRequest) (core.FactReviewResult, error) {
	return s.reviewFact(ctx, req, true)
}

func (s *Service) reviewFact(ctx context.Context, req core.FactReviewRequest, admin bool) (core.FactReviewResult, error) {
	var result core.FactReviewResult
	id, err := uuid.Parse(req.EdgeID)
	if err != nil {
		return result, fmt.Errorf("invalid edge ID: %w", err)
	}
	if req.Action != "approve" && req.Action != "reject" {
		return result, errors.New("fact review action must be approve or reject")
	}
	if s.pool == nil {
		return result, errMemoryDB
	}
	tenant := s.tenant(req.TenantID)
	reason, _ := s.clean(req.Reason)
	if strings.TrimSpace(reason) == "" {
		reason = "candidate fact rejected"
	}
	err = store.WithTx(ctx, s.pool, func(tx pgx.Tx, q *sqlcgen.Queries) error {
		if err := lockMemoryWrites(ctx, tx, tenant); err != nil {
			return err
		}
		// The row lock also serializes review with database writers outside the memory service.
		if err := tx.QueryRow(ctx, "SELECT edge_id FROM kg_edges WHERE tenant_id = $1 AND edge_id = $2 FOR UPDATE", tenant, id).Scan(&id); err != nil {
			return err
		}
		edge, err := q.GetEdgeByID(ctx, sqlcgen.GetEdgeByIDParams{TenantID: tenant, EdgeID: id})
		if err != nil {
			return err
		}
		pending := edge.TrustState == sqlcgen.TrustStateEnumCandidate || edge.TrustState == sqlcgen.TrustStateEnumQuarantined
		rejectActive := admin && req.Action == "reject" && (edge.TrustState == sqlcgen.TrustStateEnumVerified || edge.TrustState == sqlcgen.TrustStateEnumCorroborated)
		if edge.SystemPeriod.UpperType != pgtype.Unbounded || (!pending && !rejectActive) {
			return errors.New("edge is no longer an active candidate or quarantined fact")
		}
		result.EdgeID = id.String()
		if req.Action == "reject" {
			if _, err := q.RejectCandidateEdge(ctx, sqlcgen.RejectCandidateEdgeParams{TenantID: tenant, EdgeID: id}); err != nil {
				return err
			}
			tombstone, err := q.InsertTombstone(ctx, sqlcgen.InsertTombstoneParams{
				TenantID: tenant, ScopeDomain: edge.ScopeDomain, TargetKind: "fact", CanonicalKeyHash: canonicalHash(edge.FactSentence),
				RejectedClaim: edge.FactSentence, Reason: reason, EmbeddingModel: optionalText(edge.EmbeddingModel),
				EmbeddingDim: pgtype.Int2{Int16: edge.EmbeddingDim, Valid: edge.Embedding != nil}, Embedding: edge.Embedding,
			})
			if err != nil {
				return err
			}
			result.NewTrustState, result.TombstoneID = "rejected", tombstone.String()
			return nil
		}
		if trustState(edge.SourceTrustTier) == sqlcgen.TrustStateEnumQuarantined && !req.AllowUntrustedBypass {
			return errors.New("fact provenance requires explicit untrusted bypass for promotion")
		}
		var overlaps []sqlcgen.FindActiveExclusiveEdgesRow
		if edge.IsExclusive {
			overlaps, err = exclusiveOverlaps(ctx, q, tenant, edge.ScopeDomain, edge.SrcEntityID, edge.Predicate, edge.ValidPeriod.Lower, edge.ValidPeriod.Upper)
			if err != nil {
				return err
			}
			if err := truncateOverlapping(ctx, q, tenant, edge.ValidPeriod.Lower, overlaps); err != nil {
				return err
			}
		}
		verified, err := q.PromoteCandidateEdge(ctx, sqlcgen.PromoteCandidateEdgeParams{
			TenantID: tenant, EdgeID: id, TargetTrustState: sqlcgen.TrustStateEnumVerified,
		})
		if err != nil {
			return err
		}
		result.NewTrustState = string(verified.TrustState)
		result.SupersededCount = len(overlaps)
		return linkSuperseded(ctx, q, tenant, id, overlaps)
	})
	if err != nil {
		return core.FactReviewResult{}, err
	}
	return result, nil
}

func mentalModelPage(row sqlcgen.MentalModel) core.MentalModelPage {
	return core.MentalModelPage{ModelPageID: row.ModelPageID.String(), ScopeDomain: row.ScopeDomain,
		TopicSlug: row.TopicSlug, Title: row.Title, MarkdownContent: row.MarkdownContent, EvidenceCount: row.EvidenceCount,
		VersionNo: row.VersionNo, Pinned: row.IsPinnedBriefing, UpdatedAt: row.UpdatedAt.Time}
}

func (s *Service) GetMentalModel(ctx context.Context, tenantID string, scopes []string, slug string) (core.MentalModelPage, error) {
	scopes = core.ResolveEffectiveScopes(scopes, "", false)
	if len(scopes) == 0 {
		return core.MentalModelPage{}, pgx.ErrNoRows
	}
	if s.pool == nil {
		return core.MentalModelPage{}, errMemoryDB
	}
	row, err := sqlcgen.New(s.pool).GetMentalModelBySlug(ctx, sqlcgen.GetMentalModelBySlugParams{
		TenantID: s.tenant(tenantID), Column2: scopes, TopicSlug: strings.TrimSpace(slug),
	})
	if err != nil {
		return core.MentalModelPage{}, err
	}
	return mentalModelPage(row), nil
}

func (s *Service) ListActiveGraveyard(ctx context.Context, tenantID string, scopes []string, limit int) ([]core.GraveyardEntry, error) {
	scopes = core.ResolveEffectiveScopes(scopes, "", false)
	if len(scopes) == 0 {
		return nil, nil
	}
	if s.pool == nil {
		return nil, errMemoryDB
	}
	rows, err := sqlcgen.New(s.pool).ListActiveGraveyardRules(ctx, sqlcgen.ListActiveGraveyardRulesParams{
		TenantID: s.tenant(tenantID), Column2: scopes, Limit: governanceLimit(limit, 10),
	})
	if err != nil {
		return nil, err
	}
	var out []core.GraveyardEntry
	for _, row := range rows {
		out = append(out, core.GraveyardEntry{
			RuleID: row.RuleID.String(), Title: row.Title, TriggerCondition: row.TriggerCondition, GuidanceBody: row.GuidanceBody,
			AbandonedApproach: row.AbandonedApproach.String, FailureReason: row.FailureReason.String,
			EffortBurned: row.EffortBurned.Int16, WorkingAlternative: row.WorkingAlternative.String,
		})
	}
	return out, nil
}

func (s *Service) Briefing(ctx context.Context, req core.MemoryBriefingRequest) (core.MemoryBriefing, error) {
	scopes := core.ResolveEffectiveScopes(req.AllowedScopes, req.ActiveMode, req.HasWorkTools)
	result := core.MemoryBriefing{TenantID: s.tenant(req.TenantID), ActiveScopes: scopes}
	if len(scopes) == 0 {
		return result, nil
	}
	if s.pool == nil {
		return core.MemoryBriefing{}, errMemoryDB
	}
	q := sqlcgen.New(s.pool)
	var models []sqlcgen.MentalModel
	var err error
	if req.Topic != "" {
		row, lookupErr := q.GetMentalModelBySlug(ctx, sqlcgen.GetMentalModelBySlugParams{TenantID: result.TenantID, Column2: scopes, TopicSlug: strings.TrimSpace(req.Topic)})
		if lookupErr == nil {
			models = append(models, row)
		} else if !errors.Is(lookupErr, pgx.ErrNoRows) {
			return core.MemoryBriefing{}, lookupErr
		}
	} else {
		models, err = q.ListMentalModelsByScopes(ctx, sqlcgen.ListMentalModelsByScopesParams{TenantID: result.TenantID, Column2: scopes, Limit: 10})
		if err != nil {
			return core.MemoryBriefing{}, err
		}
	}
	for _, model := range models {
		if model.IsPinnedBriefing || req.Topic != "" {
			result.MentalModels = append(result.MentalModels, mentalModelPage(model))
		}
	}
	rows, err := q.ListTopVerifiedFacts(ctx, sqlcgen.ListTopVerifiedFactsParams{TenantID: result.TenantID, Column2: scopes, Limit: 16})
	if err != nil {
		return core.MemoryBriefing{}, err
	}
	for _, row := range rows {
		result.KeyFacts = append(result.KeyFacts, core.MemoryItem{
			ID: row.EdgeID.String(), Kind: "fact", Content: row.FactSentence, ScopeDomain: row.ScopeDomain,
			DisclosureChannel: core.DisclosureChannel(row.DisclosureChannel), MentionPolicy: string(row.MentionPolicy), Score: float64(row.Confidence),
		})
	}
	result.DeadEnds, err = s.ListActiveGraveyard(ctx, result.TenantID, scopes, 10)
	return result, err
}

func (s *Service) ProposeMemoryEdit(ctx context.Context, in core.MemoryEditProposalInput) (core.MemoryEditProposalResult, error) {
	var out core.MemoryEditProposalResult
	table := strings.ToLower(strings.TrimSpace(in.TargetTable))
	switch table {
	case "kg_edges", "kg_entities", "kg_entity_aliases", "memory_episodes", "mental_models", "experience_rules":
	default:
		return out, fmt.Errorf("memory edit target %q is forbidden; L0 and persona_revisions are read-only", table)
	}
	var target pgtype.UUID
	if in.TargetID != "" {
		id, err := uuid.Parse(in.TargetID)
		if err != nil {
			return out, fmt.Errorf("invalid edit target ID: %w", err)
		}
		target = pgtype.UUID{Bytes: id, Valid: true}
	}
	change, err := s.cleanToolCalls(in.ProposedChange)
	if err != nil || len(change) == 0 || change[0] != '{' {
		return out, errors.New("proposed change must be a JSON object")
	}
	reason, _ := s.clean(in.Reason)
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return out, errors.New("edit reason is required")
	}
	if s.pool == nil {
		return out, errMemoryDB
	}
	row, err := sqlcgen.New(s.pool).InsertMemoryEditProposal(ctx, sqlcgen.InsertMemoryEditProposalParams{
		TenantID: s.tenant(in.TenantID), ScopeDomain: scopeDomain(in.ScopeDomain), TargetTable: table,
		TargetID: target, ProposedChange: change, Reason: reason, SourceTrustTier: sqlcgen.SourceTrustTierEnumAssistantDerived,
	})
	if err != nil {
		return out, err
	}
	return core.MemoryEditProposalResult{ProposalID: row.ProposalID.String(), Status: row.Status, CreatedAt: row.CreatedAt.Time}, nil
}

const reflectionInterval = time.Minute

type reflectionQuota struct {
	mu   sync.Mutex
	next map[string]time.Time
}

func (q *reflectionQuota) take(tenant string, now time.Time) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	for id, expires := range q.next {
		if !expires.After(now) {
			delete(q.next, id)
		}
	}
	if _, found := q.next[tenant]; found || len(q.next) >= 1024 {
		return false
	}
	if q.next == nil {
		q.next = make(map[string]time.Time)
	}
	q.next[tenant] = now.Add(reflectionInterval)
	return true
}

func (s *Service) ReflectSynthesis(ctx context.Context, req core.ReflectSynthesisRequest) (core.ReflectSynthesisResult, error) {
	topic, _ := s.clean(req.Topic)
	topic = strings.TrimSpace(topic)
	result := core.ReflectSynthesisResult{Topic: topic}
	if topic == "" {
		return result, errors.New("reflection topic is required")
	}
	scopes := core.ResolveEffectiveScopes(req.AllowedScopes, req.ActiveMode, req.HasWorkTools)
	if len(scopes) == 0 {
		return result, nil
	}
	if s.pool == nil {
		return result, errMemoryDB
	}
	tenant := s.tenant(req.TenantID)
	if !s.reflections.take(tenant, time.Now()) {
		return result, errors.New("reflection quota exceeded")
	}
	// Topic matching runs over verified, explicit evidence and stays local.
	rows, err := s.pool.Query(ctx, `SELECT id, kind, scope_domain, content FROM (
		SELECT episode_id AS id, 'episode' AS kind, scope_domain, summary_text AS content, occurred_at AS recency
		FROM memory_episodes WHERE tenant_id = $1 AND scope_domain = ANY($2::text[])
		  AND trust_state IN ('verified','corroborated') AND lifecycle_state IN ('active','deprioritised')
		  AND disclosure_channel = 'explicit'
		UNION ALL
		SELECT edge_id, 'fact', scope_domain, fact_sentence, created_at
		FROM kg_edges WHERE tenant_id = $1 AND scope_domain = ANY($2::text[])
		  AND trust_state IN ('verified','corroborated') AND upper_inf(system_period)
		  AND valid_period @> now() AND disclosure_channel = 'explicit'
	) evidence WHERE strpos(lower(content), lower($3::text)) > 0
	ORDER BY recency DESC, id LIMIT 12`, tenant, scopes, topic)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	var facts, episodes []string
	var evidenceScopes []string
	for rows.Next() {
		var id uuid.UUID
		var kind, scope, content string
		if err := rows.Scan(&id, &kind, &scope, &content); err != nil {
			return result, err
		}
		result.EvidenceIDs = append(result.EvidenceIDs, id.String())
		if !slices.Contains(evidenceScopes, scope) {
			evidenceScopes = append(evidenceScopes, scope)
		}
		if kind == "fact" && !slices.Contains(facts, content) {
			facts = append(facts, content)
		}
		if kind == "episode" && !slices.Contains(episodes, content) {
			episodes = append(episodes, content)
		}
	}
	if err := rows.Err(); err != nil {
		return result, err
	}
	var sections []string
	if len(facts) > 0 {
		sections = append(sections, "Verified facts\n- "+strings.Join(facts, "\n- "))
	}
	if len(episodes) > 0 {
		sections = append(sections, "Supporting episodes\n- "+strings.Join(episodes, "\n- "))
	}
	result.Synthesized = strings.Join(sections, "\n\n")
	if len(facts) > 0 && len(episodes) > 0 && len(evidenceScopes) == 1 {
		change, err := json.Marshal(map[string]any{"topic": topic, "markdown_content": result.Synthesized, "evidence_ids": result.EvidenceIDs})
		if err != nil {
			return result, err
		}
		proposal, err := s.ProposeMemoryEdit(ctx, core.MemoryEditProposalInput{TenantID: tenant, ScopeDomain: evidenceScopes[0],
			TargetTable: "mental_models", ProposedChange: change, Reason: "evidence-backed reflection"})
		if err != nil {
			return result, err
		}
		result.StagedProposal = proposal.ProposalID
	}
	return result, nil
}
