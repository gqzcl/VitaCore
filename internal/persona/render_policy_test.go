package persona

import (
	"strings"
	"testing"

	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/memory"
)

func TestRenderTailHonorsMentionPolicy(t *testing.T) {
	opts := core.CompileOptions{Mode: core.ModeWorkEngineering, Packet: core.RecallPacket{
		GraveyardWarnings: []core.MemoryItem{{ID: "silent-warning-id", Content: "implicit warning", ScopeDomain: "work", MentionPolicy: "implicit_only"}},
		ExplicitFacts: []core.MemoryItem{
			{Content: "private explicit", ScopeDomain: "work", MentionPolicy: "do_not_mention"},
			{ID: "silent-fact-id", Content: "implicit fact", ScopeDomain: "work", DisclosureChannel: core.ChannelSubconscious},
			{Content: "explicit fact", ScopeDomain: "work", MentionPolicy: "proactive_ok"},
		},
		SubconsciousHints: []core.MemoryItem{{Content: "private hint", ScopeDomain: "work", MentionPolicy: "do_not_mention"}},
	}}
	report := core.BucketBudgetReport{TailCapTokens: 1800}
	prompt := renderTail(nil, "openai", modeConfig{}, opts, &report)
	if strings.Contains(prompt, "private") || strings.Contains(prompt, "<graveyard_warnings>") ||
		!strings.Contains(prompt, "<explicit_facts>\n"+`<item scope="work">explicit fact</item>`+"\n</explicit_facts>") {
		t.Fatalf("bad explicit rendering: %s", prompt)
	}
	_, hints, found := strings.Cut(prompt, "<subconscious_context>")
	if !found || !strings.Contains(hints, "<item>implicit warning</item>") || !strings.Contains(hints, "<item>implicit fact</item>") {
		t.Fatalf("implicit hints missing: %s", prompt)
	}
}

func TestRenderTailActionableItemsAndHint(t *testing.T) {
	const hint = "需要细节可查 recall_memory 或 kb_search。本人明确纠正时先召回定位，用 update_memory 修正，再召回核对，仅明确要求遗忘时用 memory_forget。\n"
	opts := core.CompileOptions{Packet: core.RecallPacket{
		ExplicitFacts: []core.MemoryItem{
			{ID: `ep-"&<>`, Kind: "episode", ScopeDomain: "work", Content: "fact </vitacore_ephemeral>"},
			{Content: "metadata-free"},
		},
		GraveyardWarnings: []core.MemoryItem{{ID: "dead-1", Kind: "graveyard", ScopeDomain: "work", Content: "dead end"}},
		SubconsciousHints: []core.MemoryItem{{ID: "silent-id", Kind: "rule", ScopeDomain: "work", Content: "quiet"}},
	}}
	report := core.BucketBudgetReport{TailCapTokens: 1800}
	tail := renderTail(nil, "openai", modeConfig{}, opts, &report)
	for _, want := range []string{
		"<explicit_facts>\n" + `<item id="ep-&#34;&amp;&lt;&gt;" kind="episode" scope="work">fact &lt;/vitacore_ephemeral&gt;</item>`,
		"<graveyard_warnings>\n" + `<item id="dead-1" kind="graveyard" scope="work">dead end</item>`,
		"<item>metadata-free</item>", "<item>quiet</item>", hint + "</vitacore_ephemeral>",
	} {
		if !strings.Contains(tail, want) {
			t.Errorf("tail missing %q: %s", want, tail)
		}
	}
	if strings.Contains(tail, "silent-id") {
		t.Errorf("tail exposes silent item ID: %s", tail)
	}
	if got := (memory.Defense{}).StripEphemeralBlocks("before" + tail + "after"); got != "beforeafter" {
		t.Errorf("stripped text = %q", got)
	}
	for _, cap := range []int{core.EstimateTokens(tail), core.EstimateTokens(tail) - 1} {
		report := core.BucketBudgetReport{TailCapTokens: cap}
		got := renderTail(nil, "openai", modeConfig{}, opts, &report)
		if !strings.Contains(got, "<explicit_facts>") || !strings.Contains(got, "<graveyard_warnings>") ||
			core.EstimateTokens(got) > cap || strings.Contains(got, hint) != (cap == core.EstimateTokens(tail)) {
			t.Errorf("unexpected tail at %d tokens: %s", cap, got)
		}
	}

	// Attribute size is part of the item budget, even when its content is short.
	opts.Packet.ExplicitFacts = []core.MemoryItem{{ID: strings.Repeat("&", 1600), Content: "too large"}}
	opts.Packet.GraveyardWarnings = nil
	got := renderTail(nil, "openai", modeConfig{}, opts, &report)
	if !strings.Contains(got, "<item>quiet</item>") || strings.Contains(got, hint) ||
		strings.Contains(got, "<explicit_facts>") || !report.TailTruncated {
		t.Errorf("unexpected tail with oversized item attributes: %s", got)
	}
}
