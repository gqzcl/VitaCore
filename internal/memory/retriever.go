package memory

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pgvector/pgvector-go"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/insight"
	"github.com/vitacore/vitacore/internal/store"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

const recallTimeout = 200 * time.Millisecond

type recallObservation struct {
	tenantID    string
	latencyMS   int64
	degraded    bool
	observedAt  time.Time
	accessTrack string
}

type PGTRetriever struct {
	lexicalBackend    atomic.Pointer[LexicalBackend]
	lexicalValidation atomic.Pointer[lexicalValidation]
	lastRecall        atomic.Pointer[recallObservation]
	pool              *pgxpool.Pool
	embedder          Embedder
	timeout           time.Duration
	tenantID          string
	audit             chan struct{}
	embeddingSlots    chan struct{}
}

var _ core.Retriever = (*PGTRetriever)(nil)

func NewPGTRetriever(pool *pgxpool.Pool, embedder Embedder, timeout time.Duration) *PGTRetriever {
	if timeout <= 0 || timeout > recallTimeout {
		timeout = recallTimeout
	}
	return &PGTRetriever{pool: pool, embedder: embedder, timeout: timeout, audit: make(chan struct{}, 8), embeddingSlots: make(chan struct{}, 8)}
}

func (r *PGTRetriever) Recall(ctx context.Context, req core.RecallRequest) (core.RecallPacket, error) {
	return r.recall(ctx, req, true, nil)
}

// RecallBackground shares ranking and disclosure with MCP without inflating
// retrieval counters, reinforcement, audit history or user-facing telemetry.
func (r *PGTRetriever) RecallBackground(ctx context.Context, req core.RecallRequest, excludeIDs map[string]bool) (core.RecallPacket, error) {
	return r.recall(ctx, req, false, excludeIDs)
}

