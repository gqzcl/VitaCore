package proxy

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/vitacore/vitacore/internal/config"
	"github.com/vitacore/vitacore/internal/core"
)

const anthropicPath = "/anthropic/v1/messages"

func TestAnthropicToolLoopKeepsTailOnHumanTurn(t *testing.T) {
	for _, user := range []string{
		`{"role":"user","content":"Analyze this result"}`,
		`{"role":"user","content":[{"type":"text","text":"Analyze this result"}]}`,
	} {
		t.Run(user, func(t *testing.T) {
			const call = `{"role":"assistant","content":[{"type":"tool_use","id":"toolu_1","name":"lookup","input":{}}]}`
			const result = `{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"tool text"}]}`
			var recalls []string
			var compiledTurns []int
			var forwarded conversation
			h := NewHandler(Dependencies{
				Retriever: recallFunc(func(_ context.Context, req core.RecallRequest) (core.RecallPacket, error) {
					recalls = append(recalls, req.QueryText)
					return core.RecallPacket{}, nil
				}),
				Compiler: compileFunc(func(_ context.Context, _ string, _ core.PersonaMode, n int, _ bool, _ core.RecallPacket) (core.CompiledPrompt, error) {
					compiledTurns = append(compiledTurns, n)
					return core.CompiledPrompt{
						StaticSystemShell: fmt.Sprintf("shell %d", len(compiledTurns)),
						EphemeralTailText: fmt.Sprintf("memory %d", len(compiledTurns)),
					}, nil
				}),
				HTTPClient: localTransport(func(r *http.Request) (int, string) {
					forwarded = readConversation(bodyOf(t, r), false)
					return http.StatusOK, `{"content":[{"type":"text","text":"ok"}]}`
				}),
			})
			send := func(messages ...string) {
				t.Helper()
				payload := `{"model":"claude-sonnet","messages":[` + strings.Join(messages, ",") + `]}`
				if out := post(h, anthropicPath, payload, map[string]string{"X-Session-Id": "anthropic-tool-loop"}); out.Code != http.StatusOK {
					t.Fatalf("proxy returned %d: %s", out.Code, out.Body.String())
				}
				if len(forwarded.messages) != len(messages) {
					t.Fatalf("forwarded %d of %d messages", len(forwarded.messages), len(messages))
				}
			}
			send(user)
			firstUser, firstSystem := string(forwarded.messages[0]), string(forwarded.body["system"])
			_, firstText, _ := transformText(asObject(forwarded.messages[0])["content"], nil)
			if len(recalls) != 1 || recalls[0] != "Analyze this result" || len(compiledTurns) != 1 || compiledTurns[0] != 1 ||
				!strings.Contains(firstText, "<vitacore_ephemeral>\nmemory 1") {
				t.Fatalf("first request had queries %q, turns %v, and user text %q", recalls, compiledTurns, firstText)
			}
			send(user, call, result)
			if len(recalls) != 1 || len(compiledTurns) != 1 || string(forwarded.messages[0]) != firstUser ||
				string(forwarded.body["system"]) != firstSystem || string(forwarded.messages[1]) != call ||
				string(forwarded.messages[2]) != result {
				t.Fatalf("tool continuation changed the prompt or tool exchange: queries=%q turns=%v body=%s",
					recalls, compiledTurns, encode(forwarded.body))
			}
			mixed := `{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"tool text"},{"type":"text","text":"A new question"}]}`
			send(user, call, mixed)
			_, mixedText, _ := transformText(asObject(forwarded.messages[2])["content"], nil)
			if len(recalls) != 2 || recalls[1] != "A new question" || len(compiledTurns) != 2 || compiledTurns[1] != 2 ||
				!strings.Contains(mixedText, "<vitacore_ephemeral>\nmemory 2") {
				t.Fatalf("mixed result and human text were misclassified: queries=%q turns=%v text=%q", recalls, compiledTurns, mixedText)
			}
		})
	}
}

