package core_test

import (
	"slices"
	"testing"

	"github.com/vitacore/vitacore/internal/core"
)

func TestResolveEffectiveScopes(t *testing.T) {
	for _, mode := range []core.PersonaMode{core.ModeWorkEngineering, core.ModeWorkAnalysis, core.ModeCasualChat, "custom"} {
		for _, tools := range []bool{true, false} {
			if got := core.ResolveEffectiveScopes(nil, mode, tools); !slices.Equal(got, []string{"general", "personal_life", "knowledge", "work", "project"}) {
				t.Fatalf("default tags: %v", got)
			}
			if got := core.ResolveEffectiveScopes([]string{" Work ", "personal_life", "diary", "work"}, mode, tools); !slices.Equal(got, []string{"work", "personal_life"}) {
				t.Fatalf("filtered tags: %v", got)
			}
		}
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