func (r *PGTRetriever) recall(ctx context.Context, req core.RecallRequest, observe bool, backgroundExclusions map[string]bool) (core.RecallPacket, error) {
	start := time.Now()
	scopes := core.ResolveEffectiveScopes(req.AllowedScopes, req.ActiveMode, req.HasWorkTools)
	if len(scopes) == 0 {
		return core.RecallPacket{}, nil
	}
	timeout := r.timeout
	if timeout <= 0 {
		timeout = recallTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout-time.Since(start))
	defer cancel()
	if req.TenantID == "" {
		req.TenantID = r.tenantID
	}
	if req.TenantID == "" {
		req.TenantID = core.DefaultTenantID
	}
	degraded := func() (core.RecallPacket, error) {
		packet := core.RecallPacket{Degraded: true, LatencyMS: time.Since(start).Milliseconds(),
			OmittedDiagnostics: map[string]int{"degraded_timeout_or_db": 1}}
		if observe {
			r.recordRecallObservation(req, packet)
		}
		return packet, nil
	}
	if r.pool == nil || ctx.Err() != nil {
		return degraded()
	}

	query, _ := (Defense{}).clean(req.QueryText)
	if !req.TimeWindow.Valid() || (req.TimeWindow != nil && req.AsOfTime != nil) {
		return core.RecallPacket{}, errors.New("invalid recall time window")
	}
	if eventQuestion.MatchString(query) {
		query = projectAliases.ReplaceAllString(query, "VitaCore")
	}
	query, req.TimeWindow = resolveRecallTime(query, req, start)
	req.QueryText = query
	configured := string(LexicalFTSSimpleTrgm)
	if backend := r.lexicalBackend.Load(); backend != nil {
		configured = string(*backend)
	}
	backend, warning, err := r.recallLexicalBackend(ctx, configured)
	if errors.Is(err, errLexicalExtensionConflict) {
		packet, _ := degraded()
		packet.OmittedDiagnostics["lexical_extension_conflict"] = 1
		return packet, nil
	}
	names := readNames(ctx, r.pool, req.TenantID)
	search := names.canonicalQuery(query, scopes)
	var patterns []string
	if req.TimeWindow == nil && req.AsOfTime == nil {
		patterns = projectPatterns(search)
	}
	vector, embedReason := r.recallVector(ctx, search)
	var rows []sqlcgen.HybridRecallRow
	var warnings []sqlcgen.SearchGraveyardLexicalRow
	var pinned []sqlcgen.ListPinnedMentalModelsRow
	var relevant []sqlcgen.SearchRelevantMentalModelsRow
	var rules []sqlcgen.SearchActiveRulesLexicalRow
	resolved := map[string]bool{}
	run := func(q *sqlcgen.Queries, tx pgx.Tx) error {
		rows, warnings, pinned, relevant, rules = nil, nil, nil, nil, nil
		params := sqlcgen.HybridRecallParams{
			TenantID: req.TenantID, AllowedScopes: scopes, AsOfTs: timestamp(start),
			RecallTopic: query, QVec: vector, EmbeddingModel: embeddingSpace(r.embedder),
		}
		if req.AsOfTime != nil {
			params.AsOfTs = timestamp(*req.AsOfTime)
		}
		if req.TimeWindow != nil {
			params.WindowStart = timestamp(req.TimeWindow.Start)
			params.WindowEnd = timestamp(req.TimeWindow.End)
			params.Overview = query == ""
		}
		var err error
		if !params.Overview {
			params.SeedEntityIds, err = q.FindSeedEntitiesByText(ctx, sqlcgen.FindSeedEntitiesByTextParams{
				TenantID: req.TenantID, Column2: scopes, Column3: query,
			})
			if err != nil {
				return err
			}
			if err := lexicalIDs(ctx, tx, backend, search, &params, patterns); err != nil {
				return err
			}
		}
		rows, err = q.HybridRecall(ctx, params)
		if err != nil || params.Overview {
			return err
		}
		clear(resolved)
		rows, err = resolveCorrections(ctx, tx, req, rows, resolved)
		if err != nil {
			return err
		}
		if req.IncludeGraveyard {
			warnings, err = searchGraveyard(ctx, q, req.TenantID, scopes, query, 10, embeddingSpace(r.embedder), vector)
			if err != nil {
				return err
			}
		}
		if req.TimeWindow != nil {
			return nil
		}
		if query != "" {
			rules, err = searchActiveRules(ctx, q, req.TenantID, scopes, query, 10, embeddingSpace(r.embedder), vector)
			if err != nil {
				return err
			}
			relevant, err = q.SearchRelevantMentalModels(ctx, sqlcgen.SearchRelevantMentalModelsParams{
				TenantID: req.TenantID, Column2: scopes, Column3: query, Limit: 2,
			})
			if err != nil {
				return err
			}
		}
		// This generated query filters by scope and projects only the briefing fields.
		pinned, err = q.ListPinnedMentalModels(ctx, sqlcgen.ListPinnedMentalModelsParams{TenantID: req.TenantID, Column2: scopes})
		return err
	}
	if query == "" {
		backend = LexicalFTSSimpleTrgm
	}
	err = r.withLexicalTx(ctx, run)
	if err != nil && backend != LexicalFTSSimpleTrgm && ctx.Err() == nil {
		warning = "lexical backend unavailable"
		backend = LexicalFTSSimpleTrgm
		err = r.withLexicalTx(ctx, run)
	}
	if err != nil || ctx.Err() != nil {
		packet, _ := degraded()
		if warning != "" {
			packet.OmittedDiagnostics["lexical_backend_fallback"] = 1
		}
		return packet, nil
	}

	items := rankRecallWithPatterns(rows, req, vector != nil, patterns)
	// A superseded lesson can be inspected, but must not become automatic guidance.
	if req.Automatic || req.AccessTrack != "mcp" {
		items = slices.DeleteFunc(items, func(item core.MemoryItem) bool { return item.HasCorrection || item.Kind == "impression" })
	}
	origins := make(map[string]string)
	for _, row := range rows {
		if strings.HasPrefix(row.SourceSessionID, "qq:") {
			origins[row.ItemID.String()] = row.SourceSessionID
		}
	}
	for i := range items {
		items[i].Content = names.render(items[i].Content, items[i].ScopeDomain)
	}
	for i := range relevant {
		relevant[i].MarkdownContent = names.render(relevant[i].MarkdownContent, relevant[i].ScopeDomain)
	}
	for i := range pinned {
		pinned[i].MarkdownContent = names.render(pinned[i].MarkdownContent, pinned[i].ScopeDomain)
	}
	if req.Automatic && query != "" {
		// Nearest-neighbour search returns a top-k even for unrelated prompts.
		// Automatic context is deliberately narrower than an explicit MCP search.
		items = slices.DeleteFunc(items, func(item core.MemoryItem) bool { return !resolved[item.ID] && !queryMentionsItem(query, item.Content) })
		relevant = slices.DeleteFunc(relevant, func(row sqlcgen.SearchRelevantMentalModelsRow) bool { return !queryMentionsItem(query, row.Title) })
	}
	if req.TimeWindow != nil || query != "" {
		var lo, hi *time.Time
		if req.TimeWindow != nil {
			lo, hi = &req.TimeWindow.Start, &req.TimeWindow.End
		}
		// Rank before LIMIT so a run of recent discussions of the feature
		// alone cannot crowd out the event for the requested project.
		topic := namedEventTopic(req)
		ev, err := r.pool.Query(ctx, `SELECT event_id,scope_domain,process_text,occurred_at,time_basis,source_session_id FROM experience_events
   WHERE tenant_id=$1 AND scope_domain=ANY($2::text[]) AND ($3::timestamptz IS NULL OR occurred_at>=$3 AND occurred_at<$4)
   AND ($5='' OR strpos(lower(process_text),lower($5))>0 OR strpos(lower(process_text),lower($6))>0 OR similarity(process_text,$5)>0.10
        OR ($7<>'' AND scope_domain IN ('work','project') AND lower(process_text) ~ $7 AND (NOT $9 OR lower(process_text) ~ $8)))
   ORDER BY ($8<>'' AND scope_domain IN ('work','project') AND lower(process_text) ~ $7 AND lower(process_text) ~ $8) DESC,
            ($7<>'' AND NOT $9 AND scope_domain IN ('work','project') AND lower(process_text) ~ $7) DESC,
            occurred_at DESC, event_id DESC LIMIT 8`, req.TenantID, scopes, lo, hi, query, search, topic.phrase, topic.qualifier, topic.requireQualifier)
		if err == nil {
			var events []core.MemoryItem
			for ev.Next() {
				var id uuid.UUID
				var scope, text, basis, source string
				var at time.Time
				if ev.Scan(&id, &scope, &text, &at, &basis, &source) != nil {
					break
				}
				text = names.render(text, scope)
				if query != "" && !queryMentionsItem(query, text) {
					continue
				}
				at = at.In(time.Local)
				if basis == "period" {
					text = "（按时段起点索引）" + text
				}
				if basis == "recorded" {
					text = "（按记录时间索引）" + text
				}
				origins[id.String()] = source
				events = append(events, core.MemoryItem{ID: id.String(), Kind: "event", ScopeDomain: scope, DisclosureChannel: core.ChannelExplicit, MentionPolicy: "explicit_ask_only", Content: text, OccurredAt: &at})
			}
			ev.Close()
			items = append(events, items...)
		}
	}
	// Do not let today's REM sources crowd older context out of the budget.
	if len(backgroundExclusions) > 0 {
		items = slices.DeleteFunc(items, func(item core.MemoryItem) bool { return backgroundExclusions[item.ID] })
	}
	for i := range items {
		if match := qqOrigin.FindStringSubmatch(origins[items[i].ID]); match != nil {
			items[i].Content = "〔QQ 私聊 · " + match[1] + " / " + match[2] + "〕" + items[i].Content
		}
	}
	refs, cost, archiveErr := r.archiveRefs(ctx, req, scopes, vector)
	packReq := req
	packReq.BudgetTokens = recallBudget(req.BudgetTokens) - cost
	packet, included := packRecall(packReq, scopes, items, warnings, pinned, rules, relevant)
	packet.Archives = refs
	packet.IncludedTokens += cost
	if archiveErr != nil {
		packet.OmittedDiagnostics["archives_unavailable"] = 1
	}
	r.attachPracticeLinks(ctx, req, &packet)
	observeRecall(&packet, rows, origins, req.BudgetTokens)
	if ctx.Err() != nil {
		return degraded()
	}
	if warning != "" {
		packet.OmittedDiagnostics["lexical_backend_fallback"] = 1
	}
	if vector == nil && embedReason != "" {
		packet.OmittedDiagnostics[embedReason] = 1
	}
	packet.LatencyMS = time.Since(start).Milliseconds()
	if observe {
		r.recordRecallObservation(req, packet)
		r.auditRecall(req, scopes, packet, included)
	}
	return packet, nil
}

