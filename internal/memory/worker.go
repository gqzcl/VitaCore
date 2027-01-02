package memory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pgvector/pgvector-go"
	"github.com/vitacore/vitacore/internal/store"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

const (
	pollInterval = 3 * time.Second
	reapInterval = 15 * time.Second
	jobLease     = 60 * time.Second
	jobTimeout   = 45 * time.Second
)

type DreamJobHandler func(ctx context.Context, tenantID string, payload json.RawMessage) error

type Worker struct {
	dreamHandler atomic.Pointer[DreamJobHandler]
	dreamCron    atomic.Pointer[dreamCron]
	dreamMinute  atomic.Int64
	service      *Service
	extractor    Extractor
	tenantID     string
}

func NewWorkerForTenant(pool *pgxpool.Pool, extractor Extractor, embedder Embedder, tenantID string) *Worker {
	if extractor == nil {
		extractor = RuleBasedExtractor{}
	}
	return &Worker{service: NewService(pool, embedder, tenantID), extractor: extractor, tenantID: tenantID}
}

func (w *Worker) SetDreamHandler(handler DreamJobHandler) {
	if handler == nil {
		w.dreamHandler.Store(nil)
		return
	}
	w.dreamHandler.Store(&handler)
}

func (w *Worker) Run(ctx context.Context) error {
	if w.service.pool == nil {
		return errors.New("memory database is unavailable")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	wakeup := make(chan struct{}, 1)
	listenerDone := make(chan struct{})
	reaperDone := make(chan struct{})
	cronDone := make(chan struct{})
	go func() {
		defer close(cronDone)
		w.runDreamCron(ctx)
	}()
	go func() {
		defer close(reaperDone)
		w.reap(ctx)
	}()
	go func() {
		defer close(listenerDone)
		w.listen(ctx, wakeup)
	}()
	defer func() {
		cancel()
		<-listenerDone
		<-reaperDone
		<-cronDone
	}()
	poll := time.NewTicker(pollInterval)
	defer poll.Stop()
	signalWorker(wakeup)
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
		case <-poll.C:
			signalWorker(wakeup)
		case <-wakeup:
			processed, err := w.ProcessOnce(ctx)
			if err != nil && ctx.Err() == nil {
				slog.Warn("memory job processing failed")
			}
			if processed {
				signalWorker(wakeup)
			}
		}
	}
	return ctx.Err()
}

func (w *Worker) reap(ctx context.Context) {
	ticker := time.NewTicker(reapInterval)
	defer ticker.Stop()
	q := sqlcgen.New(w.service.pool)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			reapCtx, cancel := context.WithTimeout(ctx, pollInterval)
			_, err := q.ReapExpiredLeases(reapCtx)
			cancel()
			if err != nil && ctx.Err() == nil {
				slog.Warn("could not reap expired memory job leases")
			}
		}
	}
}

func signalWorker(wakeup chan<- struct{}) {
	select {
	case wakeup <- struct{}{}:
	default:
	}
}

func (w *Worker) listen(ctx context.Context, wakeup chan<- struct{}) {
	cfg := w.service.pool.Config().ConnConfig
	for ctx.Err() == nil {
		connectCtx, cancel := context.WithTimeout(ctx, pollInterval)
		conn, err := pgx.ConnectConfig(connectCtx, cfg)
		if err == nil {
			_, err = conn.Exec(connectCtx, "LISTEN memory_jobs_wakeup")
		}
		cancel()
		if err == nil {
			signalWorker(wakeup)
			for {
				if _, err = conn.WaitForNotification(ctx); err != nil {
					break
				}
				signalWorker(wakeup)
			}
		}
		if conn != nil {
			closeCtx, closeCancel := context.WithTimeout(context.Background(), time.Second)
			_ = conn.Close(closeCtx)
			closeCancel()
		}
		retry := time.NewTimer(pollInterval)
		select {
		case <-ctx.Done():
		case <-retry.C:
		}
		retry.Stop()
	}
}

