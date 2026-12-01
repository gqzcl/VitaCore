package proxy

import (
	"encoding/json"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/vitacore/vitacore/internal/core"
)

type object = map[string]json.RawMessage

type conversation struct {
	body       object
	key        string
	messages   []json.RawMessage
	shortInput bool
	dirty      bool
}

type historyTurn struct {
	role string
	text string
}

func readConversation(body object, responses bool) conversation {
	c := conversation{body: body, key: "messages"}
	if responses {
		c.key = "input"
	}
	if responses {
		var input string
		if raw := body[c.key]; len(raw) > 0 && raw[0] == '"' && json.Unmarshal(raw, &input) == nil {
			c.shortInput = true
			c.messages = []json.RawMessage{encode(object{"role": encode("user"), "content": encode(input)})}
			return c
		}
	}
	_ = json.Unmarshal(body[c.key], &c.messages)
	return c
}

func (c *conversation) save() {
	if !c.dirty {
		return
	}
	if c.shortInput {
		c.body[c.key] = asObject(c.messages[0])["content"]
		return
	}
	c.body[c.key] = encode(c.messages)
}

// clean snapshots textual history before modifying the wire representation for the next model.
func (c *conversation) clean(strip func(string) string) (history []historyTurn, latestUser int, userCount int) {
	latestUser = -1
	for i, raw := range c.messages {
		msg := asObject(raw)
		role := asString(msg["role"])
		itemType := asString(msg["type"])
		if itemType == "function_call_output" && role == "" {
			role = "tool"
		}

		changed := false
		if role == "assistant" {
			for _, key := range []string{"reasoning_content", "reasoning"} {
				if _, ok := msg[key]; ok {
					delete(msg, key)
					changed = true
				}
			}
		}
		key := "content"
		if itemType == "function_call_output" {
			key = "output"
		}
		content, text, contentChanged := transformText(msg[key], strip)
		if contentChanged {
			msg[key], changed = content, true
		}

		if role == "user" {
			latestUser = i
			userCount++
		}
		if role == "user" || role == "assistant" || role == "tool" {
			history = append(history, historyTurn{role: role, text: text})
		}
		if changed {
			c.messages[i], c.dirty = encode(msg), true
		}
	}
	if instructions, ok := c.body["instructions"]; ok {
		if clean, _, changed := transformText(instructions, strip); changed {
			c.body["instructions"], c.dirty = clean, true
		}
	}
	return history, latestUser, userCount
}

// Responses can replay opaque reasoning items to the same family with store disabled.
func (c *conversation) dropReasoningItems() {
	if c.key != "input" {
		return
	}
	kept := c.messages[:0]
	for _, item := range c.messages {
		if asString(asObject(item)["type"]) == "reasoning" {
			c.dirty = true
			continue
		}
		kept = append(kept, item)
	}
	c.messages = kept
}

func (c *conversation) summarizeHistory() {
	recent := 0
	for i := len(c.messages) - 1; i >= 0; i-- {
		msg := asObject(c.messages[i])
		if asString(msg["role"]) != "assistant" {
			continue
		}
		recent++
		if recent <= 2 {
			continue
		}
		_, text, _ := transformText(msg["content"], nil)
		if utf8.RuneCountInString(text) <= 280 {
			continue
		}
		summary := summarize(text)
		content, _, _ := transformText(msg["content"], func(string) string {
			replacement := summary
			summary = ""
			return replacement
		})
		msg["content"] = content
		c.messages[i], c.dirty = encode(msg), true
	}
}

// summarize uses an extractive first sentence so it neither invents a claim nor calls an LLM.
func summarize(text string) string {
	runes := []rune(strings.Join(strings.Fields(text), " "))
	for i, r := range runes {
		if i == 240 {
			return string(runes[:i]) + "…"
		}
		if strings.ContainsRune("。！？!?", r) || (r == '.' && (i+1 == len(runes) || runes[i+1] == ' ')) {
			return string(runes[:i+1])
		}
	}
	return string(runes)
}

func (c *conversation) inject(prompt core.CompiledPrompt, family, model string, latestUser int) {
	if tail := prompt.EphemeralTailText; tail != "" && latestUser >= 0 {
		msg := asObject(c.messages[latestUser])
		if !strings.HasPrefix(strings.TrimSpace(tail), "<vitacore_ephemeral>") {
			tail = "<vitacore_ephemeral>\n" + tail + "\n</vitacore_ephemeral>"
		}
		partType := "text"
		if c.key == "input" {
			partType = "input_text"
		}
		msg["content"] = extendText(msg["content"], partType, tail, false)
		c.messages[latestUser], c.dirty = encode(msg), true
	}
	if shell := prompt.StaticSystemShell; shell != "" {
		if c.key == "input" {
			c.body["instructions"] = extendText(c.body["instructions"], "input_text", shell, true)
			return
		}
		role := "system"
		model = strings.ToLower(strings.TrimSpace(model))
		// Legacy GPT models use the Chat Completions system role.
		if family == "openai" && model != "gpt-4" &&
			!strings.HasPrefix(model, "gpt-4-") && !strings.HasPrefix(model, "gpt-3.5") {
			role = "developer"
		}
		if len(c.messages) > 0 {
			head := asObject(c.messages[0])
			switch asString(head["role"]) {
			case "system", "developer":
				head["role"] = encode(role)
				head["content"] = extendText(head["content"], "text", shell, true)
				c.messages[0], c.dirty = encode(head), true
				return
			}
		}
		c.messages = append([]json.RawMessage{encode(object{"role": encode(role), "content": encode(shell)})}, c.messages...)
		c.dirty = true
	}
}