func (r *PGTRetriever) recordRecallObservation(req core.RecallRequest, packet core.RecallPacket) {
	if r == nil {
		return
	}
	tenant := req.TenantID
	if tenant == "" {
		tenant = r.tenantID
	}
	if tenant == "" {
		tenant = core.DefaultTenantID
	}
	track := req.AccessTrack
	if track == "" {
		track = "mcp"
	}
	r.lastRecall.Store(&recallObservation{
		tenantID:    tenant,
		latencyMS:   packet.LatencyMS,
		degraded:    packet.Degraded,
		observedAt:  time.Now().UTC(),
		accessTrack: track,
	})
}

// LatestRecallTelemetry returns the latest server-side recall latency and fuse state for tenantID,
// combining in-process observations (including degraded calls) with persisted retrieval_audit_logs.
func (r *PGTRetriever) LatestRecallTelemetry(ctx context.Context, tenantID string) core.RecallTelemetry {
	limit := recallTimeout
	if r != nil && r.timeout > 0 {
		limit = r.timeout
	}
	out := core.RecallTelemetry{LimitMS: limit.Milliseconds()}
	if r == nil {
		return out
	}
	tenant := strings.TrimSpace(tenantID)
	if tenant == "" {
		tenant = r.tenantID
	}
	if tenant == "" {
		tenant = core.DefaultTenantID
	}
	var best *recallObservation
	if mem := r.lastRecall.Load(); mem != nil && mem.tenantID == tenant {
		copyObs := *mem
		best = &copyObs
	}
	if r.pool != nil {
		qCtx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
		defer cancel()
		var latency int32
		var track string
		var createdAt time.Time
		err := r.pool.QueryRow(qCtx, `SELECT latency_ms, access_track, created_at
			FROM retrieval_audit_logs
			WHERE tenant_id = $1
			ORDER BY created_at DESC
			LIMIT 1`, tenant).Scan(&latency, &track, &createdAt)
		if err == nil {
			dbObs := &recallObservation{
				tenantID:    tenant,
				latencyMS:   int64(latency),
				degraded:    int64(latency) > out.LimitMS,
				observedAt:  createdAt.UTC(),
				accessTrack: track,
			}
			if best == nil || dbObs.observedAt.After(best.observedAt) {
				best = dbObs
			}
		}
	}
	if best != nil {
		ms := best.latencyMS
		ts := best.observedAt
		out.LatencyMS = &ms
		out.Degraded = best.degraded
		out.ObservedAt = &ts
		out.AccessTrack = best.accessTrack
	}
	return out
}

