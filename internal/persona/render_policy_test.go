package persona

import (
	"strings"
	"testing"

	"github.com/vitacore/vitacore/internal/core"
)

func TestRenderTailHonorsMentionPolicy(t *testing.T) {
	opts := core.CompileOptions{Mode: core.ModeWorkEngineering, Packet: core.RecallPacket{
		GraveyardWarnings: []core.MemoryItem{{Content: "implicit warning", ScopeDomain: "work", MentionPolicy: "implicit_only"}},
		ExplicitFacts: []core.MemoryItem{
			{Content: "private explicit", ScopeDomain: "work", MentionPolicy: "do_not_mention"},
			{Content: "implicit fact", ScopeDomain: "work", MentionPolicy: "implicit_only"},
			{Content: "explicit fact", ScopeDomain: "work", MentionPolicy: "proactive_ok"},
		},
		SubconsciousHints: []core.MemoryItem{{Content: "private hint", ScopeDomain: "work", MentionPolicy: "do_not_mention"}},
	}}
	report := core.BucketBudgetReport{TailCapTokens: 1800}
	prompt := renderTail(nil, "openai", modeConfig{}, opts, &report)
	if strings.Contains(prompt, "private") || strings.Contains(prompt, "<graveyard_warnings>") ||
		!strings.Contains(prompt, "<explicit_facts>\n<item>explicit fact</item>\n</explicit_facts>") {
		t.Fatalf("bad explicit rendering: %s", prompt)
	}
	_, hints, found := strings.Cut(prompt, "<subconscious_context>")
	if !found || !strings.Contains(hints, "<item>implicit warning</item>") || !strings.Contains(hints, "<item>implicit fact</item>") {
		t.Fatalf("implicit hints missing: %s", prompt)
	}
}
