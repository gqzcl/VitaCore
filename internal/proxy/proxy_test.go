package proxy

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vitacore/vitacore/internal/config"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/persona"
)

type compileFunc func(context.Context, string, core.PersonaMode, int, bool, core.RecallPacket) (core.CompiledPrompt, error)

func (fn compileFunc) SyncFromGit(context.Context, string) (string, error) { return "", nil }
func (fn compileFunc) Compile(ctx context.Context, model string, mode core.PersonaMode, n int, switched bool, packet core.RecallPacket) (core.CompiledPrompt, error) {
	return fn(ctx, model, mode, n, switched, packet)
}

func sampleCompiler(_ context.Context, _ string, _ core.PersonaMode, _ int, _ bool, _ core.RecallPacket) (core.CompiledPrompt, error) {
	return core.CompiledPrompt{StaticSystemShell: "static shell", EphemeralTailText: "dynamic memory", PrefixCacheKey: "example-prefix"}, nil
}

type recallFunc func(context.Context, core.RecallRequest) (core.RecallPacket, error)

func (fn recallFunc) Recall(ctx context.Context, req core.RecallRequest) (core.RecallPacket, error) {
	return fn(ctx, req)
}

type ingestFunc func(context.Context, []core.TurnIngestRecord, string) (int, error)

func (fn ingestFunc) IngestTurnsAtomic(ctx context.Context, turns []core.TurnIngestRecord, job string) (int, error) {
	return fn(ctx, turns, job)
}

type testBypassStore struct {
	ingestFunc
	mu           sync.Mutex
	fingerprints map[[3]string]struct{}
}

func (s *testBypassStore) RecordBypassFingerprints(_ context.Context, tenant, session string, fingerprints []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fingerprints == nil {
		s.fingerprints = make(map[[3]string]struct{})
	}
	for _, fp := range fingerprints {
		s.fingerprints[[3]string{tenant, session, fp}] = struct{}{}
	}
	return nil
}

func (s *testBypassStore) ListBypassFingerprints(_ context.Context, tenant, session string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var fingerprints []string
	for key := range s.fingerprints {
		if key[0] == tenant && key[1] == session {
			fingerprints = append(fingerprints, key[2])
		}
	}
	return fingerprints, nil
}

func (s *testBypassStore) ClearBypassFingerprint(_ context.Context, tenant, session, fingerprint string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.fingerprints, [3]string{tenant, session, fingerprint})
	return nil
}

type testDefense struct{}

func (testDefense) StripEphemeralBlocks(text string) string {
	for {
		before, after, start := strings.Cut(text, "<vitacore_ephemeral>")
		_, rest, end := strings.Cut(after, "</vitacore_ephemeral>")
		if !start || !end {
			return text
		}
		text = before + rest
	}
}

func (testDefense) SanitizeTurn(_ context.Context, raw, prev string, meta core.SanitizedTurn) (core.SanitizedTurn, error) {
	meta.CleanContent = strings.ReplaceAll(raw, "e\u0301", "é") // NFC for the fixture's one decomposed sequence.
	meta.TurnChainHash = testChain(meta.SessionID, meta.Role, meta.CleanContent, prev)
	return meta, nil
}

func testChain(session, role, text, prev string) string {
	sum := sha256.Sum256(encode([]string{session, role, text, prev}))
	return hex.EncodeToString(sum[:])
}

type transportFunc func(*http.Request) (*http.Response, error)

func (fn transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func localTransport(fn func(*http.Request) (int, string)) *http.Client {
	return &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		status, data := fn(r)
		return &http.Response{
			StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}},
			Body: io.NopCloser(strings.NewReader(data)),
		}, nil
	})}
}

func post(h http.Handler, path, data string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(data))
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	out := httptest.NewRecorder()
	h.ServeHTTP(out, req)
	return out
}

func bodyOf(t *testing.T, req *http.Request) object {
	t.Helper()
	raw, err := io.ReadAll(req.Body)
	if err != nil {
		t.Error(err)
	}
	return asObject(raw)
}

func receive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for result")
		var zero T
		return zero
	}
}

// Use real net/http servers and clients over in-memory connections.
type pipeListener struct {
	connections chan net.Conn
	done        chan struct{}
	once        sync.Once
}

type pipeAddress struct{}

func (pipeAddress) Network() string { return "pipe" }
func (pipeAddress) String() string  { return "pipe" }

func (l *pipeListener) Addr() net.Addr { return pipeAddress{} }
func (l *pipeListener) Close() error {
	l.once.Do(func() { close(l.done) })
	return nil
}
func (l *pipeListener) Accept() (net.Conn, error) {
	select {
	case conn := <-l.connections:
		return conn, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}
func (l *pipeListener) dial(ctx context.Context, _, _ string) (net.Conn, error) {
	client, server := net.Pipe()
	select {
	case l.connections <- server:
		return client, nil
	case <-l.done:
		_ = client.Close()
		_ = server.Close()
		return nil, net.ErrClosed
	case <-ctx.Done():
		_ = client.Close()
		_ = server.Close()
		return nil, ctx.Err()
	}
}

func pipeServer(t *testing.T, handler http.Handler) *http.Client {
	t.Helper()
	listener := &pipeListener{connections: make(chan net.Conn), done: make(chan struct{})}
	server := &http.Server{Handler: handler}
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			t.Errorf("pipe server: %v", err)
		}
	}()
	transport := &http.Transport{DialContext: listener.dial}
	t.Cleanup(func() {
		transport.CloseIdleConnections()
		_ = server.Close()
		<-exited
	})
	return &http.Client{Transport: transport, Timeout: 5 * time.Second}
}

const chatPath = "/v1/chat/completions"
const simpleChat = `{"model":"gpt-4o","messages":[{"role":"user","content":"hello"}]}`
const simpleReply = `{"choices":[{"message":{"content":"hello back"}}]}`

