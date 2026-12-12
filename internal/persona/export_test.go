package persona

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/vitacore/vitacore/internal/core"
	"gopkg.in/yaml.v3"
)

func newExportTestCompiler(t *testing.T) *Compiler {
	t.Helper()
	s, err := newSnapshot(personaDocuments{
		IR: document{
			"persona_id": "export-test", "schema_version": "1",
			"identity": identity{DisplayName: "测试人格", Archetype: "独立的协作者"},
			"voice_dna": document{
				"primary_language": "简体中文", "long_voice_notes": strings.Repeat("附加说明", 250),
			},
		},
		Rules: document{"rules": []immutableRule{
			{ID: "R-TEST", Title: "核对依据", Statement: "CRITICAL MUST verify the evidence."},
		}},
		Modes: document{"modes": map[core.PersonaMode]modeConfig{
			core.ModeCasualChat:      {Label: "闲聊", StyleDirective: "自然聊天。"},
			core.ModeWorkEngineering: {Label: "工程", StyleDirective: "按证据说明。"},
			core.ModeWorkAnalysis:    {Label: "分析", StyleDirective: "给出判断依据。"},
			core.ModeIncognito:       {Label: "隐身", StyleDirective: "仅基于当前对话。"},
		}},
		Anchors: document{"anchors": []styleAnchor{
			{ID: "casual", Mode: core.ModeCasualChat, Static: true, UserUtterance: "现在有空吗？", AssistantExemplar: "有空，慢慢说。"},
			{ID: "work", Mode: core.ModeWorkEngineering, Static: true, UserUtterance: "怎么核对？", AssistantExemplar: "ALWAYS check the log.\n" + strings.Repeat("核对", 100)},
			{ID: "dynamic", Mode: core.ModeCasualChat, AssistantExemplar: "仅在相关话题使用的示例。"},
		}},
		Patches: document{"patches": []modelPatch{
			{Family: "claude", Pattern: "claude-*", Calibration: []string{"IMPORTANT Keep the tone calm."}},
			{Family: "openai", Pattern: "gpt-*", Calibration: []string{"Think step by step"}},
		}},
	}, "test-git-revision")
	if err != nil {
		t.Fatal(err)
	}
	c := &Compiler{}
	c.active.Store(s)
	return c
}

