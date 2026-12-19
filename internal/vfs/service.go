package vfs

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/memory"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

const (
	vfsTimeout      = 2 * time.Second
	maxSessionTurns = 500
	maxRegexScan    = 1000
	maxGrepPerSess  = 3
)

var (
	errDBUnavailable = errors.New("vfs database is unavailable")
	qqOriginRe       = regexp.MustCompile(`^qq:([a-z][a-z0-9_-]{1,31}):(aurabot|hakimipara):mask:[0-9a-f]{64}:[0-9a-f]{64}$`)
	dailyFileRe      = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2})\.md$`)
)

// Service exposes a strictly read-only virtual Markdown filesystem over PG18.
type Service struct {
	pool     *pgxpool.Pool
	kb       core.KnowledgeBaseService
	tenantID string
	defense  memory.Defense
}

var _ core.ExplorerService = (*Service)(nil)

// NewService constructs a read-only virtual filesystem backed by PostgreSQL 18.
func NewService(pool *pgxpool.Pool, kb core.KnowledgeBaseService, tenantID string) *Service {
	return &Service{
		pool:     pool,
		kb:       kb,
		tenantID: tenantID,
	}
}

func (s *Service) tenant(requested string) string {
	if t := strings.TrimSpace(requested); t != "" {
		return t
	}
	if t := strings.TrimSpace(s.tenantID); t != "" {
		return t
	}
	return core.DefaultTenantID
}

func (s *Service) withReadTx(ctx context.Context, fn func(ctx context.Context, tx pgx.Tx, q *sqlcgen.Queries) error) error {
	if s.pool == nil {
		return errDBUnavailable
	}
	txCtx, cancel := context.WithTimeout(ctx, vfsTimeout)
	defer cancel()
	tx, err := s.pool.BeginTx(txCtx, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(txCtx) }()
	if err := fn(txCtx, tx, sqlcgen.New(tx)); err != nil {
		return err
	}
	return tx.Commit(txCtx)
}

func localOffsetSeconds() int {
	_, offset := time.Now().In(time.Local).Zone()
	return offset
}

func formatQQPrefix(sessionID string) string {
	if m := qqOriginRe.FindStringSubmatch(sessionID); m != nil {
		return "〔QQ 私聊 · " + m[1] + " / " + m[2] + "〕"
	}
	return ""
}

func readParticipants(ctx context.Context, q *sqlcgen.Queries, tenant string) memory.Participants {
	p, err := memory.ReadParticipants(ctx, q, tenant)
	if err != nil {
		return memory.Participants{Owner: "用户", Agent: "助手"}
	}
	return p
}

// isKnownDirectory reports whether a normalized path names a fixed directory
// (independent of whether it currently has visible entries).
func isKnownFixedDir(p string) bool {
	switch p {
	case "/", "/kb", "/models", "/memories", "/sessions",
		"/memories/daily", "/memories/lessons", "/memories/impressions",
		"/memories/facts", "/memories/graveyard":
		return true
	default:
		return false
	}
}

func hasMDFileSuffix(seg string) bool {
	return strings.HasSuffix(seg, ".md") && len(seg) > 3
}

func timePtr(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	c := t.In(time.Local)
	return &c
}
