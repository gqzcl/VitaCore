package dream

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

func (d stageData) light(ctx context.Context, tx pgx.Tx) ([]proposal, error) {
	type duplicateGroup struct {
		scope, channel, policy string
	}
	type canonical struct {
		ep     sqlcgen.MemoryEpisode
		tokens map[string]bool
	}
	kept := make(map[duplicateGroup][]canonical)
	var proposals []proposal
	// Prefer pinned rows, then the earliest stable representative.
	episodes := slices.Clone(d.episodes)
	slices.SortStableFunc(episodes, func(a, b sqlcgen.MemoryEpisode) int {
		if a.IsPinned == b.IsPinned {
			return 0
		}
		if a.IsPinned {
			return -1
		}
		return 1
	})
	for _, ep := range episodes {
		if ep.LifecycleState != "active" || !cleanTier(ep.SourceTrustTier) || ep.TrustState == "rejected" || ep.TrustState == "quarantined" {
			continue
		}
		group := duplicateGroup{ep.ScopeDomain, string(ep.DisclosureChannel), string(ep.MentionPolicy)}
		tokens := tokenSet(ep.SummaryText)
		index := slices.IndexFunc(kept[group], func(c canonical) bool {
			return c.ep.TrustState == ep.TrustState && similar(c.tokens, tokens)
		})
		if index < 0 || ep.IsPinned {
			kept[group] = append(kept[group], canonical{ep, tokens})
			continue
		}
		keep := kept[group][index].ep.EpisodeID
		p, err := existingProposal(ctx, tx, d.tenant, "light", "dedup_episode", "low_auto",
			rowKey{Table: episodesTable, ID: ep.EpisodeID},
			episodeChange{TargetState: "deprioritised", Retention: ep.RetentionScore, KeepID: &keep}, nil)
		if err != nil {
			return nil, err
		}
		proposals = append(proposals, p)
	}

	pairs, err := d.cooccurrences(ctx, tx)
	return append(proposals, pairs...), err
}

type entityName struct {
	ID          uuid.UUID
	Scope, Name string
}

func mentions(text, name string) bool {
	for _, r := range name {
		if unicode.Is(unicode.Han, r) {
			return strings.Contains(strings.ToLower(text), strings.ToLower(name))
		}
	}
	needle := strings.Join(words(name), " ")
	return needle != "" && strings.Contains(" "+strings.Join(words(text), " ")+" ", " "+needle+" ")
}

type sessionKey struct{ scope, id string }

type sessionMention struct {
	at    time.Time
	turns []uuid.UUID
}

