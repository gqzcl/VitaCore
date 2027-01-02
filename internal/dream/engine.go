// Package dream stages offline memory consolidation for human review.
package dream

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vitacore/vitacore/internal/config"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/memory"
	"github.com/vitacore/vitacore/internal/store"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

var errDreamDBUnavailable = errors.New("dream database is unavailable")

type Engine struct {
	nightlyOnly    bool
	dailyTasks     bool
	personalTasks  bool
	pool           *pgxpool.Pool
	tenantID       string
	now            func() time.Time
	gate           promotionGate
	llmMu          sync.RWMutex
	llmLoader      LLMConfigLoader
	embeddingMu    sync.RWMutex
	embedder       core.VectorEmbedder
	embeddingModel string
}

var (
	_ core.DreamEngine  = (*Engine)(nil)
	_ core.DreamService = (*Engine)(nil)
)

func NewEngine(pool *pgxpool.Pool, cfg config.Config) *Engine {
	engine := &Engine{pool: pool, now: time.Now, gate: promotionGate{0.78, 3, 3, 2}}
	engine.nightlyOnly = strings.TrimSpace(cfg.DreamCron) != ""
	engine.dailyTasks = cfg.DailyDreamTasks
	engine.personalTasks = cfg.PersonalDreamTasks
	engine.tenantID = tenantOrDefault(cfg.TenantID, core.DefaultTenantID)
	engine.embeddingModel = cfg.EmbeddingModel
	if engine.embeddingModel == "" {
		engine.embeddingModel = "bge-m3"
	}
	return engine
}

// SetEmbedder configures rule vectors. An empty model name keeps the current space.
func (e *Engine) SetEmbedder(embedder core.VectorEmbedder, modelName string) {
	e.embeddingMu.Lock()
	defer e.embeddingMu.Unlock()
	e.embedder = embedder
	if modelName != "" {
		e.embeddingModel = modelName
	}
}

func tenantOrDefault(tenantID, fallback string) string {
	if tenantID == "" {
		return fallback
	}
	return tenantID
}

type window struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
}

func (w window) valid() bool {
	return !w.From.IsZero() && !w.To.IsZero() && w.From.Before(w.To)
}

func timestamp(t time.Time) pgtype.Timestamptz {
	return pgtype.Timestamptz{Time: t, Valid: true}
}

func optionalText(s string) pgtype.Text {
	return pgtype.Text{String: s, Valid: s != ""}
}

func (e *Engine) RunDry(ctx context.Context, tenantID string, from, to time.Time) (string, error) {
	if e == nil || e.pool == nil {
		return "", errDreamDBUnavailable
	}
	return e.runDry(ctx, tenantOrDefault(tenantID, e.tenantID), window{from, to}, false)
}

func (e *Engine) runDry(ctx context.Context, tenant string, w window, queued bool) (string, error) {
	if e == nil || e.pool == nil {
		return "", errDreamDBUnavailable
	}
	if !w.valid() {
		return "", fmt.Errorf("dream window requires from < to and both timestamps")
	}

	// Prepare LLM-synthesized mental model drafts OUTSIDE the write transaction so
	// HTTP calls never hold database write locks.
	synthesized, err := e.prepareLLMSynthesis(ctx, tenant, w)
	if err != nil {
		return "", err
	}

	var runID uuid.UUID
	var summary diarySummary
	err = store.WithTx(ctx, e.pool, func(tx pgx.Tx, q *sqlcgen.Queries) error {
		if !queued {
			if _, err := tx.Exec(ctx, "SET TRANSACTION ISOLATION LEVEL REPEATABLE READ"); err != nil {
				return err
			}
		}
		if queued {
			// Serialize retries for one queued window and keep completion atomic with staging.
			key := tenant + "/" + windowKey(w)
			if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, key); err != nil {
				return err
			}
			err := tx.QueryRow(ctx, `SELECT dream_run_id FROM dream_runs
				WHERE tenant_id = $1 AND watermark_from = $2 AND watermark_to = $3
				AND status IN ('staged', 'applied', 'partial_applied') ORDER BY started_at DESC LIMIT 1`, tenant, w.From, w.To).Scan(&runID)
			if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		}
		if _, err := tx.Exec(ctx, "SET LOCAL TIME ZONE 'UTC'"); err != nil {
			return err
		}
		run, err := q.CreateDreamRun(ctx, sqlcgen.CreateDreamRunParams{
			TenantID: tenant, WatermarkFrom: timestamp(w.From), WatermarkTo: timestamp(w.To),
		})
		if err != nil {
			return err
		}
		runID = run.DreamRunID
		return e.stage(ctx, tx, q, run, synthesized, &summary)
	})
	if err != nil {
		return "", fmt.Errorf("stage dream: %w", err)
	}
	e.polishDiary(ctx, tenant, runID, summary)
	return runID.String(), nil
}

