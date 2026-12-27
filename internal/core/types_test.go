package core_test

import (
	"slices"
	"testing"

	"github.com/vitacore/vitacore/internal/core"
)

func TestResolveEffectiveScopes(t *testing.T) {
	if got := core.ResolveEffectiveScopes(nil); !slices.Equal(got, []string{"general", "personal_life", "knowledge", "work", "project"}) {
		t.Fatalf("default tags: %v", got)
	}
	if got := core.ResolveEffectiveScopes([]string{" Work ", "personal_life", "diary", "work"}); !slices.Equal(got, []string{"work", "personal_life"}) {
		t.Fatalf("filtered tags: %v", got)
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
