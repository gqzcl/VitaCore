package proxy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/vitacore/vitacore/internal/config"
	"github.com/vitacore/vitacore/internal/core"
)

const (
	maxProxyRequestBytes     = 16 << 20
	maxProxyCaptureBytes     = 2 << 20
	incompleteBypassSentinel = "__incomplete_bypass__"
)

type bypassFingerprintStore interface {
	RecordBypassFingerprints(ctx context.Context, tenantID, sessionID string, fingerprints []string) error
	ListBypassFingerprints(ctx context.Context, tenantID, sessionID string) ([]string, error)
	ClearBypassFingerprint(ctx context.Context, tenantID, sessionID, fingerprint string) error
}

// Dependencies are the proxy's runtime services.
type Dependencies struct {
	Config       config.Config
	Compiler     core.PersonaCompiler
	Retriever    core.Retriever
	Ingestor     core.TurnIngestor
	Defense      core.MemoryDefense
	HTTPClient   *http.Client
	OnIngestDone func()
}

// Handler serves the OpenAI and Anthropic proxy endpoints.
type Handler struct {
	deps          Dependencies
	client        *http.Client
	tenant        string
	modes         ModeTracker
	static        staticPrompts
	tails         tailCache
	bypasses      bypassTracker
	bypassStore   bypassFingerprintStore
	bypassSlots   chan struct{}
	routes        *http.ServeMux
	recallSlots   chan struct{}
	compileSlots  chan struct{}
	auditSlots    chan struct{}
	cacheRecorder core.RetrievalAuditCacheRecorder
}