func (w *Worker) ProcessOnce(ctx context.Context) (bool, error) {
	if w.service.pool == nil {
		return false, errors.New("memory database is unavailable")
	}
	q := sqlcgen.New(w.service.pool)
	claimCtx, cancelClaim := context.WithTimeout(ctx, pollInterval)
	var (
		job sqlcgen.MemoryJob
		err error
	)
	if w.tenantID != "" {
		job, err = q.ClaimNextJobForTenant(claimCtx, sqlcgen.ClaimNextJobForTenantParams{
			TenantID:     w.tenantID,
			LeaseSeconds: int32(jobLease / time.Second),
		})
	} else {
		job, err = q.ClaimNextJob(claimCtx, int32(jobLease/time.Second))
	}
	cancelClaim()
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	timeout := jobTimeout
	if job.JobType == "dream_run" {
		timeout = 15 * time.Minute
	}
	jobCtx, cancelJob := context.WithTimeout(ctx, timeout)
	defer cancelJob()
	if err := w.processJob(jobCtx, q, job); err != nil {
		// The processing context may already be expired; use a fresh bounded context to release the lease.
		failCtx, cancelFail := context.WithTimeout(context.WithoutCancel(ctx), pollInterval)
		defer cancelFail()
		_, failErr := q.FailJob(failCtx, sqlcgen.FailJobParams{
			JobID: job.JobID, FencingToken: job.FencingToken, LastError: optionalText("memory extraction or persistence failed"),
		})
		return true, errors.Join(err, failErr)
	}
	return true, nil
}

func (w *Worker) processJob(ctx context.Context, q *sqlcgen.Queries, job sqlcgen.MemoryJob) error {
	if job.JobType == "dream_run" {
		handler := w.dreamHandler.Load()
		if handler == nil {
			return errors.New("dream job handler is unavailable")
		}
		if err := (*handler)(ctx, job.TenantID, job.Payload); err != nil {
			return err
		}
		completed, err := q.CompleteJob(ctx, sqlcgen.CompleteJobParams{JobID: job.JobID, FencingToken: job.FencingToken})
		if err == nil && completed == 0 {
			return errors.New("dream job lease was lost")
		}
		return err
	}
	var payload jobPayload
	if err := json.Unmarshal(job.Payload, &payload); err != nil ||
		payload.TenantID != job.TenantID || payload.SessionID == "" || payload.Scope == "" || len(payload.TurnIDs) == 0 {
		return errors.New("invalid memory job payload")
	}
	forgotten, err := sessionForgotten(ctx, q, payload.TenantID, payload.SessionID)
	if err != nil {
		return err
	}
	var turns []sqlcgen.ConversationTurn
	var batch ExtractedBatch
	tier := sqlcgen.SourceTrustTierEnumAssistantDerived
	if !forgotten {
		turns, err = q.GetTurnsByIDs(ctx, sqlcgen.GetTurnsByIDsParams{TenantID: payload.TenantID, Column2: payload.TurnIDs})
		if err != nil {
			return err
		}
		for i := range turns {
			turn := &turns[i]
			if turn.SessionID != payload.SessionID || turn.ScopeDomain != payload.Scope {
				return errors.New("memory job turns do not match its lineage")
			}
			turn.CleanContent, _ = w.service.Defense.clean(turn.CleanContent)
			turn.ReasoningSummary, turn.ToolCallsJson, turn.ContentEncrypted = optionalText(""), nil, nil
			turn.OneSentenceSum = optionalText("")
			switch {
			case turn.Role == "tool" || turn.SourceTrustTier == sqlcgen.SourceTrustTierEnumExternalToolUntrusted:
				tier = sqlcgen.SourceTrustTierEnumExternalToolUntrusted
			case turn.SourceTrustTier == sqlcgen.SourceTrustTierEnumSystemRuntime && tier != sqlcgen.SourceTrustTierEnumExternalToolUntrusted:
				tier = sqlcgen.SourceTrustTierEnumSystemRuntime
			}
		}
		if len(turns) != len(payload.TurnIDs) {
			forgotten, err = sessionForgotten(ctx, q, payload.TenantID, payload.SessionID)
			if err != nil {
				return err
			}
			if !forgotten {
				return errors.New("memory job is missing source turns")
			}
		} else if AMACFilter(turns) {
			batch, err = w.extractor.Extract(ctx, turns)
			if err != nil {
				return err
			}
			batch = cleanExtracted(w.service.Defense, batch)
			batch.Facts = groundExtractedFacts(batch.Facts, turns)
			if trustState(tier) == sqlcgen.TrustStateEnumVerified {
				batch = disposition(turns, batch)
			} else {
				batch.Kind, batch.Method, batch.Reason = "conversation", "gate", "外部来源隔离"
			}
		}
		if !forgotten && (batch.Kind == "" || (batch.Kind == routeSkip && batch.Method == "llm")) {
			batch = w.reviewSkippedOutcome(ctx, turns, batch)
		}
	}

	if batch.Kind == routeEvent || batch.Kind == routeLesson || batch.Kind == routeFact {
		names := readNames(ctx, w.service.pool, payload.TenantID)
		batch.Summary = names.encode(batch.Summary)
		batch.Process = names.encode(batch.Process)
		batch.Cognition = names.encode(batch.Cognition)
	}
	if batch.Kind == routeEvent {
		if !HasStandaloneContent(batch.Process) {
			batch.Process = batch.Summary
		}
		distinctCognition := HasStandaloneContent(batch.Cognition) && batch.Cognition != batch.Process
		if batch.Method == "llm" && outcomeCandidate(turns) {
			batch.Process = preserveReportedRevision(batch.Process, turns[1].CleanContent)
		}
		if distinctCognition {
			batch.Summary = batch.Cognition
		} else {
			batch.Summary = batch.Process
		}
	}
	var vector *pgvector.HalfVector
	if batch.Summary != "" && trustState(tier) == sqlcgen.TrustStateEnumVerified {
		vector = w.service.embed(ctx, batch.Summary)
	}
	vectors := w.service.factVectors(ctx, batch.Facts, func(fact FactTriple) bool { return extractedObjectType(fact) != "" }, trustState(tier), batch.Summary, vector)
	return store.WithTx(ctx, w.service.pool, func(tx pgx.Tx, q *sqlcgen.Queries) error {
		if err := lockMemoryWrites(ctx, tx, payload.TenantID); err != nil {
			return err
		}
		forgotten, err := sessionForgotten(ctx, q, payload.TenantID, payload.SessionID)
		if err != nil {
			return err
		}
		// Completing inside the write transaction fences stale leases before any side effects.
		completed, err := q.CompleteJob(ctx, sqlcgen.CompleteJobParams{JobID: job.JobID, FencingToken: job.FencingToken})
		if err != nil || completed == 0 || forgotten {
			return err
		}
		if batch.Kind == routeArchive {
			if err := stageArchive(ctx, tx, q, payload, turns, &batch); err != nil {
				return err
			}
		}
		var ep uuid.UUID
		if batch.Summary != "" {
			if err := w.persistExtraction(ctx, tx, q, payload, turns, batch, tier, vector, vectors, &ep); err != nil {
				return err
			}
		}
		return routeJob(ctx, tx, job.JobID, payload.TenantID, batch, ep)
	})
}