func observeRecall(packet *core.RecallPacket, rows []sqlcgen.HybridRecallRow, origins map[string]string, budget int) {
	if len(packet.ExplicitFacts) < 2 {
		return
	}
	if budget <= 0 {
		budget = 1500
	}
	sessions := make(map[string]string)
	for _, row := range rows {
		if row.ItemKind == "episode" && cleanProofTier(row.SourceTrustTier) {
			sessions[row.ItemID.String()] = row.SourceSessionID
		}
	}
	var sources []insight.Source
	var moments []insight.Moment
	times := map[string]time.Time{}
	for _, r := range rows {
		if r.TimeStart.Valid {
			times[r.ItemID.String()] = r.TimeStart.Time
		}
	}
	for _, item := range packet.ExplicitFacts {
		if item.Kind == "event" && item.OccurredAt != nil && !item.HasCorrection {
			stream, _ := QQStream(origins[item.ID])
			moments = append(moments, insight.Moment{Stream: stream, Source: insight.Source{ID: item.ID, Session: origins[item.ID], Scope: item.ScopeDomain, Text: item.Content}, At: *item.OccurredAt})
		}
		if session := sessions[item.ID]; session != "" && item.Kind == "episode" && !item.HasCorrection {
			sources = append(sources, insight.Source{ID: item.ID, Session: session, Scope: item.ScopeDomain, Text: item.Content})
			stream, _ := QQStream(session)
			moments = append(moments, insight.Moment{Stream: stream, Source: sources[len(sources)-1], At: times[item.ID], Lesson: item.IsLesson})
		}
	}
	for _, pattern := range append(insight.Thread(moments), insight.Observe(sources)...) {
		available := min(budget, 1800) - packet.IncludedTokens
		if len(pattern.Steps) > 0 && core.EstimateTokens(pattern.Summary) > available {
			pattern = insight.CompactThread(pattern)
		}
		cost := core.EstimateTokens(pattern.Summary)
		if packet.IncludedTokens+cost > min(budget, 1800) {
			packet.OmittedDiagnostics["observations"]++
			continue
		}
		packet.Observations = append(packet.Observations, pattern)
		packet.IncludedTokens += cost
	}
}