func TestAnthropicToolResultOnlyHistoryRole(t *testing.T) {
	body := asObject([]byte(`{"messages":[{"role":"user","content":"human prompt"},
		{"role":"user","content":[{"type":"tool_result","content":"tool output"},{"type":"text","text":" "}]},
		{"role":"assistant","content":"prefill"}]}`))
	c := readConversation(body, false)
	history, latest, count := c.clean(nil)
	history = c.dropAssistantPrefill(history)
	if latest != 0 || count != 1 || len(history) != 2 || history[1].role != "tool" ||
		strings.TrimSpace(history[1].text) != "" || asString(asObject(c.messages[1])["role"]) != "user" {
		t.Fatalf("unexpected tool history or wire role: history=%+v latest=%d count=%d wire=%s", history, latest, count, c.messages)
	}
}

func TestAnthropicMessagesAndIngestion(t *testing.T) {
	key, upstreamKey, token, beta := rand.Text(), rand.Text(), rand.Text(), rand.Text()
	const version = "2023-06-01"
	reply := fmt.Sprintf(`{"content":[{"type":"text","text":"first "},{"type":"thinking","thinking":"omit reply thinking"},{"type":"tool_use","text":"omit tool text"},{"type":"text","text":"%s %s %s %s"}]}`, upstreamKey, token, version, beta)
	records := make(chan []core.TurnIngestRecord, 1)
	calls := 0
	h := NewHandler(Dependencies{
		Config:   config.Config{MemoryAPIKey: key, UpstreamAnthropicBaseURL: "http://upstream.test/prefix/v1?deployment=test", MinOutputTokens: 5000},
		Compiler: compileFunc(sampleCompiler), Defense: testDefense{},
		HTTPClient: localTransport(func(r *http.Request) (int, string) {
			calls++
			if r.URL.String() != "http://upstream.test/prefix/v1/messages?deployment=test&trace=on" {
				t.Errorf("unexpected upstream URL %s", r.URL)
			}
			for name, value := range map[string]string{
				"X-Api-Key": upstreamKey, "Authorization": "Bearer " + token,
				"Anthropic-Version": version, "Anthropic-Beta": beta,
			} {
				if r.Header.Get(name) != value {
					t.Errorf("missing upstream header %s", name)
				}
			}
			for _, name := range []string{"X-Memory-Api-Key", "X-Session-Id", "X-Context-Compacted", "X-Persona-Mode", "X-Prev-Model"} {
				if r.Header.Get(name) != "" {
					t.Errorf("forwarded proxy control %s", name)
				}
			}
			body := bodyOf(t, r)
			var system, messages []json.RawMessage
			_ = json.Unmarshal(body["system"], &system)
			_ = json.Unmarshal(body["messages"], &messages)
			if len(system) != 3 || asString(asObject(system[0])["text"]) != "static shell" ||
				asString(asObject(asObject(system[0])["cache_control"])["type"]) != "ephemeral" ||
				asString(asObject(system[1])["text"]) != "first system" || asString(asObject(system[2])["text"]) != "second system" {
				t.Errorf("Anthropic system blocks changed: %s", body["system"])
			}
			if len(messages) != 3 || !strings.Contains(string(messages[2]), "dynamic memory") {
				t.Errorf("tail missing or assistant prefill survived: %s", body["messages"])
			}
			for _, unexpected := range []string{"old memory", "thinking", "prefill"} {
				if strings.Contains(string(body["messages"]), unexpected) {
					t.Errorf("unexpected Anthropic history: %s", body["messages"])
				}
			}
			var tools []json.RawMessage
			_ = json.Unmarshal(body["tools"], &tools)
			if len(tools) != 2 || toolName(tools[0]) != "Bash" || string(body["max_tokens"]) != "5000" {
				t.Error("tools not sorted or output reserve missing")
			}
			return http.StatusOK, reply
		}),
		Retriever: recallFunc(func(_ context.Context, req core.RecallRequest) (core.RecallPacket, error) {
			if !req.HasWorkTools || len(req.AllowedScopes) != 1 || req.AllowedScopes[0] != "work" ||
				req.ActiveMode != core.ModeWorkAnalysis {
				t.Errorf("unexpected recall options: %+v", req)
			}
			return core.RecallPacket{}, nil
		}),
		Ingestor: ingestFunc(func(_ context.Context, turns []core.TurnIngestRecord, job string) (int, error) {
			if job != "extract_turns" {
				t.Errorf("unexpected job %q", job)
			}
			records <- turns
			return len(turns), nil
		}),
	})
	if out := post(h, anthropicPath, `{}`, nil); out.Code != http.StatusUnauthorized || calls != 0 {
		t.Fatal("unauthenticated request reached upstream")
	}
	payload := `{"model":"claude-sonnet","system":[{"type":"text","text":"first system<vitacore_ephemeral data_only=\"true\">old memory</vitacore_ephemeral>"},{"type":"text","text":"second system"}],
		"messages":[{"role":"user","content":"previous<vitacore_ephemeral>old memory</vitacore_ephemeral>"},
		{"role":"assistant","content":[{"type":"thinking","thinking":"private"},{"type":"redacted_thinking","data":"private"},{"type":"text","text":"previous reply"}]},
		{"role":"user","content":[{"type":"text","text":"latest <vitacore_ephemeral>old memory</vitacore_ephemeral>"}]},
		{"role":"assistant","content":"prefill"}],"tools":[{"name":"z_search"},{"name":"Bash"}],"max_tokens":200}`
	out := post(h, anthropicPath+"?trace=on", payload, map[string]string{
		"X-Memory-Api-Key": key, "X-Api-Key": upstreamKey, "Authorization": "Bearer " + token,
		"Anthropic-Version": version, "Anthropic-Beta": beta, "X-Prev-Model": "gpt-5",
		"X-Session-Id": "anthropic-session", "X-Memory-Diagnostics": "true", "X-Persona-Mode": "work_analysis",
		"X-Context-Compacted": "true", "X-Memory-Scope": "personal_life, work",
	})
	if out.Code != 200 || out.Body.String() != reply || out.Header().Get("X-VitaCore-Mode") != "work_analysis" {
		t.Fatalf("unexpected HTTP result %d %v", out.Code, out.Header())
	}
	got := receive(t, records)
	if len(got) != 4 || got[2].RawContent != "latest" || got[3].RawContent != fmt.Sprintf("first [REDACTED] [REDACTED] %s %s", version, beta) {
		t.Fatalf("unexpected captured Anthropic text or credential redaction: %+v", got)
	}
	for _, turn := range got {
		if turn.Channel != "anthropic_proxy" || turn.SessionID != "anthropic-session" || turn.ScopeDomain != "work" {
			t.Error("incorrect ingestion metadata")
		}
	}
	for _, secret := range []string{key, upstreamKey, token} {
		if strings.Contains(string(encode(got)), secret) || strings.Contains(string(encode(out.Header())), secret) {
			t.Error("upstream credential or private header persisted")
		}
	}
	if !strings.Contains(got[3].RawContent, version) || !strings.Contains(got[3].RawContent, beta) {
		t.Error("public Anthropic-Version / Anthropic-Beta text should not be redacted")
	}
}

