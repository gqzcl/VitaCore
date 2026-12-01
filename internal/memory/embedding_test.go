package memory

import (
	"encoding/json"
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
