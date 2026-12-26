package dream

import (
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

type topicKey struct{ scope, theme, stream string }

type observation struct {
	quoteRef
	episode *sqlcgen.MemoryEpisode
}

type modelChange struct {
	Timeline           []core.Observation `json:"timeline,omitempty"`
	Patterns           []core.Observation `json:"patterns,omitempty"`
	TopicSlug          string             `json:"topic_slug"`
	Title              string             `json:"title"`
	Markdown           string             `json:"markdown_content"`
	EdgeIDs            []uuid.UUID        `json:"source_edge_ids"`
	EvidenceCount      int32              `json:"evidence_count"`
	Pinned             bool               `json:"is_pinned_briefing"`
	Evidence           evidence           `json:"evidence"`
	EvidenceSessionIDs []string           `json:"evidence_session_ids,omitempty"`
	EvidenceTurnIDs    []uuid.UUID        `json:"evidence_turn_ids,omitempty"`
}

type ruleChange struct {
	RuleKind       string            `json:"rule_kind"`
	Title          string            `json:"title"`
	Trigger        string            `json:"trigger_condition"`
	Guidance       string            `json:"guidance_body"`
	ActionBoundary map[string]string `json:"action_boundary"`
	Abandoned      string            `json:"abandoned_approach,omitempty"`
	Failure        string            `json:"failure_reason,omitempty"`
	Alternative    string            `json:"working_alternative,omitempty"`
	Blessed        bool              `json:"is_user_blessed"`
	Recurrence     int               `json:"recurrence_sessions"`
	Sessions       []string          `json:"evidence_session_ids"`
	Turns          []uuid.UUID       `json:"evidence_turn_ids"`
	Score          float64           `json:"promotion_score"`
	Evidence       evidence          `json:"evidence"`
}

func keyword(text string) string {
	for _, word := range words(text) {
		if utf8.RuneCountInString(word) < 3 {
			continue
		}
		switch word {
		case "when", "use", "the", "always", "never", "for", "should", "after", "before", "avoid", "this":
			continue
		}
		return word
	}
	return ""
}

func (d stageData) cleanLineage(ids []uuid.UUID, session, scope string) bool {
	if len(ids) == 0 || d.noninteractive[session] || d.forgotten[session] || !d.hasLineage(ids, session, scope) {
		return false
	}
	for _, id := range ids {
		turn := d.byTurn[id]
		if !cleanTier(turn.SourceTrustTier) || turn.ErasedAt.Valid || d.forgotten[turn.SessionID] ||
			(turn.SessionKind != "" && turn.SessionKind != "interactive") ||
			(d.tenant != "" && turn.TenantID != "" && turn.TenantID != d.tenant) {
			return false
		}
	}
	return true
}

func (d stageData) observations() (map[topicKey][]observation, int) {
	groups := make(map[topicKey][]observation)
	associated := make(map[uuid.UUID]bool)
	dropped := 0
	for i := range d.episodes {
		ep := &d.episodes[i]
		for _, id := range ep.SourceTurnIds {
			associated[id] = true
		}
		if !cleanTier(ep.SourceTrustTier) || !d.cleanLineage(ep.SourceTurnIds, ep.SourceSessionID, ep.ScopeDomain) ||
			ep.LifecycleState == "forgotten" ||
			ep.TrustState == "rejected" || ep.TrustState == "quarantined" || ep.TrustState == "candidate" ||
			ep.DisclosureChannel != "explicit" || ep.MentionPolicy != "proactive_ok" {
			dropped++
			continue
		}
		verified := verifyEpisodeQuotes(ep, d.byTurn)
		if len(verified) == 0 {
			dropped++
			continue
		}
		rawTheme := strings.Join(words(ep.ThematicScope), " ")
		added := 0
		for _, ref := range verified {
			theme := rawTheme
			if theme == "" || theme == "general" || theme == "conversation" {
				theme = keyword(ref.Text)
				if theme == "" {
					theme = keyword(ep.SummaryText)
				}
				if theme == "" && rawTheme == "conversation" {
					theme = rawTheme
				}
			}
			if theme == "" {
				continue
			}
			key := topicKey{ep.ScopeDomain, theme, streamOf(d.byTurn[ref.TurnID].SessionID)}
			groups[key] = append(groups[key], observation{ref, ep})
			added++
		}
		if added == 0 {
			dropped++
		}
	}
	for _, turn := range d.turns {
		if associated[turn.TurnID] || d.noninteractive[turn.SessionID] || d.forgotten[turn.SessionID] ||
			turn.ErasedAt.Valid || (turn.SessionKind != "" && turn.SessionKind != "interactive") ||
			(d.tenant != "" && turn.TenantID != "" && turn.TenantID != d.tenant) {
			continue
		}
		if !isUserTurn(turn) || isCodexTurn(turn) {
			continue
		}
		if !cleanTier(turn.SourceTrustTier) {
			dropped++
			continue
		}
		if _, ok := d.byTurn[turn.TurnID]; !ok {
			continue
		}
		// Legacy standalone user turns contribute bounded verbatim sentences
		// after filtering out chitchat, questions, and one-off commands.
		for _, sentence := range splitVerbatimSentences(turn.CleanContent) {
			if !hasStandaloneSubstance(sentence) || isChitchatOrEphemeral(sentence) {
				continue
			}
			if theme := keyword(sentence); theme != "" {
				key := topicKey{turn.ScopeDomain, theme, streamOf(turn.SessionID)}
				groups[key] = append(groups[key], observation{quoteRef{turn.TurnID, sentence}, nil})
			}
		}
	}
	return groups, dropped
}

func collectEvidence(scope string, items []observation, turns map[uuid.UUID]sqlcgen.ConversationTurn) (evidence, []string) {
	set := evidence{Scope: scope}
	turnIDs, episodeIDs, sessions := map[uuid.UUID]bool{}, map[uuid.UUID]bool{}, map[string]bool{}
	var refs []quoteRef
	for _, item := range items {
		turn, ok := turns[item.quoteRef.TurnID]
		if !ok || !isUserTurn(turn) || turn.ScopeDomain != scope {
			continue
		}
		if len(verifiedQuotes([]quoteRef{item.quoteRef}, turns)) == 0 {
			continue
		}
		refs = append(refs, item.quoteRef)
		if item.episode != nil {
			episodeIDs[item.episode.EpisodeID] = true
			for _, id := range item.episode.SourceTurnIds {
				turnIDs[id] = true
			}
		}
	}
	set.Quotes = verifiedQuotes(refs, turns)
	for _, ref := range set.Quotes {
		turnIDs[ref.TurnID] = true
		sessions[turns[ref.TurnID].SessionID] = true
	}
	set.Turns = slices.SortedFunc(maps.Keys(turnIDs), compareUUID)
	set.Episodes = slices.SortedFunc(maps.Keys(episodeIDs), compareUUID)
	return set, slices.Sorted(maps.Keys(sessions))
}

type ruleKey struct {
	scope, kind, title, guidance, abandoned, failure string
}

func (e *Engine) rem(ctx context.Context, tx pgx.Tx, q *sqlcgen.Queries, d stageData, synthesized preSynthesizedModels) ([]proposal, int, error) {
	rules, err := q.ListExistingRulesForDream(ctx, d.tenant)
	if err != nil {
		return nil, 0, err
	}
	rulesByKey := make(map[ruleKey]sqlcgen.ListExistingRulesForDreamRow, len(rules))
	for _, rule := range rules {
		key := ruleKey{rule.ScopeDomain, rule.RuleKind, rule.Title, rule.GuidanceBody, rule.AbandonedApproach, rule.FailureReason}
		// The query orders blessings first, then by ID.
		if _, exists := rulesByKey[key]; !exists {
			rulesByKey[key] = rule
		}
	}
	models, err := q.ListMentalModelsForDream(ctx, d.tenant)
	if err != nil {
		return nil, 0, err
	}
	modelsByTopic := make(map[topicKey]sqlcgen.MentalModel, len(models))
	for _, model := range models {
		modelsByTopic[topicKey{scope: model.ScopeDomain, theme: model.TopicSlug}] = model
	}
	groups, dropped := d.observations()
	var proposals []proposal
	if synthesized.Enabled {
		llmProposals, llmDropped, err := stageSynthesizedModels(ctx, tx, d, synthesized, modelsByTopic)
		if err != nil {
			return nil, dropped, err
		}
		proposals = append(proposals, llmProposals...)
		dropped += synthesized.Dropped + llmDropped
	}
	keys := slices.SortedFunc(maps.Keys(groups), func(a, b topicKey) int {
		if order := strings.Compare(a.scope, b.scope); order != 0 {
			return order
		}
		if a.stream != b.stream {
			return strings.Compare(a.stream, b.stream)
		}
		return strings.Compare(a.theme, b.theme)
	})
	for _, key := range keys {
		items := groups[key]
		support, _ := collectEvidence(key.scope, items, d.byTurn)
		if len(support.Quotes) == 0 {
			dropped++
			continue
		}
		tombstoneCheckTexts := make([]string, 0, len(support.Quotes)+len(items))
		seenText := make(map[string]bool, len(support.Quotes)+len(items))
		for _, ref := range support.Quotes {
			if !seenText[ref.Text] {
				seenText[ref.Text] = true
				tombstoneCheckTexts = append(tombstoneCheckTexts, ref.Text)
			}
		}
		for _, item := range items {
			if item.episode != nil {
				if summary := strings.TrimSpace(item.episode.SummaryText); summary != "" && !seenText[summary] {
					seenText[summary] = true
					tombstoneCheckTexts = append(tombstoneCheckTexts, summary)
				}
			}
		}
		blocked, err := tombstonedTexts(ctx, tx, d.tenant, support.Scope, tombstoneCheckTexts)
		if err != nil {
			return nil, dropped, err
		}
		if blocked {
			dropped++
			continue
		}
		if !synthesized.Enabled {
			model, ok, err := stageModel(ctx, tx, d, key, support, modelsByTopic)
			if err != nil {
				return nil, dropped, err
			}
			if ok {
				proposals = append(proposals, model)
			} else {
				dropped++
			}
		}

		claims := make(map[string][]observation)
		for _, item := range items {
			// Keep punctuation and negation boundaries in guidance. Similarity of
			// topics alone cannot establish recurrence of a particular rule.
			claim := strings.Join(strings.Fields(item.Text), " ")
			claims[claim] = append(claims[claim], item)
		}
		for _, claim := range slices.Sorted(maps.Keys(claims)) {
			rule, ok := e.stageRule(d, key, claim, claims[claim], rulesByKey)
			if ok {
				proposals = append(proposals, rule)
			} else {
				dropped++
			}
		}
	}

	scopes := make(map[string]bool)
	for _, turn := range d.byTurn {
		scopes[turn.ScopeDomain] = true
	}
	var edges []sqlcgen.ListCandidateEdgesRow
	if len(scopes) > 0 {
		edges, err = q.ListCandidateEdges(ctx, sqlcgen.ListCandidateEdgesParams{
			TenantID: d.tenant, AllowedScopes: slices.Sorted(maps.Keys(scopes)), MaxResults: 500,
		})
		if err != nil {
			return nil, dropped, err
		}
	}
	for _, edge := range edges {
		if edge.CreatedAt.Time.After(d.watermark) || edge.ConflictFlag || !cleanTier(edge.SourceTrustTier) ||
			!d.cleanLineage(edge.SourceTurnIds, edge.SourceSessionID, edge.ScopeDomain) {
			dropped++
			continue
		}
		ev := evidence{Scope: edge.ScopeDomain, Turns: edge.SourceTurnIds}
		for _, id := range ev.Turns {
			if !isUserTurn(d.byTurn[id]) {
				continue
			}
			ev.Quotes = append(ev.Quotes, quoteRef{id, strings.TrimSpace(edge.FactSentence)})
		}
		ev.Quotes = verifiedQuotes(ev.Quotes, d.byTurn)
		if len(ev.Quotes) == 0 {
			dropped++
			continue
		}
		blocked, err := tombstonedEvidence(ctx, tx, d.tenant, ev)
		if err != nil {
			return nil, dropped, err
		}
		if blocked {
			dropped++
			continue
		}
		proposals = append(proposals, proposal{
			phase: "rem", action: "promote_l1_edge", risk: "high_review",
			target: rowKey{Table: edgesTable, ID: edge.EdgeID}, after: edgeChange{"verified", ev}, quotes: ev.Quotes,
		})
	}
	if err := loadBeforeStates(ctx, tx, d.tenant, proposals); err != nil {
		return nil, dropped, err
	}
	return proposals, dropped, nil
}

// A single-claim tombstone can outlive the row it removed while its source
// turns remain available. Check both the canonical hash and literal phrases.
func tombstonedEvidence(ctx context.Context, tx pgx.Tx, tenant string, ev evidence) (bool, error) {
	texts := make([]string, 0, len(ev.Quotes))
	for _, ref := range ev.Quotes {
		texts = append(texts, ref.Text)
	}
	return tombstonedTexts(ctx, tx, tenant, ev.Scope, texts)
}

func tombstonedTexts(ctx context.Context, tx pgx.Tx, tenant, scope string, texts []string) (bool, error) {
	if len(texts) == 0 {
		return false, nil
	}
	var blocked bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (
		SELECT 1 FROM memory_tombstones t, unnest($3::text[]) AS evidence(quote)
		WHERE t.tenant_id = $1 AND t.scope_domain = $2
		AND (t.canonical_key_hash = encode(sha256(convert_to(normalize(btrim(evidence.quote), NFC), 'UTF8')), 'hex')
			OR (t.rejected_claim <> '' AND strpos(lower(normalize(evidence.quote, NFC)),
				lower(normalize(t.rejected_claim, NFC))) > 0))
	)`, tenant, scope, texts).Scan(&blocked)
	return blocked, err
}

func stageModel(ctx context.Context, tx pgx.Tx, d stageData, key topicKey, ev evidence, models map[topicKey]sqlcgen.MentalModel) (proposal, bool, error) {
	slug := topicPrefix(key.stream) + strings.ReplaceAll(key.theme, " ", "-")
	change := modelChange{TopicSlug: slug, Title: key.theme, EdgeIDs: []uuid.UUID{}, Evidence: ev}
	var draft strings.Builder
	change.Timeline = remTimeline(key.scope, ev.Quotes, d.byTurn)
	change.Patterns = observeModelPatterns(key.scope, ev.Quotes, d.byTurn)
	fmt.Fprintf(&draft, "# %s\n\n## Observations\n", change.Title)
	for _, pattern := range change.Patterns {
		fmt.Fprintf(&draft, "- 跨会话观察（非规则）：%q\n", pattern.Summary)
	}
	seen := make(map[string]bool)
	for _, ref := range ev.Quotes {
		if seen[ref.Text] {
			continue
		}
		seen[ref.Text] = true
		// Keep observations as single Markdown entries even when a source
		// quotation includes newlines or Markdown control characters.
		fmt.Fprintf(&draft, "- %q\n", strings.Join(strings.Fields(ref.Text), " "))
	}
	edgeIDs, err := groundedModelEdges(ctx, tx, d, key.scope, ev)
	if err != nil {
		return proposal{}, false, err
	}
	change.EdgeIDs = edgeIDs
	change.Markdown = draft.String()
	change.EvidenceCount = int32(len(ev.Quotes))
	prior, exists := models[topicKey{scope: key.scope, theme: slug}]
	if exists && !sameStream(prior.EvidenceSessionIds, key.stream) {
		return proposal{}, false, nil
	}
	sessions, turns := quoteLineage(ev.Quotes, d.byTurn)
	change.EvidenceSessionIDs, change.EvidenceTurnIDs = normalizeLineage(
		append(sessions, prior.EvidenceSessionIds...), append(turns, prior.EvidenceTurnIds...),
	)
	if !exists {
		return proposal{
			phase: "rem", action: "upsert_mental_model", risk: "high_review",
			target: rowKey{Table: modelsTable, Scope: key.scope, Slug: slug}, after: change, quotes: ev.Quotes,
		}, true, nil
	}
	if prior.WatermarkTs.Time.After(d.watermark) {
		return proposal{}, false, nil
	}
	var ok bool
	change.Markdown, ok = retainModel(prior.MarkdownContent, change.Markdown)
	if !ok {
		return proposal{}, false, nil
	}
	change.Title = prior.Title
	change.Pinned = prior.IsPinnedBriefing
	change.EvidenceCount = max(prior.EvidenceCount, change.EvidenceCount)
	priorEdges, err := priorModelEdges(ctx, tx, d.tenant, key.scope, prior.SourceEdgeIds, nil)
	if err != nil {
		return proposal{}, false, err
	}
	change.EdgeIDs = append(change.EdgeIDs, priorEdges...)
	slices.SortFunc(change.EdgeIDs, compareUUID)
	change.EdgeIDs = slices.Compact(change.EdgeIDs)
	return proposal{
		phase: "rem", action: "upsert_mental_model", risk: "high_review",
		target: rowKey{Table: modelsTable, ID: prior.ModelPageID}, after: change, quotes: ev.Quotes,
	}, true, nil
}

func groundedModelEdges(ctx context.Context, tx pgx.Tx, d stageData, scope string, ev evidence) ([]uuid.UUID, error) {
	rows, err := tx.Query(ctx, `SELECT edge_id, source_session_id, source_turn_ids, source_trust_tier, fact_sentence
		FROM kg_edges WHERE tenant_id = $1 AND scope_domain = $2 AND upper_inf(system_period)
		AND trust_state IN ('verified', 'corroborated') AND NOT conflict_flag AND source_turn_ids && $3::uuid[]
		ORDER BY edge_id`, d.tenant, scope, ev.Turns)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []uuid.UUID{}
	for rows.Next() {
		var id uuid.UUID
		var session, fact string
		var lineage []uuid.UUID
		var tier sqlcgen.SourceTrustTierEnum
		if err := rows.Scan(&id, &session, &lineage, &tier, &fact); err != nil {
			return nil, err
		}
		if cleanTier(tier) && d.cleanLineage(lineage, session, scope) && slices.ContainsFunc(ev.Quotes, func(ref quoteRef) bool {
			return slices.Contains(lineage, ref.TurnID) && strings.Contains(ref.Text, fact) && fact != ""
		}) {
			ids = append(ids, id)
		}
	}
	return ids, rows.Err()
}

// Historical links may be retained only when all of their lineage is still
// eligible. Current proposals require their own, independently verified quotes.
// Only synthesized pages may cite a standalone insight. Require the exact live
// episode paired with the edge in a session already covered by the proposal.
// Missing or erased turns on a turn-backed edge never take this branch.
func priorModelEdges(ctx context.Context, tx pgx.Tx, tenant, scope string, ids []uuid.UUID, standaloneSessions []string) ([]uuid.UUID, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := tx.Query(ctx, `SELECT e.edge_id FROM kg_edges e
		WHERE e.tenant_id = $1 AND e.scope_domain = $2 AND e.edge_id = ANY($3::uuid[])
		AND upper_inf(e.system_period) AND e.trust_state IN ('verified', 'corroborated') AND NOT e.conflict_flag
		AND e.source_trust_tier IN ('user_explicit', 'user_implicit', 'assistant_derived')
		AND ((cardinality(e.source_turn_ids) = 0
			AND e.source_session_id <> '' AND e.source_session_id = ANY($4::text[])
			AND e.disclosure_channel='explicit' AND e.mention_policy='proactive_ok'
			AND e.valid_period @> now() AND trim(e.fact_sentence)<>''
			AND EXISTS (
				SELECT 1 FROM memory_episodes m WHERE m.tenant_id=e.tenant_id
				AND m.scope_domain=e.scope_domain AND m.source_session_id=e.source_session_id
				AND m.summary_text=e.fact_sentence AND cardinality(m.source_turn_ids)=0
				AND m.lifecycle_state='active' AND m.trust_state IN ('verified','corroborated')
				AND m.source_trust_tier=e.source_trust_tier
				AND m.disclosure_channel='explicit' AND m.mention_policy='proactive_ok'
				FOR SHARE OF m
			) AND NOT EXISTS (
				SELECT 1 FROM conversation_turns t WHERE t.tenant_id=e.tenant_id
				AND t.session_id=e.source_session_id AND t.session_kind<>'interactive'
			)
		) OR (cardinality(e.source_turn_ids) > 0 AND NOT EXISTS (
			SELECT 1 FROM unnest(e.source_turn_ids) AS source(turn_id)
			WHERE NOT EXISTS (
				SELECT 1 FROM conversation_turns t
				WHERE t.turn_id = source.turn_id AND t.tenant_id = e.tenant_id
				AND t.scope_domain = e.scope_domain AND t.session_id = e.source_session_id
				AND t.session_kind = 'interactive' AND t.erased_at IS NULL
				AND t.source_trust_tier IN ('user_explicit', 'user_implicit', 'assistant_derived')
			)
		))) AND NOT EXISTS (
			SELECT 1 FROM forgotten_sessions s WHERE s.tenant_id = e.tenant_id AND s.session_id = e.source_session_id
		) ORDER BY e.edge_id FOR SHARE OF e`, tenant, scope, ids, standaloneSessions)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

func (e *Engine) stageRule(d stageData, key topicKey, claim string, items []observation, rules map[ruleKey]sqlcgen.ListExistingRulesForDreamRow) (proposal, bool) {
	if isChitchatOrEphemeral(claim) {
		return proposal{}, false
	}
	change := ruleChange{
		RuleKind: "rule", Title: key.theme, Trigger: key.theme, Guidance: claim,
		ActionBoundary: map[string]string{"scope_domain": key.scope, "execution": "requires_explicit_authorization"},
	}
	if approach, reason, alternative := graveyardFields(claim); approach != "" && reason != "" && alternative != "" {
		change.RuleKind, change.Abandoned, change.Failure, change.Alternative = "graveyard", approach, reason, alternative
		change.Guidance = alternative
	} else if !ruleCue(claim) {
		return proposal{}, false
	}
	change.Evidence, change.Sessions = collectEvidence(key.scope, items, d.byTurn)
	change.Recurrence = countDistinctSessions(change.Sessions)
	change.Turns = change.Evidence.Turns
	if len(change.Evidence.Quotes) == 0 {
		return proposal{}, false
	}
	for _, ref := range change.Evidence.Quotes {
		turn, ok := d.byTurn[ref.TurnID]
		if !ok || !isUserTurn(turn) || turn.ScopeDomain != key.scope || !cleanTier(turn.SourceTrustTier) ||
			turn.ErasedAt.Valid || d.forgotten[turn.SessionID] || d.noninteractive[turn.SessionID] ||
			(turn.SessionKind != "" && turn.SessionKind != "interactive") {
			return proposal{}, false
		}
	}
	userTurns := 0
	for _, id := range change.Evidence.Turns {
		if turn, ok := d.byTurn[id]; ok && isUserTurn(turn) {
			userTurns++
		}
	}
	if userTurns == 0 {
		return proposal{}, false
	}

	// Only a previously persisted human blessing can waive recurrence.
	existing, exists := rules[ruleKey{key.scope, change.RuleKind, change.Title, change.Guidance, change.Abandoned, change.Failure}]
	if exists && (existing.TrustState != "candidate" || !existing.IsUserBlessed) {
		return proposal{}, false
	}
	change.Blessed = existing.IsUserBlessed
	metrics := ruleMetrics{
		evidenceDensity: float64(len(change.Evidence.Quotes)) / float64(userTurns),
		recurrence:      change.Recurrence, blessed: change.Blessed, clean: true,
		specificity: float64(len(tokenSet(claim))) / 8,
	}
	for _, item := range items {
		if item.episode != nil {
			metrics.recalls = max(metrics.recalls, int(item.episode.RecallCount))
			metrics.uniqueQueries = max(metrics.uniqueQueries, int(item.episode.UniqueQueryCount))
		}
	}
	var passed bool
	change.Score, passed = e.gate.evaluate(metrics)
	if !passed {
		return proposal{}, false
	}

	return proposal{
		phase: "rem", action: "create_l3_rule", risk: "high_review", target: rowKey{Table: rulesTable, ID: existing.RuleID}, after: change, quotes: change.Evidence.Quotes,
	}, true
}

func ruleCue(text string) bool {
	lower := strings.ToLower(text)
	for _, cue := range []string{"when ", "always ", "never ", "use ", "avoid ", "rule:", "should "} {
		if strings.HasPrefix(lower, cue) || strings.Contains(lower, " "+cue) {
			return true
		}
	}
	for _, cue := range []string{"必须", "应当", "优先", "避免", "不要", "规则："} {
		if strings.Contains(lower, cue) {
			return true
		}
	}
	return false
}

var (
	abandonedCue   = regexp.MustCompile(`(?i)abandoned (?:approach:\s*)?|abandoned:\s*|放弃方案：|放弃了`)
	failureCue     = regexp.MustCompile(`(?i)failure reason:\s*|failed because |because |失败原因：|因为`)
	alternativeCue = regexp.MustCompile(`(?i)working alternative:\s*|instead |改用方案：|改用`)
)

func graveyardFields(text string) (approach, reason, alternative string) {
	a := abandonedCue.FindStringIndex(text)
	if a == nil {
		return "", "", ""
	}
	rest := text[a[1]:]
	b := failureCue.FindStringIndex(rest)
	if b == nil {
		return "", "", ""
	}
	afterReason := rest[b[1]:]
	c := alternativeCue.FindStringIndex(afterReason)
	if c == nil {
		return "", "", ""
	}
	trim := func(s string) string { return strings.Trim(s, " \t:;,.：；，。") }
	return trim(rest[:b[0]]), trim(afterReason[:c[0]]), trim(afterReason[c[1]:])
}