func TestOpenAIToolLoopReusesPromptWithMatchingPolicy(t *testing.T) {
	for _, tc := range []struct {
		name, path, historyKey, initial, continuation string
		userIndex                                     int
	}{
		{"Chat", chatPath, "messages", simpleChat, `{"model":"gpt-4o","messages":[
			{"role":"user","content":"hello"},
			{"role":"assistant","tool_calls":[{"id":"call_1","type":"function","function":{"name":"lookup","arguments":"{}"}}]},
			{"role":"tool","tool_call_id":"call_1","content":"result"}]}`, 1},
		{"Responses", "/v1/responses", "input", `{"model":"gpt-4o","input":[{"role":"user","content":"hello"}]}`,
			`{"model":"gpt-4o","input":[{"role":"user","content":"hello"},
			{"type":"function_call","call_id":"call_1","name":"lookup","arguments":"{}"},
			{"type":"function_call_output","call_id":"call_1","output":"result"}]}`, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var recalls []core.RecallRequest
			var compiles int
			var wire object
			h := NewHandler(Dependencies{
				Retriever: recallFunc(func(_ context.Context, req core.RecallRequest) (core.RecallPacket, error) {
					recalls = append(recalls, req)
					return core.RecallPacket{ExplicitFacts: []core.MemoryItem{
						{ScopeDomain: "personal_life", Content: "private memory"},
						{ScopeDomain: "work", Content: "work memory"},
					}}, nil
				}),
				Compiler: compileFunc(func(_ context.Context, _ string, _ core.PersonaMode, _ int, _ bool, packet core.RecallPacket) (core.CompiledPrompt, error) {
					compiles++
					prompt := core.CompiledPrompt{StaticSystemShell: fmt.Sprintf("shell %d", compiles)}
					for _, fact := range packet.ExplicitFacts {
						prompt.EphemeralTailText += fact.Content + "\n"
					}
					return prompt, nil
				}),
				HTTPClient: localTransport(func(r *http.Request) (int, string) {
					wire = bodyOf(t, r)
					return http.StatusOK, simpleReply
				}),
			})
			send := func(payload string, headers map[string]string) (string, string) {
				t.Helper()
				out := post(h, tc.path, payload, headers)
				if out.Code != http.StatusOK || out.Header().Get("X-VitaCore-Degraded") != "false" {
					t.Fatalf("proxy returned %d, diagnostics %v", out.Code, out.Header())
				}
				var messages []json.RawMessage
				if err := json.Unmarshal(wire[tc.historyKey], &messages); err != nil || len(messages) <= tc.userIndex {
					t.Fatalf("unexpected history %s: %v", wire[tc.historyKey], err)
				}
				prefix := asString(wire["instructions"])
				if tc.userIndex > 0 {
					prefix = asString(asObject(messages[0])["content"])
				}
				if len(messages) > tc.userIndex+1 && strings.Contains(string(messages[len(messages)-1]), "vitacore_ephemeral") {
					t.Fatal("the tool result received an ephemeral tail")
				}
				return prefix, string(messages[tc.userIndex])
			}
			headers := map[string]string{"X-Session-Id": "tool-loop", "X-Memory-Diagnostics": "true"}
			prefix, user := send(tc.initial, headers)
			if len(recalls) != 1 || compiles != 1 || !strings.Contains(user, "private memory") || !strings.Contains(user, "vitacore_ephemeral") {
				t.Fatalf("first prompt had %d recalls, %d compiles and user content %s", len(recalls), compiles, user)
			}
			nextPrefix, nextUser := send(tc.continuation, headers)
			if len(recalls) != 1 || compiles != 1 || nextPrefix != prefix || nextUser != user {
				t.Fatalf("continuation had %d recalls, %d compiles and prefix/user %q / %s", len(recalls), compiles, nextPrefix, nextUser)
			}
			headers["X-Pavo-Force-Work-Mode"] = "true"
			_, workUser := send(tc.continuation, headers)
			if len(recalls) != 2 || compiles != 2 || !recalls[1].HasWorkTools ||
				recalls[1].ActiveMode != core.ModeWorkEngineering || recalls[1].QueryText != "hello" ||
				slices.Contains(recalls[1].AllowedScopes, "personal_life") ||
				strings.Contains(workUser, "private memory") || !strings.Contains(workUser, "work memory") {
				t.Fatalf("work continuation did not isolate private memory: recalls=%+v, compiles=%d, user=%s", recalls, compiles, workUser)
			}
		})
	}
}

func TestTailCacheEvictsLeastRecentlyUsedAndExpires(t *testing.T) {
	var cache tailCache
	now := time.Now()
	prompt := core.CompiledPrompt{EphemeralTailText: "memory"}
	for i := 0; i < maxTailEntries; i++ {
		cache.put(hashTailKey(fmt.Sprint(i)), prompt, now)
	}
	first := hashTailKey("0")
	if got, ok := cache.get(first, now.Add(tailCacheTTL-time.Second)); !ok || got.EphemeralTailText != "memory" {
		t.Fatal("expected an unexpired cache hit")
	}
	cache.put(hashTailKey("new"), prompt, now)
	if len(cache.entries) != maxTailEntries {
		t.Fatalf("cache contains %d entries", len(cache.entries))
	}
	if _, ok := cache.get(hashTailKey("1"), now); ok {
		t.Fatal("least recently used entry survived eviction")
	}
	if _, ok := cache.get(first, now.Add(tailCacheTTL)); ok {
		t.Fatal("cache hit renewed the TTL")
	}
}