func TestAnthropicBypassStillCleansReplay(t *testing.T) {
	h := NewHandler(Dependencies{
		Compiler: compileFunc(func(context.Context, string, core.PersonaMode, int, bool, core.RecallPacket) (core.CompiledPrompt, error) {
			t.Error("bypass compiled a persona")
			return core.CompiledPrompt{}, nil
		}),
		Retriever: recallFunc(func(context.Context, core.RecallRequest) (core.RecallPacket, error) {
			t.Error("bypass recalled memory")
			return core.RecallPacket{}, nil
		}),
		Defense: testDefense{},
		Ingestor: ingestFunc(func(context.Context, []core.TurnIngestRecord, string) (int, error) {
			t.Error("bypass ingested a turn")
			return 0, nil
		}),
		HTTPClient: localTransport(func(r *http.Request) (int, string) {
			body := bodyOf(t, r)
			if r.URL.String() != "https://api.anthropic.com/v1/messages" || asString(body["system"]) != "original" ||
				strings.Contains(string(body["messages"]), "ephemeral") || strings.Contains(string(body["messages"]), "prefill") ||
				string(body["max_tokens"]) != "42" {
				t.Errorf("unexpected bypass request: %s %s", r.URL, encode(body))
			}
			return 200, `{"content":[{"type":"text","text":"ok"}]}`
		}),
	})
	out := post(h, anthropicPath, `{"model":"claude-sonnet","system":"original<vitacore_ephemeral>old</vitacore_ephemeral>",
		"messages":[{"role":"user","content":"hi<vitacore_ephemeral>old</vitacore_ephemeral>"},
			{"role":"assistant","content":"prefill"}],"max_tokens":42}`,
		map[string]string{"X-Memory-Bypass": "true", "X-Memory-Diagnostics": "true", "X-Persona-Mode": "incognito"})
	if out.Code != 200 || out.Header().Get("X-VitaCore-Bypass") != "true" {
		t.Fatalf("unexpected bypass result %d %v", out.Code, out.Header())
	}
}

