package memory

import (
	"context"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

// Follow at most two disclosed lesson-to-lesson edges per search hit.
// At the boundary check for a successor without fetching its content.
// History is a snapshot, not a request for today's recommendation.
func resolveCorrections(ctx context.Context, tx pgx.Tx, req core.RecallRequest, rows []sqlcgen.HybridRecallRow, resolved map[string]bool) ([]sqlcgen.HybridRecallRow, error) {
	if req.TimeWindow != nil || req.AsOfTime != nil {
		return rows, nil
	}
	var ids []uuid.UUID
	for _, r := range rows {
		if r.IsLesson && r.HasCorrection && r.DisclosureChannel == "explicit" && (r.MentionPolicy == "proactive_ok" || r.MentionPolicy == "explicit_ask_only" && queryMentionsItem(req.QueryText, r.Content)) && (!req.Automatic || queryMentionsItem(req.QueryText, r.Content)) {
			ids = append(ids, r.ItemID)
		}
	}
	if len(ids) == 0 {
		return slices.DeleteFunc(rows, func(r sqlcgen.HybridRecallRow) bool { return r.HasCorrection }), nil
	}
	result, err := tx.Query(ctx, `WITH RECURSIVE visible AS NOT MATERIALIZED (
 SELECT episode_id,scope_domain,summary_text,occurred_at,source_session_id,source_trust_tier,mention_policy
 FROM memory_episodes WHERE tenant_id=$1 AND thematic_scope='lesson' AND lifecycle_state='active'
 AND trust_state IN ('verified','corroborated') AND disclosure_channel='explicit'
 AND (mention_policy='proactive_ok' OR (mention_policy='explicit_ask_only' AND length($3::text)>=2 AND strpos(lower(summary_text),lower($3))>0))
 ), successors AS NOT MATERIALIZED (
 SELECT l.to_id AS prior,n.episode_id,n.scope_domain FROM memory_links l
 JOIN visible n ON n.episode_id=l.from_id WHERE l.tenant_id=$1 AND l.relation='corrects'
 ), chain(root,prior,id,scope,depth) AS (
 SELECT episode_id,episode_id,episode_id,scope_domain,0 FROM visible WHERE episode_id=ANY($2::uuid[])
 UNION SELECT c.root,c.id,s.episode_id,c.scope,c.depth+1 FROM chain c
 JOIN successors s ON s.prior=c.id AND s.scope_domain=c.scope WHERE c.depth<2)
 SELECT c.root,c.prior,n.episode_id,n.summary_text,n.occurred_at,n.source_session_id,n.source_trust_tier,n.mention_policy,
 c.depth=2 AND EXISTS (SELECT FROM successors s WHERE s.prior=c.id AND s.scope_domain=c.scope)
 FROM chain c JOIN visible n ON n.episode_id=c.id WHERE c.depth>0
 ORDER BY n.occurred_at DESC,n.episode_id DESC`, req.TenantID, ids, strings.TrimSpace(req.QueryText))
	if err != nil {
		return nil, err
	}
	defer result.Close()
	var edges []correctionEdge
	for result.Next() {
		var root, prior uuid.UUID
		var r sqlcgen.HybridRecallRow
		var tier, policy string
		if err := result.Scan(&root, &prior, &r.ItemID, &r.Content, &r.TimeStart, &r.SourceSessionID, &tier, &policy, &r.HasCorrection); err != nil {
			return nil, err
		}
		r.SourceTrustTier = sqlcgen.SourceTrustTierEnum(tier)
		r.MentionPolicy = sqlcgen.MentionPolicyEnum(policy)
		edges = append(edges, correctionEdge{root, prior, r})
	}
	if err := result.Err(); err != nil {
		return nil, err
	}
	return replaceCorrected(rows, edges, resolved), nil
}

type correctionEdge struct {
	root, prior uuid.UUID
	next        sqlcgen.HybridRecallRow
}

// Only visible leaves survive. A cycle or a truncated branch has no recommendation.
func replaceCorrected(rows []sqlcgen.HybridRecallRow, edges []correctionEdge, resolved map[string]bool) []sqlcgen.HybridRecallRow {
	superseded := map[uuid.UUID]bool{}
	for _, edge := range edges {
		superseded[edge.prior] = true
	}
	latest := map[uuid.UUID][]sqlcgen.HybridRecallRow{}
	for _, e := range edges {
		if !e.next.HasCorrection && !superseded[e.next.ItemID] {
			latest[e.root] = append(latest[e.root], e.next)
			resolved[e.next.ItemID.String()] = true
		}
	}

	out := slices.DeleteFunc(slices.Clone(rows), func(r sqlcgen.HybridRecallRow) bool { return r.HasCorrection || superseded[r.ItemID] })
	seen := map[uuid.UUID]bool{}
	for _, r := range out {
		seen[r.ItemID] = true
	}
	for _, r := range rows {
		if !r.HasCorrection {
			continue
		}
		for _, n := range latest[r.ItemID] {
			if seen[n.ItemID] {
				continue
			}
			seen[n.ItemID] = true
			n.ScopeDomain, n.ItemKind, n.DisclosureChannel, n.IsLesson = r.ScopeDomain, "episode", "explicit", true
			n.LexicalRank, n.SemanticRank, n.GraphRank, n.Modulation = r.LexicalRank, r.SemanticRank, r.GraphRank, r.Modulation
			out = append(out, n)
		}
	}
	return out
}
