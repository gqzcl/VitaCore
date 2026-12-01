package memory

import (
	"bytes"
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/pgvector/pgvector-go"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/store"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

var parentheticalAlias = regexp.MustCompile(`^([^()（）]+)(?:\(([^()（）]+)\)|（([^()（）]+)）)$`)

func extractEntityAlias(raw string) (string, string) {
	name := strings.TrimSpace(raw)
	if m := parentheticalAlias.FindStringSubmatch(name); m != nil {
		canonical, alias := strings.TrimSpace(m[1]), strings.TrimSpace(m[2]+m[3])
		if canonical != "" && alias != "" && !strings.EqualFold(canonical, alias) {
			return canonical, alias
		}
	}
	return name, ""
}

// Prepare vectors before taking the tenant write lock. Each distinct name is embedded once per batch.
func (s *Service) factVectors(ctx context.Context, facts []FactTriple, objectEntity func(FactTriple) bool, state sqlcgen.TrustStateEnum, epText string, epVector *pgvector.HalfVector) map[string]*pgvector.HalfVector {
	vectors := make(map[string]*pgvector.HalfVector)
	if state == sqlcgen.TrustStateEnumQuarantined || s.embedder == nil {
		return vectors
	}
	vectors[epText] = epVector
	for _, fact := range facts {
		subject, _ := extractEntityAlias(fact.Subject)
		object, alias := extractEntityAlias(fact.Object)
		texts := []string{fact.Sentence, subject}
		if objectEntity(fact) || alias != "" {
			texts = append(texts, object)
		}
		for _, item := range texts {
			if _, exists := vectors[item]; !exists {
				vectors[item] = s.embed(ctx, item)
			}
		}
	}
	return vectors
}

func entityCandidates(ctx context.Context, q *sqlcgen.Queries, tenant string, scopes []string, name, model string, vector *pgvector.HalfVector) ([]sqlcgen.FindCandidateEntitiesByTrgmOrVecRow, error) {
	return q.FindCandidateEntitiesByTrgmOrVec(ctx, sqlcgen.FindCandidateEntitiesByTrgmOrVecParams{
		TenantID: tenant, AllowedScopes: scopes, QText: name, QVec: vector, EmbeddingModel: model, MaxResults: 20,
	})
}

func aliasEntity(ctx context.Context, q *sqlcgen.Queries, tenant, scope, name string) (uuid.UUID, error) {
	row, err := q.ResolveEntityByAlias(ctx, sqlcgen.ResolveEntityByAliasParams{TenantID: tenant, ScopeDomain: scope, Column3: name})
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, nil
	}
	if err != nil {
		return uuid.Nil, err
	}
	entity, err := q.GetEntityByID(ctx, sqlcgen.GetEntityByIDParams{TenantID: tenant, EntityID: row.EntityID})
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && entity.ScopeDomain != scope) {
		return uuid.Nil, nil
	}
	return entity.EntityID, err
}

func peerUUID(value any) uuid.UUID {
	switch id := value.(type) {
	case [16]byte:
		return uuid.UUID(id)
	case uuid.UUID:
		return id
	case string:
		parsed, _ := uuid.Parse(id)
		return parsed
	}
	return uuid.Nil
}

func cooccurring(ctx context.Context, q *sqlcgen.Queries, tenant string, id uuid.UUID) ([]sqlcgen.ListCooccurringEntitiesRow, error) {
	return q.ListCooccurringEntities(ctx, sqlcgen.ListCooccurringEntitiesParams{TenantID: tenant, EntityID1: id, Limit: 20})
}