func (r *PGTRetriever) withLexicalTx(ctx context.Context, run func(*sqlcgen.Queries, pgx.Tx) error) error {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err = tx.Exec(ctx, "SET LOCAL hnsw.iterative_scan = relaxed_order; SET LOCAL hnsw.max_scan_tuples = 20000; SET LOCAL plan_cache_mode = force_custom_plan;"); err != nil {
		return err
	}
	if err = run(sqlcgen.New(tx), tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (r *PGTRetriever) recallVector(ctx context.Context, query string) (*pgvector.HalfVector, string) {
	if r.embedder == nil || query == "" {
		return nil, ""
	}
	deadline, _ := ctx.Deadline()
	embeddingCtx, cancel := context.WithTimeout(ctx, min(time.Until(deadline)/2, 80*time.Millisecond))
	defer cancel()
	select {
	case r.embeddingSlots <- struct{}{}:
	default:
		return nil, "embed_slots_full"
	}
	type vecResult struct {
		vec    *pgvector.HalfVector
		reason string
	}
	result := make(chan vecResult, 1)
	go func() {
		defer func() { <-r.embeddingSlots }()
		v, reason := bgeVectorWithReason(embeddingCtx, r.embedder, query)
		result <- vecResult{vec: v, reason: reason}
	}()
	select {
	case <-embeddingCtx.Done():
		return nil, "embed_timeout"
	case res := <-result:
		return res.vec, res.reason
	}
}

func searchGraveyard(ctx context.Context, q *sqlcgen.Queries, tenant string, scopes []string, query string, limit int32, model string, vector *pgvector.HalfVector) ([]sqlcgen.SearchGraveyardLexicalRow, error) {
	lexical, err := q.SearchGraveyardLexical(ctx, sqlcgen.SearchGraveyardLexicalParams{
		TenantID: tenant, AllowedScopes: scopes, QText: query, MaxResults: limit,
	})
	if err != nil || vector == nil {
		return lexical, err
	}
	semantic, err := q.SearchGraveyardBgeM3(ctx, sqlcgen.SearchGraveyardBgeM3Params{
		TenantID: tenant, AllowedScopes: scopes, EmbeddingModel: model, QVec: *vector, MaxResults: limit,
	})
	return mergeRules(lexical, semantic, int(limit),
		func(row sqlcgen.SearchGraveyardLexicalRow) uuid.UUID { return row.RuleID },
		func(row sqlcgen.SearchGraveyardBgeM3Row) sqlcgen.SearchGraveyardLexicalRow {
			return sqlcgen.SearchGraveyardLexicalRow(row)
		}), err
}

func searchActiveRules(ctx context.Context, q *sqlcgen.Queries, tenant string, scopes []string, query string, limit int32, model string, vector *pgvector.HalfVector) ([]sqlcgen.SearchActiveRulesLexicalRow, error) {
	lexical, err := q.SearchActiveRulesLexical(ctx, sqlcgen.SearchActiveRulesLexicalParams{
		TenantID: tenant, AllowedScopes: scopes, QText: query, MaxResults: limit,
	})
	if err != nil || vector == nil {
		return lexical, err
	}
	semantic, err := q.SearchActiveRulesBgeM3(ctx, sqlcgen.SearchActiveRulesBgeM3Params{
		TenantID: tenant, AllowedScopes: scopes, EmbeddingModel: model, QVec: *vector, MaxResults: limit,
	})
	return mergeRules(lexical, semantic, int(limit),
		func(row sqlcgen.SearchActiveRulesLexicalRow) uuid.UUID { return row.RuleID },
		func(row sqlcgen.SearchActiveRulesBgeM3Row) sqlcgen.SearchActiveRulesLexicalRow {
			return sqlcgen.SearchActiveRulesLexicalRow(row)
		}), err
}

// Reserve result slots for lexical matches even when the vector index is full.
// Keep each arm's ranking and give the lexical arm the first slot.
func mergeRules[L, V any](lexical []L, semantic []V, limit int, id func(L) uuid.UUID, convert func(V) L) []L {
	out := make([]L, 0, limit)
	seen := make(map[uuid.UUID]bool, limit)
	add := func(row L) {
		key := id(row)
		if len(out) < limit && !seen[key] {
			seen[key] = true
			out = append(out, row)
		}
	}
	for i := 0; i < max(len(lexical), len(semantic)) && len(out) < limit; i++ {
		if i < len(lexical) {
			add(lexical[i])
		}
		if i < len(semantic) {
			add(convert(semantic[i]))
		}
	}
	return out
}

func packRecall(req core.RecallRequest, scopes []string, items []core.MemoryItem,
	warnings []sqlcgen.SearchGraveyardLexicalRow, pinned []sqlcgen.ListPinnedMentalModelsRow,
	rules []sqlcgen.SearchActiveRulesLexicalRow, models []sqlcgen.SearchRelevantMentalModelsRow) (core.RecallPacket, []uuid.UUID) {
	budget := recallBudget(req.BudgetTokens)
	packet := core.RecallPacket{TimeWindow: req.TimeWindow, OmittedDiagnostics: make(map[string]int)}
	var touched []uuid.UUID
	appendItem := func(item core.MemoryItem, dst *[]core.MemoryItem, remaining *int) bool {
		item.TokenEstimate = core.EstimateTokens(item.DatedContent())
		if item.TokenEstimate > *remaining {
			return false
		}
		*remaining -= item.TokenEstimate
		packet.IncludedTokens += item.TokenEstimate
		*dst = append(*dst, item)
		if item.Kind == "episode" {
			touched = append(touched, uuid.MustParse(item.ID))
		}
		return true
	}
	for _, warning := range warnings {
		if !slices.Contains(scopes, warning.ScopeDomain) {
			packet.OmittedDiagnostics["scope"]++
			continue
		}
		content := strings.TrimSpace(strings.Join([]string{warning.Title, warning.TriggerCondition, warning.GuidanceBody,
			warning.AbandonedApproach.String, warning.FailureReason.String, warning.WorkingAlternative.String}, "\n"))
		item := core.MemoryItem{ID: warning.RuleID.String(), Kind: "graveyard", Content: content,
			ScopeDomain: warning.ScopeDomain, DisclosureChannel: core.ChannelExplicit, Score: warning.Similarity}
		if !appendItem(item, &packet.GraveyardWarnings, &budget) {
			packet.OmittedDiagnostics["graveyard"]++
		}
	}

	explicitBudget := budget * 2 / 3
	subconsciousBudget := budget - explicitBudget
	var overflow []core.MemoryItem
	channel := func(item core.MemoryItem) (*[]core.MemoryItem, *int, string) {
		if item.DisclosureChannel == core.ChannelExplicit {
			return &packet.ExplicitFacts, &explicitBudget, "explicit"
		}
		return &packet.SubconsciousHints, &subconsciousBudget, "subconscious"
	}
	type summaryKey struct {
		scope, content    string
		lesson, corrected bool
	}
	summaries := make(map[summaryKey]bool)
	seen := make(map[string]bool)
	silentCount := 0
	pack := func(item core.MemoryItem) {
		if !slices.Contains(scopes, item.ScopeDomain) {
			packet.OmittedDiagnostics["scope"]++
			return
		}
		if seen[item.ID] {
			return
		}
		seen[item.ID] = true
		switch item.MentionPolicy {
		case "do_not_mention":
			packet.OmittedDiagnostics["mention_policy_blocked"]++
			return
		case "implicit_only":
			item.DisclosureChannel = core.ChannelSubconscious
		case "explicit_ask_only":
			// An explicit "what happened that day?" asks for a timeline.
			// A silent-only item can never become explicit through this branch.
			timeline := req.TimeWindow != nil && req.QueryText == "" && (item.Kind == "episode" || item.Kind == "impression" || item.Kind == "event")
			if !timeline && !queryMentionsItem(req.QueryText, item.Content) {
				item.DisclosureChannel = core.ChannelSubconscious
			}
		}
		if item.DisclosureChannel != core.ChannelExplicit {
			if silentCount >= 3 {
				packet.OmittedDiagnostics["silent_limit"]++
				return
			}
			silentCount++
			item.Trace, item.OccurredAt, item.ValidFrom, item.ValidTo = nil, nil, nil, nil
		}
		// Collapse only identical explicit summaries in topical recall. Retain
		// individual experiences, dated evidence and retrieval traces.
		if req.TimeWindow == nil && req.AsOfTime == nil && !req.Trace && item.Kind == "episode" && item.DisclosureChannel == core.ChannelExplicit {
			key := summaryKey{item.ScopeDomain, item.Content, item.IsLesson, item.HasCorrection}
			if summaries[key] {
				packet.OmittedDiagnostics["duplicate_summary"]++
				return
			}
			summaries[key] = true
		}
		dst, remaining, _ := channel(item)
		if !appendItem(item, dst, remaining) {
			overflow = append(overflow, item)
		}
	}
	for _, rule := range rules {
		pack(core.MemoryItem{ID: rule.RuleID.String(), Kind: "rule", ScopeDomain: rule.ScopeDomain,
			Content:           strings.Join([]string{rule.Title, rule.TriggerCondition, rule.GuidanceBody}, "\n"),
			DisclosureChannel: core.ChannelExplicit, MentionPolicy: "proactive_ok", Score: rule.Similarity})
	}
	// On tight progress requests reserve the result and the open work
	// before a long account of earlier attempts consumes both channels.
	if req.TimeWindow == nil && req.AsOfTime == nil && budget <= compactProgressBudget {
		for _, item := range progressItems(req.QueryText, items, scopes, explicitBudget) {
			pack(item)
		}
	}
	// Reserve one slot for a named project experience before generally
	// related memories can exhaust the budget. Leave historical order intact.
	if topic := namedEventTopic(req); req.TimeWindow == nil && topic.phrase != "" {
		re := regexp.MustCompile(topic.phrase)
		var required *regexp.Regexp
		if topic.requireQualifier {
			required = regexp.MustCompile(topic.qualifier)
		}
		if topic.qualifier != "" && !topic.requireQualifier {
			preferred := regexp.MustCompile(topic.qualifier)
			priority := func(item core.MemoryItem) bool {
				text := strings.ToLower(item.Content)
				return (item.Kind == "event" || item.Kind == "episode") && (item.ScopeDomain == "project" || item.ScopeDomain == "work") && re.MatchString(text) && preferred.MatchString(text)
			}
			items = slices.Clone(items)
			slices.SortStableFunc(items, func(a, b core.MemoryItem) int {
				x, y := priority(a), priority(b)
				if x == y {
					return 0
				}
				if x {
					return -1
				}
				return 1
			})
		}
		for _, item := range items {
			if item.Kind != "event" || (item.ScopeDomain != "work" && item.ScopeDomain != "project") {
				continue
			}
			text := strings.ToLower(item.Content)
			if re.MatchString(text) && (required == nil || required.MatchString(text)) {
				pack(item)
				break
			}
		}
	}
	// For topical recall reserve the remaining slots for ranked memories.
	// History queries keep chronological evidence first.
	for _, item := range items {
		if req.TimeWindow == nil && (item.Kind == "fact" || item.Kind == "episode" || item.Kind == "impression") || req.TimeWindow != nil && item.Kind == "event" {
			pack(item)
		}
	}
	for _, model := range models {
		summary := []rune(strings.Join(strings.Fields(model.MarkdownContent), " "))
		if len(summary) > 320 {
			summary = append(summary[:320], '…')
		}
		pack(core.MemoryItem{ID: model.ModelPageID.String(), Kind: "mental_model", ScopeDomain: model.ScopeDomain,
			Content: strings.TrimSpace(model.Title + "\n" + string(summary)), DisclosureChannel: core.ChannelExplicit})
	}
	for _, item := range items {
		if !seen[item.ID] {
			pack(item)
		}
	}
	budget = explicitBudget + subconsciousBudget
	for _, item := range overflow {
		dst, _, diagnostic := channel(item)
		if !appendItem(item, dst, &budget) {
			packet.OmittedDiagnostics[diagnostic]++
		}
	}
	for _, model := range pinned {
		cost := core.EstimateTokens(model.MarkdownContent)
		if cost > budget {
			packet.OmittedDiagnostics["pinned_mental_models"]++
			continue
		}
		packet.PinnedMentalModels = append(packet.PinnedMentalModels, model.MarkdownContent)
		budget -= cost
		packet.IncludedTokens += cost
	}
	return packet, touched
}

// Long accounts score poorly against whole questions. Use the longest
// embedded Latin phrase as an additional candidate, retaining the original
// mention check and time/scope filters. Only literal alphanumerics and spaces
// enter the PostgreSQL pattern.
var (
	projectAliases  = regexp.MustCompile(`(?i)\b(?:vita[ _-]?core|pavo)\b`)
	projectFeature  = regexp.MustCompile(`前端|召回|时间线|授权|签名|发布|构建|登录`)
	eventQuestion   = regexp.MustCompile(`怎么改|如何改|前端|进度|上次|上回|当时|那次|后来|进展|做到哪|发生了什么|怎么解决|复盘`)
	latinPhrase     = regexp.MustCompile(`\b[A-Za-z][A-Za-z0-9]*(?: [A-Za-z][A-Za-z0-9]*)+\b`)
	latinTerm       = regexp.MustCompile(`\b[A-Za-z][A-Za-z0-9]{2,63}\b`)
	eventIdentifier = regexp.MustCompile(`[a-z][A-Z]|[A-Z]{2}|[a-zA-Z][0-9]`)
)

type eventTopic struct {
	phrase, qualifier string
	requireQualifier  bool
}

// Match the same boundaries as the SQL label pattern without compiling a
// query-specific regular expression on every automatic recall candidate.
func matchesProjectName(name, content string) bool {
	text := strings.ToLower(content)
	name = strings.ToLower(name)
	boundary := func(c byte) bool { return !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '-') }
	for offset := 0; offset < len(text); {
		pos := strings.Index(text[offset:], name)
		if pos < 0 {
			break
		}
		pos += offset
		end := pos + len(name)
		if (pos == 0 || boundary(text[pos-1])) && (end == len(text) || boundary(text[end]) && text[end] != ':') {
			return true
		}
		offset = end
	}
	return false
}

func namedEventTopic(req core.RecallRequest) eventTopic {
	query := projectAliases.ReplaceAllString(strings.TrimSpace(req.QueryText), "VitaCore")
	if len(query) > 512 {
		return eventTopic{}
	}
	var phrase string
	for _, part := range latinPhrase.FindAllString(query, -1) {
		if len(part) > len(phrase) {
			phrase = part
		}
	}
	// A project name often touches a Chinese verb without a space.
	if phrase == "" && req.TimeWindow == nil && req.AsOfTime == nil && eventQuestion.MatchString(query) {
		for _, name := range latinTerm.FindAllString(query, -1) {
			if len(name) >= 5 && eventIdentifier.MatchString(name) {
				pattern := strings.ToLower(name)
				if pattern == "vitacore" {
					pattern = "(vita[ _-]?core|pavo)"
				}
				return eventTopic{phrase: "(^|[^a-z0-9_-])" + pattern + "([^a-z0-9_:-]|$)", qualifier: projectFeature.FindString(query)}
			}
		}
	}
	if len(phrase) < 8 || len(phrase) > 96 {
		return eventTopic{}
	}
	bounded := func(term string) string {
		return "(^|[^a-z0-9])" + strings.ToLower(term) + "([^a-z0-9]|$)"
	}
	// A URI scheme or a tool-name prefix alone is weak evidence that
	// the account is about that project.
	labelPattern := func(term string) string {
		return "(^|[^a-z0-9_-])" + strings.ToLower(term) + "([^a-z0-9_:-]|$)"
	}
	topic := eventTopic{phrase: bounded(phrase)}
	historical := req.TimeWindow != nil || req.AsOfTime != nil
	if strings.ContainsFunc(query, func(r rune) bool { return unicode.Is(unicode.Han, r) }) {
		if !historical && !req.Automatic {
			// An extra label outside the phrase is a preference, never a
			// filter. Older records may omit the project or host name.
			var label string
			for _, term := range latinTerm.FindAllString(strings.Replace(query, phrase, " ", 1), -1) {
				if len(term) > len(label) {
					label = term
				}
			}
			if label != "" {
				topic.qualifier = labelPattern(label)
			}
		}
		return topic
	}
	// In a compact identifier query ("CloudAtlas Tool Sync Protocol"),
	// the name and feature can be separated by a verb in the event.
	if historical || req.Automatic || query != phrase || !eventIdentifier.MatchString(phrase) {
		return eventTopic{}
	}
	first, rest, _ := strings.Cut(phrase, " ")
	if len(first) >= 3 && len(rest) >= 8 && strings.Count(rest, " ") >= 2 {
		topic = eventTopic{phrase: bounded(rest), qualifier: labelPattern(first), requireQualifier: true}
	}
	return topic
}

// Match complete lexical terms so substrings of unrelated Latin words cannot
// open the explicit channel. Han text typically has no word separators.
func queryMentionsItem(query, content string) bool {
	if eventQuestion.MatchString(query) {
		query = projectAliases.ReplaceAllString(query, "VitaCore")
		content = projectAliases.ReplaceAllString(content, "VitaCore")
	}
	words := func(text string) []string {
		return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsNumber(r)
		})
	}
	// In progress questions the project name may touch a Han verb.
	if len(query) <= 512 && eventQuestion.MatchString(query) {
		for _, name := range latinTerm.FindAllString(query, -1) {
			if len(name) >= 5 && eventIdentifier.MatchString(name) && matchesProjectName(name, content) {
				return true
			}
		}
	}
	queryWords := words(query)
	for _, term := range words(content) {
		switch term {
		case "about", "also", "am", "an", "and", "any", "are", "as", "at", "be", "by", "can", "could", "do", "does", "for", "from", "have", "he", "how", "if", "in", "is", "it", "its", "me", "my", "no", "of", "on", "or", "our", "please", "she", "should", "so", "that", "the", "their", "them", "there", "they", "this", "to", "up", "us", "was", "we", "were", "what", "when", "where", "which", "who", "why", "will", "with", "would", "you", "your":
			continue
		}
		runes := []rune(term)
		if slices.Contains(queryWords, term) && len(runes) >= 2 {
			return true
		}
		for i, r := range runes {
			if !unicode.Is(unicode.Han, r) {
				continue
			}
			if i+1 < len(runes) && unicode.Is(unicode.Han, runes[i+1]) {
				part := string(runes[i : i+2])
				switch part {
				case "我在", "我们", "你们", "的是", "什么", "这个", "那个", "可以", "我的", "你的", "怎么", "如何":
					continue
				}
				if strings.Contains(query, part) {
					return true
				}
			}
		}
	}
	return false
}

