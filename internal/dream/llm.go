package dream

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
)

type dreamLLM struct {
	baseURL, model, apiKey string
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
	if summary.Actions == nil || strings.TrimSpace(e.llm.baseURL) == "" {
		return
	}
	template := summary.template()
	if diary := e.llm.narrative(ctx, summary); diary != template {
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
	endpoint, err := url.Parse(strings.TrimSpace(l.baseURL))
	if err != nil || (endpoint.Scheme != "https" && endpoint.Scheme != "http") || endpoint.Host == "" {
		return fallback
	}
	anthropic := strings.Contains(strings.ToLower(l.model), "claude") ||
		strings.Contains(strings.ToLower(endpoint.Hostname()), "anthropic") ||
		strings.Contains(strings.ToLower(endpoint.Path), "anthropic")
	endpoint.Path = strings.TrimRight(endpoint.Path, "/")
	if endpoint.Path == "" {
		endpoint.Path = "/v1"
	}

	type message struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}
	messages := []message{{Role: "user", Content: string(counts)}}
	payload := map[string]any{"model": l.model, "max_tokens": 250}
	if anthropic {
		if !strings.HasSuffix(endpoint.Path, "/messages") {
			endpoint.Path += "/messages"
		}
		payload["system"] = instructions
	} else {
		if !strings.HasSuffix(endpoint.Path, "/chat/completions") {
			endpoint.Path += "/chat/completions"
		}
		messages = append([]message{{Role: "system", Content: instructions}}, messages...)
	}
	payload["messages"] = messages
	body, err := json.Marshal(payload)
	if err != nil {
		return fallback
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), bytes.NewReader(body))
	if err != nil {
		return fallback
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
	resp, err := diaryHTTPClient.Do(req)
	if err != nil {
		return fallback
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fallback
	}
	var reply struct {
		Choices []struct{ Message message } `json:"choices"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&reply); err != nil {
		return fallback
	}
	var prose string
	if anthropic {
		for _, block := range reply.Content {
			if block.Type == "text" {
				prose += " " + block.Text
			}
		}
	} else if len(reply.Choices) > 0 {
		prose = reply.Choices[0].Message.Content
	}
	prose = strings.Join(strings.Fields(prose), " ")
	if prose == "" {
		return fallback
	}
	// Use a Markdown code block as a plain-text container without active links
	// or formatting. Collapsing whitespace above keeps the text on one line.
	return fallback + "\n## Narrative summary\n\n    " + prose + "\n"
}