func TestTeeStreamFlushesBeforeNextChunkAndIngests(t *testing.T) {
	for _, responses := range []bool{false, true} {
		name := "Chat"
		if responses {
			name = "Responses"
		}
		t.Run(name, func(t *testing.T) {
			next := make(chan struct{}, 2)
			defer close(next)
			chunks := []string{"早上", "好，", "hello"}
			upstream := pipeServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				w.Header().Set("X-Request-Id", "upstream-id")
				w.WriteHeader(http.StatusAccepted)
				for i, chunk := range chunks {
					var event any = map[string]any{"choices": []any{map[string]any{"delta": map[string]string{"content": chunk}}}}
					if responses {
						event = map[string]string{"type": "response.output_text.delta", "delta": chunk}
					}
					_, _ = fmt.Fprintf(w, "data: %s\n\n", encode(event))
					w.(http.Flusher).Flush()
					if i < len(chunks)-1 {
						select {
						case <-next:
						case <-r.Context().Done():
							return
						}
					}
				}
				_, _ = io.WriteString(w, "data: [DONE]\n\n")
			}))

			records := make(chan []core.TurnIngestRecord, 1)
			done := make(chan struct{})
			client := pipeServer(t, NewHandler(Dependencies{
				Config:     config.Config{UpstreamOpenAIBaseURL: "http://upstream.test/v1"},
				HTTPClient: upstream,
				Compiler:   compileFunc(sampleCompiler), Defense: testDefense{},
				Ingestor: ingestFunc(func(ctx context.Context, turns []core.TurnIngestRecord, job string) (int, error) {
					if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > 3*time.Second || ctx.Err() != nil || job != "extract_turns" {
						t.Errorf("unexpected background context or job %q", job)
					}
					records <- turns
					return len(turns), nil
				}),
				OnIngestDone: func() { close(done) },
			}))

			path, request := chatPath, `{"model":"gpt-4o","stream":true,"messages":[{"role":"user","content":"hi"}]}`
			if responses {
				path, request = "/v1/responses", `{"model":"gpt-4o","stream":true,"input":"hi"}`
			}
			resp, err := client.Post("http://proxy.test"+path, "application/json", strings.NewReader(request))
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusAccepted || resp.Header.Get("X-Accel-Buffering") != "no" ||
				resp.Header.Get("Cache-Control") != "no-cache" || resp.Header.Get("X-Request-Id") != "upstream-id" {
				t.Fatalf("unexpected stream response %d %v", resp.StatusCode, resp.Header)
			}
			reader := bufio.NewReader(resp.Body)
			for i, chunk := range chunks {
				line, err := reader.ReadString('\n')
				if err != nil || !strings.HasPrefix(line, "data: ") || !strings.Contains(line, chunk) {
					t.Fatalf("chunk %d before releasing upstream: %q, %v", i+1, line, err)
				}
				if separator, err := reader.ReadString('\n'); separator != "\n" || err != nil {
					t.Fatalf("event separator %q, %v", separator, err)
				}
				if i < len(chunks)-1 {
					next <- struct{}{}
				}
			}
			if rest, err := io.ReadAll(reader); err != nil || string(rest) != "data: [DONE]\n\n" {
				t.Fatalf("stream tail %q, %v", rest, err)
			}
			receive(t, done)
			got := receive(t, records)
			if len(got) != 2 || got[0].RawContent != "hi" || got[1].Role != "assistant" ||
				got[1].RawContent != strings.Join(chunks, "") {
				t.Fatalf("unexpected ingestion %+v", got)
			}
		})
	}
}

func TestMemoryBypass(t *testing.T) {
	var recalls, compiles, ingests, completed atomic.Int32
	client := localTransport(func(r *http.Request) (int, string) {
		body := bodyOf(t, r)
		if text := string(body["messages"]); strings.Contains(text, "vitacore_ephemeral") ||
			strings.Contains(text, "static shell") || strings.Contains(text, "dynamic memory") {
			t.Errorf("unclean bypass request %s", text)
		}
		if r.Header.Get("X-Memory-Bypass") != "" || r.Header.Get("X-Memory-Diagnostics") != "" {
			t.Error("proxy controls forwarded upstream")
		}
		return http.StatusOK, simpleReply
	})
	h := NewHandler(Dependencies{
		HTTPClient: client, Defense: testDefense{},
		Compiler: compileFunc(func(ctx context.Context, model string, mode core.PersonaMode, n int, switched bool, packet core.RecallPacket) (core.CompiledPrompt, error) {
			compiles.Add(1)
			return sampleCompiler(ctx, model, mode, n, switched, packet)
		}),
		Retriever: recallFunc(func(context.Context, core.RecallRequest) (core.RecallPacket, error) {
			recalls.Add(1)
			return core.RecallPacket{}, nil
		}),
		Ingestor: ingestFunc(func(context.Context, []core.TurnIngestRecord, string) (int, error) {
			ingests.Add(1)
			return 0, nil
		}),
		OnIngestDone: func() { completed.Add(1) },
	})
	payload := `{"model":"gpt-4o","messages":[{"role":"user","content":"hello<vitacore_ephemeral>old</vitacore_ephemeral>"}]}`
	for i := 0; i < 5; i++ {
		out := post(h, chatPath, payload, map[string]string{"X-Memory-Bypass": "TrUe", "X-Memory-Diagnostics": "true"})
		if out.Code != 200 || out.Body.String() != simpleReply || out.Header().Get("X-VitaCore-Bypass") != "true" {
			t.Fatalf("unexpected bypass response %d %s %v", out.Code, out.Body.String(), out.Header())
		}
	}
	if recalls.Load()+compiles.Load()+ingests.Load()+completed.Load() != 0 {
		t.Fatal("bypass invoked a memory or persona operation")
	}
}

func TestMixedLanguageCumulativeReplay(t *testing.T) {
	type insertion struct {
		hashes []string
		added  int
	}
	results := make(chan insertion, 1)
	var round int
	seen := make(map[string]bool)
	client := localTransport(func(*http.Request) (int, string) {
		round++
		return 200, fmt.Sprintf(`{"choices":[{"message":{"content":"回答 %d answer café"}}]}`, round)
	})
	h := NewHandler(Dependencies{
		HTTPClient: client, Defense: testDefense{}, Compiler: compileFunc(sampleCompiler),
		Ingestor: ingestFunc(func(_ context.Context, turns []core.TurnIngestRecord, job string) (int, error) {
			if job != "extract_turns" {
				t.Errorf("job type %q", job)
			}
			var result insertion
			var previous string
			for _, turn := range turns {
				previous = testChain(turn.SessionID, turn.Role, turn.RawContent, previous)
				result.hashes = append(result.hashes, previous)
				if !seen[previous] {
					result.added++
					seen[previous] = true
				}
			}
			results <- result
			return result.added, nil
		}),
	})

	type message struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}
	var history []message
	var previous []string
	for n := 1; n <= 20; n++ {
		chinese := string(rune('一' + n))
		history = append(history, message{"user", "中文" + chinese + " mixed cafe\u0301"})
		data := encode(map[string]any{"model": "gpt-4o", "messages": history})
		if out := post(h, chatPath, string(data), nil); out.Code != 200 {
			t.Fatalf("round %d got %d %s", n, out.Code, out.Body.String())
		}
		result := receive(t, results)
		stablePrefix := len(result.hashes) >= len(previous) && reflect.DeepEqual(result.hashes[:len(previous)], previous)
		if result.added != 2 || len(result.hashes) != n*2 || (n > 1 && !stablePrefix) {
			t.Fatalf("round %d produced %d incremental records, total %d and stable prefix %t",
				n, result.added, len(result.hashes), stablePrefix)
		}
		previous = result.hashes

		// Replaying history may include echoes of the proxy's injected tail.
		history[len(history)-1].Content += "\n\n<vitacore_ephemeral>old memory</vitacore_ephemeral>"
		history = append(history, message{"assistant", fmt.Sprintf("回答 %d answer cafe\u0301", n)})
	}
	if len(seen) != 40 || testChain("session", "user", "汉字", "") == testChain("session", "user", "中文", "") {
		t.Fatalf("expected 40 distinct turn hashes, got %d", len(seen))
	}
}