func resolveFactEntity(ctx context.Context, q *sqlcgen.Queries, ep sqlcgen.InsertMemoryEpisodeParams, raw, kind string,
	vectors map[string]*pgvector.HalfVector, peers []uuid.UUID, quarantined bool) (uuid.UUID, error) {
	name, alias := extractEntityAlias(raw)
	id, err := aliasEntity(ctx, q, ep.TenantID, ep.ScopeDomain, name)
	if err != nil {
		return uuid.Nil, err
	}
	if id == uuid.Nil && !quarantined {
		rows, err := entityCandidates(ctx, q, ep.TenantID, []string{ep.ScopeDomain}, name, ep.EmbeddingModel, vectors[name])
		if err != nil {
			return uuid.Nil, err
		}
		for _, row := range rows {
			if strings.EqualFold(name, row.CanonicalName) && (kind == "entity" || row.EntityType == kind) {
				id = row.EntityID
				break
			}
		}
		if id == uuid.Nil && alias != "" {
			id, err = aliasEntity(ctx, q, ep.TenantID, ep.ScopeDomain, alias)
			if err != nil {
				return uuid.Nil, err
			}
		}
		if id == uuid.Nil {
			id, err = disambiguateEntity(ctx, q, ep.TenantID, kind, rows, peers)
			if err != nil {
				return uuid.Nil, err
			}
		}
	}
	if id == uuid.Nil {
		id, err = q.UpsertEntity(ctx, sqlcgen.UpsertEntityParams{TenantID: ep.TenantID, ScopeDomain: ep.ScopeDomain,
			EntityType: kind, CanonicalName: name, EmbeddingModel: ep.EmbeddingModel, EmbeddingDim: embeddingDim, Embedding: vectors[name]})
	} else if !quarantined {
		var entity sqlcgen.KgEntity
		entity, err = q.GetEntityByID(ctx, sqlcgen.GetEntityByIDParams{TenantID: ep.TenantID, EntityID: id})
		if err == nil && entity.ScopeDomain != ep.ScopeDomain {
			return uuid.Nil, errors.New("resolved entity belongs to a different scope")
		}
		if err == nil {
			id, err = q.UpsertEntity(ctx, sqlcgen.UpsertEntityParams{TenantID: ep.TenantID, ScopeDomain: ep.ScopeDomain,
				EntityType: entity.EntityType, CanonicalName: entity.CanonicalName, EmbeddingModel: ep.EmbeddingModel, EmbeddingDim: embeddingDim})
		}
		if err == nil && entity.Embedding == nil && strings.EqualFold(name, entity.CanonicalName) && vectors[name] != nil {
			_, err = q.UpdateEntityEmbedding(ctx, sqlcgen.UpdateEntityEmbeddingParams{TenantID: ep.TenantID, EntityID: id,
				EmbeddingModel: ep.EmbeddingModel, EmbeddingDim: embeddingDim, Embedding: vectors[name]})
		}
	}
	if err != nil {
		return uuid.Nil, err
	}
	if alias != "" && !quarantined {
		existing, err := aliasEntity(ctx, q, ep.TenantID, ep.ScopeDomain, alias)
		if err != nil {
			return uuid.Nil, err
		}
		if existing == uuid.Nil {
			err = q.UpsertEntityAlias(ctx, sqlcgen.UpsertEntityAliasParams{TenantID: ep.TenantID, ScopeDomain: ep.ScopeDomain,
				EntityID: id, AliasName: alias, Confidence: 0.8})
			if err != nil {
				return uuid.Nil, err
			}
		}
	}
	return id, nil
}

func disambiguateEntity(ctx context.Context, q *sqlcgen.Queries, tenant, kind string, rows []sqlcgen.FindCandidateEntitiesByTrgmOrVecRow, peers []uuid.UUID) (uuid.UUID, error) {
	var best uuid.UUID
	var bestScore, runnerUp float64
	for _, row := range rows {
		// Semantic proximity alone is insufficient to merge two named entities.
		if (kind != "entity" && row.EntityType != kind) ||
			(row.TrgmScore < 0.8 && (row.TrgmScore < 0.55 || row.VecScore < 0.9)) {
			continue
		}
		score := row.TrgmScore + max(0, row.VecScore)*0.2
		if len(peers) > 0 {
			related, err := cooccurring(ctx, q, tenant, row.EntityID)
			if err != nil {
				return uuid.Nil, err
			}
			for _, peer := range related {
				if slices.Contains(peers, peerUUID(peer.PeerEntityID)) {
					score += 0.2
					break
				}
			}
		}
		if score > bestScore {
			best, bestScore, runnerUp = row.EntityID, score, bestScore
		} else {
			runnerUp = max(runnerUp, score)
		}
	}
	if bestScore-runnerUp < 0.05 {
		return uuid.Nil, nil
	}
	return best, nil
}

type entityBatch struct {
	prior   []uuid.UUID
	current []uuid.UUID
}

