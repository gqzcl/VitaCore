package memory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/insight"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

type reflectionRow = sqlcgen.ReflectionEvidenceRow

const reflectionReason = "evidence-backed reflection"

func invalidateReflections(ctx context.Context, tx pgx.Tx, tenant string, changed []uuid.UUID) error {
	if err := invalidateSummaryDrafts(ctx, tx, tenant, changed); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `WITH invalidated AS (UPDATE memory_edit_proposals p
		SET proposed_change='{"redacted":true,"reason":"evidence_changed"}'::jsonb,
		    status=CASE WHEN status='pending' THEN 'rejected' ELSE status END,
		    decided_at=coalesce(decided_at,now())
		WHERE p.tenant_id=$1 AND p.target_table='mental_models' AND p.reason=$2
		AND EXISTS (SELECT 1 FROM jsonb_array_elements_text(
			CASE WHEN jsonb_typeof(p.proposed_change->'evidence_ids')='array'
			THEN p.proposed_change->'evidence_ids' ELSE '[]'::jsonb END) AS ref(id)
			CROSS JOIN LATERAL (SELECT CASE WHEN pg_input_is_valid(ref.id,'uuid') THEN ref.id::uuid END AS id) typed
			WHERE typed.id=ANY($3::uuid[]) OR NOT EXISTS (
				SELECT 1 FROM memory_episodes e WHERE e.tenant_id=p.tenant_id AND e.episode_id=typed.id
				  AND e.scope_domain=p.scope_domain AND e.lifecycle_state IN ('active','deprioritised')
				  AND e.trust_state IN ('verified','corroborated')
				UNION ALL
				SELECT 1 FROM kg_edges g WHERE g.tenant_id=p.tenant_id AND g.edge_id=typed.id
				  AND g.scope_domain=p.scope_domain AND upper_inf(g.system_period)
				  AND g.trust_state IN ('verified','corroborated')
			)) RETURNING proposal_id, scope_domain, status)
		DELETE FROM mental_models m USING invalidated p
		WHERE p.status='accepted' AND m.tenant_id=$1 AND m.scope_domain=p.scope_domain
		  AND m.topic_slug='reflection-' || p.proposal_id::text`, tenant, reflectionReason, changed)
	return err
}

func (s *Service) ReflectSynthesis(ctx context.Context, req core.ReflectSynthesisRequest) (core.ReflectSynthesisResult, error) {
	topic, _ := s.clean(req.Topic)
	topic = strings.TrimSpace(topic)
	if req.TimeWindow == nil {
		if trimmed, win := resolveRecallTime(topic, core.RecallRequest{}, time.Now()); win != nil && trimmed != "" {
			topic, req.TimeWindow = trimmed, win
		}
	}
	result := core.ReflectSynthesisResult{Topic: topic, TimeWindow: req.TimeWindow}
	if topic == "" || len(topic) > 512 {
		return result, errors.New("reflection topic is required (max 512 bytes)")
	}
	if !req.TimeWindow.Valid() {
		return result, errors.New("invalid reflection time window")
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
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	opts := pgx.TxOptions{}
	if req.ReadOnly {
		opts = pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}
	}
	err := pgx.BeginTxFunc(ctx, s.pool, opts, func(tx pgx.Tx) error {
		if !req.ReadOnly {
			if err := lockMemoryWrites(ctx, tx, tenant); err != nil {
				return err
			}
		}
		q := sqlcgen.New(tx)
		rows, err := gatherEvidence(ctx, q, tenant, scopes, &result)
		if err != nil {
			return err
		}
		// Render only the display copy. Review digests always use canonical content.
		if req.ReadOnly {
			names, err := ReadParticipants(ctx, q, tenant)
			if err != nil {
				return err
			}
			for i, v := range rows {
				rows[i].Content = names.render(v.Content, v.ScopeDomain)
			}
		}
		analyzeEvidence(&result, rows)
		result.Synthesized = renderReflection(result)
		if req.ReadOnly || !canStageReflection(rows, result) {
			return nil
		}
		scope := rows[0].ScopeDomain
		draft, err := json.Marshal(reflectionDraft{topic, result.Synthesized, result.EvidenceIDs, req.TimeWindow})
		if err != nil {
			return err
		}
		proposal, err := s.proposeEdit(ctx, q, core.MemoryEditProposalInput{TenantID: tenant, ScopeDomain: scope, TargetTable: "mental_models", ProposedChange: draft, Reason: reflectionReason})
		if err != nil {
			return err
		}
		result.StagedProposal = proposal.ProposalID
		return nil
	})
	if err != nil {
		return core.ReflectSynthesisResult{}, err
	}
	return result, nil
}