func (e *Engine) Inspect(ctx context.Context, tenantID, dreamRunID string) (core.DreamInspectResult, error) {
	if e == nil || e.pool == nil {
		return core.DreamInspectResult{}, errDreamDBUnavailable
	}
	return e.InspectWithOptions(ctx, tenantID, dreamRunID, true)
}

func (e *Engine) InspectWithOptions(ctx context.Context, tenantID, dreamRunID string, includeHumanDiary bool) (core.DreamInspectResult, error) {
	if e == nil || e.pool == nil {
		return core.DreamInspectResult{}, errDreamDBUnavailable
	}
	return e.inspect(ctx, tenantOrDefault(tenantID, e.tenantID), dreamRunID, false, includeHumanDiary)
}

func (e *Engine) LatestDiary(ctx context.Context, tenantID string) (core.DreamInspectResult, error) {
	if e == nil || e.pool == nil {
		return core.DreamInspectResult{}, errDreamDBUnavailable
	}
	return e.inspect(ctx, tenantOrDefault(tenantID, e.tenantID), "", true, true)
}

func (e *Engine) inspect(ctx context.Context, tenant, id string, latestDiary, includeHumanDiary bool) (core.DreamInspectResult, error) {
	if e == nil || e.pool == nil {
		return core.DreamInspectResult{}, errDreamDBUnavailable
	}
	var result core.DreamInspectResult
	tx, err := e.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return result, err
	}
	defer tx.Rollback(ctx)
	q := sqlcgen.New(tx)

	var run sqlcgen.DreamRun
	switch {
	case latestDiary:
		var latest sqlcgen.GetLatestDreamDiaryRow
		latest, err = q.GetLatestDreamDiary(ctx, tenant)
		if err == nil {
			run, err = q.GetDreamRunByID(ctx, sqlcgen.GetDreamRunByIDParams{TenantID: tenant, DreamRunID: latest.DreamRunID})
		}
	case id == "":
		run, err = q.GetLatestDreamRun(ctx, tenant)
	default:
		var runID uuid.UUID
		runID, err = uuid.Parse(id)
		if err == nil {
			run, err = q.GetDreamRunByID(ctx, sqlcgen.GetDreamRunByIDParams{TenantID: tenant, DreamRunID: runID})
		}
	}
	if err != nil {
		return result, fmt.Errorf("inspect dream: %w", err)
	}
	proposals, err := q.ListDreamProposalsByRun(ctx, run.DreamRunID)
	if err != nil {
		return result, err
	}
	result = core.DreamInspectResult{
		Run: core.DreamRunSummary{
			DreamRunID: run.DreamRunID.String(), TenantID: run.TenantID, Status: run.Status,
			WatermarkFrom: run.WatermarkFrom.Time, WatermarkTo: run.WatermarkTo.Time, StartedAt: run.StartedAt.Time,
		},
		UnifiedDiffMD: run.UnifiedDiffMd.String,
	}
	if includeHumanDiary {
		result.NarrativeDiary = run.NarrativeDiary.String
	}
	if run.DecidedAt.Valid {
		result.Run.DecidedAt = &run.DecidedAt.Time
	}
	result.Proposals, err = proposalViews(proposals)
	if err != nil {
		return core.DreamInspectResult{}, err
	}
	return result, tx.Commit(ctx)
}

func proposalViews(proposals []sqlcgen.DreamProposal) ([]core.DreamProposalView, error) {
	views := make([]core.DreamProposalView, 0, len(proposals))
	for _, p := range proposals {
		view := core.DreamProposalView{
			SourceMasks: memory.SourceMasks(p.EvidenceSessionIds),
			ProposalID:  p.ProposalID.String(), Phase: p.Phase, ActionType: p.ActionType, RiskLevel: p.RiskLevel,
			TargetTable: p.TargetTable, BeforeState: p.BeforeState, AfterState: p.AfterState, Decision: p.Decision,
		}
		if p.TargetID.Valid {
			view.TargetID = uuid.UUID(p.TargetID.Bytes).String()
		}
		if err := json.Unmarshal(p.EvidenceQuotes, &view.EvidenceQuotes); err != nil {
			return nil, err
		}
		views = append(views, view)
	}
	return views, nil
}

func windowKey(w window) string {
	return fmt.Sprintf("dream_run:%x", sha256.Sum256([]byte(w.From.UTC().Format(time.RFC3339Nano)+"/"+w.To.UTC().Format(time.RFC3339Nano))))
}

