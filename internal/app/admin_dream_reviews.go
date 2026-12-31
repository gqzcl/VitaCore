package app

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vitacore/vitacore/internal/dream"
)

type reviewTarget struct {
	ID        uuid.UUID `json:"id"`
	StartedAt time.Time `json:"started_at"`
}

type reviewResult struct {
	reviewTarget
	dream.ReviewCounts
	Issue string `json:"issue,omitempty"`
}

type reviewReport struct {
	Running   bool `json:"running"`
	Total     int  `json:"total"`
	Completed int  `json:"completed"`
	Skipped   int  `json:"skipped"`
	dream.ReviewCounts
	Results   []reviewResult `json:"results"`
	StartedAt time.Time      `json:"started_at"`
}

// One tenant per gateway. Keep only the latest progress, never prompts or
// model replies. The canonical decisions live in the existing dream tables.
type codexReviewQueue struct {
	mu     sync.Mutex
	report reviewReport
	cancel context.CancelFunc
	done   chan struct{}
	closed bool
}

func (q *codexReviewQueue) stop() {
	q.mu.Lock()
	q.closed = true
	if q.cancel != nil {
		q.cancel()
	}
	done := q.done
	q.mu.Unlock()
	if done != nil {
		<-done
	}
}

const reviewPageSize = 6

func (q *codexReviewQueue) snapshot(page int) reviewReport {
	q.mu.Lock()
	defer q.mu.Unlock()
	report := q.report
	start := min((page-1)*reviewPageSize, len(report.Results))
	// Finished entries are immutable.
	report.Results = report.Results[start:min(start+reviewPageSize, len(report.Results))]
	return report
}

func (a *App) adminReviewAll(w http.ResponseWriter, r *http.Request) {
	if a.Cfg.AdminAPIKey == "" || a.Dream == nil || a.Pool == nil {
		writeAdminError(w, 403, "批量审核需要管理员权限与数据库")
		return
	}
	q := &a.dreamReviews
	switch r.Method {
	case http.MethodGet:
		page := 1
		if r.URL.Query().Has("page") {
			page, _ = strconv.Atoi(r.URL.Query().Get("page"))
		}
		if page < 1 || page > 1000000 {
			writeAdminError(w, 400, "请检查页码")
			return
		}
		writeAdminJSON(w, 200, q.snapshot(page))
	case http.MethodPost:
		var req struct {
			Reviewer string `json:"reviewer"`
		}
		if decodeAdminJSON(w, r, &req) != nil || req.Reviewer != "codex" {
			writeAdminError(w, 400, "请选择 Codex 审核")
			return
		}
		if err := a.startReviews(r.Context()); err != nil {
			writeAdminError(w, 503, "无法读取待审核梦境")
			return
		}
		writeAdminJSON(w, http.StatusAccepted, q.snapshot(1))
	default:
		w.Header().Set("Allow", "GET, POST")
		writeAdminError(w, 405, "请选择查询或启动审核")
	}
}

func (a *App) startReviews(parent context.Context) error {
	q := &a.dreamReviews
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return context.Canceled
	}
	if q.report.Running {
		return nil
	}
	// A single statement freezes the scope of the click, independently of
	// the browser's search, page number, or new dreams staged later.
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	tenant := a.Cfg.TenantID
	rows, err := a.Pool.Query(ctx, `SELECT dream_run_id,started_at FROM dream_runs
 WHERE tenant_id=$1 AND status='staged' ORDER BY started_at,dream_run_id`, tenant)
	if err != nil {
		return err
	}
	runs, err := pgx.CollectRows(rows, pgx.RowToStructByPos[reviewTarget])
	if err != nil {
		return err
	}
	q.report = reviewReport{Running: len(runs) > 0, Total: len(runs), StartedAt: time.Now().UTC(), Results: make([]reviewResult, 0, len(runs))}
	if len(runs) == 0 {
		return nil
	}
	// The browser can leave without interrupting an authorized review.
	background, stop := context.WithCancel(context.Background())
	q.cancel = stop
	q.done = make(chan struct{})
	go func() {
		defer stop()
		defer func() {
			q.mu.Lock()
			q.report.Running = false
			close(q.done)
			q.mu.Unlock()
		}()
		for _, target := range runs {
			if background.Err() != nil {
				return
			}
			runCtx, finish := context.WithTimeout(background, 30*time.Minute)
			counts, err := a.Dream.DecideWithCodex(runCtx, tenant, target.ID)
			finish()
			result := reviewResult{reviewTarget: target, ReviewCounts: counts}
			switch {
			case errors.Is(err, dream.ErrCodexReview):
				result.Issue = "Codex 未完成审核，请检查登录或连接后重试"
			case errors.Is(err, dream.ErrReviewChanged):
				result.Issue = "批次已变化，未重复处理"
			case err != nil:
				result.Issue = "未能安全提交，请刷新后检查提案及依据"
			}
			q.mu.Lock()
			q.report.Completed++
			q.report.Accepted += counts.Accepted
			q.report.Rejected += counts.Rejected
			if err != nil {
				q.report.Skipped++
			}
			q.report.Results = append(q.report.Results, result)
			q.mu.Unlock()
		}
	}()
	return nil
}
