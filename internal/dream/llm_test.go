package dream

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/vitacore/vitacore/internal/config"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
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
			engine := NewEngine(nil, config.Config{})
			engine.SetLLMConfigLoader(func(context.Context) (LLMConfig, error) {
				return LLMConfig{Enabled: true, BaseURL: server.URL + "/v1/", Model: tc.model, APIKey: "test-key"}, nil
			})
			llm, ok := engine.activeLLM(context.Background())
			if !ok {
				t.Fatal("expected activeLLM to be enabled")
			}
			got := llm.narrative(context.Background(), summary)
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

func TestDreamSynthesizeModels(t *testing.T) {
	turnID := uuid.New()
	epID := uuid.New()
	evID := uuid.New()
	edgeID := uuid.New()

	input := dailyScopeInput{
		Scope:     "project",
		DateLabel: "2026-12-20",
		Items: []dailyInputItem{
			{Ref: "T1", Kind: "turn", ID: turnID, SessionID: "s1", TurnIDs: []uuid.UUID{turnID}, Role: "user", OccurredAt: "2026-12-20 10:00", Text: "把管理台时间线改成倒序分页"},
			{Ref: "M1", Kind: "episode", ID: epID, SessionID: "s1", TurnIDs: []uuid.UUID{turnID}, OccurredAt: "2026-12-20 10:01", Text: "管理台与 Agent 工具应拆开时间线排序接口。"},
			{Ref: "E1", Kind: "event", ID: evID, SessionID: "s2", TurnIDs: nil, OccurredAt: "2026-12-20 11:00", Text: "远程管理域名反代补充 /admin/api/timeline 白名单。"},
			{Ref: "F1", Kind: "edge", ID: edgeID, SessionID: "s2", TurnIDs: nil, OccurredAt: "2026-12-20 11:05", Text: "VitaCore 远程管理走 vitacore-mac-mcp Nginx 反代。"},
		},
		byRef: map[string]dailyInputItem{},
	}
	for _, it := range input.Items {
		input.byRef[it.Ref] = it
	}

	t.Run("deepseek-flash-code-fence-and-filtering", func(t *testing.T) {
		var gotThinking map[string]string
		var gotRespFormat map[string]string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/v1/chat/completions" {
				t.Errorf("unexpected path: %s", r.URL.Path)
			}
			var body struct {
				Model          string            `json:"model"`
				Thinking       map[string]string `json:"thinking"`
				ResponseFormat map[string]string `json:"response_format"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			gotThinking = body.Thinking
			gotRespFormat = body.ResponseFormat
			// Include one valid draft, one with invalid source_refs, one with empty points, and a secret to verify redaction.
			content := "```json\n" + `{
				"models": [
					{
						"topic_slug": "VitaCore_Admin_Timeline!",
						"title": "VitaCore 管理台时间线与反代规范",
						"points": ["管理台使用 /admin/api/timeline 倒序分页。", "新增路径必须同步加入 Nginx 白名单，避免 sk-proj-ABCDEFGHIJKLMNOP123456 泄露。"],
						"source_refs": ["T1", "M1", "E1", "F1", "BADREF"],
						"evidence_quotes": ["把管理台时间线改成倒序分页"]
					},
					{
						"topic_slug": "invalid-ref",
						"title": "无有效来源",
						"points": ["这条应被丢弃"],
						"source_refs": ["NOPE"]
					},
					{
						"topic_slug": "no-points",
						"title": "空要点",
						"points": [],
						"source_refs": ["T1"]
					}
				]
			}` + "\n```"
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{
					{"message": map[string]string{"content": content}},
				},
			})
		}))
		defer server.Close()

		llm := dreamLLM{baseURL: server.URL + "/v1", model: "deepseek-flash", apiKey: "k"}
		drafts, dropped, err := llm.synthesizeModels(context.Background(), input)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if gotThinking["type"] != "disabled" {
			t.Fatalf("expected thinking disabled for deepseek-flash, got %+v", gotThinking)
		}
		if gotRespFormat["type"] != "json_object" {
			t.Fatalf("expected json_object response_format, got %+v", gotRespFormat)
		}
		if dropped != 2 || len(drafts) != 1 {
			t.Fatalf("got drafts=%d dropped=%d, want 1 and 2", len(drafts), dropped)
		}
		d := drafts[0]
		if d.Slug != "vitacore-admin-timeline" {
			t.Fatalf("slug=%q, want vitacore-admin-timeline", d.Slug)
		}
		if strings.Contains(d.Markdown, "sk-proj-ABCDEFGHIJKLMNOP123456") {
			t.Fatal("secret was not redacted from synthesized markdown")
		}
		if len(d.Turns) != 1 || len(d.Episodes) != 1 || len(d.Events) != 1 || len(d.Edges) != 1 || d.EvidenceCount != 4 {
			t.Fatalf("unexpected lineage: %+v", d)
		}
	})

	t.Run("empty-models-list", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{
					{"message": map[string]string{"content": `{"models":[]}`}},
				},
			})
		}))
		defer server.Close()
		llm := dreamLLM{baseURL: server.URL, model: "gpt-test", apiKey: "k"}
		drafts, dropped, err := llm.synthesizeModels(context.Background(), input)
		if err != nil || len(drafts) != 0 || dropped != 0 {
			t.Fatalf("drafts=%+v dropped=%d err=%v", drafts, dropped, err)
		}
	})

	t.Run("http-error-returns-err-without-fallback", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
		}))
		defer server.Close()
		llm := dreamLLM{baseURL: server.URL, model: "gpt-test", apiKey: "k"}
		drafts, _, err := llm.synthesizeModels(context.Background(), input)
		if err == nil || len(drafts) != 0 {
			t.Fatalf("expected error on 502, got drafts=%+v err=%v", drafts, err)
		}
	})

	t.Run("topic-slug-fallback-hash", func(t *testing.T) {
		slug := normalizeTopicSlug("全中文标题没有英文", "全中文标题没有英文")
		if !strings.HasPrefix(slug, "topic-") || len(slug) != 18 {
			t.Fatalf("unexpected fallback slug: %q", slug)
		}
	})
}