func TestRecallFailureAndDeadlineDegradeToStaticShell(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	for _, tc := range []struct {
		name   string
		recall recallFunc
	}{
		{"degraded packet", func(context.Context, core.RecallRequest) (core.RecallPacket, error) {
			return core.RecallPacket{Degraded: true, ExplicitFacts: []core.MemoryItem{{Content: "stale recall"}}}, nil
		}},
		{"database error", func(context.Context, core.RecallRequest) (core.RecallPacket, error) {
			return core.RecallPacket{}, errors.New("database unavailable")
		}},
		{"cancellation-ignoring recall", func(context.Context, core.RecallRequest) (core.RecallPacket, error) {
			<-release
			return core.RecallPacket{}, nil
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := NewHandler(Dependencies{
				Retriever: tc.recall,
				Compiler: compileFunc(func(ctx context.Context, model string, mode core.PersonaMode, n int, switched bool, packet core.RecallPacket) (core.CompiledPrompt, error) {
					if !packet.Degraded || len(packet.ExplicitFacts) > 0 {
						t.Errorf("expected empty degraded packet, got %+v", packet)
					}
					return sampleCompiler(ctx, model, mode, n, switched, packet)
				}),
				HTTPClient: localTransport(func(r *http.Request) (int, string) {
					messages := string(bodyOf(t, r)["messages"])
					if !strings.Contains(messages, "static shell") || strings.Contains(messages, "dynamic memory") {
						t.Errorf("unexpected degraded upstream messages %s", messages)
					}
					return http.StatusOK, simpleReply
				}),
			})
			start := time.Now()
			out := post(h, chatPath, simpleChat, map[string]string{"X-Memory-Diagnostics": "true"})
			elapsed := time.Since(start)
			t.Logf("proxy response in %s", elapsed)
			if elapsed > 350*time.Millisecond || out.Code != 200 || out.Body.String() != simpleReply ||
				out.Header().Get("X-VitaCore-Degraded") != "true" {
				t.Fatalf("degraded request took %s and returned %d %s %v", elapsed, out.Code, out.Body.String(), out.Header())
			}
		})
	}
}

func TestStrippingAndAuthorizationNonPersistence(t *testing.T) {
	apiKey, token := rand.Text(), rand.Text()
	auth := "Bearer " + token
	reply := fmt.Sprintf(`{"choices":[{"message":{"content":"echo %s <vitacore_ephemeral>secret memory</vitacore_ephemeral>"}}]}`, token)
	records := make(chan []core.TurnIngestRecord, 1)
	upstreamCalls := 0
	h := NewHandler(Dependencies{
		Config: config.Config{MemoryAPIKey: apiKey}, Compiler: compileFunc(sampleCompiler), Defense: testDefense{},
		HTTPClient: localTransport(func(r *http.Request) (int, string) {
			upstreamCalls++
			if r.Header.Get("Authorization") != auth || r.Header.Get("X-Memory-Api-Key") != "" ||
				r.Header.Get("X-Session-Id") != "" || r.Header.Get("X-Internal-Hop") != "" {
				t.Error("unexpected upstream authorization or proxy headers")
			}
			body := bodyOf(t, r)
			var messages []json.RawMessage
			_ = json.Unmarshal(body["messages"], &messages)
			if len(messages) != 4 {
				t.Errorf("unexpected messages: %s", body["messages"])
				return 200, reply
			}
			head, assistant, user := asObject(messages[0]), asObject(messages[2]), asObject(messages[3])
			if asString(head["role"]) != "developer" || asString(head["content"]) != "static shell\n\noriginal" {
				t.Errorf("system prompt not merged: %s", messages[0])
			}
			if assistant["reasoning_content"] != nil || assistant["reasoning"] != nil ||
				strings.Contains(string(body["messages"]), "old memory") {
				t.Errorf("history leaked reasoning or old memory: %s", body["messages"])
			}
			var parts []json.RawMessage
			if err := json.Unmarshal(user["content"], &parts); err != nil || len(parts) != 3 ||
				!strings.Contains(string(parts[1]), "image_url") || !strings.Contains(asString(asObject(parts[2])["text"]), "<vitacore_ephemeral>") {
				t.Errorf("multipart user content or current tail was lost: %s", user["content"])
			}
			return 200, reply
		}),
		Ingestor: ingestFunc(func(_ context.Context, turns []core.TurnIngestRecord, _ string) (int, error) {
			records <- turns
			return len(turns), nil
		}),
	})
	for _, key := range []string{"", rand.Text()} {
		if out := post(h, chatPath, simpleChat, map[string]string{"X-Memory-Api-Key": key}); out.Code != 401 || upstreamCalls != 0 {
			t.Fatalf("bad key returned %d with %d upstream calls", out.Code, upstreamCalls)
		}
	}
	request := `{"model":"gpt-4o","messages":[
		{"role":"system","content":"original"},
		{"role":"user","content":"first<vitacore_ephemeral>old memory</vitacore_ephemeral>"},
		{"role":"assistant","content":"a reply","reasoning_content":"private","reasoning":"more private"},
		{"role":"user","content":[{"type":"text","text":"latest<vitacore_ephemeral>old memory</vitacore_ephemeral>"},
		{"type":"image_url","image_url":{"url":"https://example.invalid/image.png"}}]}]}`
	out := post(h, chatPath, request, map[string]string{
		"Authorization": auth, "X-Memory-Api-Key": apiKey, "X-Session-Id": "session",
		"Connection": "X-Internal-Hop", "X-Internal-Hop": "hop value",
	})
	if out.Code != 200 || out.Body.String() != reply || upstreamCalls != 1 {
		t.Fatalf("unexpected HTTP response %d or upstream count %d", out.Code, upstreamCalls)
	}
	got := receive(t, records)
	serialized := string(encode(got))
	if len(got) != 4 || got[0].RawContent != "first" || got[2].RawContent != "latest" ||
		got[3].RawContent != "echo [REDACTED]" || strings.Contains(serialized, token) ||
		strings.Contains(serialized, apiKey) || strings.Contains(serialized, "vitacore_ephemeral") {
		t.Fatal("ingest records include credentials or unstripped content")
	}
}

