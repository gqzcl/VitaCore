package proxy

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/vitacore/vitacore/internal/core"
)

func (c *conversation) injectAnthropic(prompt core.CompiledPrompt, latest int) {
	if shell := prompt.StaticSystemShell; shell != "" {
		first := encode(object{
			"type": encode("text"), "text": encode(shell),
			"cache_control": encode(object{"type": encode("ephemeral")}),
		})
		var system []json.RawMessage
		if userSystem := asString(c.body["system"]); userSystem != "" {
			system = []json.RawMessage{encode(object{"type": encode("text"), "text": encode(userSystem)})}
		} else {
			_ = json.Unmarshal(c.body["system"], &system)
		}
		c.body["system"] = encode(append([]json.RawMessage{first}, system...))
	}
	c.appendTail(prompt.EphemeralTailText, "text", latest)
}

func (c *conversation) dropAssistantPrefill(history []historyTurn) []historyTurn {
	for len(c.messages) > 0 && asString(asObject(c.messages[len(c.messages)-1])["role"]) == "assistant" {
		c.messages = c.messages[:len(c.messages)-1]
		history = history[:len(history)-1]
		c.dirty = true
	}
	return history
}

func (c *conversation) dropAnthropicThinking(latestUser int) int {
	messages := c.messages[:0]
	for i, raw := range c.messages {
		message := asObject(raw)
		var parts []json.RawMessage
		if json.Unmarshal(message["content"], &parts) == nil {
			kept := parts[:0]
			for _, part := range parts {
				switch asString(asObject(part)["type"]) {
				case "thinking", "redacted_thinking":
					continue
				}
				kept = append(kept, part)
			}
			if len(kept) != len(parts) {
				c.dirty = true
				if len(kept) == 0 && asString(message["role"]) == "assistant" {
					continue
				}
				message["content"] = encode(kept)
				raw = encode(message)
			}
		}
		if i == latestUser {
			latestUser = len(messages)
		}
		messages = append(messages, raw)
	}
	c.messages = messages
	return latestUser
}

func anthropicReplyText(raw []byte) string {
	var blocks []json.RawMessage
	_ = json.Unmarshal(asObject(raw)["content"], &blocks)
	var reply strings.Builder
	for _, block := range blocks {
		part := asObject(block)
		if asString(part["type"]) == "text" {
			reply.WriteString(asString(part["text"]))
		}
	}
	return reply.String()
}

func teeAnthropicStream(w http.ResponseWriter, upstream io.Reader, collect bool) (string, bool) {
	return teeSSE(w, upstream, collect, &sseCapture{parse: captureAnthropicEvent})
}

func anthropicCacheUsage(response object) cacheUsage {
	usage := asObject(response["usage"])
	return cacheUsage{
		read:  usageCount(usage["cache_read_input_tokens"]),
		write: usageCount(usage["cache_creation_input_tokens"]),
	}
}

func captureAnthropicEvent(s *sseCapture, name string, event object) {
	s.usage.merge(anthropicCacheUsage(event))
	s.usage.merge(anthropicCacheUsage(asObject(event["message"])))
	kind := asString(event["type"])
	if name == "error" || kind == "error" {
		s.failed = true
		return
	}
	if name == "message_stop" || kind == "message_stop" {
		s.done = true
	}
	if kind == "content_block_delta" || kind == "" && name == "content_block_delta" {
		delta := asObject(event["delta"])
		if asString(delta["type"]) == "text_delta" {
			s.text.WriteString(asString(delta["text"]))
		}
	}
}