func TestDreamSynthesizeMergesExistingModel(t *testing.T) {
	modelID := uuid.New()
	turnID := uuid.New()
	existing := map[topicKey]sqlcgen.MentalModel{
		{scope: "project", theme: "vitacore-admin"}: {
			ModelPageID:     modelID,
			ScopeDomain:     "project",
			TopicSlug:       "vitacore-admin",
			Title:           "VitaCore 管理台设计",
			MarkdownContent: "# VitaCore 管理台设计\n\n## 核心要点（2026-12-19 整理）\n- 旧要点一：保持管理员鉴权边界。\n",
			EvidenceCount:   2,
		},
	}
	pre := preSynthesizedModels{
		Enabled: true,
		ByScope: map[string][]resolvedModelDraft{
			"project": {
				{
					Scope:         "project",
					Slug:          "vitacore-admin",
					Title:         "新标题不应覆盖旧标题",
					Markdown:      "# 新标题不应覆盖旧标题\n\n## 核心要点（2026-12-20 整理）\n- 新要点二：时间线改为倒序分页。\n",
					Turns:         []uuid.UUID{turnID},
					Sessions:      []string{"s-new"},
					EvidenceCount: 1,
				},
			},
		},
	}
	// Verify retainModel preserves prior bullet when merging without needing a live DB.
	prior := existing[topicKey{scope: "project", theme: "vitacore-admin"}]
	merged, ok := retainModel(prior.MarkdownContent, pre.ByScope["project"][0].Markdown)
	if !ok {
		t.Fatal("expected retainModel to succeed")
	}
	if !strings.Contains(merged, "旧要点一") || !strings.Contains(merged, "新要点二") {
		t.Fatalf("merged model lost entries: %s", merged)
	}
}

func TestDreamPG18PersistsPolishedDiary(t *testing.T) {
	db := openDreamDB(t)
	db.episode(t, "diary-old", "test episode", "user_explicit", "A local test episode.", db.now.AddDate(-1, 0, 0), false)
	const prose = "One lifecycle change is waiting for review."
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ResponseFormat map[string]string `json:"response_format"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.ResponseFormat["type"] == "json_object" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{
					{"message": map[string]string{"content": `{"models":[]}`}},
				},
			})
			return
		}
		var staged int
		err := db.pool.QueryRow(db.ctx, `SELECT count(*) FROM dream_runs
			WHERE tenant_id=$1 AND status='staged' AND narrative_diary LIKE '# DREAMS.md%'`, db.tenant).Scan(&staged)
		if err != nil || staged != 1 {
			t.Errorf("fallback diary was not committed before generation: %v", err)
		}
		fmt.Fprint(w, `{"choices":[{"message":{"content":"`+prose+`"}}]}`)
	}))
	defer server.Close()
	engine := NewEngine(db.pool, config.Config{TenantID: db.tenant})
	engine.SetLLMConfigLoader(func(context.Context) (LLMConfig, error) {
		return LLMConfig{Enabled: true, BaseURL: server.URL, Model: "dream-test"}, nil
	})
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