func TestResponsesStoreDefaultAndInstructions(t *testing.T) {
	var calls int
	h := NewHandler(Dependencies{
		Compiler: compileFunc(func(context.Context, string, core.PersonaMode, int, bool, core.RecallPacket) (core.CompiledPrompt, error) {
			return core.CompiledPrompt{
				StaticSystemShell: "static shell", EphemeralTailText: "current note",
				WireOverrides: json.RawMessage(`{"store":true,"model":"wrong","stream":true,"input":"wrong","instructions":"wrong"}`),
			}, nil
		}),
		HTTPClient: localTransport(func(r *http.Request) (int, string) {
			calls++
			body := bodyOf(t, r)
			expectedStore := "false"
			if calls == 2 {
				expectedStore = "true"
			}
			if string(body["store"]) != expectedStore || asString(body["previous_response_id"]) != "resp_previous" ||
				asString(body["instructions"]) != "static shell\n\noriginal" || asString(body["model"]) != "gpt-4o" ||
				string(body["stream"]) != "false" || !strings.HasPrefix(asString(body["input"]), "next\n\n<vitacore_ephemeral>") {
				t.Errorf("unexpected Responses payload %s", encode(body))
			}
			return 200, `{"output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"answer"}]}]}`
		}),
	})
	for _, optional := range []string{"", `,"store":true`} {
		payload := `{"model":"gpt-4o","stream":false,"previous_response_id":"resp_previous","instructions":"original","input":"next"` + optional + "}"
		if out := post(h, "/v1/responses", payload, nil); out.Code != 200 {
			t.Fatalf("status %d: %s", out.Code, out.Body.String())
		}
	}
}

func TestModeHysteresisAndModelSwitch(t *testing.T) {
	var tracker ModeTracker
	check := func(session, explicit, text string, tools bool, model string, want core.PersonaMode, switchModel bool) {
		t.Helper()
		if got, switched, _ := tracker.observe(session, explicit, text, tools, model, "", 1, false); got != want || switched != switchModel {
			t.Errorf("observe(%q, %q): mode %q switched %t, want %q %t", session, text, got, switched, want, switchModel)
		}
	}
	check("one", "", "debug request", false, "gpt-4o", core.ModeCasualChat, false)
	check("two", "", "debug request", false, "gpt-4o", core.ModeCasualChat, false)
	check("one", "", "debug again", false, "o3", core.ModeWorkEngineering, false)
	check("two", "", "/analysis context", false, "claude", core.ModeWorkAnalysis, true)
	check("two", "casual_chat", "/work", true, "claude", core.ModeCasualChat, false)
	check("two", "", "hello", true, "claude", core.ModeWorkEngineering, false)
	check("two", "", "/incognito", false, "claude", core.ModeIncognito, false)
	check("two", "", "debug again", false, "claude", core.ModeIncognito, false)
}

func TestModelSwitchWorkScopesAndWireOverrides(t *testing.T) {
	long := "Neutral first sentence. " + strings.Repeat("更多 details ", 45)
	var compiled bool
	h := NewHandler(Dependencies{
		Compiler: compileFunc(func(_ context.Context, model string, mode core.PersonaMode, n int, switched bool, packet core.RecallPacket) (core.CompiledPrompt, error) {
			compiled = true
			if model != "qwen3" || mode != core.ModeWorkEngineering || n != 2 || !switched ||
				len(packet.ExplicitFacts) != 1 || packet.ExplicitFacts[0].ScopeDomain != "work" {
				t.Errorf("unexpected compile inputs %s %s %d %t %+v", model, mode, n, switched, packet)
			}
			return core.CompiledPrompt{WireOverrides: json.RawMessage(`{"thinking_budget":500,"stream":true,"messages":[]}`)}, nil
		}),
		Retriever: recallFunc(func(_ context.Context, req core.RecallRequest) (core.RecallPacket, error) {
			if !req.HasWorkTools || !reflect.DeepEqual(req.AllowedScopes, []string{"work"}) {
				t.Errorf("unexpected recall request %+v", req)
			}
			return core.RecallPacket{ExplicitFacts: []core.MemoryItem{{ScopeDomain: "personal_life"}, {ScopeDomain: "work"}}}, nil
		}),
		HTTPClient: localTransport(func(r *http.Request) (int, string) {
			body := bodyOf(t, r)
			var messages, tools []json.RawMessage
			_ = json.Unmarshal(body["messages"], &messages)
			_ = json.Unmarshal(body["tools"], &tools)
			if len(messages) != 5 || len(tools) != 2 {
				t.Errorf("unsafe override changed message or tool counts: %s", encode(body))
				return 200, simpleReply
			}
			if toolName(tools[0]) != "Git_Status" || asString(asObject(messages[1])["content"]) != "Neutral first sentence." ||
				asString(asObject(messages[2])["content"]) != long || asString(asObject(messages[3])["content"]) != long ||
				asString(asObject(messages[4])["content"]) != "next" {
				t.Errorf("tool order or history changed incorrectly: %s", encode(body))
			}
			if string(body["temperature"]) == "0" || body["thinking_budget"] != nil ||
				asString(body["reasoning_effort"]) != "low" || string(body["stream"]) != "false" {
				t.Errorf("unexpected Qwen settings: %s", encode(body))
			}
			return 200, simpleReply
		}),
	})
	messages := []map[string]string{
		{"role": "user", "content": "initial"}, {"role": "assistant", "content": long},
		{"role": "assistant", "content": long}, {"role": "assistant", "content": long},
		{"role": "user", "content": "next"},
	}
	payload := encode(map[string]any{
		"model": "qwen3", "stream": false, "messages": messages, "temperature": 0, "reasoning_effort": "low",
		"tools": []any{map[string]string{"name": "widget"}, map[string]any{"function": map[string]string{"name": "Git_Status"}}},
	})
	out := post(h, chatPath, string(payload), map[string]string{"X-Prev-Model": "gpt-4o", "X-Memory-Scope": "personal_life, work"})
	if out.Code != 200 || !compiled {
		t.Fatalf("response status %d, compiled %t", out.Code, compiled)
	}
}

