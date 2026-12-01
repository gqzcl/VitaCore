package core_test

import (
	"slices"
	"testing"

	"github.com/vitacore/vitacore/internal/core"
)

func TestResolveEffectiveScopes(t *testing.T) {
	// work_engineering strips personal_life and diary even if explicitly requested.
	got := core.ResolveEffectiveScopes([]string{"work", "personal_life", "diary", "general"}, core.ModeWorkEngineering, false)
	if slices.Contains(got, "personal_life") || slices.Contains(got, "diary") {
		t.Fatalf("expected personal_life and diary stripped in work_engineering, got %v", got)
	}
	if !slices.Contains(got, "work") || !slices.Contains(got, "general") {
		t.Fatalf("expected work and general kept, got %v", got)
	}

	// hasWorkTools=true strips personal_life even in casual_chat.
	gotTools := core.ResolveEffectiveScopes([]string{"general", "personal_life"}, core.ModeCasualChat, true)
	if slices.Contains(gotTools, "personal_life") {
		t.Fatalf("expected personal_life stripped when hasWorkTools=true, got %v", gotTools)
	}

	// incognito returns empty.
	if gotInc := core.ResolveEffectiveScopes([]string{"general"}, core.ModeIncognito, false); len(gotInc) != 0 {
		t.Fatalf("expected empty scopes in incognito, got %v", gotInc)
	}
}

func TestDetectModelFamily(t *testing.T) {
	cases := map[string]string{
		"claude-sonnet-4-5": "claude",
		"gpt-5":             "openai",
		"o3-mini":           "openai",
		"gemini-2.5-pro":    "gemini",
		"deepseek-chat":     "deepseek",
		"qwen3-coder":       "qwen",
	}
	for id, want := range cases {
		if got := core.DetectModelFamily(id); got != want {
			t.Errorf("DetectModelFamily(%q) = %q, want %q", id, got, want)
		}
	}
}
