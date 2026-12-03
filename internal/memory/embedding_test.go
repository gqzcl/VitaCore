package memory

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/vitacore/vitacore/internal/core"
)

func TestMemoryDBEmbeddingSpace(t *testing.T) {
	pool, svc, tenant := integrationMemory(t)
	endpoint := os.Getenv("PAVO_MEMORY_TEST_EMBEDDING_URL")
	if endpoint == "" {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var request struct {
				Model string `json:"model"`
				Input string `json:"input"`
			}
			if r.Method != http.MethodPost || r.URL.Path != "/v1/embeddings" ||
				json.NewDecoder(r.Body).Decode(&request) != nil || request.Model != "bge-m3-int8" || request.Input == "" {
				http.Error(w, "unexpected embedding request", http.StatusBadRequest)
				return
			}
			vector := make([]float32, 1024)
			vector[0] = 1
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]any{"embedding": vector}}})
		}))
		t.Cleanup(server.Close)
		endpoint = server.URL + "/v1"
	}
	embedder := NewHTTPEmbedder("openai_compatible", endpoint, "bge-m3-int8", "")
	ctx := t.Context()
	svc.embedder = embedder
	insight := requireInsight(t, svc, core.InsightInput{
		ScopeDomain: "work", Summary: "批准将服务改为使用憑據輪替", TrustTier: core.TrustUserExplicit,
	})
	var model string
	var dimensions int
	err := pool.QueryRow(ctx, `SELECT embedding_model, vector_dims(embedding)
		FROM memory_episodes WHERE tenant_id = $1 AND episode_id = $2`, tenant, insight.EpisodeID).Scan(&model, &dimensions)
	if err != nil || model != "bge-m3-int8" || dimensions != 1024 {
		t.Fatalf("stored embedding = %q, %d, %v", model, dimensions, err)
	}

	// The legacy episode has the same vector but belongs to a different model.
	var legacyID string
	err = pool.QueryRow(ctx, `INSERT INTO memory_episodes (
		tenant_id, scope_domain, summary_text, source_session_id, source_turn_ids, occurred_at,
		thematic_scope, source_trust_tier, embedding_model, embedding_dim, embedding
	)
	SELECT tenant_id, scope_domain, 'legacy orchard axiom', source_session_id, source_turn_ids, occurred_at,
		thematic_scope, source_trust_tier, 'bge-m3', embedding_dim, embedding
	FROM memory_episodes WHERE tenant_id = $1 AND episode_id = $2
	RETURNING episode_id::text`, tenant, insight.EpisodeID).Scan(&legacyID)
	if err != nil {
		t.Fatal(err)
	}
	request := core.RecallRequest{QueryText: "rotate authorization secrets", AllowedScopes: []string{"work"}}
	svc.embedder = nil
	packet, err := svc.Recall(ctx, request)
	svc.embedder = embedder
	if err != nil || packet.Degraded || len(packet.ExplicitFacts)+len(packet.SubconsciousHints) != 0 {
		t.Fatalf("query should require vector recall, lexical result = %+v, %v", packet, err)
	}

	packet, err = svc.Recall(ctx, request)
	if err != nil || packet.Degraded {
		t.Fatalf("vector recall failed: %+v, %v", packet, err)
	}
	found := false
	for _, bucket := range [][]core.MemoryItem{packet.ExplicitFacts, packet.SubconsciousHints} {
		for _, item := range bucket {
			if item.ID == legacyID {
				t.Fatal("vector recall matched an episode in the legacy model space")
			}
			found = found || item.ID == insight.EpisodeID
		}
	}
	if !found {
		t.Fatalf("INT8 episode was not recalled: %+v", packet)
	}
}

type stubEmbedder func(context.Context, string) ([]float32, error)

func (f stubEmbedder) Embed(ctx context.Context, text string) ([]float32, error) {
	return f(ctx, text)
}

func TestRecallEmbeddingDegradationReasons(t *testing.T) {
	_, svc, _ := integrationMemory(t)
	ctx := t.Context()
	req := core.RecallRequest{QueryText: "diag probe", AllowedScopes: []string{"work"}}

	for _, tc := range []struct {
		name     string
		embedder Embedder
		wantKey  string
	}{
		{
			name: "dim_mismatch",
			embedder: stubEmbedder(func(context.Context, string) ([]float32, error) {
				return make([]float32, 768), nil
			}),
			wantKey: "embed_dim_mismatch",
		},
		{
			name: "error",
			embedder: stubEmbedder(func(context.Context, string) ([]float32, error) {
				return nil, errors.New("connection refused")
			}),
			wantKey: "embed_error",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc.embedder = tc.embedder
			packet, err := svc.Recall(ctx, req)
			if err != nil {
				t.Fatalf("Recall error: %v", err)
			}
			if packet.OmittedDiagnostics[tc.wantKey] != 1 {
				t.Fatalf("expected OmittedDiagnostics[%q]=1, got %+v", tc.wantKey, packet.OmittedDiagnostics)
			}
		})
	}
}

func TestCrossScopeHistoryReplayDoesNotCloneTurns(t *testing.T) {
	pool, svc, tenant := integrationMemory(t)
	ctx := t.Context()

	inserted1, err := svc.IngestTurnsAtomic(ctx, []core.TurnIngestRecord{
		{TenantID: tenant, SessionID: "s-cross", ScopeDomain: "personal_life", Channel: "proxy", Role: "user", RawContent: "weekend coffee", TrustTier: core.TrustUserExplicit, TokenCount: 2},
		{TenantID: tenant, SessionID: "s-cross", ScopeDomain: "personal_life", Channel: "proxy", Role: "assistant", RawContent: "enjoy your coffee", TrustTier: core.TrustAssistantDerived, TokenCount: 3},
	}, "extract_turns")
	if err != nil || inserted1 != 2 {
		t.Fatalf("initial ingest failed: inserted=%d err=%v", inserted1, err)
	}

	inserted2, err := svc.IngestTurnsAtomic(ctx, []core.TurnIngestRecord{
		{TenantID: tenant, SessionID: "s-cross", ScopeDomain: "work", Channel: "proxy", Role: "user", RawContent: "weekend coffee", TrustTier: core.TrustUserExplicit, TokenCount: 2},
		{TenantID: tenant, SessionID: "s-cross", ScopeDomain: "work", Channel: "proxy", Role: "assistant", RawContent: "enjoy your coffee", TrustTier: core.TrustAssistantDerived, TokenCount: 3},
		{TenantID: tenant, SessionID: "s-cross", ScopeDomain: "work", Channel: "proxy", Role: "user", RawContent: "debug pg18 index", TrustTier: core.TrustUserExplicit, TokenCount: 3},
		{TenantID: tenant, SessionID: "s-cross", ScopeDomain: "work", Channel: "proxy", Role: "assistant", RawContent: "checking index", TrustTier: core.TrustAssistantDerived, TokenCount: 2},
	}, "extract_turns")
	if err != nil || inserted2 != 2 {
		t.Fatalf("cross-scope replay expected only 2 new work turns, got inserted=%d err=%v", inserted2, err)
	}

	var workCount, lifeCount int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE scope_domain = 'work'),
		       count(*) FILTER (WHERE scope_domain = 'personal_life')
		FROM conversation_turns
		WHERE tenant_id = $1 AND session_id = 's-cross' AND erased_at IS NULL`, tenant).Scan(&workCount, &lifeCount); err != nil {
		t.Fatal(err)
	}
	if workCount != 2 || lifeCount != 2 {
		t.Fatalf("expected 2 personal_life and 2 work turns, got work=%d personal_life=%d", workCount, lifeCount)
	}
}