type reflectionDraft struct {
	Topic       string             `json:"topic"`
	Markdown    string             `json:"markdown_content"`
	EvidenceIDs []string           `json:"evidence_ids"`
	TimeWindow  *core.RecallWindow `json:"time_window"`
}

func canStageReflection(rows []reflectionRow, result core.ReflectSynthesisResult) bool {
	if len(result.Conflicts) > 0 || len(rows) == 0 {
		return false
	}
	var fact, episode bool
	for _, row := range rows {
		if row.ScopeDomain != rows[0].ScopeDomain {
			return false
		}
		fact = fact || row.Kind == "fact"
		episode = episode || row.Kind == "episode"
	}
	return fact && episode || len(result.Observations) > 0
}

func (s *Service) applyReflection(ctx context.Context, tx pgx.Tx, tenant string, prop core.MemoryEditProposalRecord) error {
	var draft reflectionDraft
	if json.Unmarshal(prop.ProposedChange, &draft) != nil || draft.Topic == "" || len(draft.Topic) > 512 || !draft.TimeWindow.Valid() {
		return ErrMemoryChanged
	}
	result := core.ReflectSynthesisResult{Topic: draft.Topic, TimeWindow: draft.TimeWindow}
	rows, err := gatherEvidence(ctx, sqlcgen.New(tx), tenant, []string{prop.ScopeDomain}, &result)
	if err != nil {
		return err
	}
	analyzeEvidence(&result, rows)
	if !canStageReflection(rows, result) || !slices.Equal(result.EvidenceIDs, draft.EvidenceIDs) {
		return ErrMemoryChanged
	}
	markdown, _ := s.clean(renderReflection(result))
	if markdown != draft.Markdown {
		return ErrMemoryChanged
	}
	ids := make([]uuid.UUID, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	_, err = tx.Exec(ctx, `WITH sources AS (
		SELECT episode_id AS id, source_session_id, source_turn_ids, false AS fact
		FROM memory_episodes WHERE tenant_id=$1 AND scope_domain=$2 AND episode_id=ANY($6::uuid[])
		UNION ALL
		SELECT edge_id, source_session_id, source_turn_ids, true
		FROM kg_edges WHERE tenant_id=$1 AND scope_domain=$2 AND edge_id=ANY($6::uuid[])
	)
	INSERT INTO mental_models (tenant_id, scope_domain, topic_slug, title, markdown_content,
		evidence_count, source_edge_ids, evidence_session_ids, evidence_turn_ids)
	VALUES ($1, $2, $3, $4, $5, cardinality($6::uuid[]),
		ARRAY(SELECT id FROM sources WHERE fact),
		ARRAY(SELECT DISTINCT source_session_id FROM sources WHERE source_session_id <> ''),
		ARRAY(SELECT DISTINCT unnest(source_turn_ids) FROM sources))`,
		tenant, prop.ScopeDomain, "reflection-"+prop.ProposalID, draft.Topic, markdown, ids)
	return err
}

func gatherEvidence(ctx context.Context, q *sqlcgen.Queries, tenant string, scopes []string, result *core.ReflectSynthesisResult) ([]reflectionRow, error) {
	params := sqlcgen.ReflectionEvidenceParams{TenantID: tenant, Scopes: scopes, Terms: []string{result.Topic}, TermScopes: []string{""}, Excluded: []uuid.UUID{}, MaxResults: 24}
	if window := result.TimeWindow; window != nil {
		params.WindowStart, params.WindowEnd = timestamp(window.Start), timestamp(window.End)
	}
	var evidence []reflectionRow
	remaining := 3000
	for round, strategy := range []string{"topic", "neighbors_and_causes", "history_and_counterevidence"} {
		params.History = round == 2
		candidates, err := q.ReflectionEvidence(ctx, params)
		if err != nil {
			return nil, err
		}
		before := len(evidence)
		for _, row := range candidates {
			if row.MentionPolicy == "explicit_ask_only" && !queryMentionsItem(result.Topic, row.Content) {
				continue
			}
			cost := core.EstimateTokens(row.Content)
			if cost > remaining {
				continue
			}
			remaining -= cost
			evidence = append(evidence, row)
			params.Excluded = append(params.Excluded, row.ID)
			if len(evidence)-before == 8 {
				break
			}
		}
		result.Rounds = append(result.Rounds, core.ReflectionRound{Strategy: strategy, Added: len(evidence) - before})
		if len(evidence) == 0 || remaining <= 0 {
			break
		}
		params.Anchors = params.Excluded
		params.Terms, params.TermScopes = nil, nil
		addTerm := func(term, scope string) {
			if len(params.Terms) >= 12 || strings.EqualFold(term, result.Topic) {
				return
			}
			for index, known := range params.Terms {
				if params.TermScopes[index] == scope && insight.Key(known) == insight.Key(term) {
					return
				}
			}
			params.Terms = append(params.Terms, term)
			params.TermScopes = append(params.TermScopes, scope)
		}
		for _, row := range evidence[before:] {
			for _, link := range insight.Links(row.Content) {
				addTerm(link.Cause, row.ScopeDomain)
				addTerm(link.Effect, row.ScopeDomain)
			}
			for _, rule := range insight.Directives(row.Content) {
				addTerm(rule.Action, row.ScopeDomain)
			}
		}
	}
	return evidence, nil
}

func analyzeEvidence(result *core.ReflectSynthesisResult, rows []reflectionRow) {
	var sources []insight.Source
	type claim struct {
		scope, cause, effect string
		denied               bool
	}
	claims := map[claim]int{}
	type policy struct {
		scope, context, action string
		forbidden              bool
	}
	policies := map[policy]string{}
	for _, row := range rows {
		id := row.ID.String()
		entry := core.ReflectionEvidence{ID: id, Scope: row.ScopeDomain, Kind: row.Kind, Content: row.Content, Source: string(row.SourceTrustTier)}
		if row.Kind == "episode" {
			entry.OccurredAt = timePointer(row.EventTime)
			sources = append(sources, insight.Source{ID: id, Session: row.SourceSessionID, Scope: row.ScopeDomain, Text: row.Content})
		} else {
			entry.ValidFrom, entry.ValidTo = timePointer(row.EventTime), timePointer(row.ValidTo)
		}
		result.EvidenceIDs = append(result.EvidenceIDs, id)
		result.Evidence = append(result.Evidence, entry)
		if row.Contested {
			result.Conflicts = append(result.Conflicts, core.EvidenceRelation{Kind: "pending_conflict", Scope: row.ScopeDomain, From: row.Content, To: "待裁决，不采信候选值", EvidenceIDs: []string{id}})
		}
		if row.Kind == "episode" {
			for _, rule := range insight.Directives(row.Content) {
				key := policy{row.ScopeDomain, insight.Key(rule.Context), insight.Key(rule.Action), rule.Forbidden}
				if policies[key] != "" {
					continue
				}
				policies[key] = id
				key.forbidden = !key.forbidden
				if other := policies[key]; other != "" {
					result.Conflicts = append(result.Conflicts, core.EvidenceRelation{Kind: "directive_disagreement", Scope: row.ScopeDomain, From: rule.Context + "必须 " + rule.Action, To: rule.Context + "禁止 " + rule.Action, EvidenceIDs: []string{other, id}})
				}
			}
		}
		for _, link := range insight.Links(row.Content) {
			key := claim{row.ScopeDomain, insight.Key(link.Cause), insight.Key(link.Effect), link.Denied}
			if index, ok := claims[key]; ok {
				rel := &result.Relations[index]
				if !slices.Contains(rel.EvidenceIDs, id) {
					rel.EvidenceIDs = append(rel.EvidenceIDs, id)
				}
				continue
			}
			kind := "reported_cause"
			if link.Denied {
				kind = "denied_cause"
			}
			relation := core.EvidenceRelation{Kind: kind, Scope: row.ScopeDomain, From: link.Cause, To: link.Effect, EvidenceIDs: []string{id}}
			opposite := key
			opposite.denied = !key.denied
			if index, ok := claims[opposite]; ok {
				result.Conflicts = append(result.Conflicts, core.EvidenceRelation{Kind: "causal_disagreement", Scope: row.ScopeDomain, From: link.Cause, To: link.Effect, EvidenceIDs: []string{result.Relations[index].EvidenceIDs[0], id}})
			}
			claims[key] = len(result.Relations)
			result.Relations = append(result.Relations, relation)
		}
	}
	result.Observations = insight.Observe(sources)
	detectCausalConflicts(result)
	if len(result.Conflicts) == 0 {
		joinCauses(result)
	}
	temporalRelations(result, rows)
}

type causalEdge struct {
	from, to string
	rel      core.EvidenceRelation
}

func causalGraph(relations []core.EvidenceRelation) (map[string]map[string][]causalEdge, map[string][]core.EvidenceRelation, map[string]map[[2]string]bool) {
	adj := map[string]map[string][]causalEdge{}
	denied := map[string][]core.EvidenceRelation{}
	direct := map[string]map[[2]string]bool{}
	for _, rel := range relations {
		u, v := insight.Key(rel.From), insight.Key(rel.To)
		if u == "" || v == "" {
			continue
		}
		switch rel.Kind {
		case "reported_cause":
			if adj[rel.Scope] == nil {
				adj[rel.Scope] = map[string][]causalEdge{}
				direct[rel.Scope] = map[[2]string]bool{}
			}
			adj[rel.Scope][u] = append(adj[rel.Scope][u], causalEdge{from: u, to: v, rel: rel})
			direct[rel.Scope][[2]string{u, v}] = true
		case "denied_cause":
			denied[rel.Scope] = append(denied[rel.Scope], rel)
		}
	}
	return adj, denied, direct
}

func findCausalPath(adj map[string][]causalEdge, start, target string) ([]core.EvidenceRelation, bool) {
	if start == "" || target == "" {
		return nil, false
	}
	type step struct {
		node string
		path []core.EvidenceRelation
	}
	visited := map[string]bool{start: true}
	queue := []step{{node: start}}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, edge := range adj[cur.node] {
			nextPath := append(slices.Clone(cur.path), edge.rel)
			if edge.to == target {
				return nextPath, true
			}
			if !visited[edge.to] {
				visited[edge.to] = true
				queue = append(queue, step{node: edge.to, path: nextPath})
			}
		}
	}
	return nil, false
}

