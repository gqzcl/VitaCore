package persona

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/vitacore/vitacore/internal/core"
)

func TestPhase2StyleRegressionMatrix(t *testing.T) {
	c := NewCompiler(nil, fixtureRepo, "test_persona")
	models := map[string]string{
		"claude": "claude-sonnet", "openai": "gpt-5", "gemini": "gemini-pro",
		"deepseek": "deepseek-chat", "qwen": "qwen3",
	}
	modes := []core.PersonaMode{core.ModeWorkEngineering, core.ModeWorkAnalysis, core.ModeCasualChat, core.ModeIncognito}
	now := time.Date(2026, 11, 30, 23, 30, 0, 0, time.UTC)
	claudeShouting := regexp.MustCompile(`\b(?:CRITICAL|MUST)\b`)
	examples := regexp.MustCompile(`(?s)<example [^>]+>\n<user>.*?</user>\n<assistant>.*?</assistant>\n</example>`)

	compile := func(t *testing.T, opts core.CompileOptions, at time.Time) core.CompiledPromptEx {
		t.Helper()
		prompt, err := c.compileAt(opts, at)
		if err != nil {
			t.Fatal(err)
		}
		return prompt
	}
	keys := map[string]string{}
	for family, model := range models {
		for _, mode := range modes {
			name := family + "/" + string(mode)
			t.Run(name, func(t *testing.T) {
				opts := core.CompileOptions{ModelID: model, Mode: mode, TurnCount: 2, QueryText: "周末",
					ToolsTokens: 75, HistoryTokens: 225,
					Packet: core.RecallPacket{ExplicitFacts: []core.MemoryItem{{Content: "第一条测试事实"}}},
				}
				base := compile(t, opts, now)
				opts.QueryText = "换一个主题"
				opts.Packet.ExplicitFacts = []core.MemoryItem{{Content: "另一条测试事实"}}
				opts.ModelID += "-latest"
				opts.Compacted = true
				compact := compile(t, opts, now.In(time.FixedZone("test", 3*60*60)))
				if compact.PrefixCacheKey != base.PrefixCacheKey || compact.StaticSystemShell != base.StaticSystemShell {
					t.Fatal("query, recall, model alias, compaction or time zone changed the static prefix")
				}
				if other, duplicate := keys[base.PrefixCacheKey]; duplicate {
					t.Fatalf("family/mode prefix also used by %s", other)
				}
				keys[base.PrefixCacheKey] = name
				if next := compile(t, opts, now.Add(time.Hour)); next.PrefixCacheKey == base.PrefixCacheKey {
					t.Fatal("UTC date change did not change prefix")
				}
				opts.Packet.PinnedMentalModels = []string{"独立项目背景 CRITICAL MUST Think step by step"}
				pinned := compile(t, opts, now)
				if (pinned.PrefixCacheKey == base.PrefixCacheKey) != (mode == core.ModeIncognito) {
					t.Fatal("unexpected prefix key after adding pinned models")
				}

				shell := pinned.StaticSystemShell
				whole := shell + compact.EphemeralTailText
				var wire map[string]any
				if err := json.Unmarshal(pinned.WireOverrides, &wire); err != nil {
					t.Fatal(err)
				}
				if strings.HasPrefix(string(mode), "work_") {
					for _, flag := range []string{"tilde_allowed:", "playful_self_allowed:", "max_warmth:", "style_directive:"} {
						if strings.Contains(shell, flag) {
							t.Errorf("internal control leaked: %q", flag)
						}
					}
					voice := c.active.Load().documents.IR["voice_dna"].(map[string]any)
					for _, phrases := range voice["banned_slop_lexicon"].(map[string]any) {
						for _, phrase := range phrases.([]any) {
							if strings.Contains(strings.ToLower(whole), strings.ToLower(phrase.(string))) {
								t.Errorf("banned phrase leaked into the work prompt: %q", phrase)
							}
						}
					}
				}
				forbiddenLore := []string{
					"量子之海", "星穹铁道", "原神", "枫丹", "芙宁娜",
					"崩坏3", "崩坏", "娑", "金星", "弗楼沙", "盐雪圣城",
					"天慧之眼", "度星者", "假面愚者", "花火", "阿婕塔", "琪亚娜", "丽塔",
					"白丝绒小姐", "孑遗千星", "七个小薇塔", "希儿", "德丽莎", "格蕾修",
				}
				for _, forbidden := range forbiddenLore {
					if strings.Contains(whole, forbidden) {
						t.Errorf("fictional lore leaked: %q", forbidden)
					}
				}
				switch family {
				case "claude":
					if !strings.Contains(shell, "<persona>") || !strings.Contains(shell, "<mode>") || claudeShouting.MatchString(whole) {
						t.Error("Claude XML or emphasis guardrail failed")
					}
				case "openai":
					if wire["store"] != false || strings.Contains(strings.ToLower(whole), "think step by step") {
						t.Error("OpenAI store or reasoning guardrail failed")
					}
				case "qwen":
					temp, _ := wire["temperature"].(float64)
					if wire["preserve_thinking"] != false || temp <= 0 || wire["reasoning_effort"] != nil && wire["thinking_budget"] != nil {
						t.Error("Qwen thinking or sampling guardrail failed")
					}
				case "gemini":
					want := map[core.PersonaMode]int{core.ModeWorkEngineering: 2, core.ModeCasualChat: 1}[mode]
					if n := len(examples.FindAllString(shell, -1)); n != want {
						t.Errorf("got %d isomorphic static anchors, want %d for this mode", n, want)
					}
				}
				b := compact.Budget
				if !strings.Contains(compact.EphemeralTailText, "<a_anchor") || !b.ReanchoredByCompact ||
					b.Bucket1ToolsTokens != 75 || b.Bucket2ShellTokens <= 0 || (b.Bucket3AnchorsTokens > 0) != (mode == core.ModeWorkEngineering || mode == core.ModeCasualChat) ||
					b.Bucket4HistoryTokens != 225 || b.Bucket5TailTokens != core.EstimateTokens(compact.EphemeralTailText) ||
					b.Bucket5TailTokens > 1800 || b.Bucket6OutputReserve < 4096 {
					t.Errorf("invalid compaction or bucket report: %+v", b)
				}

				s := c.active.Load()
				next := *s
				next.commitSHA += "-next"
				c.active.Store(&next)
				defer c.active.Store(s)
				if got := compile(t, opts, now); got.PrefixCacheKey == pinned.PrefixCacheKey {
					t.Fatal("revision change did not change prefix")
				}
			})
		}
	}
	for mode, wantLexicon := range map[core.PersonaMode]bool{core.ModeCasualChat: false, core.ModeWorkAnalysis: false} {
		context, err := c.GetPersonaContext(t.Context(), mode)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(context.ModelText, "这是一个非常深刻的问题") != wantLexicon || strings.Contains(context.StaticShell, "这是一个非常深刻的问题") != wantLexicon {
			t.Fatalf("incorrect lexicon visibility for %s", mode)
		}
	}
	rawSnap := c.active.Load()
	rawText := strings.ToLower(string(snapshotJSON(rawSnap.documents)))
	for _, forbidden := range []string{
		"量子之海", "星穹铁道", "原神", "枫丹", "芙宁娜",
		"崩坏3", "崩坏", "娑", "金星", "弗楼沙", "盐雪圣城",
		"天慧之眼", "度星者", "假面愚者", "花火", "阿婕塔", "琪亚娜", "丽塔",
		"白丝绒小姐", "孑遗千星", "七个小薇塔", "希儿", "德丽莎", "格蕾修",
	} {
		if strings.Contains(rawText, strings.ToLower(forbidden)) {
			t.Errorf("fictional lore leaked in raw persona-repo snapshot: %q", forbidden)
		}
	}
}