func (w *Worker) persistExtraction(ctx context.Context, tx pgx.Tx, q *sqlcgen.Queries, payload jobPayload,
	turns []sqlcgen.ConversationTurn, batch ExtractedBatch, tier sqlcgen.SourceTrustTierEnum, vector *pgvector.HalfVector, vectors map[string]*pgvector.HalfVector, saved *uuid.UUID) error {
	model := embeddingSpace(w.service.embedder)
	claims, err := q.ListActiveTombstoneClaims(ctx, sqlcgen.ListActiveTombstoneClaimsParams{
		TenantID: payload.TenantID, ScopeDomain: payload.Scope,
	})
	if err != nil {
		return err
	}
	blocked := batchTombstoneMatcher(claims)
	if blocked(batch.Summary) {
		return nil
	}
	state := trustState(tier)
	channel := sqlcgen.DisclosureChannelEnumSubconscious
	policy := sqlcgen.MentionPolicyEnumImplicitOnly
	if len(batch.Facts) > 0 {
		channel = sqlcgen.DisclosureChannelEnumExplicit
		policy = sqlcgen.MentionPolicyEnumProactiveOk
	}
	theme := "conversation"
	if batch.Kind == routeEvent || batch.Kind == routeLesson {
		theme = map[string]string{routeEvent: "shared_experience", routeLesson: "lesson"}[batch.Kind]
		channel = sqlcgen.DisclosureChannelEnumExplicit
		policy = sqlcgen.MentionPolicyEnumProactiveOk
		if _, mask := QQStream(payload.SessionID); mask != "" {
			policy = sqlcgen.MentionPolicyEnumExplicitAskOnly
		}
	}
	episode := sqlcgen.InsertMemoryEpisodeParams{
		TenantID: payload.TenantID, ScopeDomain: payload.Scope, ThematicScope: theme, SummaryText: batch.Summary,
		SourceSessionID: payload.SessionID, SourceTurnIds: payload.TurnIDs, OccurredAt: timestamp(episodeAnchor(turns, batch)),
		SourceTrustTier: tier, TrustState: state, DisclosureChannel: channel,
		MentionPolicy: policy, ImportanceScore: boundedScore(batch.Importance), ArousalScore: boundedScore(batch.Arousal),
		EmbeddingModel: model, EmbeddingDim: embeddingDim, Embedding: vector,
	}
	facts := make([]FactTriple, 0, len(batch.Facts))
	var tombstoneVectors []string
	if vector != nil {
		tombstoneVectors = append(tombstoneVectors, vector.String())
	}
	for _, fact := range batch.Facts {
		claim := fact.Subject + " " + fact.Predicate + " " + fact.Object
		if blocked(fact.Sentence) || blocked(claim) {
			// The episode summarizes this batch and may include the forgotten fact.
			return nil
		}
		if v := vectors[fact.Sentence]; v != nil {
			tombstoneVectors = append(tombstoneVectors, v.String())
		}
		info, err := q.GetPredicateInfo(ctx, fact.Predicate)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			return err
		}
		if info.DefaultPolicy == "implicit_only" || info.DefaultPolicy == "never_cross_domain" {
			episode.MentionPolicy = info.DefaultPolicy
		} else if info.DefaultPolicy == "explicit_ask_only" && episode.MentionPolicy == "proactive_ok" {
			episode.MentionPolicy = info.DefaultPolicy
		}
		facts = append(facts, fact)
	}
	if len(tombstoneVectors) > 0 {
		match, err := batchVectorTombstone(ctx, tx, payload, model, tombstoneVectors)
		if err != nil || match {
			return err
		}
	}
	var eventID uuid.UUID
	if state == "verified" && episode.MentionPolicy != "implicit_only" && episode.MentionPolicy != "never_cross_domain" && (batch.Kind == routeEvent || batch.Kind == routeLesson || batch.Kind == routeFact) {
		process := batch.Process
		if !HasStandaloneContent(process) {
			process = userMaterial(turns)
		}
		if blocked(process) {
			return nil
		}
		if HasStandaloneContent(process) {
			at := episodeAnchor(turns, batch)
			basis := "recorded"
			if !at.Equal(turns[len(turns)-1].CreatedAt.Time) {
				basis = "period"
			}
			eventID, err = saveEvent(ctx, tx, payload, process, at, basis, string(episode.MentionPolicy))
			if err != nil {
				return err
			}
			if batch.Kind == routeEvent && batch.Summary == batch.Process && len(facts) == 0 {
				*saved = eventID
				return nil
			}
		}
	}
	for _, turn := range turns {
		local, err := (RuleBasedExtractor{}).Extract(ctx, []sqlcgen.ConversationTurn{turn})
		if err != nil {
			return err
		}
		sentence := local.OneSentenceSum
		if len(turns) == 1 {
			sentence = batch.OneSentenceSum
		}
		if sentence == "" {
			continue
		}
		if !blocked(sentence) {
			if err := q.UpdateTurnOneSentenceSum(ctx, sqlcgen.UpdateTurnOneSentenceSumParams{
				TenantID: payload.TenantID, TurnID: turn.TurnID, OneSentenceSum: optionalText(sentence),
			}); err != nil {
				return err
			}
		}
	}
	episodeID, err := q.InsertMemoryEpisode(ctx, episode)
	if err != nil {
		return fmt.Errorf("insert extracted episode: %w", err)
	}
	*saved = episodeID
	if eventID != uuid.Nil {
		if _, err := tx.Exec(ctx, `INSERT INTO memory_links(tenant_id,from_id,to_id,relation) VALUES($1,$2,$3,'derived_from') ON CONFLICT DO NOTHING`, payload.TenantID, episodeID, eventID); err != nil {
			return err
		}
	}
	if len(facts) == 0 {
		return nil
	}
	entities, err := loadEntityBatch(ctx, tx, episode, state)
	if err != nil {
		return err
	}
	conflicted := false
	for _, fact := range facts {
		factEpisode := episode
		factEpisode.SourceTurnIds = nil
		for _, turn := range turns {
			if (turn.Role == "user" || turn.Role == "") && eligibleTurn(turn) && directStatement(turn.CleanContent, fact.Sentence, fact.Predicate) {
				if len(factEpisode.SourceTurnIds) == 0 {
					factEpisode.OccurredAt = turn.CreatedAt
				}
				factEpisode.SourceTurnIds = append(factEpisode.SourceTurnIds, turn.TurnID)
			}
		}
		kind := extractedObjectType(fact)
		factID, conflict, _, err := persistFact(ctx, tx, q, factEpisode, fact, kind != "", kind, state, vectors, &entities)
		if err != nil {
			return fmt.Errorf("insert extracted fact: %w", err)
		}
		if factID != uuid.Nil {
			if _, err := tx.Exec(ctx, `INSERT INTO memory_links(tenant_id,from_id,to_id,relation) VALUES($1,$2,$3,'derived_from') ON CONFLICT DO NOTHING`, payload.TenantID, factID, episodeID); err != nil {
				return err
			}
		}
		conflicted = conflicted || conflict
	}
	if conflicted {
		if _, err := tx.Exec(ctx, `UPDATE memory_episodes SET trust_state='candidate' WHERE tenant_id=$1 AND episode_id=$2`, payload.TenantID, episodeID); err != nil {
			return err
		}
	}
	return entities.recordCooccurrences(ctx, q, payload.TenantID, payload.Scope)
}