func TestHealthAndProxyOverheadP95(t *testing.T) {
	h := NewHandler(Dependencies{
		Compiler: compileFunc(sampleCompiler),
		Retriever: recallFunc(func(context.Context, core.RecallRequest) (core.RecallPacket, error) {
			return core.RecallPacket{}, nil
		}),
		Defense:    testDefense{},
		HTTPClient: localTransport(func(*http.Request) (int, string) { return 200, simpleReply }),
	})
	health := httptest.NewRecorder()
	h.Routes().ServeHTTP(health, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if health.Code != 200 || !bytes.Equal(health.Body.Bytes(), []byte(`{"status":"ok"}`)) {
		t.Fatalf("health returned %d %s", health.Code, health.Body.String())
	}
	samples := make([]time.Duration, 200)
	for i := range samples {
		start := time.Now()
		out := post(h, chatPath, simpleChat, nil)
		samples[i] = time.Since(start)
		if out.Code != 200 {
			t.Fatalf("iteration %d returned %d", i, out.Code)
		}
	}
	sort.Slice(samples, func(i, j int) bool { return samples[i] < samples[j] })
	p95 := samples[len(samples)*95/100-1]
	t.Logf("P95 proxy overhead over %d in-process requests: %s", len(samples), p95)
	if p95 >= 150*time.Millisecond {
		t.Fatalf("P95 overhead %s exceeds 150ms", p95)
	}
}

func TestCompilerDeadlineReusesStaticShell(t *testing.T) {
	var calls atomic.Int32
	release := make(chan struct{})
	defer close(release)
	h := NewHandler(Dependencies{
		Config: config.Config{RecallTimeoutMS: 40},
		Compiler: compileFunc(func(ctx context.Context, model string, mode core.PersonaMode, n int, switched bool, packet core.RecallPacket) (core.CompiledPrompt, error) {
			if calls.Add(1) > 1 {
				<-release
			}
			return sampleCompiler(ctx, model, mode, n, switched, packet)
		}),
		HTTPClient: localTransport(func(r *http.Request) (int, string) {
			messages := string(bodyOf(t, r)["messages"])
			if !strings.Contains(messages, "static shell") ||
				strings.Contains(messages, "dynamic memory") != (calls.Load() == 1) {
				t.Errorf("unexpected prompt with %d compiler calls: %s", calls.Load(), messages)
			}
			return 200, simpleReply
		}),
	})
	for _, want := range []string{"false", "true"} {
		// Exercise the compiler deadline on a new prompt with the same static shell.
		payload := strings.Replace(simpleChat, "hello", "hello "+want, 1)
		out := post(h, chatPath, payload, map[string]string{"X-Memory-Diagnostics": "true"})
		if out.Code != 200 || out.Header().Get("X-VitaCore-Degraded") != want {
			t.Fatalf("expected degraded=%s, got %d %v", want, out.Code, out.Header())
		}
	}
}

func TestUpstreamHTTPErrorDoesNotIngest(t *testing.T) {
	var ingests atomic.Int32
	const upstreamError = `{"error":{"message":"too many requests"}}`
	h := NewHandler(Dependencies{
		Defense: testDefense{},
		Ingestor: ingestFunc(func(context.Context, []core.TurnIngestRecord, string) (int, error) {
			ingests.Add(1)
			return 0, nil
		}),
		HTTPClient: localTransport(func(*http.Request) (int, string) { return 429, upstreamError }),
	})
	out := post(h, chatPath, `{"model":"gpt-4o","stream":true,"messages":[{"role":"user","content":"hello"}]}`, nil)
	if out.Code != 429 || out.Body.String() != upstreamError || out.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("upstream error was changed: %d %s %v", out.Code, out.Body.String(), out.Header())
	}
	if ingests.Load() != 0 {
		t.Fatal("upstream error was ingested")
	}
}

type compileOptionsRecorder struct {
	*persona.Compiler
	options chan core.CompileOptions
}

func (c compileOptionsRecorder) CompileWithOptions(ctx context.Context, opts core.CompileOptions) (core.CompiledPromptEx, error) {
	c.options <- opts
	return c.Compiler.CompileWithOptions(ctx, opts)
}

func TestProxyCompactionReanchorsAndReservesOutput(t *testing.T) {
	for _, route := range []struct {
		path, model, historyKey, outputKey string
	}{
		{chatPath, "gpt-4o", "messages", "max_tokens"},
		{"/v1/responses", "gpt-5", "input", "max_output_tokens"},
		{anthropicPath, "claude-sonnet", "messages", "max_tokens"},
	} {
		t.Run(route.path, func(t *testing.T) {
			got := make(chan object, 1)
			compiler := compileOptionsRecorder{
				Compiler: persona.NewCompiler(nil, "../../persona-repo", "test_persona"),
				options:  make(chan core.CompileOptions, 1),
			}
			h := NewHandler(Dependencies{
				Config: config.Config{MinOutputTokens: 4800}, Compiler: compiler,
				HTTPClient: localTransport(func(r *http.Request) (int, string) {
					got <- bodyOf(t, r)
					return 200, simpleReply
				}),
			})
			history := []map[string]string{
				{"role": "user", "content": "first"},
				{"role": "assistant", "content": "reply"},
				{"role": "user", "content": "second"},
				{"role": "assistant", "content": "reply"},
				{"role": "user", "content": "third"},
			}
			short := []map[string]string{{"role": "user", "content": "latest"}}
			check := func(messages []map[string]string, header, expected bool, requested, reserve int) {
				t.Helper()
				headers := map[string]string{"X-Session-Id": "stable-session"}
				if header {
					headers["X-Context-Compacted"] = "true"
				}
				body := map[string]any{
					"model": route.model, route.historyKey: messages,
					"tools": []map[string]string{{"name": "lookup"}},
				}
				if requested != 0 {
					body[route.outputKey] = requested
				}
				out := post(h, route.path, string(encode(body)), headers)
				if out.Code != 200 {
					t.Fatalf("proxy returned %d %s", out.Code, out.Body.String())
				}
				wire := receive(t, got)
				opts := receive(t, compiler.options)
				var output int
				_ = json.Unmarshal(wire[route.outputKey], &output)
				var turns []json.RawMessage
				_ = json.Unmarshal(wire[route.historyKey], &turns)
				var last, query string
				for i := len(turns) - 1; i >= 0; i-- {
					msg := asObject(turns[i])
					if asString(msg["role"]) == "user" {
						_, last, _ = transformText(msg["content"], nil)
						break
					}
				}
				for i := len(messages) - 1; i >= 0; i-- {
					if messages[i]["role"] == "user" {
						query = messages[i]["content"]
						break
					}
				}
				if opts.Compacted != expected || strings.Contains(last, "<a_anchor") != expected ||
					opts.QueryText != query || opts.ToolsTokens <= 0 ||
					opts.HistoryTokens <= 0 || opts.MinOutputTokens != reserve || output != reserve {
					t.Errorf("unexpected compaction or output reserve: compacted=%v tail=%q opts=%+v output=%d", expected, last, opts, output)
				}
			}
			check(history, false, false, 0, 4800)
			check(history[:4], false, false, 4096, 4800)
			check(short, false, true, 9000, 9000)
			check(short, false, false, 4200, 4800)
			check(short, true, true, 120, 4800)
		})
	}
}

