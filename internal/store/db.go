package store

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pgvector/pgvector-go"
	pgxvec "github.com/pgvector/pgvector-go/pgx"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

// NewPool creates a PostgreSQL 18 connection pool with pgvector halfvec codec registration.
func NewPool(ctx context.Context, dbURL string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(dbURL)
	if err != nil {
		return nil, fmt.Errorf("parse database url: %w", err)
	}
	if cfg.MaxConns == 0 {
		cfg.MaxConns = 16
	}
	cfg.MinConns = 1
	cfg.HealthCheckPeriod = 30 * time.Second
	cfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		return pgxvec.RegisterTypes(ctx, conn)
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("create pgx pool: %w", err)
	}
	return pool, nil
}

// WithTx executes fn inside a read-write transaction and rolls back on error or panic.
func WithTx(ctx context.Context, pool *pgxpool.Pool, fn func(tx pgx.Tx, q *sqlcgen.Queries) error) error {
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() {
		if r := recover(); r != nil {
			_ = tx.Rollback(ctx)
			panic(r)
		}
	}()
	if err := fn(tx, sqlcgen.New(tx)); err != nil {
		_ = tx.Rollback(ctx)
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit tx: %w", err)
	}
	return nil
}

// WithReadOnlyIterativeScanTx executes fn in a read-only transaction with pgvector iterative scan enabled.
func WithReadOnlyIterativeScanTx(ctx context.Context, pool *pgxpool.Pool, fn func(q *sqlcgen.Queries) error) error {
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return fmt.Errorf("begin readonly tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, "SET LOCAL hnsw.iterative_scan = relaxed_order; SET LOCAL hnsw.max_scan_tuples = 20000; SET LOCAL plan_cache_mode = force_custom_plan;"); err != nil {
		return fmt.Errorf("set hnsw iterative_scan: %w", err)
	}
	if err := fn(sqlcgen.New(tx)); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit readonly tx: %w", err)
	}
	return nil
}

// ReplaceExclusiveEdgeParams specifies arguments for non-destructive bitemporal edge replacement.
type ReplaceExclusiveEdgeParams struct {
	TenantID          string
	ScopeDomain       string
	SrcEntityID       uuid.UUID
	Predicate         string
	DstEntityID       uuid.UUID
	HasDstEntity      bool
	LiteralValue      string
	FactSentence      string
	EffectiveAt       time.Time
	StanceDelta       string
	SourceSessionID   string
	SourceTurnIDs     []uuid.UUID
	SourceTrustTier   sqlcgen.SourceTrustTierEnum
	TrustState        sqlcgen.TrustStateEnum
	DisclosureChannel sqlcgen.DisclosureChannelEnum
	MentionPolicy     sqlcgen.MentionPolicyEnum
	Confidence        float32
	EmbeddingModel    string
	EmbeddingDim      int16
	Embedding         *pgvector.HalfVector
}

// ReplaceExclusiveEdgeTx truncates overlapping active exclusive edges at EffectiveAt,
// inserts the new [EffectiveAt, NULL) edge, and links superseded_by_edge_id atomically.
func ReplaceExclusiveEdgeTx(ctx context.Context, pool *pgxpool.Pool, p ReplaceExclusiveEdgeParams) (uuid.UUID, error) {
	if p.EffectiveAt.IsZero() {
		p.EffectiveAt = time.Now().UTC()
	}
	if p.SourceTurnIDs == nil {
		p.SourceTurnIDs = []uuid.UUID{}
	}
	if p.EmbeddingModel == "" {
		p.EmbeddingModel = "bge-m3"
	}
	if p.EmbeddingDim == 0 {
		p.EmbeddingDim = 1024
	}

	var newEdgeID uuid.UUID
	err := WithTx(ctx, pool, func(_ pgx.Tx, q *sqlcgen.Queries) error {
		existing, err := q.FindActiveExclusiveEdges(ctx, sqlcgen.FindActiveExclusiveEdgesParams{
			TenantID:     p.TenantID,
			ScopeDomain:  p.ScopeDomain,
			SrcEntityID:  p.SrcEntityID,
			Predicate:    p.Predicate,
			NewValidFrom: pgtype.Timestamptz{Time: p.EffectiveAt, Valid: true},
			NewValidTo:   pgtype.Timestamptz{Valid: false},
		})
		if err != nil {
			return fmt.Errorf("find overlapping exclusive edges: %w", err)
		}

		for _, oldEdge := range existing {
			if oldEdge.ValidPeriod.Valid && oldEdge.ValidPeriod.Lower.Valid && oldEdge.ValidPeriod.Lower.Time.Before(p.EffectiveAt) {
				if err := q.TruncateEdgeValidPeriod(ctx, sqlcgen.TruncateEdgeValidPeriodParams{
					TenantID: p.TenantID,
					EdgeID:   oldEdge.EdgeID,
					EndTs:    pgtype.Timestamptz{Time: p.EffectiveAt, Valid: true},
				}); err != nil {
					return fmt.Errorf("truncate old edge %s: %w", oldEdge.EdgeID, err)
				}
			} else {
				if err := q.CloseEdgeSystemPeriod(ctx, sqlcgen.CloseEdgeSystemPeriodParams{
					TenantID: p.TenantID,
					EdgeID:   oldEdge.EdgeID,
				}); err != nil {
					return fmt.Errorf("close old edge system_period %s: %w", oldEdge.EdgeID, err)
				}
			}
		}

		var dstUUID pgtype.UUID
		if p.HasDstEntity {
			dstUUID = pgtype.UUID{Bytes: p.DstEntityID, Valid: true}
		}
		var lit pgtype.Text
		if p.LiteralValue != "" {
			lit = pgtype.Text{String: p.LiteralValue, Valid: true}
		}
		var stance pgtype.Text
		if p.StanceDelta != "" {
			stance = pgtype.Text{String: p.StanceDelta, Valid: true}
		}

		newEdgeID, err = q.InsertKGEdge(ctx, sqlcgen.InsertKGEdgeParams{
			TenantID:          p.TenantID,
			ScopeDomain:       p.ScopeDomain,
			SrcEntityID:       p.SrcEntityID,
			Predicate:         p.Predicate,
			DstEntityID:       dstUUID,
			LiteralValue:      lit,
			FactSentence:      p.FactSentence,
			IsExclusive:       true,
			ValidFrom:         pgtype.Timestamptz{Time: p.EffectiveAt, Valid: true},
			ValidTo:           pgtype.Timestamptz{Valid: false},
			StanceDelta:       stance,
			SourceSessionID:   p.SourceSessionID,
			SourceTurnIds:     p.SourceTurnIDs,
			SourceTrustTier:   p.SourceTrustTier,
			TrustState:        p.TrustState,
			DisclosureChannel: p.DisclosureChannel,
			MentionPolicy:     p.MentionPolicy,
			Confidence:        p.Confidence,
			ConflictFlag:      false,
			EmbeddingModel:    p.EmbeddingModel,
			EmbeddingDim:      p.EmbeddingDim,
			Embedding:         p.Embedding,
		})
		if err != nil {
			return fmt.Errorf("insert replacement edge: %w", err)
		}

		for _, oldEdge := range existing {
			if err := q.SetEdgeSupersededBy(ctx, sqlcgen.SetEdgeSupersededByParams{
				TenantID:           p.TenantID,
				EdgeID:             oldEdge.EdgeID,
				SupersededByEdgeID: pgtype.UUID{Bytes: newEdgeID, Valid: true},
			}); err != nil {
				return fmt.Errorf("link superseded_by on %s: %w", oldEdge.EdgeID, err)
			}
		}
		return nil
	})
	if err != nil {
		return uuid.Nil, err
	}
	return newEdgeID, nil
}