func TestAnthropicStreamFlushesBeforeNextChunk(t *testing.T) {
	next := make(chan struct{})
	records := make(chan []core.TurnIngestRecord, 1)
	upstream := pipeServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: content_block_delta\n")
		_, _ = io.WriteString(w, "data: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"早上\"}}\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-next:
		case <-r.Context().Done():
			return
		}
		_, _ = io.WriteString(w, "data: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"thinking_delta\",\"thinking\":\"private\"}}\n\n")
		_, _ = io.WriteString(w, "data: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"好\"}}\n\n")
		_, _ = io.WriteString(w, "data: {\"type\":\"message_stop\"}\n\n")
	}))
	client := pipeServer(t, NewHandler(Dependencies{
		Config: config.Config{UpstreamAnthropicBaseURL: "http://upstream.test"}, HTTPClient: upstream, Defense: testDefense{},
		Ingestor: ingestFunc(func(_ context.Context, turns []core.TurnIngestRecord, _ string) (int, error) {
			records <- turns
			return len(turns), nil
		}),
	}))
	resp, err := client.Post("http://proxy.test"+anthropicPath, "application/json",
		strings.NewReader(`{"model":"claude-sonnet","stream":true,"messages":[{"role":"user","content":"你好"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "text/event-stream" ||
		resp.Header.Get("X-Accel-Buffering") != "no" || resp.Header.Get("Cache-Control") != "no-cache" {
		t.Fatalf("unexpected streaming status or headers %d %v", resp.StatusCode, resp.Header)
	}
	reader := bufio.NewReader(resp.Body)
	for _, want := range []string{"event: content_block_delta", "早上", "\n"} {
		line, err := reader.ReadString('\n')
		if err != nil || !strings.Contains(line, want) {
			t.Fatalf("first chunk arrived late or was changed: %q, %v", line, err)
		}
	}
	close(next)
	rest, err := io.ReadAll(reader)
	if err != nil || !strings.Contains(string(rest), "message_stop") {
		t.Fatalf("unexpected stream tail: %q, %v", rest, err)
	}
	got := receive(t, records)
	if len(got) != 2 || got[1].RawContent != "早上好" || got[1].Channel != "anthropic_proxy" {
		t.Fatalf("unexpected captured stream: %+v", got)
	}
}

func TestAnthropicSSEErrorIsForwardedWithoutCaptureSuccess(t *testing.T) {
	const data = "event: error\r\ndata: {\"error\":{\"type\":\"overloaded_error\"}}\r\n\r\n"
	w := httptest.NewRecorder()
	if _, complete := teeAnthropicStream(w, strings.NewReader(data), true); complete || w.Body.String() != data {
		t.Fatal("Anthropic SSE error was swallowed or treated as a successful response")
	}
}