func (r *PGTRetriever) auditRecall(req core.RecallRequest, scopes []string, packet core.RecallPacket, episodes []uuid.UUID) {
	select {
	case r.audit <- struct{}{}:
	default:
		return
	}
	if req.RequestID == "" {
		req.RequestID = uuid.NewString()
	}
	if req.AccessTrack == "" {
		req.AccessTrack = "mcp"
	}
	var ids = []string{}
	for _, bucket := range [][]core.MemoryItem{packet.GraveyardWarnings, packet.ExplicitFacts, packet.SubconsciousHints} {
		for _, item := range bucket {
			ids = append(ids, item.ID)
		}
	}
	included, _ := json.Marshal(ids)
	omitted, _ := json.Marshal(packet.OmittedDiagnostics)
	go func() {
		defer func() { <-r.audit }()
		ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
		defer cancel()
		q := sqlcgen.New(r.pool)
		_ = q.InsertRetrievalAuditLog(ctx, sqlcgen.InsertRetrievalAuditLogParams{
			TenantID: req.TenantID, RequestID: req.RequestID, AccessTrack: req.AccessTrack, ActiveMode: optionalText(string(req.ActiveMode)),
			TargetModel: optionalText(req.TargetModel), PersonaCommitSha: optionalText(req.PersonaCommitSHA),
			PrefixCacheKey: optionalText(req.PrefixCacheKey),
			ScopeDomains:   scopes, IncludedIds: included, OmittedSummary: omitted, LatencyMs: int32(packet.LatencyMS),
		})
		if len(episodes) != 0 {
			_ = q.TouchRecalledEpisodes(ctx, sqlcgen.TouchRecalledEpisodesParams{TenantID: req.TenantID, Column2: episodes})
		}
	}()
}

