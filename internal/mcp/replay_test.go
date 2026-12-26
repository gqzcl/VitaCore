package mcp

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/internalapi"
)

func TestResumeWireContract(t *testing.T) {
	var r struct {
		Full, Tight, Hook core.RecallPacket
		Brief             core.Continuity
	}
	raw, err := os.ReadFile("../../web/testdata/resume.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &r); err != nil {
		t.Fatal(err)
	}
	render := func(p core.RecallPacket) string {
		return internalapi.RenderEphemeral(internalapi.FilterPacket(p, []string{"project"}, true))
	}
	old := core.MemoryItem{Kind: "episode", Content: "旧方案甲", HasCorrection: true, ScopeDomain: "project", DisclosureChannel: core.ChannelExplicit}
	r.Hook.ExplicitFacts = append(r.Hook.ExplicitFacts, old)
	old.Content = "旧方案乙"
	r.Hook.SubconsciousHints = append(r.Hook.SubconsciousHints, old)
	for name, text := range map[string]string{"MCP": formatRecallText(r.Full), "brief": formatBootstrapText(core.BootstrapSessionResult{Continuity: r.Brief}, true, nil), "tightMCP": formatRecallText(r.Tight), "hook": render(r.Hook), "tightHook": render(r.Tight)} {
		if strings.Contains(text, "旧方案") || !strings.Contains(text, "定位测试通过") || !strings.Contains(text, "待部署后验证窄屏") {
			t.Error(name, text)
		}
		if !strings.HasPrefix(name, "tight") && !strings.Contains(text, "相同工单") {
			t.Error(name, "missing grouping evidence")
		}
	}
}
