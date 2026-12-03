package memory

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pgvector/pgvector-go"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/store"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

const recallTimeout = 200 * time.Millisecond

type PGTRetriever struct {
	lexicalBackend    atomic.Pointer[LexicalBackend]
	lexicalValidation atomic.Pointer[lexicalValidation]
	pendingAudits     sync.Map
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
	degraded := func() (core.RecallPacket, error) {
		return core.RecallPacket{Degraded: true, LatencyMS: time.Since(start).Milliseconds(),
			OmittedDiagnostics: map[string]int{"degraded_timeout_or_db": 1}}, nil
	}
	if r.pool == nil || ctx.Err() != nil {
		return degraded()
	}
	if req.TenantID == "" {
		req.TenantID = r.tenantID
	}
	if req.TenantID == "" {
		req.TenantID = core.DefaultTenantID
	}

	query, _ := (Defense{}).clean(req.QueryText)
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
	vector, embedReason := r.recallVector(ctx, query)
	var rows []sqlcgen.HybridRecallLexicalRow
	var warnings []sqlcgen.SearchGraveyardLexicalRow
	var pinned []sqlcgen.ListPinnedMentalModelsRow
	var relevant []sqlcgen.SearchRelevantMentalModelsRow
	var rules []sqlcgen.SearchActiveRulesLexicalRow
	run := func(q *sqlcgen.Queries, tx pgx.Tx) error {
		rows, warnings, pinned, relevant, rules = nil, nil, nil, nil, nil
		seeds, err := q.FindSeedEntitiesByText(ctx, sqlcgen.FindSeedEntitiesByTextParams{
			TenantID: req.TenantID, Column2: scopes, Column3: query,
		})
		if err != nil {
			return err
		}
		asOf := timestamp(time.Now())
		if req.AsOfTime != nil {
			asOf = timestamp(*req.AsOfTime)
		}
		const limit = 60
		lexicalQuery := query
		if tx != nil {
			lexicalQuery = ""
		}
		if vector == nil && tx != nil {
			if len(seeds) > 0 {
				graph, graphErr := q.QueryGraphNeighborhood(ctx, sqlcgen.QueryGraphNeighborhoodParams{
					TenantID: req.TenantID, AllowedScopes: scopes, SeedEntityIds: seeds, AsOfTs: asOf, MaxDepth: 2, MaxResults: limit,
				})
				if graphErr != nil {
					return graphErr
				}
				sort.SliceStable(graph, func(i, j int) bool {
					if graph[i].Depth != graph[j].Depth {
						return graph[i].Depth < graph[j].Depth
					}
					return graph[i].Confidence > graph[j].Confidence
				})
				rows, graphErr = lexicalGraphRows(ctx, tx, req.TenantID, graph[:min(len(graph), 20)])
				if graphErr != nil {
					return graphErr
				}
			}
		} else if vector == nil {
			rows, err = q.HybridRecallLexical(ctx, sqlcgen.HybridRecallLexicalParams{
				MaxResults: limit, TenantID: req.TenantID, AllowedScopes: scopes, QText: lexicalQuery, SeedEntityIds: seeds, AsOfTs: asOf,
			})
		} else {
			var hybrid []sqlcgen.HybridRecallBgeM3Row
			hybrid, err = q.HybridRecallBgeM3(ctx, sqlcgen.HybridRecallBgeM3Params{
				MaxResults: limit, TenantID: req.TenantID, AllowedScopes: scopes, QText: lexicalQuery, EmbeddingModel: embeddingSpace(r.embedder), QVec: *vector, SeedEntityIds: seeds, AsOfTs: asOf,
			})
			for _, row := range hybrid {
				rows = append(rows, sqlcgen.HybridRecallLexicalRow(row))
			}
		}
		if err != nil {
			return err
		}
		if tx != nil {
			rows, err = extensionRecall(ctx, tx, backend, req.TenantID, scopes, query, asOf, vector != nil, rows)
			if err != nil {
				return err
			}
		}
		if req.IncludeGraveyard {
			warnings, err = searchGraveyard(ctx, q, req.TenantID, scopes, query, 10, embeddingSpace(r.embedder), vector)
			if err != nil {
				return err
			}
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
	baseline := func(q *sqlcgen.Queries) error { return run(q, nil) }
	if backend != string(LexicalFTSSimpleTrgm) && query != "" {
		err = r.withLexicalTx(ctx, run)
		if err != nil && ctx.Err() == nil {
			warning = "lexical backend unavailable"
			err = store.WithReadOnlyIterativeScanTx(ctx, r.pool, baseline)
		}
	} else {
		err = store.WithReadOnlyIterativeScanTx(ctx, r.pool, baseline)
	}
	if err != nil || ctx.Err() != nil {
		packet, _ := degraded()
		if warning != "" {
			packet.OmittedDiagnostics["lexical_backend_fallback"] = 1
		}
		return packet, nil
	}

	packet, included := packRecall(req, scopes, rows, warnings, pinned, rules, relevant)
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
	r.auditRecall(req, scopes, packet, included)
	return packet, nil
}

func (r *PGTRetriever) withLexicalTx(ctx context.Context, run func(*sqlcgen.Queries, pgx.Tx) error) error {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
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

func packRecall(req core.RecallRequest, scopes []string, rows []sqlcgen.HybridRecallLexicalRow,
	warnings []sqlcgen.SearchGraveyardLexicalRow, pinned []sqlcgen.ListPinnedMentalModelsRow,
	rules []sqlcgen.SearchActiveRulesLexicalRow, models []sqlcgen.SearchRelevantMentalModelsRow) (core.RecallPacket, []uuid.UUID) {
	budget := req.BudgetTokens
	if budget <= 0 {
		budget = 1500
	}
	budget = min(budget, 1800)
	packet := core.RecallPacket{OmittedDiagnostics: make(map[string]int)}
	var touched []uuid.UUID
	appendItem := func(item core.MemoryItem, dst *[]core.MemoryItem, remaining *int) bool {
		item.TokenEstimate = core.EstimateTokens(item.Content)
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
	seen := make(map[string]bool)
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
			if !queryMentionsItem(req.QueryText, item.Content) {
				item.DisclosureChannel = core.ChannelSubconscious
			}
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
	for _, model := range models {
		summary := []rune(strings.Join(strings.Fields(model.MarkdownContent), " "))
		if len(summary) > 320 {
			summary = append(summary[:320], '…')
		}
		pack(core.MemoryItem{ID: model.ModelPageID.String(), Kind: "mental_model", ScopeDomain: model.ScopeDomain,
			Content: strings.TrimSpace(model.Title + "\n" + string(summary)), DisclosureChannel: core.ChannelExplicit})
	}
	for _, row := range rows {
		pack(core.MemoryItem{ID: row.ItemID.String(), Kind: row.ItemKind, Content: row.Content, ScopeDomain: row.ScopeDomain,
			DisclosureChannel: core.DisclosureChannel(row.DisclosureChannel), MentionPolicy: string(row.MentionPolicy), Score: row.FinalScore})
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

// Match complete lexical terms so substrings of unrelated Latin words cannot
// open the explicit channel. Han text typically has no word separators.
func queryMentionsItem(query, content string) bool {
	words := func(text string) []string {
		return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsNumber(r)
		})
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

type retrievalAuditKey struct{ tenant, request string }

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
	key := retrievalAuditKey{req.TenantID, req.RequestID}
	inserted := make(chan struct{})
	r.pendingAudits.Store(key, inserted)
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
		close(inserted)
		r.pendingAudits.CompareAndDelete(key, inserted)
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
