package proxy

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/vitacore/vitacore/internal/core"
)

type recordedCacheUsage struct {
	tenant, request string
	cacheUsage
}

type auditRetriever struct {
	recall   chan core.RecallRequest
	cache    chan recordedCacheUsage
	prefixes chan [2]string
}

func (r auditRetriever) Recall(_ context.Context, req core.RecallRequest) (core.RecallPacket, error) {
	r.recall <- req
	return core.RecallPacket{PinnedMentalModels: []string{"pinned"}}, nil
}

func (r auditRetriever) RecordRetrievalCacheUsage(_ context.Context, tenant, request string, read, write int) error {
	r.cache <- recordedCacheUsage{tenant, request, cacheUsage{read, write}}
	return nil
}

func (r auditRetriever) RecordRetrievalPrompt(_ context.Context, _, _ string, commit, prefix string) error {
	r.prefixes <- [2]string{commit, prefix}
	return nil
}

func TestProxyRetrievalAuditOnAllRoutes(t *testing.T) {
	for _, tc := range []struct {
		name, path, contentType, body string
		want                          cacheUsage
	}{
		{"chat JSON", chatPath, "application/json",
			`{"usage":{"prompt_tokens_details":{"cached_tokens":400}}}`, cacheUsage{read: 400}},
		{"chat SSE", chatPath, "text/event-stream",
			"data: {\"object\":\"chat.completion.chunk\",\"choices\":[],\"usage\":{\"prompt_tokens_details\":{\"cached_tokens\":401}}}\r\n\r\ndata: [DONE]\r\n\r\n", cacheUsage{read: 401}},
		{"responses JSON", "/v1/responses", "application/json",
			`{"usage":{"input_tokens_details":{"cached_tokens":402}}}`, cacheUsage{read: 402}},
		{"responses SSE", "/v1/responses", "text/event-stream",
			"event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"usage\":{\"input_tokens_details\":{\"cached_tokens\":403}}}}\n\n", cacheUsage{read: 403}},
		{"anthropic JSON", anthropicPath, "application/json",
			`{"usage":{"cache_read_input_tokens":404,"cache_creation_input_tokens":64}}`, cacheUsage{read: 404, write: 64}},
		{"anthropic SSE", anthropicPath, "text/event-stream",
			"event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"cache_read_input_tokens\":405,\"cache_creation_input_tokens\":65}}}\n\n" +
				"event: message_delta\ndata: {\"type\":\"message_delta\",\"usage\":{\"cache_read_input_tokens\":405,\"output_tokens\":17}}\n\n",
			cacheUsage{read: 405, write: 65}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spy := auditRetriever{make(chan core.RecallRequest, 1), make(chan recordedCacheUsage, 1), make(chan [2]string, 1)}
			handler := NewHandler(Dependencies{
				Retriever: spy,
				Compiler: compileFunc(func(_ context.Context, _ string, _ core.PersonaMode, _ int, _ bool, packet core.RecallPacket) (core.CompiledPrompt, error) {
					prompt := core.CompiledPrompt{StaticSystemShell: "base shell", PersonaCommitSHA: "test-commit", PrefixCacheKey: "base-prefix"}
					if len(packet.PinnedMentalModels) > 0 {
						prompt.PrefixCacheKey = "pinned-prefix"
					}
					return prompt, nil
				}),
				HTTPClient: &http.Client{Transport: transportFunc(func(*http.Request) (*http.Response, error) {
					return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {tc.contentType}},
						Body: io.NopCloser(strings.NewReader(tc.body))}, nil
				})},
			})
			model, track, field := "gpt-5", "openai_proxy", "messages"
			if tc.path == "/v1/responses" {
				field = "input"
			}
			if tc.path == anthropicPath {
				model, track = "claude-sonnet", "anthropic_proxy"
			}
			req := string(encode(map[string]any{"model": model, field: []map[string]string{{"role": "user", "content": "recall audit"}}}))
			out := post(handler, tc.path, req, map[string]string{"X-Memory-Scope": "work"})
			if out.Code != 200 || out.Body.String() != tc.body {
				t.Fatalf("proxy response changed: %d %q", out.Code, out.Body.String())
			}
			recalled := receive(t, spy.recall)
			id, err := uuid.Parse(recalled.RequestID)
			if err != nil || id.Version() != 4 || recalled.AccessTrack != track || recalled.TargetModel != model ||
				recalled.PersonaCommitSHA != "test-commit" || recalled.PrefixCacheKey != "base-prefix" {
				t.Fatalf("recall audit metadata = %+v, %v", recalled, err)
			}
			if got := receive(t, spy.prefixes); got != [2]string{"test-commit", "pinned-prefix"} {
				t.Fatalf("final prompt audit = %v", got)
			}
			got := receive(t, spy.cache)
			if got.tenant != recalled.TenantID || got.request != recalled.RequestID || got.cacheUsage != tc.want {
				t.Fatalf("upstream usage = %+v, want %+v", got, tc.want)
			}
		})
	}
}
