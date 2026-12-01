package store_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/vitacore/vitacore/internal/store"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

func testDBURL() string {
	if v := os.Getenv("DATABASE_URL"); v != "" {
		return v
	}
	user := getenvDefault("POSTGRES_USER", "pavo_app")
	pass := getenvDefault("POSTGRES_PASSWORD", "change_me_strong_password")
	port := getenvDefault("POSTGRES_PORT", "5432")
	db := getenvDefault("POSTGRES_DB", "vitacore")
	return "postgres://" + user + ":" + pass + "@127.0.0.1:" + port + "/" + db + "?sslmode=disable"
}

func getenvDefault(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func TestBitemporalExclusiveEdgesAndTimeTravel(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	pool, err := store.NewPool(ctx, testDBURL())
	if err != nil {
		t.Fatalf("NewPool failed: %v", err)
	}
	t.Cleanup(pool.Close)

	if err := pool.Ping(ctx); err != nil {
		t.Fatalf("PG18 ping failed: %v", err)
	}

	tenantID := "test_bitemporal_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanCancel()
		if err := store.CleanupTenantForTest(cleanCtx, pool, tenantID); err != nil {
			t.Errorf("cleanup failed: %v", err)
		}
	})

	q := sqlcgen.New(pool)
	userEntityID, err := q.UpsertEntity(ctx, sqlcgen.UpsertEntityParams{
		TenantID:       tenantID,
		ScopeDomain:    "general",
		EntityType:     "person",
		CanonicalName:  "User",
		EmbeddingModel: "bge-m3",
		EmbeddingDim:   1024,
	})
	if err != nil {
		t.Fatalf("UpsertEntity failed: %v", err)
	}

	t0 := time.Date(2026, 1, 10, 0, 0, 0, 0, time.UTC)
	t1 := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	tQueryOld := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	tQueryNew := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)

	// 1. Insert verified exclusive lives_in = Shanghai starting at t0 with NULL upper bound.
	edge1ID, err := q.InsertKGEdge(ctx, sqlcgen.InsertKGEdgeParams{
		TenantID:          tenantID,
		ScopeDomain:       "general",
		SrcEntityID:       userEntityID,
		Predicate:         "lives_in",
		LiteralValue:      pgtype.Text{String: "Shanghai", Valid: true},
		FactSentence:      "User lives in Shanghai",
		IsExclusive:       true,
		ValidFrom:         pgtype.Timestamptz{Time: t0, Valid: true},
		ValidTo:           pgtype.Timestamptz{Valid: false},
		SourceSessionID:   "sess-1",
		SourceTurnIds:     []uuid.UUID{},
		SourceTrustTier:   sqlcgen.SourceTrustTierEnumUserExplicit,
		TrustState:        sqlcgen.TrustStateEnumVerified,
		DisclosureChannel: sqlcgen.DisclosureChannelEnumExplicit,
		MentionPolicy:     sqlcgen.MentionPolicyEnumImplicitOnly,
		Confidence:        0.95,
		EmbeddingModel:    "bge-m3",
		EmbeddingDim:      1024,
	})
	if err != nil {
		t.Fatalf("InsertKGEdge initial failed: %v", err)
	}

	// 2. Overlapping verified insert for same exclusive predicate MUST fail with PG excl constraint 23P01.
	_, overlapErr := q.InsertKGEdge(ctx, sqlcgen.InsertKGEdgeParams{
		TenantID:          tenantID,
		ScopeDomain:       "general",
		SrcEntityID:       userEntityID,
		Predicate:         "lives_in",
		LiteralValue:      pgtype.Text{String: "Tokyo", Valid: true},
		FactSentence:      "User lives in Tokyo",
		IsExclusive:       true,
		ValidFrom:         pgtype.Timestamptz{Time: t1, Valid: true},
		ValidTo:           pgtype.Timestamptz{Valid: false},
		SourceSessionID:   "sess-2",
		SourceTurnIds:     []uuid.UUID{},
		SourceTrustTier:   sqlcgen.SourceTrustTierEnumUserExplicit,
		TrustState:        sqlcgen.TrustStateEnumVerified,
		DisclosureChannel: sqlcgen.DisclosureChannelEnumExplicit,
		MentionPolicy:     sqlcgen.MentionPolicyEnumImplicitOnly,
		Confidence:        0.95,
		EmbeddingModel:    "bge-m3",
		EmbeddingDim:      1024,
	})
	if overlapErr == nil {
		t.Fatalf("expected exclusion constraint error for overlapping verified exclusive edge, got nil")
	}
	var pgErr *pgconn.PgError
	if !errors.As(overlapErr, &pgErr) || pgErr.Code != "23P01" || pgErr.ConstraintName != "excl_kg_edges_bitemporal_exclusive" {
		t.Fatalf("expected 23P01 excl_kg_edges_bitemporal_exclusive, got: %v", overlapErr)
	}

	// 3. Truncate old edge to t1 and insert [t1, NULL) replacement atomically.
	edge2ID, err := store.ReplaceExclusiveEdgeTx(ctx, pool, store.ReplaceExclusiveEdgeParams{
		TenantID:          tenantID,
		ScopeDomain:       "general",
		SrcEntityID:       userEntityID,
		Predicate:         "lives_in",
		LiteralValue:      "Tokyo",
		FactSentence:      "User lives in Tokyo",
		EffectiveAt:       t1,
		StanceDelta:       "relocated from Shanghai to Tokyo",
		SourceSessionID:   "sess-2",
		SourceTrustTier:   sqlcgen.SourceTrustTierEnumUserExplicit,
		TrustState:        sqlcgen.TrustStateEnumVerified,
		DisclosureChannel: sqlcgen.DisclosureChannelEnumExplicit,
		MentionPolicy:     sqlcgen.MentionPolicyEnumImplicitOnly,
		Confidence:        0.98,
	})
	if err != nil {
		t.Fatalf("ReplaceExclusiveEdgeTx failed: %v", err)
	}

	// 4. Time-travel query at t0..t1 (tQueryOld) returns Shanghai with superseded_by_edge_id = edge2ID.
	oldRows, err := q.QueryEdgesAsOf(ctx, sqlcgen.QueryEdgesAsOfParams{
		TenantID:    tenantID,
		ScopeDomain: "general",
		SrcEntityID: userEntityID,
		Predicate:   "lives_in",
		AsOfTs:      pgtype.Timestamptz{Time: tQueryOld, Valid: true},
	})
	if err != nil {
		t.Fatalf("QueryEdgesAsOf old failed: %v", err)
	}
	if len(oldRows) != 1 || oldRows[0].EdgeID != edge1ID || oldRows[0].LiteralValue.String != "Shanghai" {
		t.Fatalf("unexpected old time-travel result: %+v", oldRows)
	}
	if oldRows[0].ValidUpperInf {
		t.Fatalf("expected old edge valid_period upper_inf to be false after truncation")
	}
	if !oldRows[0].SupersededByEdgeID.Valid || uuid.UUID(oldRows[0].SupersededByEdgeID.Bytes) != edge2ID {
		t.Fatalf("expected superseded_by_edge_id=%s, got %+v", edge2ID, oldRows[0].SupersededByEdgeID)
	}

	// 5. Time-travel query at tQueryNew returns Tokyo with upper_inf(valid_period) = true and upper_inf(system_period) = true.
	newRows, err := q.QueryEdgesAsOf(ctx, sqlcgen.QueryEdgesAsOfParams{
		TenantID:    tenantID,
		ScopeDomain: "general",
		SrcEntityID: userEntityID,
		Predicate:   "lives_in",
		AsOfTs:      pgtype.Timestamptz{Time: tQueryNew, Valid: true},
	})
	if err != nil {
		t.Fatalf("QueryEdgesAsOf new failed: %v", err)
	}
	if len(newRows) != 1 || newRows[0].EdgeID != edge2ID || newRows[0].LiteralValue.String != "Tokyo" {
		t.Fatalf("unexpected new time-travel result: %+v", newRows)
	}
	if !newRows[0].ValidUpperInf || !newRows[0].SystemUpperInf {
		t.Fatalf("expected upper_inf(valid_period) and upper_inf(system_period) to be true, got valid=%v system=%v",
			newRows[0].ValidUpperInf, newRows[0].SystemUpperInf)
	}
}
