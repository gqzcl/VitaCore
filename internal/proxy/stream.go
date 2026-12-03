package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/vitacore/vitacore/internal/core"
)

const maxSSECaptureBytes = 2 << 20

type sseCapture struct {
	line      []byte
	data      []byte
	text      strings.Builder
	maxBytes  int
	truncated bool
	failed    bool
	done      bool
	sawDelta  bool
	usage     cacheUsage
	name      string
	parse     func(*sseCapture, string, object)
}

func (s *sseCapture) limitBytes() int {
	if s.maxBytes > 0 {
		return s.maxBytes
	}
	return maxSSECaptureBytes
}

func (s *sseCapture) add(chunk []byte) {
	if s.truncated {
		return
	}
	limit := s.limitBytes()
	if len(s.line)+len(s.data)+s.text.Len()+len(chunk) > limit {
		s.truncated = true
		s.line = s.line[:0]
		s.data = s.data[:0]
		s.name = ""
		return
	}
	for len(chunk) > 0 {
		line, rest, complete := bytes.Cut(chunk, []byte("\n"))
		s.line = append(s.line, line...)
		if !complete {
			return
		}
		s.readLine()
		chunk = rest
	}
}

func (s *sseCapture) readLine() {
	line := bytes.TrimSuffix(s.line, []byte("\r"))
	switch {
	case len(line) == 0:
		s.event()
	case bytes.HasPrefix(line, []byte("event:")):
		s.name = string(bytes.TrimSpace(line[len("event:"):]))
	case bytes.HasPrefix(line, []byte("data:")):
		if len(s.data) != 0 {
			s.data = append(s.data, '\n')
		}
		s.data = append(s.data, bytes.TrimPrefix(line[len("data:"):], []byte(" "))...)
	}
	s.line = s.line[:0]
}

func (s *sseCapture) event() {
	if bytes.Equal(bytes.TrimSpace(s.data), []byte("[DONE]")) {
		s.done = true
	} else if len(s.data) != 0 || s.name != "" {
		s.parse(s, s.name, asObject(s.data))
		if s.text.Len() > s.limitBytes() {
			s.truncated = true
		}
	}
	s.data = s.data[:0]
	s.name = ""
}

type cacheUsage struct{ read, write int }

func usageCount(value json.RawMessage) int {
	var count int
	if err := json.Unmarshal(value, &count); err != nil {
		return 0
	}
	return max(0, count)
}

func (u *cacheUsage) merge(next cacheUsage) {
	u.read, u.write = max(u.read, next.read), max(u.write, next.write)
}

func openAICacheUsage(response object) cacheUsage {
	usage := asObject(response["usage"])
	return cacheUsage{read: max(
		usageCount(asObject(usage["prompt_tokens_details"])["cached_tokens"]),
		usageCount(asObject(usage["input_tokens_details"])["cached_tokens"]),
	)}
}

func captureOpenAIEvent(s *sseCapture, _ string, event object) {
	s.usage.merge(openAICacheUsage(event))
	s.usage.merge(openAICacheUsage(asObject(event["response"])))
	switch asString(event["type"]) {
	case "response.output_text.delta":
		s.text.WriteString(asString(event["delta"]))
		s.sawDelta = true
	case "response.completed":
		s.done = true
		if !s.sawDelta {
			s.text.WriteString(replyText(event["response"]))
		}
	case "error", "response.failed", "response.incomplete":
		s.failed = true
	default:
		if asString(event["object"]) == "chat.completion.chunk" || event["choices"] != nil {
			choice := firstChoice(event)
			if reason := asString(choice["finish_reason"]); reason == "content_filter" {
				s.failed = true
			} else if reason != "" {
				s.done = true
			}
			_, delta, _ := transformText(asObject(choice["delta"])["content"], nil)
			s.text.WriteString(delta)
		}
		if errorValue := event["error"]; len(errorValue) != 0 && string(errorValue) != "null" {
			s.failed = true
		}
	}
}

