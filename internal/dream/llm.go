package dream

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/vitacore/vitacore/internal/memory"
)

// LLMConfig holds the dynamically loaded LLM endpoint reused by Dream (typically from extraction settings).
type LLMConfig struct {
	Background memory.BackgroundReader
	Enabled    bool
	BaseURL    string
	Model      string
	APIKey     string
}

// LLMConfigLoader resolves the current LLM configuration at Dream runtime so changes take effect without restart.
type LLMConfigLoader func(ctx context.Context) (LLMConfig, error)

type dreamLLM struct {
	background             memory.BackgroundReader
	tenant                 string
	baseURL, model, apiKey string
}

func (e *Engine) SetLLMConfigLoader(loader LLMConfigLoader) {
	if e == nil {
		return
	}
	e.llmMu.Lock()
	defer e.llmMu.Unlock()
	e.llmLoader = loader
}

func (e *Engine) activeLLM(ctx context.Context) (dreamLLM, bool) {
	if e == nil {
		return dreamLLM{}, false
	}
	e.llmMu.RLock()
	loader := e.llmLoader
	e.llmMu.RUnlock()
	if loader == nil {
		return dreamLLM{}, false
	}
	cfg, err := loader(ctx)
	if err != nil {
		slog.Warn("dream LLM settings unavailable, falling back to local rules", "err", err)
		return dreamLLM{}, false
	}
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	model := strings.TrimSpace(cfg.Model)
	if !cfg.Enabled || baseURL == "" || model == "" {
		return dreamLLM{}, false
	}
	return dreamLLM{
		background: cfg.Background,
		baseURL:    baseURL,
		model:      model,
		apiKey:     strings.TrimSpace(cfg.APIKey),
	}, true
}

func resolveLLMEndpoint(baseURL, model string) (string, bool, error) {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	endpoint, err := url.Parse(trimmed)
	if err != nil || (endpoint.Scheme != "https" && endpoint.Scheme != "http") || endpoint.Host == "" {
		return "", false, errors.New("invalid LLM base URL")
	}
	anthropic := strings.Contains(strings.ToLower(model), "claude") ||
		strings.Contains(strings.ToLower(endpoint.Hostname()), "anthropic") ||
		strings.Contains(strings.ToLower(endpoint.Path), "anthropic")
	path := strings.TrimRight(endpoint.Path, "/")
	if anthropic {
		if path == "" {
			path = "/v1"
		}
		if !strings.HasSuffix(path, "/messages") {
			path += "/messages"
		}
	} else {
		if !strings.HasSuffix(path, "/chat/completions") {
			path = strings.TrimSuffix(path, "/v1") + "/v1/chat/completions"
		}
	}
	endpoint.Path = path
	return endpoint.String(), anthropic, nil
}

func isDeepSeekNoThinkModel(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	return m == "deepseek-flash" || m == "deepseek-v4-flash" || m == "deepseek-v4-pro"
}

type diarySummary struct {
	Light   int            `json:"light_proposals"`
	REM     int            `json:"rem_proposals"`
	Deep    int            `json:"deep_proposals"`
	Dropped int            `json:"dropped_candidates"`
	Actions map[string]int `json:"staged_actions"`
}

func summarizeDiary(light, rem, deep []proposal, dropped int) diarySummary {
	summary := diarySummary{len(light), len(rem), len(deep), dropped, make(map[string]int)}
	for _, phase := range [][]proposal{light, rem, deep} {
		for _, p := range phase {
			summary.Actions[p.action]++
		}
	}
	return summary
}

func (s diarySummary) template() string {
	return fmt.Sprintf("# DREAMS.md\n\n> **For human inspection only. NEVER inject this diary into LLM context.**\n\n"+
		"## Light\n\n%d proposals for duplicates and co-occurrences.\n\n"+
		"## REM\n\n%d grounded proposals passed the Deep gates. %d candidates were dropped.\n\n"+
		"## Deep\n\n%d lifecycle proposals. All staged proposals await human review.\n", s.Light, s.REM, s.Dropped, s.Deep)
}

// Polish only after committing the grounded proposals and fallback diary.
func (e *Engine) polishDiary(ctx context.Context, tenant string, runID uuid.UUID, summary diarySummary) {
	if summary.Actions == nil {
		return
	}
	llm, ok := e.activeLLM(ctx)
	if !ok {
		return
	}
	template := summary.template()
	if diary := llm.narrative(ctx, summary); diary != template {
		// Optional polish cannot make an already committed staging operation fail.
		_, _ = e.pool.Exec(ctx, `UPDATE dream_runs SET narrative_diary = $3
			WHERE tenant_id = $1 AND dream_run_id = $2 AND status = 'staged' AND narrative_diary = $4`,
			tenant, runID, diary, template)
	}
}

var diaryHTTPClient = &http.Client{
	Timeout: 10 * time.Second,
	CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

func (l dreamLLM) doChat(ctx context.Context, client *http.Client, systemPrompt, userContent string, maxTokens int, jsonMode bool) (string, error) {
	endpoint, anthropic, err := resolveLLMEndpoint(l.baseURL, l.model)
	if err != nil {
		return "", err
	}
	type message struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}
	messages := []message{{Role: "user", Content: userContent}}
	payload := map[string]any{"model": l.model, "max_tokens": maxTokens}
	if anthropic {
		payload["system"] = systemPrompt
	} else {
		messages = append([]message{{Role: "system", Content: systemPrompt}}, messages...)
		if jsonMode {
			payload["response_format"] = map[string]string{"type": "json_object"}
			payload["temperature"] = 0.2
		}
		if isDeepSeekNoThinkModel(l.model) {
			payload["thinking"] = map[string]string{"type": "disabled"}
		}
	}
	payload["messages"] = messages
	body, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if anthropic {
		req.Header.Set("anthropic-version", "2023-06-01")
		if l.apiKey != "" {
			req.Header.Set("x-api-key", l.apiKey)
		}
	} else if l.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+l.apiKey)
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("LLM HTTP %d", resp.StatusCode)
	}
	var reply struct {
		Choices []struct{ Message message } `json:"choices"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 512<<10)).Decode(&reply); err != nil {
		return "", err
	}
	if anthropic {
		var parts []string
		for _, block := range reply.Content {
			if block.Type == "text" {
				parts = append(parts, block.Text)
			}
		}
		return strings.Join(parts, "\n"), nil
	}
	if len(reply.Choices) == 0 {
		return "", errors.New("empty LLM choices")
	}
	return reply.Choices[0].Message.Content, nil
}

func (l dreamLLM) narrative(ctx context.Context, summary diarySummary) string {
	fallback := summary.template()
	if strings.TrimSpace(l.baseURL) == "" {
		return fallback
	}
	// Send structural counts only. Evidence, identifiers and diary text stay local.
	counts, err := json.Marshal(summary)
	if err != nil {
		return fallback
	}
	const instructions = "Write one brief plain-text paragraph for a human dream review. Use only the supplied staged action types and counts. Do not invent facts, evidence, outcomes, or decisions. All proposals still await human review."
	prose, err := l.doChat(ctx, diaryHTTPClient, instructions, string(counts), 250, false)
	if err != nil {
		return fallback
	}
	prose = strings.Join(strings.Fields(prose), " ")
	if prose == "" {
		return fallback
	}
	// Use a Markdown code block as a plain-text container without active links
	// or formatting. Collapsing whitespace above keeps the text on one line.
	return fallback + "\n## Narrative summary\n\n    " + prose + "\n"
}
