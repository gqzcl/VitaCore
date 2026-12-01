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
	service      *Service
	extractor    Extractor
	tenantID     string
}

func NewWorker(pool *pgxpool.Pool, extractor Extractor, embedder Embedder) *Worker {
	return NewWorkerForTenant(pool, extractor, embedder, "")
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

	jobCtx, cancelJob := context.WithTimeout(ctx, jobTimeout)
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
		}
	}

	var vector *pgvector.HalfVector
	if trustState(tier) == sqlcgen.TrustStateEnumVerified {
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
		if err != nil || completed == 0 || forgotten || batch.Summary == "" {
			return err
		}
		return w.persistExtraction(ctx, tx, q, payload, turns, batch, tier, vector, vectors)
	})
}

func (w *Worker) persistExtraction(ctx context.Context, tx pgx.Tx, q *sqlcgen.Queries, payload jobPayload,
	turns []sqlcgen.ConversationTurn, batch ExtractedBatch, tier sqlcgen.SourceTrustTierEnum, vector *pgvector.HalfVector, vectors map[string]*pgvector.HalfVector) error {
	model := embeddingSpace(w.service.embedder)
	blocked, _, err := checkTombstone(ctx, tx, q, payload.TenantID, payload.Scope, batch.Summary, model, vector)
	if err != nil || blocked {
		return err
	}
	state := trustState(tier)
	channel := sqlcgen.DisclosureChannelEnumSubconscious
	policy := sqlcgen.MentionPolicyEnumImplicitOnly
	if len(batch.Facts) > 0 {
		channel = sqlcgen.DisclosureChannelEnumExplicit
		policy = sqlcgen.MentionPolicyEnumProactiveOk
	}
	episode := sqlcgen.InsertMemoryEpisodeParams{
		TenantID: payload.TenantID, ScopeDomain: payload.Scope, ThematicScope: "conversation", SummaryText: batch.Summary,
		SourceSessionID: payload.SessionID, SourceTurnIds: payload.TurnIDs, OccurredAt: turns[len(turns)-1].CreatedAt,
		SourceTrustTier: tier, TrustState: state, DisclosureChannel: channel,
		MentionPolicy: policy, ImportanceScore: boundedScore(batch.Importance), ArousalScore: boundedScore(batch.Arousal),
		EmbeddingModel: model, EmbeddingDim: embeddingDim, Embedding: vector,
	}
	facts := make([]FactTriple, 0, len(batch.Facts))
	for _, fact := range batch.Facts {
		blocked, _, err := checkTombstone(ctx, tx, q, payload.TenantID, payload.Scope, fact.Sentence, model, vectors[fact.Sentence])
		if err != nil || blocked {
			return err
		}
		claim := fact.Subject + " " + fact.Predicate + " " + fact.Object
		blocked, _, err = checkTombstone(ctx, tx, q, payload.TenantID, payload.Scope, claim, "", nil)
		if err != nil || blocked {
			// The episode summarizes this batch and may include the forgotten fact.
			return err
		}
		if _, err := q.GetPredicateInfo(ctx, fact.Predicate); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			return err
		}
		facts = append(facts, fact)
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
		blocked, _, err := checkTombstone(ctx, tx, q, payload.TenantID, payload.Scope, sentence, "", nil)
		if err != nil {
			return err
		}
		if !blocked {
			if err := q.UpdateTurnOneSentenceSum(ctx, sqlcgen.UpdateTurnOneSentenceSumParams{
				TenantID: payload.TenantID, TurnID: turn.TurnID, OneSentenceSum: optionalText(sentence),
			}); err != nil {
				return err
			}
		}
	}
	if _, err := q.InsertMemoryEpisode(ctx, episode); err != nil {
		return fmt.Errorf("insert extracted episode: %w", err)
	}
	if state == sqlcgen.TrustStateEnumVerified {
		state = sqlcgen.TrustStateEnumCandidate
	}
	if len(facts) == 0 {
		return nil
	}
	entities, err := loadEntityBatch(ctx, tx, episode, state)
	if err != nil {
		return err
	}
	for _, fact := range facts {
		factEpisode := episode
		factEpisode.SourceTurnIds = nil
		for _, turn := range turns {
			if (turn.Role == "user" || turn.Role == "") && eligibleTurn(turn) && strings.Contains(turn.CleanContent, fact.Sentence) {
				if len(factEpisode.SourceTurnIds) == 0 {
					factEpisode.OccurredAt = turn.CreatedAt
				}
				factEpisode.SourceTurnIds = append(factEpisode.SourceTurnIds, turn.TurnID)
			}
		}
		kind := extractedObjectType(fact)
		if _, err := persistFact(ctx, tx, q, factEpisode, fact, kind != "", kind, state, vectors, &entities); err != nil {
			return fmt.Errorf("insert extracted fact: %w", err)
		}
	}
	return entities.recordCooccurrences(ctx, q, payload.TenantID, payload.Scope)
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
			if (turn.Role == "user" || turn.Role == "") && eligibleTurn(turn) && strings.Contains(turn.CleanContent, fact.Sentence) {
				out = append(out, groundFact(fact, turn.CreatedAt.Time))
				break
			}
		}
	}
	return out
}

var _ Extractor = RuleBasedExtractor{}
var _ Extractor = (*LLMExtractor)(nil)