func batchTombstoneMatcher(rows []sqlcgen.ListActiveTombstoneClaimsRow) func(string) bool {
	claims := make([]string, len(rows))
	hashes := make(map[string]bool, len(rows))
	for i, row := range rows {
		claims[i] = strings.ToLower(row.RejectedClaim)
		hashes[canonicalHash(row.RejectedClaim)] = true
	}
	return func(text string) bool {
		if len(claims) == 0 {
			return false
		}
		if hashes[canonicalHash(text)] {
			return true
		}
		text = strings.ToLower(text)
		for _, claim := range claims {
			if strings.Contains(text, claim) {
				return true
			}
		}
		return false
	}
}

func batchVectorTombstone(ctx context.Context, tx pgx.Tx, payload jobPayload, model string, vectors []string) (bool, error) {
	if _, err := tx.Exec(ctx, "SET LOCAL hnsw.iterative_scan = relaxed_order; SET LOCAL hnsw.max_scan_tuples = 20000; SET LOCAL plan_cache_mode = force_custom_plan;"); err != nil {
		return false, err
	}
	var match bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (
		SELECT 1 FROM unnest($4::text[]) AS query(vec)
		CROSS JOIN LATERAL (
			SELECT 1 FROM memory_tombstones t
			WHERE t.tenant_id = $1 AND t.scope_domain = $2 AND t.embedding_model = $3
			  AND t.embedding IS NOT NULL AND t.embedding_dim = 1024
			  AND 1.0 - (t.embedding::halfvec(1024) <=> query.vec::halfvec(1024)) >= 0.90
			ORDER BY t.embedding::halfvec(1024) <=> query.vec::halfvec(1024)
			LIMIT 1
		) AS matching
	)`, payload.TenantID, payload.Scope, model, vectors).Scan(&match)
	return match, err
}

// Preferences and decisions retain free-form literal values.
func extractedObjectType(fact FactTriple) string {
	switch fact.Predicate {
	case "lives_in":
		return "place"
	case "works_at":
		return "organization"
	case "uses_tech":
		return "entity"
	default:
		return ""
	}
}

// Accept extracted facts only when the cited sentence is present in a source turn.
func groundExtractedFacts(facts []FactTriple, turns []sqlcgen.ConversationTurn) []FactTriple {
	out := facts[:0]
	for _, fact := range facts {
		for _, turn := range turns {
			if (turn.Role == "user" || turn.Role == "") && eligibleTurn(turn) && directStatement(turn.CleanContent, fact.Sentence, fact.Predicate) {
				out = append(out, groundFact(fact, turn.CreatedAt.Time))
				break
			}
		}
	}
	return out
}

var _ Extractor = RuleBasedExtractor{}
var _ Extractor = (*LLMExtractor)(nil)