func (d stageData) cooccurrences(ctx context.Context, tx pgx.Tx) ([]proposal, error) {
	rows, err := tx.Query(ctx, `SELECT entity_id, scope_domain, canonical_name FROM kg_entities
		WHERE tenant_id = $1
		UNION
		SELECT a.entity_id, a.scope_domain, a.alias_name FROM kg_entity_aliases a
		JOIN kg_entities e USING (tenant_id, scope_domain, entity_id) WHERE a.tenant_id = $1
		ORDER BY 1, 2, 3`, d.tenant)
	if err != nil {
		return nil, err
	}
	names, err := pgx.CollectRows(rows, pgx.RowToStructByPos[entityName])
	if err != nil {
		return nil, err
	}
	byScope := make(map[string][]entityName)
	for _, name := range names {
		byScope[name.Scope] = append(byScope[name.Scope], name)
	}

	sessions := make(map[sessionKey]map[uuid.UUID]sessionMention)
	record := func(turn sqlcgen.ConversationTurn, entityID uuid.UUID) {
		session := sessionKey{turn.ScopeDomain, turn.SessionID}
		if sessions[session] == nil {
			sessions[session] = make(map[uuid.UUID]sessionMention)
		}
		m := sessions[session][entityID]
		if turn.CreatedAt.Time.After(m.at) {
			m.at = turn.CreatedAt.Time
		}
		if !slices.Contains(m.turns, turn.TurnID) {
			m.turns = append(m.turns, turn.TurnID)
		}
		sessions[session][entityID] = m
	}
	for _, turn := range d.turns {
		if !cleanTier(turn.SourceTrustTier) || d.noninteractive[turn.SessionID] {
			continue
		}
		for _, entity := range byScope[turn.ScopeDomain] {
			if entity.Name != "" && mentions(turn.CleanContent, entity.Name) {
				record(turn, entity.ID)
			}
		}
	}
	if err := d.edgeMentions(ctx, tx, record); err != nil {
		return nil, err
	}

	pairs := make(map[rowKey]map[string]sessionMention)
	var keys []rowKey
	for session, entities := range sessions {
		var ids []uuid.UUID
		for id := range entities {
			ids = append(ids, id)
		}
		slices.SortFunc(ids, compareUUID)
		for i, first := range ids {
			for _, second := range ids[i+1:] {
				key := rowKey{Table: pairsTable, Scope: session.scope, ID: first, Second: second}
				if pairs[key] == nil {
					pairs[key] = make(map[string]sessionMention)
					keys = append(keys, key)
				}
				a, b := entities[first], entities[second]
				at := a.at
				if b.at.After(at) {
					at = b.at
				}
				pairs[key][session.id] = sessionMention{at, slices.Concat(a.turns, b.turns)}
			}
		}
	}
	slices.SortFunc(keys, func(a, b rowKey) int {
		if order := strings.Compare(a.Scope, b.Scope); order != 0 {
			return order
		}
		if order := compareUUID(a.ID, b.ID); order != 0 {
			return order
		}
		return compareUUID(a.Second, b.Second)
	})
	var proposals []proposal
	for _, key := range keys {
		before, err := readRow(ctx, tx, d.tenant, key, false)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
		change := pairChange{Scope: key.Scope, First: key.ID, Second: key.Second}
		if before != nil {
			if err := json.Unmarshal(before, &change); err != nil {
				return nil, err
			}
		}
		previous := change.Last
		var ids []string
		for id := range pairs[key] {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		for _, id := range ids {
			occurrence := pairs[key][id]
			if !occurrence.at.After(previous) {
				continue
			}
			change.Count++
			change.Sessions = append(change.Sessions, id)
			change.Turns = append(change.Turns, occurrence.turns...)
			if occurrence.at.After(change.Last) {
				change.Last = occurrence.at
			}
		}
		if len(change.Sessions) != 0 {
			proposals = append(proposals, proposal{
				phase: "light", action: "update_cooccurrence", risk: "low_auto", target: key, before: before, after: change,
			})
		}
	}
	return proposals, nil
}

// Edges can associate an entity with a session even when the turn refers
// to it indirectly. Only grounded edges with clean provenance contribute.
func (d stageData) edgeMentions(ctx context.Context, tx pgx.Tx, record func(sqlcgen.ConversationTurn, uuid.UUID)) error {
	if len(d.turns) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, 0, len(d.turns))
	inWindow := make(map[uuid.UUID]bool, len(d.turns))
	for _, turn := range d.turns {
		ids = append(ids, turn.TurnID)
		inWindow[turn.TurnID] = true
	}
	rows, err := tx.Query(ctx, `SELECT e.src_entity_id, e.dst_entity_id, e.source_session_id, e.scope_domain,
		e.source_trust_tier, e.source_turn_ids, e.fact_sentence
		FROM kg_edges e JOIN kg_entities src ON
			src.entity_id = e.src_entity_id AND src.tenant_id = e.tenant_id AND src.scope_domain = e.scope_domain
		LEFT JOIN kg_entities dst ON
			dst.entity_id = e.dst_entity_id AND dst.tenant_id = e.tenant_id AND dst.scope_domain = e.scope_domain
		WHERE e.tenant_id = $1 AND e.source_turn_ids && $2::uuid[] AND upper_inf(e.system_period)
		AND e.trust_state IN ('candidate', 'verified', 'corroborated') AND NOT e.conflict_flag
		AND (e.dst_entity_id IS NULL OR dst.entity_id IS NOT NULL)
		ORDER BY e.edge_id`, d.tenant, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var src uuid.UUID
		var dst pgtype.UUID
		var session, scope, quote string
		var tier sqlcgen.SourceTrustTierEnum
		var lineage []uuid.UUID
		if err := rows.Scan(&src, &dst, &session, &scope, &tier, &lineage, &quote); err != nil {
			return err
		}
		if strings.TrimSpace(quote) == "" || !cleanTier(tier) || !d.cleanLineage(lineage, session, scope) {
			continue
		}
		for _, id := range lineage {
			turn := d.byTurn[id]
			if inWindow[id] && strings.Contains(turn.CleanContent, quote) {
				record(turn, src)
				if dst.Valid {
					record(turn, uuid.UUID(dst.Bytes))
				}
			}
		}
	}
	return rows.Err()
}

func compareUUID(a, b uuid.UUID) int {
	return slices.Compare(a[:], b[:])
}