// teeSSE forwards upstream bytes before parsing any part of the chunk.
func teeSSE(w http.ResponseWriter, upstream io.Reader, collect bool, capture *sseCapture) (string, bool) {
	buf := make([]byte, 32*1024)
	controller := http.NewResponseController(w)
	for {
		n, err := upstream.Read(buf)
		if n > 0 {
			written, writeErr := w.Write(buf[:n])
			if writeErr != nil || written != n {
				return "", false
			}
			if flushErr := controller.Flush(); flushErr != nil {
				return "", false
			}
			if collect {
				capture.add(buf[:n])
			}
		}
		if err == io.EOF {
			if !capture.truncated {
				if len(capture.line) > 0 {
					capture.readLine()
				}
				capture.event()
			}
			return capture.text.String(), !capture.failed && !capture.truncated
		}
		if err != nil {
			return "", false
		}
	}
}

func firstChoice(response object) object {
	var choices []json.RawMessage
	if json.Unmarshal(response["choices"], &choices) == nil && len(choices) > 0 {
		return asObject(choices[0])
	}
	return nil
}

func replyText(raw []byte) string {
	response := asObject(raw)
	if message := asObject(firstChoice(response)["message"]); message != nil {
		_, text, _ := transformText(message["content"], nil)
		return text
	}
	if text := asString(response["output_text"]); text != "" {
		return text
	}
	var output []json.RawMessage
	_ = json.Unmarshal(response["output"], &output)
	var reply strings.Builder
	for _, raw := range output {
		item := asObject(raw)
		if asString(item["type"]) == "message" && asString(item["role"]) == "assistant" {
			_, text, _ := transformText(item["content"], nil)
			reply.WriteString(text)
		}
	}
	return reply.String()
}

type ingestBatch struct {
	history  []historyTurn
	reply    string
	session  string
	scope    string
	channel  string
	model    string
	family   string
	commit   string
	redactor *strings.Replacer
}

func (h *Handler) ingest(batch ingestBatch) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if h.deps.OnIngestDone != nil {
		defer h.deps.OnIngestDone()
	}

	turns := append(batch.history, historyTurn{role: "assistant", text: batch.reply})
	records := make([]core.TurnIngestRecord, 0, len(turns))
	var previousHash string
	for _, turn := range turns {
		text := strings.TrimSpace(h.strip(turn.text))
		if batch.redactor != nil {
			text = batch.redactor.Replace(text)
		}
		if text == "" {
			continue
		}
		trust := core.TrustExternalUntrusted
		switch turn.role {
		case "user":
			trust = core.TrustUserExplicit
		case "assistant":
			trust = core.TrustAssistantDerived
		}
		meta := core.SanitizedTurn{
			TenantID: h.tenant, SessionID: batch.session, SessionKind: "interactive",
			ScopeDomain: batch.scope, Channel: batch.channel, Role: turn.role,
			ModelFamily: batch.family, ModelID: batch.model, TrustTier: trust,
		}
		sanitized, err := h.deps.Defense.SanitizeTurn(ctx, text, previousHash, meta)
		if err != nil {
			return
		}
		previousHash = sanitized.TurnChainHash
		records = append(records, core.TurnIngestRecord{
			TenantID: meta.TenantID, SessionID: meta.SessionID, SessionKind: meta.SessionKind,
			ScopeDomain: meta.ScopeDomain, Channel: meta.Channel, Role: meta.Role,
			ModelFamily: meta.ModelFamily, ModelID: meta.ModelID, PersonaCommitSHA: batch.commit,
			RawContent: sanitized.CleanContent, TrustTier: meta.TrustTier,
			TokenCount: core.EstimateTokens(sanitized.CleanContent),
		})
	}
	if len(records) > 0 && ctx.Err() == nil {
		// The ingestor owns the atomic write and recomputes idempotency hashes from the full sequence.
		if _, err := h.deps.Ingestor.IngestTurnsAtomic(ctx, records, "extract_turns"); err != nil {
			slog.Warn("proxy turn ingestion failed", "session", batch.session, "err", err)
		}
	}
}