func mergeEvidenceIDs(rels ...core.EvidenceRelation) []string {
	var ids []string
	for _, rel := range rels {
		for _, id := range rel.EvidenceIDs {
			if id != "" && !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}
	return ids
}

func detectCausalConflicts(result *core.ReflectSynthesisResult) {
	adj, _, direct := causalGraph(result.Relations)
	seenCycle := map[string]bool{}
	for _, rel := range result.Relations {
		if rel.Kind != "reported_cause" {
			continue
		}
		u, v := insight.Key(rel.From), insight.Key(rel.To)
		if u == "" || v == "" {
			continue
		}
		path, ok := findCausalPath(adj[rel.Scope], v, u)
		if !ok {
			continue
		}
		nodes := []string{u, v}
		for _, edge := range path {
			if key := insight.Key(edge.To); !slices.Contains(nodes, key) {
				nodes = append(nodes, key)
			}
		}
		slices.Sort(nodes)
		sig := rel.Scope + "\x00" + strings.Join(nodes, "\x00")
		if seenCycle[sig] {
			continue
		}
		seenCycle[sig] = true
		all := append([]core.EvidenceRelation{rel}, path...)
		result.Conflicts = append(result.Conflicts, core.EvidenceRelation{
			Kind:        "causal_disagreement",
			Scope:       rel.Scope,
			From:        rel.From,
			To:          rel.To,
			EvidenceIDs: mergeEvidenceIDs(all...),
		})
	}
	for _, rel := range result.Relations {
		if rel.Kind != "denied_cause" {
			continue
		}
		u, v := insight.Key(rel.From), insight.Key(rel.To)
		if u == "" || v == "" || direct[rel.Scope][[2]string{u, v}] {
			continue
		}
		path, ok := findCausalPath(adj[rel.Scope], u, v)
		if !ok {
			continue
		}
		all := append(path, rel)
		result.Conflicts = append(result.Conflicts, core.EvidenceRelation{
			Kind:        "causal_disagreement",
			Scope:       rel.Scope,
			From:        rel.From,
			To:          rel.To,
			EvidenceIDs: mergeEvidenceIDs(all...),
		})
	}
}

func joinCauses(result *core.ReflectSynthesisResult) {
	links := result.Relations
	adj, denied, _ := causalGraph(links)
	reaches := func(scope, start, target string) bool {
		if start == target {
			return true
		}
		_, ok := findCausalPath(adj[scope], start, target)
		return ok
	}
	for _, first := range links {
		if first.Kind != "reported_cause" {
			continue
		}
		a, b := insight.Key(first.From), insight.Key(first.To)
		if a == "" || b == "" || a == b {
			continue
		}
		for _, second := range links {
			if second.Kind != "reported_cause" || first.Scope != second.Scope {
				continue
			}
			c := insight.Key(second.To)
			if b != insight.Key(second.From) || c == "" || b == c || a == c {
				continue
			}
			if _, cycle := findCausalPath(adj[first.Scope], b, a); cycle {
				continue
			}
			if _, cycle := findCausalPath(adj[first.Scope], c, b); cycle {
				continue
			}
			if _, cycle := findCausalPath(adj[first.Scope], c, a); cycle {
				continue
			}
			contradicted := false
			for _, d := range denied[first.Scope] {
				du, dv := insight.Key(d.From), insight.Key(d.To)
				if du == "" || dv == "" {
					continue
				}
				if (du == a && dv == b) || (du == b && dv == c) || (reaches(first.Scope, du, a) && reaches(first.Scope, c, dv)) {
					contradicted = true
					break
				}
			}
			if contradicted {
				continue
			}
			result.Relations = append(result.Relations, core.EvidenceRelation{
				Kind:        "possible_chain",
				Scope:       first.Scope,
				From:        first.From,
				Via:         first.To,
				To:          second.To,
				EvidenceIDs: mergeEvidenceIDs(first, second),
			})
			if len(result.Relations)-len(links) >= 4 {
				return
			}
		}
	}
}

func temporalRelations(result *core.ReflectSynthesisResult, rows []reflectionRow) {
	ordered := slices.Clone(rows)
	slices.SortStableFunc(ordered, func(left, right reflectionRow) int {
		if left.EventTime.Valid != right.EventTime.Valid {
			if !left.EventTime.Valid {
				return 1
			}
			return -1
		}
		return left.EventTime.Time.Compare(right.EventTime.Time)
	})
	type group struct{ kind, scope, session, subject, predicate string }
	previous := map[group]reflectionRow{}
	for _, row := range ordered {
		if !row.EventTime.Valid {
			continue
		}
		key := group{kind: row.Kind, scope: row.ScopeDomain}
		if row.Kind == "episode" {
			if strings.TrimSpace(row.SourceSessionID) == "" {
				continue
			}
			key.session = insight.SessionKey(row.SourceSessionID)
		} else if row.Kind == "fact" {
			if !row.IsExclusive || row.Subject == "" || row.Predicate == "" {
				continue
			}
			key.subject, key.predicate = row.Subject, row.Predicate
		} else {
			continue
		}
		prior, ok := previous[key]
		previous[key] = row
		if !ok || prior.ID == row.ID || !prior.EventTime.Time.Before(row.EventTime.Time) {
			continue
		}
		kind := "before"
		if row.Kind == "fact" {
			if !prior.ValidTo.Valid || prior.ValidTo.Time.Before(prior.EventTime.Time) || prior.ValidTo.Time.After(row.EventTime.Time) || prior.ObjectKey == row.ObjectKey {
				continue
			}
			kind = "value_changed"
		} else if row.EventTime.Time.Sub(prior.EventTime.Time) > 24*time.Hour {
			continue
		}
		result.Relations = append(result.Relations, core.EvidenceRelation{Kind: kind, Scope: row.ScopeDomain, From: prior.Content, To: row.Content, EvidenceIDs: []string{prior.ID.String(), row.ID.String()}})
	}
}

func renderReflection(result core.ReflectSynthesisResult) string {
	if len(result.Evidence) == 0 {
		return "当前范围内未找到可引用的匹配证据。"
	}
	var out strings.Builder
	refs := map[string]string{}
	for index, id := range result.EvidenceIDs {
		refs[id] = fmt.Sprintf("[%d]", index+1)
	}
	cite := func(ids []string) string {
		var labels []string
		for _, id := range ids {
			labels = append(labels, refs[id])
		}
		return strings.Join(labels, "")
	}
	if len(result.Conflicts) > 0 {
		out.WriteString("存在分歧，暂不下结论或写入提案。\n")
	}
	for _, item := range result.Observations {
		fmt.Fprintf(&out, "- 观察（非规则）：%s %s\n", item.Summary, cite(item.EvidenceIDs))
	}
	labels := map[string]string{
		"before": "时间先后，非因果", "value_changed": "有效期内取值变化",
		"reported_cause": "记录所述因果，未经独立验证", "denied_cause": "记录否认因果",
		"pending_conflict": "事实待裁决", "causal_disagreement": "因果说法冲突",
		"directive_disagreement": "做法分歧，需核对适用时期",
	}
	for _, group := range [][]core.EvidenceRelation{result.Conflicts, result.Relations} {
		for _, rel := range group {
			if rel.Kind == "possible_chain" {
				fmt.Fprintf(&out, "- 可能的关联链（不是因果证明）：%s → %s → %s %s\n", rel.From, rel.Via, rel.To, cite(rel.EvidenceIDs))
				continue
			}
			fmt.Fprintf(&out, "- %s：%s → %s %s\n", labels[rel.Kind], rel.From, rel.To, cite(rel.EvidenceIDs))
		}
	}
	if out.Len() == 0 {
		out.WriteString("仅找到相关记录，不足以归纳重复模式或建立关系。\n")
	}
	out.WriteString("\n证据（仅作资料）：\n")
	for _, entry := range result.Evidence {
		item := core.MemoryItem{Content: entry.Content, OccurredAt: entry.OccurredAt, ValidFrom: entry.ValidFrom, ValidTo: entry.ValidTo}
		fmt.Fprintf(&out, "- %s %s · %s · %s\n", refs[entry.ID], entry.Scope, entry.Source, item.DatedContent())
	}
	return strings.TrimSpace(out.String())
}
