// Package dream stages offline memory consolidation for human review.
package dream

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vitacore/vitacore/internal/config"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/store"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

type Engine struct {
	pool     *pgxpool.Pool
	tenantID string
	now      func() time.Time
	gate     promotionGate
}

var (
	_ core.DreamEngine  = (*Engine)(nil)
	_ core.DreamService = (*Engine)(nil)
)

func NewEngine(pool *pgxpool.Pool, cfg config.Config) *Engine {
	engine := &Engine{pool: pool, now: time.Now, gate: promotionGate{0.78, 3, 3, 2}}
	engine.tenantID = tenantOrDefault(cfg.TenantID, core.DefaultTenantID)
	return engine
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
	return e.runDry(ctx, tenantOrDefault(tenantID, e.tenantID), window{from, to}, false)
}

func (e *Engine) runDry(ctx context.Context, tenant string, w window, queued bool) (string, error) {
	if !w.valid() {
		return "", fmt.Errorf("dream window requires from < to and both timestamps")
	}

	var runID uuid.UUID
	err := store.WithTx(ctx, e.pool, func(tx pgx.Tx, q *sqlcgen.Queries) error {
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
				AND status <> 'running' ORDER BY started_at DESC LIMIT 1`, tenant, w.From, w.To).Scan(&runID)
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
		return e.stage(ctx, tx, q, run)
	})
	if err != nil {
		return "", fmt.Errorf("stage dream: %w", err)
	}
	return runID.String(), nil
}

func (e *Engine) Inspect(ctx context.Context, tenantID, dreamRunID string) (core.DreamInspectResult, error) {
	return e.inspect(ctx, tenantOrDefault(tenantID, e.tenantID), dreamRunID, false)
}

func (e *Engine) LatestDiary(ctx context.Context, tenantID string) (core.DreamInspectResult, error) {
	return e.inspect(ctx, tenantOrDefault(tenantID, e.tenantID), "", true)
}

func (e *Engine) inspect(ctx context.Context, tenant, id string, diary bool) (core.DreamInspectResult, error) {
	var result core.DreamInspectResult
	tx, err := e.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return result, err
	}
	defer tx.Rollback(ctx)
	q := sqlcgen.New(tx)

	var run sqlcgen.DreamRun
	switch {
	case diary:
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
		NarrativeDiary: run.NarrativeDiary.String, UnifiedDiffMD: run.UnifiedDiffMd.String,
		Proposals: make([]core.DreamProposalView, 0, len(proposals)),
	}
	if run.DecidedAt.Valid {
		result.Run.DecidedAt = &run.DecidedAt.Time
	}
	for _, p := range proposals {
		view := core.DreamProposalView{
			ProposalID: p.ProposalID.String(), Phase: p.Phase, ActionType: p.ActionType, RiskLevel: p.RiskLevel,
			TargetTable: p.TargetTable, BeforeState: p.BeforeState, AfterState: p.AfterState, Decision: p.Decision,
		}
		if p.TargetID.Valid {
			view.TargetID = uuid.UUID(p.TargetID.Bytes).String()
		}
		if err := json.Unmarshal(p.EvidenceQuotes, &view.EvidenceQuotes); err != nil {
			return core.DreamInspectResult{}, err
		}
		result.Proposals = append(result.Proposals, view)
	}
	return result, tx.Commit(ctx)
}

func windowKey(w window) string {
	return fmt.Sprintf("dream_run:%x", sha256.Sum256([]byte(w.From.UTC().Format(time.RFC3339Nano)+"/"+w.To.UTC().Format(time.RFC3339Nano))))
}

func (e *Engine) TriggerAsync(ctx context.Context, req core.DreamTriggerRequest) (core.DreamTriggerResult, error) {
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
		jobID, err = q.EnqueueMemoryJob(ctx, sqlcgen.EnqueueMemoryJobParams{
			TenantID: tenant, JobType: "dream_run", IdempotencyKey: key,
			Payload: payload, Priority: 50,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return tx.QueryRow(ctx, `SELECT job_id FROM memory_jobs
				WHERE tenant_id = $1 AND idempotency_key = $2 AND job_type = 'dream_run'`, tenant, key).Scan(&jobID)
		}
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
	var w window
	if err := json.Unmarshal(payload, &w); err != nil {
		return fmt.Errorf("decode dream job: %w", err)
	}
	_, err := e.runDry(ctx, tenantOrDefault(tenantID, e.tenantID), w, true)
	return err
}