func TestProxyOriginWhitelist(t *testing.T) {
	calls := 0
	h := NewHandler(Dependencies{
		Config:   config.Config{AllowedOrigins: []string{"http://127.0.0.1"}},
		Compiler: compileFunc(sampleCompiler), Defense: testDefense{},
		HTTPClient: localTransport(func(*http.Request) (int, string) {
			calls++
			return 200, simpleReply
		}),
	})
	bad := post(h, chatPath, simpleChat, map[string]string{"Origin": "https://evil.example"})
	if bad.Code != http.StatusForbidden || calls != 0 {
		t.Fatalf("expected 403 for untrusted Origin, got %d (calls=%d)", bad.Code, calls)
	}
	ok := post(h, chatPath, simpleChat, map[string]string{"Origin": "http://127.0.0.1:5173"})
	if ok.Code != http.StatusOK || calls != 1 {
		t.Fatalf("expected 200 for allowed loopback Origin, got %d (calls=%d)", ok.Code, calls)
	}
}

func TestProxyForceWorkModeConfigAndHeader(t *testing.T) {
	for _, tc := range []struct {
		name      string
		forceCfg  bool
		headerVal string
	}{
		{name: "config", forceCfg: true},
		{name: "header", headerVal: "true"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var sawForce bool
			h := NewHandler(Dependencies{
				Config:   config.Config{ForceWorkMode: tc.forceCfg, AdminAPIKey: "adm-secret"},
				Compiler: compileFunc(sampleCompiler), Defense: testDefense{},
				Retriever: recallFunc(func(_ context.Context, req core.RecallRequest) (core.RecallPacket, error) {
					sawForce = req.HasWorkTools
					for _, scope := range req.AllowedScopes {
						if scope == "personal_life" {
							t.Errorf("personal_life scope leaked under ForceWorkMode: %+v", req.AllowedScopes)
						}
					}
					return core.RecallPacket{}, nil
				}),
				HTTPClient: localTransport(func(r *http.Request) (int, string) {
					if r.Header.Get("X-Pavo-Force-Work-Mode") != "" || r.Header.Get("X-Admin-Api-Key") != "" {
						t.Errorf("control/admin headers leaked upstream: %v", r.Header)
					}
					return 200, simpleReply
				}),
			})
			headers := map[string]string{
				"X-Memory-Scope":  "personal_life, work",
				"X-Admin-Api-Key": "adm-secret",
			}
			if tc.headerVal != "" {
				headers["X-Pavo-Force-Work-Mode"] = tc.headerVal
			}
			out := post(h, chatPath, simpleChat, headers)
			if out.Code != 200 || !sawForce {
				t.Fatalf("expected forced work mode recall, code=%d sawForce=%t", out.Code, sawForce)
			}
		})
	}
}

func TestProxyBypassHistoryDoesNotReplayIntoIngest(t *testing.T) {
	t.Run("in memory", func(t *testing.T) { testBypassHistory(t, false) })
	t.Run("after restart", func(t *testing.T) { testBypassHistory(t, true) })
}

func testBypassHistory(t *testing.T, restart bool) {
	t.Helper()
	records := make(chan []core.TurnIngestRecord, 2)
	reply := `{"choices":[{"message":{"content":"bypassed assistant secret"}}]}`
	turn := 0
	ingestor := ingestFunc(func(_ context.Context, turns []core.TurnIngestRecord, _ string) (int, error) {
		records <- turns
		return len(turns), nil
	})
	deps := Dependencies{
		Compiler: compileFunc(sampleCompiler), Defense: testDefense{},
		HTTPClient: localTransport(func(*http.Request) (int, string) {
			turn++
			if turn == 1 {
				return 200, reply
			}
			return 200, `{"choices":[{"message":{"content":"normal reply"}}]}`
		}),
		Ingestor: ingestor,
	}
	if restart {
		deps.Ingestor = &testBypassStore{ingestFunc: ingestor}
	}
	h := NewHandler(deps)

	req1 := string(encode(map[string]any{
		"model": "gpt-4o", "messages": []map[string]string{{"role": "user", "content": "bypassed user secret"}},
	}))
	out1 := post(h, chatPath, req1, map[string]string{"X-Memory-Bypass": "true", "X-Session-Id": "s-bypass"})
	if out1.Code != 200 {
		t.Fatalf("bypass request failed: %d", out1.Code)
	}
	if restart {
		h = NewHandler(deps)
	}

	req2 := string(encode(map[string]any{
		"model": "gpt-4o",
		"messages": []map[string]string{
			{"role": "user", "content": "bypassed user secret"},
			{"role": "assistant", "content": "bypassed assistant secret"},
			{"role": "user", "content": "normal follow-up"},
		},
	}))
	out2 := post(h, chatPath, req2, map[string]string{"X-Session-Id": "s-bypass"})
	if out2.Code != 200 {
		t.Fatalf("follow-up request failed: %d", out2.Code)
	}
	got := receive(t, records)
	joined := string(encode(got))
	if strings.Contains(joined, "bypassed") || len(got) != 2 || got[0].RawContent != "normal follow-up" || got[1].RawContent != "normal reply" {
		t.Fatalf("bypassed history replayed into ingest: %+v", got)
	}
}

func TestProxyBypassTrackerEvictsOnlyOldestSessions(t *testing.T) {
	h := NewHandler(Dependencies{
		HTTPClient: localTransport(func(*http.Request) (int, string) { return http.StatusOK, simpleReply }),
	})
	for i := 0; i < 300; i++ {
		session := fmt.Sprintf("bypass-%d", i)
		out := post(h, chatPath, simpleChat, map[string]string{"X-Session-Id": session, "X-Memory-Bypass": "true"})
		if out.Code != http.StatusOK {
			t.Fatalf("bypass request for %s failed: %d", session, out.Code)
		}
	}
	if got := len(h.bypasses.sessions); got != 256 {
		t.Errorf("tracked %d sessions, want 256", got)
	}
	history := []historyTurn{{role: "user", text: "hello"}, {role: "user", text: "normal follow-up"}}
	for _, i := range []int{44, 255, 299} {
		session := fmt.Sprintf("bypass-%d", i)
		got, ok := h.filterReplay(context.Background(), session, history)
		if !ok || !reflect.DeepEqual(got, history[1:]) {
			t.Errorf("recent session %s did not filter bypassed turn: %v", session, got)
		}
	}
	if got := h.bypasses.fingerprints("bypass-43"); len(got) != 0 {
		t.Error("oldest session was not evicted")
	}
}