func (e *Engine) TriggerAsync(ctx context.Context, req core.DreamTriggerRequest) (core.DreamTriggerResult, error) {
	if e == nil || e.pool == nil {
		return core.DreamTriggerResult{}, errDreamDBUnavailable
	}
	tenant := tenantOrDefault(req.TenantID, e.tenantID)
	to := e.now().UTC()
	if req.To != nil {
		to = req.To.UTC()
	}
	from := to.Add(-24 * time.Hour)
	if req.From != nil {
		from = req.From.UTC()
	}
	w := window{from.Truncate(time.Microsecond), to.Truncate(time.Microsecond)}
	if !w.valid() {
		return core.DreamTriggerResult{}, fmt.Errorf("invalid dream job window")
	}
	payload, err := json.Marshal(w)
	if err != nil {
		return core.DreamTriggerResult{}, err
	}

	key := windowKey(w)
	var jobID uuid.UUID
	err = store.WithTx(ctx, e.pool, func(tx pgx.Tx, q *sqlcgen.Queries) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, tenant+"/"+key); err != nil {
			return err
		}
		var priorRun uuid.UUID
		var runStatus string
		err := tx.QueryRow(ctx, `SELECT dream_run_id, status
			FROM dream_runs WHERE tenant_id = $1 AND watermark_from = $2 AND watermark_to = $3
			ORDER BY started_at DESC, dream_run_id DESC LIMIT 1`, tenant, w.From, w.To).Scan(&priorRun, &runStatus)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		retryPrefix := key + ":"
		if runStatus == "discarded" || runStatus == "rolled_back" {
			key += ":reset:" + priorRun.String()
			retryPrefix = key + ":retry:"
		}

		var priorKey string
		var status sqlcgen.JobStatusEnum
		err = tx.QueryRow(ctx, `SELECT job_id, idempotency_key, status FROM memory_jobs
			WHERE tenant_id = $1 AND job_type = 'dream_run'
			AND (idempotency_key = $2 OR starts_with(idempotency_key, $3))
			ORDER BY job_id DESC LIMIT 1`, tenant, key, retryPrefix).Scan(&jobID, &priorKey, &status)
		if err == nil {
			if status != sqlcgen.JobStatusEnumCompleted && status != sqlcgen.JobStatusEnumDeadLetter {
				key = priorKey
				return nil
			}
			key += ":retry:" + uuid.NewString()
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		jobID, err = q.EnqueueMemoryJob(ctx, sqlcgen.EnqueueMemoryJobParams{
			TenantID: tenant, JobType: "dream_run", IdempotencyKey: key,
			Payload: payload, Priority: 50,
		})
		if err != nil {
			return err
		}
		return q.NotifyMemoryJobsWakeup(ctx, tenant)
	})
	if err != nil {
		return core.DreamTriggerResult{}, fmt.Errorf("enqueue dream: %w", err)
	}
	return core.DreamTriggerResult{JobID: jobID.String(), IdempotencyKey: key, From: w.From, To: w.To}, nil
}

func (e *Engine) RunDreamJob(ctx context.Context, tenantID string, payload json.RawMessage) error {
	if e == nil || e.pool == nil {
		return errDreamDBUnavailable
	}
	var w window
	if err := json.Unmarshal(payload, &w); err != nil {
		return fmt.Errorf("decode dream job: %w", err)
	}
	_, err := e.runDry(ctx, tenantOrDefault(tenantID, e.tenantID), w, true)
	return err
}

// ListPending uses the UUIDv7 run key so deciding earlier pages cannot shift the next page.
func (e *Engine) ListPending(ctx context.Context, tenantID, after string, limit int) (core.PendingDreams, error) {
	if e == nil || e.pool == nil {
		return core.PendingDreams{}, errDreamDBUnavailable
	}
	if limit == 0 {
		limit = 20
	}
	if limit < 1 || limit > 100 {
		return core.PendingDreams{}, errors.New("limit must be 1..100")
	}
	var cursor uuid.UUID
	if after != "" {
		var err error
		cursor, err = uuid.Parse(after)
		if err != nil {
			return core.PendingDreams{}, errors.New("invalid after_run_id")
		}
	}
	rows, err := e.pool.Query(ctx, `SELECT r.dream_run_id::text, r.started_at,
 (SELECT count(*) FROM dream_proposals p WHERE p.dream_run_id=r.dream_run_id AND p.decision='pending')
 FROM dream_runs r WHERE r.tenant_id=$1 AND r.status='staged' AND r.dream_run_id>$2
 ORDER BY r.dream_run_id LIMIT $3`, tenantOrDefault(tenantID, e.tenantID), cursor, limit+1)
	if err != nil {
		return core.PendingDreams{}, err
	}
	defer rows.Close()
	out := core.PendingDreams{Runs: []core.PendingDream{}}
	for rows.Next() {
		if len(out.Runs) == limit {
			out.Next = out.Runs[limit-1].DreamRunID
			break
		}
		var run core.PendingDream
		if err := rows.Scan(&run.DreamRunID, &run.StartedAt, &run.PendingCount); err != nil {
			return core.PendingDreams{}, err
		}
		out.Runs = append(out.Runs, run)
	}
	return out, rows.Err()
}