func (s *Service) SearchGraveyard(ctx context.Context, tenantID string, scopes []string, query string, maxResults int) ([]core.GraveyardEntry, error) {
	scopes = core.ResolveEffectiveScopes(scopes, "", false)
	if len(scopes) == 0 {
		return nil, nil
	}
	if s.pool == nil {
		return nil, errors.New("memory database is unavailable")
	}
	if maxResults <= 0 {
		maxResults = 10
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	query, _ = s.Defense.clean(query)
	vector, _ := s.recallVector(ctx, query)
	var out []core.GraveyardEntry
	err := store.WithReadOnlyIterativeScanTx(ctx, s.pool, func(q *sqlcgen.Queries) error {
		rows, err := searchGraveyard(ctx, q, s.tenant(tenantID), scopes, query, int32(min(maxResults, 100)), embeddingSpace(s.embedder), vector)
		for _, row := range rows {
			if slices.Contains(scopes, row.ScopeDomain) {
				out = append(out, core.GraveyardEntry{
					RuleID: row.RuleID.String(), Title: row.Title, TriggerCondition: row.TriggerCondition,
					GuidanceBody: row.GuidanceBody, AbandonedApproach: row.AbandonedApproach.String,
					FailureReason: row.FailureReason.String, EffortBurned: row.EffortBurned.Int16,
					WorkingAlternative: row.WorkingAlternative.String, Similarity: row.Similarity,
				})
			}
		}
		return err
	})
	return out, err
}

func timestamp(t time.Time) pgtype.Timestamptz {
	return pgtype.Timestamptz{Time: t.UTC(), Valid: true}
}

func optionalText(s string) pgtype.Text {
	return pgtype.Text{String: s, Valid: s != ""}
}

var qqOrigin = regexp.MustCompile(`^qq:([a-z][a-z0-9_-]{1,31}):(aurabot|hakimipara):mask:[0-9a-f]{64}:[0-9a-f]{64}$`)