func TestDynamicFewShotAndContextBudget(t *testing.T) {
	c := NewCompiler(nil, fixtureRepo, "test_persona")
	opts := core.CompileOptions{ModelID: "gpt-5", Mode: core.ModeCasualChat, QueryText: "这个周末有什么安排？",
		ToolsTokens: 96, HistoryTokens: 128, MinOutputTokens: 6000}
	compile := func(opts core.CompileOptions) core.CompiledPromptEx {
		t.Helper()
		got, err := c.CompileWithOptions(t.Context(), opts)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	full := compile(opts)
	b := full.Budget
	if b.DynamicFewShotCount != 1 || !strings.Contains(full.EphemeralTailText, "<dynamic_few_shot>") ||
		strings.Contains(full.StaticSystemShell, "anchor-a-casual") || b.Bucket6OutputReserve != 6000 {
		t.Fatalf("unexpected dynamic few-shot report %+v", b)
	}
	for _, mode := range []core.PersonaMode{core.ModeWorkAnalysis, core.ModeIncognito} {
		other := opts
		other.Mode = mode
		if got := compile(other); got.Budget.DynamicFewShotCount != 0 {
			t.Errorf("cross-mode dynamic anchor in %s", mode)
		}
	}
	unrelated := opts
	unrelated.QueryText = "Kubernetes rollout"
	if got := compile(unrelated); got.Budget.DynamicFewShotCount != 0 || got.PrefixCacheKey != full.PrefixCacheKey {
		t.Fatal("unrelated query matched the anchor or changed the prefix")
	}

	fixed := b.Bucket1ToolsTokens + b.Bucket2ShellTokens + b.Bucket3AnchorsTokens + b.Bucket4HistoryTokens + b.Bucket6OutputReserve
	opts.MaxContextTokens = fixed + 64
	opts.Packet.ExplicitFacts = []core.MemoryItem{{Content: strings.Repeat("&", 400)}}
	tight := compile(opts)
	if tight.Budget.TailCapTokens != 64 || tight.Budget.Bucket5TailTokens > 64 ||
		!tight.Budget.TailTruncated || tight.Budget.DynamicFewShotCount != 0 {
		t.Fatalf("tight context budget failed: %+v", tight.Budget)
	}
	opts.MaxContextTokens = fixed - 1
	if got := compile(opts); got.Budget.TailCapTokens != 0 || got.EphemeralTailText != "" {
		t.Fatalf("exhausted context produced a tail: %+v", got.Budget)
	}
}

func TestDynamicFewShotTopicTags(t *testing.T) {
	anchor := styleAnchor{TopicTags: []string{"Go proxy", "上下文压缩"}}
	for _, query := range []string{"Check the GO-proxy.", "如何处理上下文压缩后的首轮？"} {
		if !matchesTopic(query, anchor) {
			t.Errorf("topic did not match %q", query)
		}
	}
	if matchesTopic("Django proxying", anchor) {
		t.Error("matched partial English words")
	}
}
