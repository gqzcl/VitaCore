package proxy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/vitacore/vitacore/internal/config"
	"github.com/vitacore/vitacore/internal/core"
)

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
	if key := h.deps.Config.MemoryAPIKey; key != "" &&
		subtle.ConstantTimeCompare([]byte(key), []byte(r.Header.Get("X-Memory-Api-Key"))) != 1 {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	payload, err := io.ReadAll(r.Body)
	if err != nil {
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
	var mode core.PersonaMode
	var prompt core.CompiledPrompt
	var batch ingestBatch
	var degraded bool
	var recall core.RecallRequest
	if !bypass {
		batch = ingestBatch{
			history: history, channel: "proxy", model: model, family: family,
			redactor: credentialRedactor(r.Header, h.deps.Config.MemoryAPIKey),
		}
		if anthropic {
			batch.channel = "anthropic_proxy"
		}
		var first, query string
		for _, turn := range history {
			if turn.role == "user" {
				if first == "" {
					first = strings.TrimSpace(turn.text)
				}
				query = strings.TrimSpace(turn.text)
			}
		}
		batch.session = sessionID(r, first)
		if batch.redactor != nil {
			batch.session = batch.redactor.Replace(batch.session)
		}
		workTools := sortTools(body)
		var switched, compacted bool
		mode, switched, compacted = h.modes.observe(batch.session, r.Header.Get("X-Persona-Mode"), query,
			workTools, model, r.Header.Get("X-Prev-Model"), len(c.messages))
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
		if batch.redactor != nil {
			query = batch.redactor.Replace(query)
		}
		if h.deps.Retriever != nil && query != "" && len(scopes) > 0 && mode != core.ModeIncognito {
			track := "openai_proxy"
			if anthropic {
				track = "anthropic_proxy"
			}
			recall.RequestID, recall.AccessTrack = uuid.NewString(), track
		}
		recall.TenantID, recall.QueryText, recall.AllowedScopes = h.tenant, query, scopes
		recall.ActiveMode, recall.HasWorkTools, recall.BudgetTokens = mode, workTools, 1500
		recall.TargetModel = model
		if batch.redactor != nil {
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
		prompt, degraded = h.compile(r.Context(), core.CompileOptions{
			ModelID: model, Mode: mode, TurnCount: turnCount, SwitchedModel: switched,
			Compacted: compacted || headerTrue(r.Header.Get("X-Context-Compacted")),
			QueryText: query, ToolsTokens: core.EstimateTokens(string(body["tools"])),
			HistoryTokens: c.historyTokens(), MinOutputTokens: outputTokens,
		}, &recall)
		h.recordFinalPrompt(recall, prompt)
		batch.commit = prompt.PersonaCommitSHA
		if anthropic {
			c.injectAnthropic(prompt, latest)
		} else {
			c.inject(prompt, family, model, latest)
			applyOverrides(body, prompt.WireOverrides, family, responses)
		}
	} else if anthropic {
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
	if isSSE || (streaming && resp.StatusCode < http.StatusBadRequest) {
		w.Header().Set("X-Accel-Buffering", "no")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(resp.StatusCode)
		capture := sseCapture{parse: captureOpenAIEvent}
		if anthropic {
			capture.parse = captureAnthropicEvent
		}
		reply, complete = teeSSE(w, resp.Body, shouldIngest || shouldAudit, &capture)
		usage = capture.usage
	} else {
		data, readErr := io.ReadAll(resp.Body)
		w.WriteHeader(resp.StatusCode)
		n, writeErr := w.Write(data)
		complete = readErr == nil && writeErr == nil && n == len(data)
		if complete && shouldAudit {
			response := asObject(data)
			if anthropic {
				usage = anthropicCacheUsage(response)
			} else {
				usage = openAICacheUsage(response)
			}
		}
		if complete && shouldIngest {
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
	if complete && shouldIngest {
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
		if connectionFields[name] || strings.HasPrefix(name, "x-memory-") || strings.HasPrefix(name, "x-vitacore-") {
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

func credentialRedactor(headers http.Header, memoryKey string) *strings.Replacer {
	var pairs []string
	for _, name := range []string{"X-Api-Key", "Anthropic-Version", "Anthropic-Beta"} {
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
	if memoryKey != "" {
		pairs = append(pairs, memoryKey, "[REDACTED]")
	}
	if len(pairs) == 0 {
		return nil
	}
	return strings.NewReplacer(pairs...)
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