func NewHandler(deps Dependencies) *Handler {
	defaultClient := &http.Client{
		Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          100,
			MaxIdleConnsPerHost:   20,
			IdleConnTimeout:       90 * time.Second,
			TLSHandshakeTimeout:   5 * time.Second,
			ResponseHeaderTimeout: 60 * time.Second,
			ExpectContinueTimeout: time.Second,
		},
	}
	if deps.HTTPClient == nil {
		deps.HTTPClient = defaultClient
	}
	client := *deps.HTTPClient
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	client.Jar = nil

	tenant := deps.Config.TenantID
	if tenant == "" {
		tenant = core.DefaultTenantID
	}
	h := &Handler{
		deps: deps, tenant: tenant, client: &client, routes: http.NewServeMux(),
		recallSlots: make(chan struct{}, 64), compileSlots: make(chan struct{}, 64),
	}
	h.auditSlots = make(chan struct{}, 64)
	h.cacheRecorder, _ = deps.Retriever.(core.RetrievalAuditCacheRecorder)
	if h.cacheRecorder == nil {
		h.cacheRecorder, _ = deps.Ingestor.(core.RetrievalAuditCacheRecorder)
	}
	h.bypassStore, _ = deps.Ingestor.(bypassFingerprintStore)
	h.bypassSlots = make(chan struct{}, 64)
	h.routes.HandleFunc("POST /v1/chat/completions", h.forward)
	h.routes.HandleFunc("POST /v1/responses", h.forward)
	h.routes.HandleFunc("POST /anthropic/v1/messages", h.forward)
	h.routes.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"status":"ok"}`)
	})
	return h
}

func (h *Handler) Routes() http.Handler { return h.routes }

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.routes.ServeHTTP(w, r)
}

func (h *Handler) forward(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	origins := r.Header.Values("Origin")
	if len(origins) > 0 {
		allowed := h.deps.Config.AllowedOrigins
		if len(allowed) == 0 {
			allowed = defaultProxyAllowedOrigins
		}
		if len(origins) != 1 || !originAllowed(origins[0], allowed) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
	}
	if key := h.deps.Config.MemoryAPIKey; key != "" &&
		subtle.ConstantTimeCompare([]byte(key), []byte(r.Header.Get("X-Memory-Api-Key"))) != 1 {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxProxyRequestBytes)
	payload, err := io.ReadAll(r.Body)
	if err != nil {
		var limitErr *http.MaxBytesError
		if errors.As(err, &limitErr) {
			http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "cannot read request body", http.StatusBadRequest)
		return
	}
	body := asObject(payload)
	if body == nil {
		http.Error(w, "expected a JSON request object", http.StatusBadRequest)
		return
	}

	bypass := headerTrue(r.Header.Get("X-Memory-Bypass"))
	responses := r.URL.Path == "/v1/responses"
	anthropic := r.URL.Path == "/anthropic/v1/messages"
	streaming := string(body["stream"]) == "true"
	c := readConversation(body, responses)
	history, latest, turnCount := c.clean(h.strip)
	model := asString(body["model"])
	family := core.DetectModelFamily(model)
	if anthropic {
		clean, _, changed := transformText(body["system"], h.strip)
		if changed {
			body["system"], c.dirty = clean, true
		}
	}
	firstUser := firstUserText(history)
	bypassSession := sessionID(r, firstUser)
	redactor := credentialRedactor(r.Header, h.deps.Config.MemoryAPIKey, h.deps.Config.AdminAPIKey)
	if redactor != nil {
		bypassSession = redactor.Replace(bypassSession)
	}
	var mode core.PersonaMode
	var prompt core.CompiledPrompt
	var batch ingestBatch
	var degraded bool
	var recall core.RecallRequest
	if !bypass {
		batch = ingestBatch{
			history: history, session: bypassSession, channel: "proxy", model: model, family: family,
			redactor: redactor,
		}
		if anthropic {
			batch.channel = "anthropic_proxy"
		}
		var query string
		for _, turn := range history {
			if turn.role == "user" && strings.TrimSpace(turn.text) != "" {
				query = strings.TrimSpace(turn.text)
			}
		}
		workTools := sortTools(body) || h.deps.Config.ForceWorkMode || headerTrue(r.Header.Get("X-Pavo-Force-Work-Mode"))
		toolContinuation := len(history) > 0 && history[len(history)-1].role == "tool"
		var switched, compacted bool
		mode, switched, compacted = h.modes.observe(batch.session, r.Header.Get("X-Persona-Mode"), query,
			workTools, model, r.Header.Get("X-Prev-Model"), len(c.messages), toolContinuation)
		if anthropic && (mode != core.ModeIncognito || family == "claude") {
			batch.history = c.dropAssistantPrefill(batch.history)
		}
		if switched {
			c.summarizeHistory()
			if anthropic {
				latest = c.dropAnthropicThinking(latest)
			} else {
				latest = c.dropReasoningItems(latest)
			}
		}

		scopes := core.ResolveEffectiveScopes(requestedScopes(r.Header), mode, workTools)
		batch.scope = "general"
		if len(scopes) > 0 {
			batch.scope = scopes[0]
		}
		recall.TenantID, recall.QueryText, recall.AllowedScopes = h.tenant, query, scopes
		recall.ActiveMode, recall.HasWorkTools, recall.BudgetTokens = mode, workTools, 1500
		recall.TargetModel = model
		if batch.redactor != nil {
			recall.QueryText = batch.redactor.Replace(query)
			recall.TargetModel = batch.redactor.Replace(model)
		}
		outputField := "max_tokens"
		if responses {
			outputField = "max_output_tokens"
		} else if !anthropic && body["max_completion_tokens"] != nil {
			// Chat Completions also supports the newer limit field.
			outputField = "max_completion_tokens"
		}
		outputTokens := ensureOutputReserve(body, outputField, h.deps.Config.MinOutputTokens)
		opts := core.CompileOptions{
			ModelID: model, Mode: mode, TurnCount: turnCount, SwitchedModel: switched,
			Compacted: compacted || headerTrue(r.Header.Get("X-Context-Compacted")),
			QueryText: recall.QueryText, ToolsTokens: core.EstimateTokens(string(body["tools"])),
			MinOutputTokens: outputTokens,
		}
		cacheable := query != "" && mode != core.ModeIncognito
		var key [sha256.Size]byte
		var hit bool
		if cacheable {
			now := time.Now()
			// HistoryTokens grows with tool results. The proxy leaves MaxContextTokens
			// unset, so that estimate does not change the rendered prompt.
			key = hashTailKey(h.tenant, batch.session, query, string(mode), strings.Join(scopes, ","),
				strconv.FormatBool(workTools), family, model, strconv.FormatBool(switched),
				strconv.FormatBool(opts.Compacted), strconv.Itoa(turnCount), r.URL.Path,
				strconv.Itoa(opts.ToolsTokens), strconv.Itoa(outputTokens), now.UTC().Format(time.DateOnly),
				string(encode(r.Header.Values("Authorization"))), string(encode(r.Header.Values("X-Api-Key"))),
				string(encode(r.Header.Values("X-Memory-Api-Key"))), string(encode(r.Header.Values("X-Admin-Api-Key"))))
			prompt, hit = h.tails.get(key, now)
		}
		if !hit {
			if h.deps.Retriever != nil && recall.QueryText != "" && len(scopes) > 0 && mode != core.ModeIncognito {
				recall.RequestID, recall.AccessTrack = uuid.NewString(), "openai_proxy"
				if anthropic {
					recall.AccessTrack = "anthropic_proxy"
				}
			}
			opts.HistoryTokens = c.historyTokens()
			prompt, degraded = h.compile(r.Context(), opts, &recall)
			h.recordFinalPrompt(recall, prompt)
			if cacheable && !degraded && !promptContainsCredential(prompt, batch.redactor) {
				h.tails.put(key, prompt, time.Now())
			}
		}
		batch.commit = prompt.PersonaCommitSHA
		if anthropic {
			c.injectAnthropic(prompt, latest)
		} else {
			c.inject(prompt, family, model, latest)
			applyOverrides(body, prompt.WireOverrides, family, responses)
		}
	} else {
		h.recordBypass(r.Context(), bypassSession, h.turnFingerprints(history))
		if anthropic {
			bypassMode := explicitMode(r.Header.Get("X-Persona-Mode"))
			if bypassMode == "" {
				bypassMode = commandMode(c.latestUserText(latest))
			}
			if bypassMode != core.ModeIncognito || family == "claude" {
				c.dropAssistantPrefill(history)
			}
			if prev := r.Header.Get("X-Prev-Model"); prev != "" && core.DetectModelFamily(prev) != family {
				c.dropAnthropicThinking(latest)
			}
		}
	}
	c.save()
	if !bypass || c.dirty {
		payload = encode(body)
	}
	if headerTrue(r.Header.Get("X-Memory-Diagnostics")) {
		prefix := prompt.PrefixCacheKey
		if batch.redactor != nil && batch.redactor.Replace(prefix) != prefix {
			prefix = ""
		}
		writeDiagnostics(w.Header(), mode, prefix, degraded, bypass, time.Since(started))
	}

	upstreamURL, err := h.upstreamURL(r.URL)
	if err != nil {
		http.Error(w, "invalid upstream configuration", http.StatusBadGateway)
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), r.Method, upstreamURL, bytes.NewReader(payload))
	if err != nil {
		http.Error(w, "invalid upstream request", http.StatusBadGateway)
		return
	}
	copyHeaders(req.Header, r.Header, true)
	req.Header.Set("Accept-Encoding", "identity")

	resp, err := h.client.Do(req)
	if err != nil {
		http.Error(w, "upstream request failed", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	copyHeaders(w.Header(), resp.Header, false)

	var reply string
	var complete bool
	var usage cacheUsage
	isSSE := strings.HasPrefix(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream")
	shouldIngest := !bypass && mode != core.ModeIncognito && resp.StatusCode < http.StatusBadRequest &&
		h.deps.Ingestor != nil && h.deps.Defense != nil
	shouldAudit := recall.RequestID != "" && h.cacheRecorder != nil && resp.StatusCode < http.StatusBadRequest
	shouldBypassCapture := bypass && resp.StatusCode < http.StatusBadRequest
	if isSSE || (streaming && resp.StatusCode < http.StatusBadRequest) {
		w.Header().Set("X-Accel-Buffering", "no")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(resp.StatusCode)
		capture := sseCapture{maxBytes: maxProxyCaptureBytes, parse: captureOpenAIEvent}
		if anthropic {
			capture.parse = captureAnthropicEvent
		}
		reply, complete = teeSSE(w, resp.Body, shouldIngest || shouldAudit || shouldBypassCapture, &capture)
		if shouldBypassCapture {
			complete = complete && capture.done
		}
		usage = capture.usage
	} else {
		capBuf := &boundedBuffer{limit: maxProxyCaptureBytes}
		w.WriteHeader(resp.StatusCode)
		_, copyErr := io.Copy(io.MultiWriter(w, capBuf), resp.Body)
		complete = copyErr == nil && !capBuf.truncated
		data := capBuf.buf.Bytes()
		if complete && shouldAudit {
			response := asObject(data)
			if anthropic {
				usage = anthropicCacheUsage(response)
			} else {
				usage = openAICacheUsage(response)
			}
		}
		if complete && (shouldIngest || shouldBypassCapture) {
			if anthropic {
				reply = anthropicReplyText(data)
			} else {
				reply = replyText(data)
			}
		}
	}

	if shouldAudit && (usage.read > 0 || usage.write > 0) {
		h.backgroundAudit(func(ctx context.Context) {
			_ = h.cacheRecorder.RecordRetrievalCacheUsage(ctx, h.tenant, recall.RequestID, usage.read, usage.write)
		})
	}
	if bypass {
		switch {
		case !complete:
			h.recordBypass(r.Context(), bypassSession, []string{incompleteBypassSentinel})
		case strings.TrimSpace(reply) != "":
			h.recordBypass(r.Context(), bypassSession, []string{turnFingerprint("assistant", reply, h.strip)})
		}
	}
	if complete && shouldIngest {
		var safe bool
		batch.history, safe = h.filterReplay(r.Context(), bypassSession, batch.history)
		if !safe {
			return
		}
		batch.reply = reply
		if batch.redactor != nil {
			batch.model = batch.redactor.Replace(batch.model)
			batch.scope = batch.redactor.Replace(batch.scope)
			batch.commit = batch.redactor.Replace(batch.commit)
		}
		go h.ingest(batch)
	}
}

type retrievalPromptRecorder interface {
	RecordRetrievalPrompt(ctx context.Context, tenantID, requestID, commit, prefix string) error
}

func (h *Handler) recordFinalPrompt(req core.RecallRequest, prompt core.CompiledPrompt) {
	recorder, ok := h.cacheRecorder.(retrievalPromptRecorder)
	if !ok || req.RequestID == "" || req.PersonaCommitSHA == prompt.PersonaCommitSHA && req.PrefixCacheKey == prompt.PrefixCacheKey {
		return
	}
	h.backgroundAudit(func(ctx context.Context) {
		_ = recorder.RecordRetrievalPrompt(ctx, req.TenantID, req.RequestID, prompt.PersonaCommitSHA, prompt.PrefixCacheKey)
	})
}

func (h *Handler) backgroundAudit(run func(context.Context)) {
	select {
	case h.auditSlots <- struct{}{}:
	default:
		return
	}
	go func() {
		defer func() { <-h.auditSlots }()
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		run(ctx)
	}()
}

func (h *Handler) upstreamURL(incoming *url.URL) (string, error) {
	rawBase := h.deps.Config.UpstreamOpenAIBaseURL
	path := incoming.Path
	if path == "/anthropic/v1/messages" {
		path = "/v1/messages"
		rawBase = h.deps.Config.UpstreamAnthropicBaseURL
		if rawBase == "" {
			rawBase = "https://api.anthropic.com"
		}
	} else if rawBase == "" {
		rawBase = "https://api.openai.com"
	}
	base, err := url.Parse(rawBase)
	if err != nil {
		return "", err
	}
	if (base.Scheme != "http" && base.Scheme != "https") || base.Host == "" || base.User != nil {
		return "", errors.New("invalid upstream URL")
	}
	if strings.HasSuffix(strings.TrimRight(base.Path, "/"), "/v1") {
		path = strings.TrimPrefix(path, "/v1")
	}
	target := base.JoinPath(path)
	if target.RawQuery != "" && incoming.RawQuery != "" {
		target.RawQuery += "&"
	}
	target.RawQuery += incoming.RawQuery
	return target.String(), nil
}

func copyHeaders(dst, src http.Header, request bool) {
	connectionFields := make(map[string]bool)
	for _, value := range src.Values("Connection") {
		for _, field := range strings.Split(value, ",") {
			connectionFields[strings.ToLower(strings.TrimSpace(field))] = true
		}
	}
	for key, values := range src {
		name := strings.ToLower(key)
		if connectionFields[name] || strings.HasPrefix(name, "x-memory-") ||
			strings.HasPrefix(name, "x-vitacore-") || strings.HasPrefix(name, "x-pavo-") ||
			name == "x-admin-api-key" {
			continue
		}
		switch name {
		case "connection", "proxy-connection", "keep-alive", "proxy-authorization", "proxy-authenticate",
			"te", "trailer", "transfer-encoding", "upgrade", "x-session-id", "x-persona-mode", "x-prev-model", "x-context-compacted",
			"cookie", "set-cookie":
			continue
		case "authorization", "x-api-key":
			if !request {
				continue
			}
		case "content-length":
			if request {
				continue
			}
		}
		dst[key] = append([]string(nil), values...)
	}
}

func headerTrue(s string) bool { return strings.EqualFold(strings.TrimSpace(s), "true") }

func requestedScopes(headers http.Header) []string {
	var scopes []string
	for _, value := range headers.Values("X-Memory-Scope") {
		for _, scope := range strings.Split(value, ",") {
			if scope = strings.TrimSpace(scope); scope != "" {
				scopes = append(scopes, scope)
			}
		}
	}
	return scopes
}

func sessionID(r *http.Request, firstUser string) string {
	if explicit := strings.TrimSpace(r.Header.Get("X-Session-Id")); explicit != "" {
		return explicit
	}
	if firstUser == "" {
		return "default-session"
	}
	client, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		client = r.RemoteAddr
	}
	hash := sha256.Sum256([]byte(client + "\x00" + r.UserAgent() + "\x00" + firstUser))
	return "session-" + hex.EncodeToString(hash[:])
}

func credentialRedactor(headers http.Header, memoryKey, adminKey string) *strings.Replacer {
	var pairs []string
	for _, name := range []string{"X-Api-Key", "X-Memory-Api-Key", "X-Admin-Api-Key"} {
		for _, value := range headers.Values(name) {
			if value != "" {
				pairs = append(pairs, value, "[REDACTED]")
			}
		}
	}
	for _, value := range headers.Values("Authorization") {
		if value != "" {
			pairs = append(pairs, value, "[REDACTED]")
			if _, token, ok := strings.Cut(value, " "); ok && strings.TrimSpace(token) != "" {
				pairs = append(pairs, strings.TrimSpace(token), "[REDACTED]")
			}
		}
	}
	for _, secret := range []string{memoryKey, adminKey} {
		if secret != "" {
			pairs = append(pairs, secret, "[REDACTED]")
		}
	}
	if len(pairs) == 0 {
		return nil
	}
	return strings.NewReplacer(pairs...)
}

var defaultProxyAllowedOrigins = []string{
	"http://localhost", "https://localhost", "http://127.0.0.1", "https://127.0.0.1",
}

func originAllowed(origin string, allowedOrigins []string) bool {
	actual := parseProxyOrigin(origin)
	if actual == nil {
		return false
	}
	for _, value := range allowedOrigins {
		allowed := parseProxyOrigin(value)
		if allowed == nil || actual.Scheme != allowed.Scheme ||
			!strings.EqualFold(actual.Hostname(), allowed.Hostname()) {
			continue
		}
		if actual.Port() == allowed.Port() {
			return true
		}
		switch strings.ToLower(allowed.Hostname()) {
		case "localhost", "127.0.0.1", "::1":
			if allowed.Port() == "" {
				return true
			}
		}
	}
	return false
}

func parseProxyOrigin(value string) *url.URL {
	if strings.ContainsAny(value, "*, \t\r\n") {
		return nil
	}
	u, err := url.Parse(value)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		u.User != nil || u.Path != "" || u.ForceQuery || u.RawQuery != "" ||
		strings.Contains(value, "#") || strings.HasSuffix(u.Host, ":") {
		return nil
	}
	return u
}

type boundedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	if b.limit <= 0 {
		b.truncated = true
		return len(p), nil
	}
	remain := b.limit - b.buf.Len()
	if remain <= 0 {
		b.truncated = true
		return len(p), nil
	}
	if len(p) > remain {
		b.buf.Write(p[:remain])
		b.truncated = true
		return len(p), nil
	}
	b.buf.Write(p)
	return len(p), nil
}

type bypassTracker struct {
	mu           sync.Mutex
	sessions     map[string]map[string]struct{}
	order        map[string][]string
	sessionOrder []string
}

func firstUserText(history []historyTurn) string {
	for _, turn := range history {
		if turn.role == "user" {
			return strings.TrimSpace(turn.text)
		}
	}
	return ""
}

func turnFingerprint(role, text string, strip func(string) string) string {
	if strip != nil {
		text = strip(text)
	}
	sum := sha256.Sum256([]byte(role + "\x00" + strings.TrimSpace(text)))
	return hex.EncodeToString(sum[:])
}

func (h *Handler) turnFingerprints(turns []historyTurn) []string {
	fingerprints := make([]string, 0, len(turns))
	for _, turn := range turns {
		if strings.TrimSpace(turn.text) != "" {
			fingerprints = append(fingerprints, turnFingerprint(turn.role, turn.text, h.strip))
		}
	}
	return fingerprints
}

func (h *Handler) recordBypass(ctx context.Context, session string, fingerprints []string) bool {
	if len(fingerprints) == 0 {
		return true
	}
	h.bypasses.mark(session, fingerprints)
	if h.bypassStore == nil {
		return true
	}
	// A client disconnect can be the reason we need to record an incomplete capture.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 200*time.Millisecond)
	defer cancel()
	return h.bypassStore.RecordBypassFingerprints(ctx, h.tenant, session, fingerprints) == nil
}

func (t *bypassTracker) mark(session string, fingerprints []string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.sessions == nil {
		t.sessions = make(map[string]map[string]struct{})
		t.order = make(map[string][]string)
	}
	set := t.sessions[session]
	if set == nil {
		if len(t.sessions) >= 256 {
			oldest := t.sessionOrder[0]
			t.sessionOrder = t.sessionOrder[1:]
			delete(t.sessions, oldest)
			delete(t.order, oldest)
		}
		set = make(map[string]struct{})
		t.sessions[session] = set
		t.sessionOrder = append(t.sessionOrder, session)
	}
	for _, fp := range fingerprints {
		if _, exists := set[fp]; exists {
			continue
		}
		set[fp] = struct{}{}
		// The guard must survive fingerprint eviction until a complete follow-up.
		if fp == incompleteBypassSentinel {
			continue
		}
		if len(t.order[session]) >= 256 {
			delete(set, t.order[session][0])
			t.order[session] = t.order[session][1:]
		}
		t.order[session] = append(t.order[session], fp)
	}
}

func (t *bypassTracker) fingerprints(session string) map[string]struct{} {
	t.mu.Lock()
	defer t.mu.Unlock()
	return maps.Clone(t.sessions[session])
}

func (t *bypassTracker) clearIncomplete(session string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.sessions[session], incompleteBypassSentinel)
}

func (h *Handler) clearIncompleteBypass(ctx context.Context, session string) {
	if h.bypassStore != nil {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 200*time.Millisecond)
		defer cancel()
		if err := h.bypassStore.ClearBypassFingerprint(ctx, h.tenant, session, incompleteBypassSentinel); err != nil {
			return
		}
	}
	h.bypasses.clearIncomplete(session)
}

func (h *Handler) filterReplay(ctx context.Context, session string, history []historyTurn) ([]historyTurn, bool) {
	var persisted []string
	if h.bypassStore != nil {
		readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 50*time.Millisecond)
		var ok bool
		persisted, ok = bounded(readCtx, h.bypassSlots, func() ([]string, error) {
			return h.bypassStore.ListBypassFingerprints(readCtx, h.tenant, session)
		})
		cancel()
		if !ok {
			// A partial fingerprint set cannot establish that the transcript is safe to ingest.
			return nil, false
		}
	}
	set := h.bypasses.fingerprints(session)
	if set == nil && len(persisted) != 0 {
		set = make(map[string]struct{}, len(persisted))
	}
	for _, fp := range persisted {
		set[fp] = struct{}{}
	}
	if len(set) == 0 {
		return history, true
	}
	if _, incomplete := set[incompleteBypassSentinel]; incomplete {
		lastUser := -1
		for i := len(history) - 1; i >= 0; i-- {
			if history[i].role == "user" {
				lastUser = i
				break
			}
		}
		var latest []historyTurn
		if lastUser >= 0 {
			turn := history[lastUser]
			if _, bypassed := set[turnFingerprint(turn.role, turn.text, h.strip)]; !bypassed {
				latest = []historyTurn{turn}
			}
		}
		// Remember excluded turns so subsequent cumulative requests cannot replay them.
		fingerprints := make([]string, 0, len(history))
		for i, turn := range history {
			if i != lastUser && strings.TrimSpace(turn.text) != "" {
				fingerprints = append(fingerprints, turnFingerprint(turn.role, turn.text, h.strip))
			}
		}
		if h.recordBypass(ctx, session, fingerprints) {
			h.clearIncompleteBypass(ctx, session)
		}
		return latest, true
	}
	out := make([]historyTurn, 0, len(history))
	for _, turn := range history {
		if _, bypassed := set[turnFingerprint(turn.role, turn.text, h.strip)]; !bypassed {
			out = append(out, turn)
		}
	}
	return out, true
}

func writeDiagnostics(header http.Header, mode core.PersonaMode, prefix string, degraded, bypass bool, latency time.Duration) {
	header.Set("X-VitaCore-Degraded", strconv.FormatBool(degraded))
	header.Set("X-VitaCore-Latency-Ms", strconv.FormatInt(latency.Milliseconds(), 10))
	header.Set("X-VitaCore-Mode", string(mode))
	if len(prefix) > 128 || strings.ContainsFunc(prefix, func(r rune) bool { return r <= ' ' || r >= 127 }) {
		prefix = ""
	}
	header.Set("X-VitaCore-Prefix-Key", prefix)
	header.Set("X-VitaCore-Bypass", strconv.FormatBool(bypass))
}

var ephemeralOpening = regexp.MustCompile(`<vitacore_ephemeral(?:[\t\r\n ][^>]*)?>`)

func (h *Handler) strip(text string) string {
	if h.deps.Defense != nil {
		text = h.deps.Defense.StripEphemeralBlocks(text)
	}
	const close = "</vitacore_ephemeral>"
	for {
		open := ephemeralOpening.FindStringIndex(text)
		if open == nil {
			return text
		}
		before, after := text[:open[0]], text[open[1]:]
		_, rest, found := strings.Cut(after, close)
		if !found {
			return before
		}
		text = before + rest
	}
}