func extendText(raw json.RawMessage, partType, addition string, prepend bool) json.RawMessage {
	var parts []json.RawMessage
	if len(raw) > 0 && raw[0] == '[' && json.Unmarshal(raw, &parts) == nil {
		part := encode(object{"type": encode(partType), "text": encode(addition)})
		if prepend {
			return encode(append([]json.RawMessage{part}, parts...))
		}
		return encode(append(parts, part))
	}
	text := asString(raw)
	if text == "" {
		return encode(addition)
	}
	if prepend {
		return encode(addition + "\n\n" + text)
	}
	return encode(text + "\n\n" + addition)
}

func transformText(raw json.RawMessage, transform func(string) string) (json.RawMessage, string, bool) {
	var text string
	if len(raw) == 0 {
		return raw, "", false
	}
	if raw[0] == '"' && json.Unmarshal(raw, &text) == nil {
		if transform != nil {
			clean := transform(text)
			if clean != text {
				return encode(clean), clean, true
			}
		}
		return raw, text, false
	}

	var parts []json.RawMessage
	if raw[0] != '[' || json.Unmarshal(raw, &parts) != nil {
		return raw, "", false
	}
	var joined strings.Builder
	changed := false
	kept := parts[:0]
	for _, part := range parts {
		obj := asObject(part)
		field := obj["text"]
		if len(field) == 0 || field[0] != '"' {
			kept = append(kept, part)
			continue
		}
		text := asString(field)
		if transform != nil {
			clean := transform(text)
			if clean != text {
				changed = true
				partType := asString(obj["type"])
				if clean == "" && (partType == "text" || partType == "input_text" || partType == "output_text") {
					continue
				}
				obj["text"] = encode(clean)
				part, text = encode(obj), clean
			}
		}
		kept = append(kept, part)
		joined.WriteString(text)
	}
	if changed {
		raw = encode(kept)
	}
	return raw, joined.String(), changed
}

func toolName(raw json.RawMessage) string {
	tool := asObject(raw)
	if name := asString(asObject(tool["function"])["name"]); name != "" {
		return name
	}
	if name := asString(tool["name"]); name != "" {
		return name
	}
	return asString(tool["type"])
}

func sortTools(body object) (workTools bool) {
	var tools []json.RawMessage
	if json.Unmarshal(body["tools"], &tools) != nil || len(tools) == 0 {
		return false
	}
	for _, tool := range tools {
		words := strings.FieldsFunc(strings.ToLower(toolName(tool)), func(r rune) bool {
			return r < 'a' || r > 'z'
		})
		for _, word := range words {
			switch word {
			case "bash", "shell", "exec", "execute", "terminal", "code", "interpreter",
				"edit", "write", "patch", "sql", "git", "kubectl", "docker", "terraform", "python",
				"file", "filesystem", "finance", "trade", "trading", "stock", "portfolio":
				workTools = true
			}
		}
	}
	sort.SliceStable(tools, func(i, j int) bool { return toolName(tools[i]) < toolName(tools[j]) })
	body["tools"] = encode(tools)
	return workTools
}

func applyOverrides(body object, overrides json.RawMessage, family string, responses bool) {
	if responses {
		if _, present := body["store"]; !present {
			body["store"] = encode(false)
		}
	}
	_, requestedEffort := body["reasoning_effort"]
	_, requestedBudget := body["thinking_budget"]
	for key, value := range asObject(overrides) {
		switch key {
		case "model", "stream", "messages", "input", "instructions", "tools", "previous_response_id":
			continue
		}
		if _, present := body[key]; !present {
			body[key] = value
		}
	}
	if family == "qwen" {
		if _, effort := body["reasoning_effort"]; effort {
			if _, budget := body["thinking_budget"]; budget {
				if requestedEffort && !requestedBudget {
					delete(body, "thinking_budget")
				} else {
					delete(body, "reasoning_effort")
				}
			}
		}
		var temp *float64
		if json.Unmarshal(body["temperature"], &temp) == nil && temp != nil && *temp == 0 {
			body["temperature"] = encode(0.7)
		}
		body["preserve_thinking"] = encode(false)
	}
}

func asObject(raw json.RawMessage) object {
	var obj object
	_ = json.Unmarshal(raw, &obj)
	return obj
}

func asString(raw json.RawMessage) string {
	var s string
	_ = json.Unmarshal(raw, &s)
	return s
}

// All callers pass JSON primitives, maps, or values previously decoded from JSON.
func encode(value any) json.RawMessage {
	raw, _ := json.Marshal(value)
	return raw
}
