package persona

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/vitacore/vitacore/internal/core"
)

func TestPersonaContextModelText(t *testing.T) {
	compiler := newExportTestCompiler(t)
	snapshot := compiler.active.Load()
	voice := snapshot.documents.IR["voice_dna"].(document)
	voice["situational_shifts"] = []any{map[string]any{"name": "跨情境矩阵", "style": "工程专用表达"}}
	voice["punctuation_limits"] = document{"tilde_policy": "跨情境波浪号说明"}
	casual := snapshot.modes[core.ModeCasualChat]
	casual.HasTildeField = true
	casual.TildeAllowed = true
	casual.HasPlayfulField = true
	casual.PlayfulSelfAllowed = true
	casual.MaxWarmth = 0.75
	snapshot.modes[core.ModeCasualChat] = casual
	snapshot.fullProfile = profileText(snapshot, false)
	snapshot.compactProfile = profileText(snapshot, true)
	got, err := compiler.GetPersonaContext(t.Context(), core.ModeCasualChat)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"你是测试人格", "独立的协作者", "简体中文",
		strings.Repeat("附加说明", 250), "verify the evidence.", "自然聊天。",
		"## 当前情境的语气示例", "用户：现在有空吗？", "助手：有空，慢慢说。",
	} {
		if !strings.Contains(got.ModelText, want) {
			t.Errorf("model text is missing content (%d bytes)", len(want))
		}
	}
	for _, text := range []string{got.ModelText, got.CompactModelText} {
		for _, unwanted := range []string{"identity:", `"display_name"`, "voice_dna:", "style_directive:", "<style_anchors>",
			"<example", "仅在相关话题使用的示例。", "Think step by step", "跨情境矩阵", "工程专用表达", "跨情境波浪号说明",
			"当前情境允许", "语气温度上限", "模型校准", "按证据说明。", "怎么核对？"} {
			if strings.Contains(text, unwanted) {
				t.Errorf("unexpected model text fragment %q", unwanted)
			}
		}
		if !strings.Contains(text, "自然聊天。") || !strings.Contains(text, "verify the evidence.") {
			t.Error("missing current mode directive or example")
		}
	}
	if strings.Contains(got.CompactModelText, "有空，慢慢说。") || strings.Contains(got.CompactModelText, "附加说明") {
		t.Error("compact repeated examples or long-form notes")
	}
	work, err := compiler.GetPersonaContext(t.Context(), core.ModeWorkEngineering)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(work.ModelText, "按证据说明。") || !strings.Contains(work.ModelText, "怎么核对？") ||
		strings.Contains(work.ModelText, "自然聊天。") || strings.Contains(work.ModelText, "现在有空吗？") {
		t.Error("work persona text uses an incorrect directive or example")
	}
	wire, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var restored core.PersonaContext
	if err := json.Unmarshal(wire, &restored); err != nil {
		t.Fatal(err)
	}
	if restored.ModelText != "" || restored.CompactModelText != "" || restored.StaticShell != got.StaticShell ||
		strings.Contains(restored.StaticShell, "identity: {") || !strings.Contains(restored.StaticShell, "你是测试人格") {
		t.Fatal("MCP presentation changed the serialized persona context")
	}
}
