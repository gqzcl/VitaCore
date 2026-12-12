package proxy

import (
	"encoding/json"
	"testing"
)

func TestPersonaWireDefaults(t *testing.T) {
	for _, tc := range []struct{ base, want string }{
		{`{"summary":"auto"}`, "low"},
		{`{"effort":"high","summary":"auto"}`, "high"},
	} {
		body := object{"reasoning": json.RawMessage(tc.base)}
		applyOverrides(body, json.RawMessage(`{"reasoning_effort":"low"}`), "openai", true)
		r := asObject(body["reasoning"])
		if asString(r["effort"]) != tc.want || asString(r["summary"]) != "auto" || body["reasoning_effort"] != nil {
			t.Fatal(string(encode(body)))
		}
	}
	chat := object{}
	applyOverrides(chat, json.RawMessage(`{"reasoning_effort":"medium"}`), "openai", false)
	if asString(chat["reasoning_effort"]) != "medium" || chat["reasoning"] != nil {
		t.Fatal("chat effort incorrectly nested")
	}
	gemini := asObject(json.RawMessage(`{"temperature":0.7,"top_p":0.8,"top_k":20}`))
	applyOverrides(gemini, json.RawMessage(`{"thinking_level":"low"}`), "gemini", false)
	if len(gemini) != 1 || asString(gemini["thinking_level"]) != "low" {
		t.Fatal(string(encode(gemini)))
	}
}
