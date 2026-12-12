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

func (c *conversation) latestUserText(index int) string {
	if index < 0 {
		return ""
	}
	_, text, _ := transformText(asObject(c.messages[index])["content"], nil)
	return text
}

func (c *conversation) historyTokens() int {
	tokens := 0
	for _, raw := range c.messages {
		tokens += core.EstimateTokens(string(raw))
	}
	for _, key := range []string{"system", "instructions"} {
		tokens += core.EstimateTokens(string(c.body[key]))
	}
	return tokens
}

func ensureOutputReserve(body object, field string, minimum int) int {
	reserve := max(4096, minimum)
	var requested int
	if json.Unmarshal(body[field], &requested) == nil && requested >= reserve {
		return requested
	}
	body[field] = encode(reserve)
	return reserve
}

// clean snapshots textual history before modifying the wire representation for the next model.
func (c *conversation) clean(strip func(string) string) (history []historyTurn, latestUser int, userCount int) {
	latestUser = -1
	for i, raw := range c.messages {
		msg := asObject(raw)
		role := asString(msg["role"])
		itemType := asString(msg["type"])
		if itemType == "function_call_output" {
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

		if role == "user" && isAnthropicToolResultMessage(msg) {
			role = "tool"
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

func isAnthropicToolResultMessage(msg object) bool {
	content := msg["content"]
	if len(content) == 0 || content[0] != '[' || asString(msg["role"]) != "user" {
		return false
	}
	var blocks []json.RawMessage
	if json.Unmarshal(content, &blocks) != nil {
		return false
	}
	hasResult := false
	for _, raw := range blocks {
		block := asObject(raw)
		switch asString(block["type"]) {
		case "tool_result":
			hasResult = true
		case "text":
			if strings.TrimSpace(asString(block["text"])) != "" {
				return false
			}
		}
	}
	return hasResult
}

// Responses can replay opaque reasoning items to the same family with store disabled.
func (c *conversation) dropReasoningItems(latestUser int) int {
	if c.key != "input" {
		return latestUser
	}
	kept := c.messages[:0]
	for i, item := range c.messages {
		if asString(asObject(item)["type"]) == "reasoning" {
			c.dirty = true
			continue
		}
		if i == latestUser {
			latestUser = len(kept)
		}
		kept = append(kept, item)
	}
	c.messages = kept
	return latestUser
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
	partType := "text"
	if c.key == "input" {
		partType = "input_text"
	}
	c.appendTail(prompt.EphemeralTailText, partType, latestUser)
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

func (c *conversation) appendTail(tail, partType string, latestUser int) {
	if tail == "" || latestUser < 0 {
		return
	}
	if match := ephemeralOpening.FindStringIndex(strings.TrimSpace(tail)); match == nil || match[0] != 0 {
		tail = "<vitacore_ephemeral>\n" + tail + "\n</vitacore_ephemeral>"
	}
	msg := asObject(c.messages[latestUser])
	msg["content"] = extendText(msg["content"], partType, tail, false)
	c.messages[latestUser], c.dirty = encode(msg), true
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
				"file", "filesystem", "ops", "deploy", "ssh", "ansible",
				"finance", "trade", "trading", "stock", "portfolio", "payment", "banking":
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
		// Responses nests effort alongside any caller-supplied reasoning options.
		if key == "reasoning_effort" && family == "openai" && responses {
			if requestedEffort {
				continue
			}
			reasoning := asObject(body["reasoning"])
			if reasoning == nil {
				if _, provided := body["reasoning"]; provided {
					continue
				}
				reasoning = object{}
			}
			if _, provided := reasoning["effort"]; !provided {
				reasoning["effort"] = value
				body["reasoning"] = encode(reasoning)
			}
			continue
		}
		if _, present := body[key]; !present {
			body[key] = value
		}
	}
	if family == "gemini" {
		for _, k := range []string{"temperature", "top_p", "top_k"} {
			delete(body, k)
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
