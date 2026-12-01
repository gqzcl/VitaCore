package dream

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/vitacore/vitacore/internal/config"
)

func TestDreamNarrative(t *testing.T) {
	summary := summarizeDiary(nil, []proposal{{action: "promote_l1_edge", before: json.RawMessage(`"local row"`),
		quotes: []quoteRef{{Text: "local quote"}}}}, nil, 2)
	fallback := summary.template()
	if got := (dreamLLM{}).narrative(context.Background(), summary); got != fallback {
		t.Fatal("disabled provider changed the fallback diary")
	}
	const prose = "One edge promotion awaits review. Two candidates were dropped."
	for _, tc := range []struct {
		name, model, path, response string
		status                      int
		anthropic                   bool
	}{
		{"openai", "dream-test", "/v1/chat/completions", `{"choices":[{"message":{"content":"` + prose + `"}}]}`, http.StatusOK, false},
		{"anthropic", "claude-test", "/v1/messages", `{"content":[{"type":"text","text":"` + prose + `"}]}`, http.StatusOK, true},
		{"http-error", "dream-test", "/v1/chat/completions", "", http.StatusBadGateway, false},
		{"empty-response", "dream-test", "/v1/chat/completions", `{"choices":[]}`, http.StatusOK, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != tc.path {
					t.Error("incorrect narrative endpoint or method")
				}
				if tc.anthropic {
					if r.Header.Get("x-api-key") != "test-key" || r.Header.Get("anthropic-version") == "" {
						t.Error("missing Anthropic request headers")
					}
				} else if r.Header.Get("Authorization") != "Bearer test-key" {
					t.Error("missing OpenAI request authorization")
				}
				var request struct {
					Model    string `json:"model"`
					Messages []struct {
						Role    string `json:"role"`
						Content string `json:"content"`
					} `json:"messages"`
				}
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Error("could not decode narrative request")
				}
				if request.Model != tc.model || len(request.Messages) == 0 {
					t.Error("missing narrative model or messages")
				} else {
					user := request.Messages[len(request.Messages)-1]
					var sent diarySummary
					if user.Role != "user" || json.Unmarshal([]byte(user.Content), &sent) != nil ||
						sent.REM != 1 || sent.Dropped != 2 || sent.Actions["promote_l1_edge"] != 1 {
						t.Error("narrative request did not contain grounded proposal counts")
					}
					if strings.Contains(user.Content, "local row") || strings.Contains(user.Content, "local quote") {
						t.Error("narrative request exposed proposal content")
					}
				}
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.response)
			}))
			defer server.Close()
			engine := NewEngine(nil, config.Config{DreamBaseURL: server.URL + "/v1/", DreamModel: tc.model, DreamAPIKey: "test-key"})
			got := engine.llm.narrative(context.Background(), summary)
			if tc.name == "openai" || tc.name == "anthropic" {
				if !strings.HasPrefix(got, fallback) || !strings.Contains(got, prose) {
					t.Fatal("polished diary lost its counts or narrative")
				}
			} else if got != fallback {
				t.Fatal("provider failure changed the fallback diary")
			}
		})
	}
}

func TestDreamPG18PersistsPolishedDiary(t *testing.T) {
	db := openDreamDB(t)
	db.episode(t, "diary-old", "test episode", "user_explicit", "A local test episode.", db.now.AddDate(-1, 0, 0), false)
	const prose = "One lifecycle change is waiting for review."
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		var staged int
		err := db.pool.QueryRow(db.ctx, `SELECT count(*) FROM dream_runs
			WHERE tenant_id=$1 AND status='staged' AND narrative_diary LIKE '# DREAMS.md%'`, db.tenant).Scan(&staged)
		if err != nil || staged != 1 {
			t.Errorf("fallback diary was not committed before generation: %v", err)
		}
		fmt.Fprint(w, `{"choices":[{"message":{"content":"`+prose+`"}}]}`)
	}))
	defer server.Close()
	engine := NewEngine(db.pool, config.Config{TenantID: db.tenant, DreamBaseURL: server.URL, DreamModel: "dream-test"})
	run, err := engine.RunDry(db.ctx, db.tenant, db.now.AddDate(0, 0, -1), db.now)
	if err != nil {
		t.Fatal(err)
	}
	result, err := engine.Inspect(db.ctx, db.tenant, run)
	if err != nil || !strings.Contains(result.NarrativeDiary, prose) || len(result.Proposals) != 1 {
		t.Fatalf("polished diary or staged proposal missing: %v", err)
	}
	private, err := engine.InspectWithOptions(db.ctx, db.tenant, run, false)
	if err != nil || private.NarrativeDiary != "" {
		t.Fatalf("polished diary was not isolated: %v", err)
	}
}