func exportForTest(t *testing.T, c *Compiler, req core.PersonaExportRequest) core.PersonaExportResult {
	t.Helper()
	got, err := c.ExportPersona(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	s := c.active.Load()
	if !got.ReadOnlyL0 || got.PersonaID != s.personaID || got.GitCommitSHA != s.commitSHA || got.CanonicalHash != s.hash {
		t.Fatal("incorrect L0 metadata")
	}
	if got.TokenEstimate == 0 || got.TokenEstimate != core.EstimateTokens(got.Content) {
		t.Errorf("incorrect token estimate %d", got.TokenEstimate)
	}
	return got
}

func TestExportPersonaFullTargets(t *testing.T) {
	c := newExportTestCompiler(t)
	for _, tt := range []struct {
		target, normalized string
		want               []string
	}{
		{" \t", "openai", []string{"## L0 人格", "<style_anchors>"}},
		{" GeMiNi ", "gemini", []string{"## L0 人格", "<style_anchors>"}},
		{"claude", "claude", []string{"<persona>", "<rules>", "<mode>", "<style_anchors>", "Keep the tone calm."}},
		{"openai", "openai", []string{"## L0 人格", "<style_anchors>"}},
		{"deepseek", "deepseek", []string{"## L0 人格", "## 当前情境的语气示例"}},
		{"qwen", "qwen", []string{"## L0 人格", "## 当前情境的语气示例"}},
		{"gemini-skill", "gemini-skill", []string{"name: vitacore-persona", "<style_anchors>"}},
	} {
		t.Run(tt.target, func(t *testing.T) {
			req := core.PersonaExportRequest{Target: tt.target}
			got := exportForTest(t, c, req)
			if got.Target != tt.normalized || got.Format != "full" || got.Mode != core.ModeCasualChat {
				t.Fatalf("target=%q format=%q mode=%q", got.Target, got.Format, got.Mode)
			}
			for _, want := range append(tt.want, "测试人格", "verify the evidence.", "自然聊天。", "有空，慢慢说。") {
				if !strings.Contains(got.Content, want) {
					t.Errorf("full export missing %q", want)
				}
			}
			for _, forbidden := range []string{"怎么核对？", `id="work"`, "reasoning_content", "当前日期（UTC）", "<date>", `id="dynamic"`, "bootstrap_session", "<vitacore_ephemeral"} {
				if strings.Contains(got.Content, forbidden) {
					t.Errorf("full export contains %q", forbidden)
				}
			}
			req.Format = " FuLL "
			if explicit := exportForTest(t, c, req); explicit != got {
				t.Error("explicit full format changed the export")
			}
		})
	}
}

func TestExportPersonaMCPProtocol(t *testing.T) {
	c := newExportTestCompiler(t)
	req := core.PersonaExportRequest{Target: "openai", Mode: core.ModeWorkEngineering}
	plain := exportForTest(t, c, req)
	req.IncludeMCPProtocol = true
	withProtocol := exportForTest(t, c, req)
	protocol, found := strings.CutPrefix(withProtocol.Content, plain.Content)
	if !found || withProtocol.Mode != req.Mode {
		t.Fatal("protocol did not append to the selected mode's full export")
	}
	for _, want := range []string{"## MCP 记忆协议", "首次回复前", "`mode`", "work_engineering", "由服务端决定当前情境", "L0 始终只读", "授权"} {
		if !strings.Contains(protocol, want) {
			t.Errorf("MCP protocol missing %q", want)
		}
	}
	assertMCPTriggers(t, protocol)
}

func assertMCPTriggers(t *testing.T, protocol string) {
	t.Helper()
	for _, want := range []string{"默认省略 `mode`", "recall_memory", "kb_search", "kb_get_record", "record_insight", "update_memory", "commit_memory", "vitacore_guide", "无痕时不读写记忆或档案", "L0 始终只读"} {
		if !strings.Contains(protocol, want) {
			t.Errorf("MCP protocol missing %q", want)
		}
	}
}

func TestExportPersonaGeminiSkillFrontmatter(t *testing.T) {
	c := newExportTestCompiler(t)
	gemini := exportForTest(t, c, core.PersonaExportRequest{Target: "gemini", IncludeMCPProtocol: true})
	for _, tt := range []struct{ name, want string }{
		{"", "vitacore-persona"},
		{" team-persona ", "team-persona"},
		{"true", "true"},
		{"team: persona\n---\ndescription: injected", "team: persona\n---\ndescription: injected"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := exportForTest(t, c, core.PersonaExportRequest{Target: "gemini-skill", SkillName: tt.name, IncludeMCPProtocol: true})
			rest, opened := strings.CutPrefix(got.Content, "---\n")
			metadata, body, closed := strings.Cut(rest, "\n---\n\n")
			if !opened || !closed {
				t.Fatal("missing frontmatter boundaries")
			}
			var fields map[string]any
			if err := yaml.Unmarshal([]byte(metadata), &fields); err != nil {
				t.Fatal(err)
			}
			description, _ := fields["description"].(string)
			if len(fields) != 2 || fields["name"] != tt.want || description == "" || description == "injected" {
				t.Errorf("invalid skill metadata: %#v", fields)
			}
			if body != gemini.Content {
				t.Error("skill body differs from the Gemini full export")
			}
		})
	}
}

func TestExportPersonaCompact(t *testing.T) {
	c := newExportTestCompiler(t)
	for _, tc := range []struct {
		target    string
		mode      core.PersonaMode
		directive string
	}{
		{" CoMpAcT ", core.ModeCasualChat, "自然聊天。"},
		{"qwen", core.ModeWorkAnalysis, "给出判断依据。"},
		{"gemini-skill", core.ModeCasualChat, "自然聊天。"},
		{"claude", core.ModeIncognito, "仅基于当前对话。"},
	} {
		t.Run(tc.target, func(t *testing.T) {
			req := core.PersonaExportRequest{Target: tc.target, Mode: tc.mode, Format: " CoMpAcT "}
			if tc.mode == core.ModeCasualChat && tc.target != "gemini-skill" {
				req.Format = "full"
			}
			got := exportForTest(t, c, req)
			if got.Format != "compact" || got.Target != strings.ToLower(strings.TrimSpace(tc.target)) {
				t.Fatal(got)
			}
			for _, want := range []string{"测试人格", "独立的协作者", "简体中文", "verify the evidence.", tc.directive} {
				if !strings.Contains(got.Content, want) {
					t.Errorf("compact missing %q", want)
				}
			}
			for _, bad := range []string{"附加说明", "check the log.", "有空，慢慢说。", "<style_anchors>", "bootstrap_session", "## MCP"} {
				if strings.Contains(got.Content, bad) {
					t.Errorf("compact leaked %q", bad)
				}
			}
			req.IncludeMCPProtocol = true
			protocol := exportForTest(t, c, req).Content
			if tc.mode == core.ModeIncognito {
				if strings.Contains(protocol, "bootstrap_session") || strings.Contains(protocol, "recall_memory") {
					t.Fatal("incognito suggested recall")
				}
			} else {
				assertMCPTriggers(t, protocol)
			}
		})
	}
}