// CleanupTenantForTest deletes all rows belonging to an isolated test tenant in FK-safe order.
// It refuses to run against the default tenant or empty tenant IDs.
func CleanupTenantForTest(ctx context.Context, pool *pgxpool.Pool, tenantID string) error {
	if tenantID == "" || tenantID == "default" || !strings.HasPrefix(tenantID, "test_") {
		return fmt.Errorf("refusing to cleanup non-test tenant %q", tenantID)
	}
	stmts := []string{
		`DELETE FROM library_items WHERE tenant_id = $1`,
		`DELETE FROM library_blobs WHERE tenant_id = $1`,
		`DELETE FROM practice_trials WHERE tenant_id = $1`,
		`DELETE FROM practice_settings WHERE tenant_id = $1`,
		`DELETE FROM memory_links WHERE tenant_id = $1`,
		`DELETE FROM experience_events WHERE tenant_id = $1`,
		`DELETE FROM kb_code_aliases WHERE tenant_id = $1`,
		`DELETE FROM kb_write_proposals WHERE tenant_id = $1`,
		`DELETE FROM kb_record_entries WHERE tenant_id = $1`,
		`DELETE FROM kb_record_links WHERE tenant_id = $1`,
		`DELETE FROM kb_record_versions WHERE tenant_id = $1`,
		`DELETE FROM kb_records WHERE tenant_id = $1`,
		`DELETE FROM kb_categories WHERE tenant_id = $1`,
		`DELETE FROM retrieval_audit_logs WHERE tenant_id = $1`,
		`DELETE FROM memory_edit_proposals WHERE tenant_id = $1`,
		`DELETE FROM dream_proposals WHERE dream_run_id IN (SELECT dream_run_id FROM dream_runs WHERE tenant_id = $1)`,
		`DELETE FROM dream_tasks WHERE tenant_id = $1`,
		`DELETE FROM dream_runs WHERE tenant_id = $1`,
		`DELETE FROM memory_jobs WHERE tenant_id = $1`,
		`DELETE FROM forgotten_sessions WHERE tenant_id = $1`,
		`DELETE FROM memory_tombstones WHERE tenant_id = $1`,
		`UPDATE experience_rules SET superseded_by_id = NULL WHERE tenant_id = $1`,
		`DELETE FROM experience_rules WHERE tenant_id = $1`,
		`DELETE FROM mental_models WHERE tenant_id = $1`,
		`UPDATE kg_edges SET superseded_by_edge_id = NULL WHERE tenant_id = $1`,
		`DELETE FROM kg_edges WHERE tenant_id = $1`,
		`DELETE FROM kg_entity_cooccurrences WHERE tenant_id = $1`,
		`DELETE FROM kg_entity_aliases WHERE tenant_id = $1`,
		`DELETE FROM kg_entities WHERE tenant_id = $1`,
		`DELETE FROM memory_episodes WHERE tenant_id = $1`,
		`DELETE FROM conversation_turns WHERE tenant_id = $1`,
		`DELETE FROM style_anchors WHERE tenant_id = $1`,
		`DELETE FROM persona_revisions WHERE tenant_id = $1`,
	}
	return WithTx(ctx, pool, func(tx pgx.Tx, _ *sqlcgen.Queries) error {
		for _, stmt := range stmts {
			if _, err := tx.Exec(ctx, stmt, tenantID); err != nil {
				return fmt.Errorf("cleanup statement %q: %w", stmt, err)
			}
		}
		return nil
	})
}