func loadEntityBatch(ctx context.Context, tx pgx.Tx, ep sqlcgen.InsertMemoryEpisodeParams, state sqlcgen.TrustStateEnum) (entityBatch, error) {
	var batch entityBatch
	if ep.SourceSessionID == "" || state == sqlcgen.TrustStateEnumQuarantined {
		return batch, nil
	}
	rows, err := tx.Query(ctx, `SELECT src_entity_id, dst_entity_id FROM kg_edges
		WHERE tenant_id = $1 AND scope_domain = $2 AND source_session_id = $3
		  AND trust_state IN ('candidate','verified','corroborated') AND upper_inf(system_period)
		ORDER BY created_at DESC, edge_id DESC LIMIT 16`, ep.TenantID, ep.ScopeDomain, ep.SourceSessionID)
	if err != nil {
		return batch, err
	}
	defer rows.Close()
	for rows.Next() {
		var src uuid.UUID
		var dst pgtype.UUID
		if err := rows.Scan(&src, &dst); err != nil {
			return batch, err
		}
		addEntity(&batch.prior, src)
		if dst.Valid {
			addEntity(&batch.prior, dst.Bytes)
		}
	}
	return batch, rows.Err()
}

func (b *entityBatch) peers() []uuid.UUID {
	return slices.Concat(b.prior, b.current)
}

func (b *entityBatch) recordCooccurrences(ctx context.Context, q *sqlcgen.Queries, tenant, scope string) error {
	pairs := make(map[[2]uuid.UUID]bool)
	peers := b.peers()
	for _, current := range b.current {
		for _, peer := range peers {
			if current == peer {
				continue
			}
			pair := [2]uuid.UUID{current, peer}
			if bytes.Compare(current[:], peer[:]) > 0 {
				pair = [2]uuid.UUID{peer, current}
			}
			if pairs[pair] {
				continue
			}
			pairs[pair] = true
			if err := q.UpsertEntityCooccurrence(ctx, sqlcgen.UpsertEntityCooccurrenceParams{
				TenantID: tenant, ScopeDomain: scope, EntityA: pair[0], EntityB: pair[1],
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

func addEntity(ids *[]uuid.UUID, id uuid.UUID) {
	if !slices.Contains(*ids, id) {
		*ids = append(*ids, id)
	}
}

func (s *Service) RegisterAlias(ctx context.Context, in core.EntityAliasInput) (string, error) {
	name, _ := s.clean(in.CanonicalName)
	alias, _ := s.clean(in.AliasName)
	kind, _ := s.clean(in.EntityType)
	name, alias, kind = strings.TrimSpace(name), strings.TrimSpace(alias), strings.TrimSpace(kind)
	if name == "" || alias == "" {
		return "", errors.New("canonical name and alias are required")
	}
	if kind == "" {
		kind = "entity"
	}
	if s.pool == nil {
		return "", errMemoryDB
	}
	tenant, scope := s.tenant(in.TenantID), scopeDomain(in.ScopeDomain)
	model, vector := embeddingSpace(s.embedder), s.embed(ctx, name)
	confidence := in.Confidence
	if confidence == 0 {
		confidence = 1
	}
	var id uuid.UUID
	err := store.WithTx(ctx, s.pool, func(tx pgx.Tx, q *sqlcgen.Queries) error {
		if err := lockMemoryWrites(ctx, tx, tenant); err != nil {
			return err
		}
		var err error
		id, err = q.UpsertEntity(ctx, sqlcgen.UpsertEntityParams{TenantID: tenant, ScopeDomain: scope, EntityType: kind,
			CanonicalName: name, EmbeddingModel: model, EmbeddingDim: embeddingDim, Embedding: vector})
		if err != nil {
			return err
		}
		if vector != nil {
			entity, err := q.GetEntityByID(ctx, sqlcgen.GetEntityByIDParams{TenantID: tenant, EntityID: id})
			if err != nil {
				return err
			}
			if entity.Embedding == nil {
				if _, err := q.UpdateEntityEmbedding(ctx, sqlcgen.UpdateEntityEmbeddingParams{TenantID: tenant, EntityID: id,
					EmbeddingModel: model, EmbeddingDim: embeddingDim, Embedding: vector}); err != nil {
					return err
				}
			}
		}
		// Preserve the stored spelling when explicitly reassigning a case-insensitive alias.
		if err := tx.QueryRow(ctx, `SELECT COALESCE((SELECT alias_name FROM kg_entity_aliases
			WHERE tenant_id=$1 AND scope_domain=$2 AND lower(alias_name)=lower($3) ORDER BY alias_name LIMIT 1), $3)`,
			tenant, scope, alias).Scan(&alias); err != nil {
			return err
		}
		return q.UpsertEntityAlias(ctx, sqlcgen.UpsertEntityAliasParams{TenantID: tenant, ScopeDomain: scope,
			EntityID: id, AliasName: alias, Confidence: boundedScore(confidence)})
	})
	if err != nil {
		return "", err
	}
	return id.String(), nil
}