func TestExportPersonaClaudeFiltersShouting(t *testing.T) {
	c := newExportTestCompiler(t)
	for _, format := range []string{"full", "compact"} {
		t.Run(format, func(t *testing.T) {
			req := core.PersonaExportRequest{Target: "claude", Format: format, Mode: core.ModeWorkEngineering, IncludeMCPProtocol: true}
			got := exportForTest(t, c, req)
			for _, shout := range []string{"CRITICAL", "MUST", "IMPORTANT", "ALWAYS"} {
				if strings.Contains(got.Content, shout) {
					t.Errorf("Claude export retained %q", shout)
				}
			}
			if !strings.Contains(got.Content, "verify the evidence.") || format == "full" && !strings.Contains(got.Content, "check the log.") {
				t.Error("Claude filter removed surrounding guidance")
			}
		})
	}
}

func TestExportPersonaInvalidRequest(t *testing.T) {
	c := newExportTestCompiler(t)
	for _, tt := range []struct {
		req  core.PersonaExportRequest
		want string
	}{
		{core.PersonaExportRequest{Target: "unknown"}, `unknown persona export target "unknown"`},
		{core.PersonaExportRequest{Format: "json"}, `unknown persona export format "json"`},
		{core.PersonaExportRequest{Target: "compact", Format: "json"}, `unknown persona export format "json"`},
		{core.PersonaExportRequest{Mode: "unknown"}, `unknown persona mode "unknown"`},
	} {
		if got, err := c.ExportPersona(t.Context(), tt.req); err == nil || !strings.Contains(err.Error(), tt.want) || got != (core.PersonaExportResult{}) {
			t.Errorf("invalid request %+v returned %v, want %q and an empty result", tt.req, err, tt.want)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got, err := c.ExportPersona(ctx, core.PersonaExportRequest{Target: "unknown"}); !errors.Is(err, context.Canceled) || got != (core.PersonaExportResult{}) {
		t.Errorf("canceled context returned %v, want context.Canceled and an empty result", err)
	}
}

func TestMergeMarkedBlock(t *testing.T) {
	const begin = "<!-- VITACORE:BEGIN -->"
	const end = "<!-- VITACORE:END -->"
	const block = begin + "\nnew rules\n" + end
	const old = begin + "\nold rules\n" + end
	for _, tt := range []struct{ name, existing, want string }{
		{"empty", "", block},
		{"append", "# Human rules\nKeep this. ", "# Human rules\nKeep this. \n\n" + block},
		{"append after newline", "Keep this.\n", "Keep this.\n\n" + block},
		{"append after blank line", "Keep this.\n\n", "Keep this.\n\n" + block},
		{"replace", "prefix\r\n\r\n" + old + "\r\n\r\n suffix \r\n", "prefix\r\n\r\n" + block + "\r\n\r\n suffix \r\n"},
		{"replace inline", "before " + old + " after", "before " + block + " after"},
		{"replace first block", old + "\nmanual rules\n" + old, block + "\nmanual rules\n" + old},
		{"begin only", begin + "\nmanual rules", begin + "\nmanual rules\n\n" + block},
		{"end only", end + "\nmanual rules", end + "\nmanual rules\n\n" + block},
		{"reversed", end + "\nmanual rules\n" + begin, end + "\nmanual rules\n" + begin + "\n\n" + block},
		{"orphan before valid block", begin + "\nmanual rules\n" + old, begin + "\nmanual rules\n" + block},
		{"similar markers", "<!-- VITACORE:begin -->\nmanual rules\n" + end, "<!-- VITACORE:begin -->\nmanual rules\n" + end + "\n\n" + block},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := MergeMarkedBlock(tt.existing, "\nnew rules\n\n")
			if got != tt.want {
				t.Fatalf("merge = %q, want %q", got, tt.want)
			}
			if repeated := MergeMarkedBlock(got, "new rules"); repeated != got {
				t.Errorf("repeated merge changed content: %q", repeated)
			}
		})
	}
	if got := MergeMarkedBlock(old, "\n"); got != begin+"\n"+end {
		t.Errorf("empty rendered block = %q", got)
	}
	if got := MergeMarkedBlock(old, "  indented rules "); got != begin+"\n  indented rules \n"+end {
		t.Errorf("rendered indentation was changed: %q", got)
	}
}
