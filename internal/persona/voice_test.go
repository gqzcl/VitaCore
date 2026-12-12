package persona

import (
	"strings"
	"testing"

	"github.com/vitacore/vitacore/internal/core"
)

// Exercise the shipped persona as well as the legacy fixture. A short profile
// should not be a long list of examples with the identity cut out.
func TestShippedVoiceAcrossModels(t *testing.T) {
	c := NewCompiler(nil, liveRepo, "voice-test")
	s := c.active.Load()
	if s == nil {
		t.Fatal(c.loadErr)
	}
	if s.personaID != "vitacore-vita-lone-planetfarer" {
		t.Skip("custom persona installed")
	}
	for _, mode := range s.modeOrder {
		for family, model := range map[string]string{"openai": "gpt-5", "claude": "claude-sonnet", "gemini": "gemini-pro", "deepseek": "deepseek-chat", "qwen": "qwen3"} {
			t.Run(family+"/"+string(mode), func(t *testing.T) {
				ctx, err := c.GetPersonaContextForModel(t.Context(), mode, model)
				if err != nil {
					t.Fatal(err)
				}
				compiled := compileForTest(t, c, model, mode, 12, true, core.RecallPacket{})
				if ctx.StaticShell != compiled.StaticSystemShell {
					t.Fatal("inspector differs from runtime")
				}
				for _, format := range []string{"compact", "full"} {
					out := exportForTest(t, c, core.PersonaExportRequest{Target: family, Format: format, Mode: mode})
					want := ctx.ModelText
					if format == "compact" {
						want = ctx.CompactModelText
					}
					if strings.TrimSpace(out.Content) != want {
						t.Fatalf("export and bootstrap differ for %s", format)
					}
					if out.TokenEstimate > 1600 {
						t.Fatalf("unexpected profile expansion: %d estimated tokens", out.TokenEstimate)
					}
					for _, part := range []string{s.identity.DisplayName, s.identity.RelationshipStance, s.modes[mode].StyleDirective} {
						if !strings.Contains(want, part) {
							t.Errorf("lost %q", part)
						}
					}
					for _, r := range s.rules {
						if !strings.Contains(want, r.Statement) {
							t.Errorf("lost rule %s", r.ID)
						}
					}
					for other, config := range s.modes {
						if mode != other && strings.Contains(want, config.StyleDirective) {
							t.Fatalf("mixed %s and %s", mode, other)
						}
					}
					for _, unwanted := range []string{"style_directive:", "max_warmth:", "banned_slop_lexicon", "reasoning_content", "<vitacore_ephemeral", "这次是真的", "蜜糖反转", "半句轻叹", "少年洒脱"} {
						if strings.Contains(want, unwanted) {
							t.Errorf("leaked %q", unwanted)
						}
					}
					expected := 0
					if family == "gemini" && format == "full" {
						expected = 3
					}
					if strings.Count(want, "<example ") != expected {
						t.Fatalf("want %d examples in %s", expected, format)
					}
					for _, example := range s.anchors {
						if example.AssistantExemplar != "" && strings.Contains(want, example.AssistantExemplar) && (expected == 0 || example.Mode != mode) {
							t.Fatalf("inappropriate example %s", example.ID)
						}
					}
				}
				if mode != core.ModeIncognito {
					tail := compiled.EphemeralTailText
					if strings.Count(tail, "<a_anchor") != 1 || strings.Contains(tail, "<assistant>") || strings.Contains(tail, "<user>") {
						t.Fatalf("expected a single reminder, got %q", tail)
					}
				}
			})
		}
	}
}

func TestCalibrationSelection(t *testing.T) {
	s := snapshot{patches: []modelPatch{
		{Family: "openai", Pattern: "gpt-5-special"},
		{Family: "openai", Pattern: "gpt-%"},
		{Family: "openai", Pattern: "gpt-5*"},
		{Family: "openai", Pattern: "gpt-5-tuned%", Priority: new(int32(10))},
		{Family: "openai", Pattern: "gpt-5-tuned-x"},
	}}
	for model, want := range map[string]string{"vendor/GPT-5-special": "gpt-5-special", "gpt-5a": "gpt-5*", "gpt-5-tuned-x": "gpt-5-tuned%", "o3": "gpt-%", "": "gpt-%"} {
		if got := s.patchForModel("openai", model); got.Pattern != want {
			t.Errorf("%s selected %s, want %s", model, got.Pattern, want)
		}
	}
	if got := s.patchForModel("claude", "gpt-5-special"); got.Family != "" {
		t.Error("selected a different family's patch")
	}
}

func TestOnlyOneDynamicExampleFitsTheCurrentMode(t *testing.T) {
	opts := core.CompileOptions{Mode: core.ModeWorkAnalysis, QueryText: "测试"}
	anchors := []styleAnchor{
		{ID: "work-only", Mode: core.ModeWorkEngineering, AAnchor: true},
		{ID: "first", Mode: opts.Mode, TopicTags: []string{"测试"}, AssistantExemplar: "first response"},
		{ID: "second", Mode: opts.Mode, TopicTags: []string{"测试"}, AssistantExemplar: "second response"},
	}
	if _, ok := selectAAnchor(anchors, opts.Mode); ok {
		t.Fatal("cross-mode reminder")
	}
	report := core.BucketBudgetReport{TailCapTokens: 1800}
	got := renderTail(anchors, "openai", modeConfig{}, opts, &report)
	if report.DynamicFewShotCount != 1 || !strings.Contains(got, "first response") || strings.Contains(got, "second response") {
		t.Fatal(got)
	}
}