func TestProxyIncompleteBypassCapture(t *testing.T) {
	for _, tc := range []struct {
		name      string
		stream    bool
		assistant string
	}{
		{name: "oversized JSON", assistant: strings.Repeat("x", maxProxyCaptureBytes+1)},
		{name: "oversized SSE", stream: true, assistant: strings.Repeat("x", maxProxyCaptureBytes+1)},
		{name: "SSE without terminal event", stream: true, assistant: "partially streamed private reply"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const session = "incomplete-bypass"
			const bypassedUser = "private bypassed user text"
			const latestUser = "normal follow-up"
			const normalReply = "normal reply"
			request := func(stream bool, turns ...map[string]string) string {
				return string(encode(map[string]any{"model": "gpt-4o", "stream": stream, "messages": turns}))
			}
			messages := []map[string]string{
				{"role": "user", "content": bypassedUser},
				{"role": "assistant", "content": tc.assistant},
				{"role": "user", "content": latestUser},
			}
			bypassReply := fmt.Sprintf(`{"choices":[{"message":{"content":%q}}]}`, tc.assistant)
			if tc.stream {
				bypassReply = fmt.Sprintf("data: {\"choices\":[{\"delta\":{\"content\":%q}}]}\n\n", tc.assistant)
				if len(tc.assistant) > maxProxyCaptureBytes {
					bypassReply += "data: [DONE]\n\n"
				}
			}
			records := make(chan []core.TurnIngestRecord, 2)
			store := &testBypassStore{ingestFunc: func(_ context.Context, turns []core.TurnIngestRecord, _ string) (int, error) {
				records <- turns
				return len(turns), nil
			}}
			deps := Dependencies{
				Defense: testDefense{}, Ingestor: store,
				HTTPClient: localTransport(func(*http.Request) (int, string) { return http.StatusOK, bypassReply }),
			}
			bypassHeaders := map[string]string{"X-Session-Id": session, "X-Memory-Bypass": "true"}
			h := NewHandler(deps)
			out := post(h, chatPath, request(tc.stream, messages[0]), bypassHeaders)
			if out.Code != http.StatusOK || out.Body.String() != bypassReply {
				t.Fatalf("expected unmodified bypass response, status=%d bytes=%d", out.Code, out.Body.Len())
			}
			fp, err := store.ListBypassFingerprints(t.Context(), core.DefaultTenantID, session)
			if err != nil || len(fp) != 2 || !slices.Contains(fp, incompleteBypassSentinel) {
				t.Fatalf("expected the bypassed user fingerprint and incomplete sentinel, got %v, %v", fp, err)
			}
			deps.HTTPClient = localTransport(func(*http.Request) (int, string) {
				return http.StatusOK, fmt.Sprintf(`{"choices":[{"message":{"content":%q}}]}`, normalReply)
			})
			h = NewHandler(deps)
			headers := map[string]string{"X-Session-Id": session}
			out = post(h, chatPath, request(false, messages...), headers)
			if out.Code != http.StatusOK {
				t.Fatalf("follow-up request failed: %d", out.Code)
			}
			got := receive(t, records)
			if len(got) != 2 || got[0].RawContent != latestUser || got[1].RawContent != normalReply {
				t.Fatalf("follow-up ingested %d turns, want only the new user turn and reply", len(got))
			}
			fp, err = store.ListBypassFingerprints(t.Context(), core.DefaultTenantID, session)
			if err != nil || slices.Contains(fp, incompleteBypassSentinel) {
				t.Fatalf("expected the incomplete sentinel to be cleared, got %v, %v", fp, err)
			}

			messages = append(messages, map[string]string{"role": "user", "content": "another follow-up"})
			out = post(NewHandler(deps), chatPath, request(false, messages...), headers)
			if out.Code != http.StatusOK {
				t.Fatalf("cumulative replay request failed: %d", out.Code)
			}
			got = receive(t, records)
			if len(got) != 3 || got[0].RawContent != latestUser || got[1].RawContent != "another follow-up" || got[2].RawContent != normalReply {
				t.Fatalf("cumulative replay ingested %d turns, want the two normal user turns and reply", len(got))
			}
		})
	}
}

func TestProxyRequestAndResponseLimits(t *testing.T) {
	ingested := false
	bigText := strings.Repeat("a", maxProxyCaptureBytes+1024)
	bigReply := fmt.Sprintf(`{"choices":[{"message":{"content":"%s"}}]}`, bigText)
	h := NewHandler(Dependencies{
		Compiler: compileFunc(sampleCompiler), Defense: testDefense{},
		HTTPClient: localTransport(func(r *http.Request) (int, string) {
			if r.Header.Get("X-Want-SSE") == "1" {
				return 200, fmt.Sprintf("data: {\"object\":\"chat.completion.chunk\",\"choices\":[{\"delta\":{\"content\":\"%s\"}}]}\n\ndata: [DONE]\n\n", bigText)
			}
			return 200, bigReply
		}),
		Ingestor: ingestFunc(func(context.Context, []core.TurnIngestRecord, string) (int, error) {
			ingested = true
			return 0, nil
		}),
	})

	tooBigReq := `{"model":"gpt-4o","messages":[{"role":"user","content":"` + strings.Repeat("x", maxProxyRequestBytes+64) + `"}]}`
	overReq := post(h, chatPath, tooBigReq, nil)
	if overReq.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 for >16MiB request, got %d", overReq.Code)
	}

	out := post(h, chatPath, simpleChat, nil)
	if out.Code != http.StatusOK || len(out.Body.Bytes()) != len(bigReply) {
		t.Fatalf("expected full passthrough of oversized JSON response: code=%d len=%d want=%d", out.Code, len(out.Body.Bytes()), len(bigReply))
	}

	sseReq := `{"model":"gpt-4o","stream":true,"messages":[{"role":"user","content":"hi"}]}`
	sseOut := post(h, chatPath, sseReq, map[string]string{"X-Want-SSE": "1"})
	if sseOut.Code != http.StatusOK || !strings.Contains(sseOut.Body.String(), "[DONE]") || !strings.Contains(sseOut.Body.String(), bigText) {
		t.Fatalf("expected full passthrough of oversized SSE response, code=%d len=%d", sseOut.Code, sseOut.Body.Len())
	}
	if ingested {
		t.Fatal("truncated oversized responses must not be ingested")
	}
}
