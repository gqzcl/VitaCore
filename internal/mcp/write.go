package mcp

import (
	"encoding/json"
	"strings"

	"github.com/vitacore/vitacore/internal/insight"
)

const writeGuide = `

### 记忆写入
- 无痕、拒绝记录时不写。未托管的事实讨论、过程和阶段进展用 commit_memory，按原角色摘录，已采集勿重交。排队不等于抽取成功。
- 先 recall_memory 查重。record_insight 只记一个新结论或可复用经验。lesson 说明验证条件、踩坑和边界，event 记经历，fact 需有依据的三元组。仅适合主动提起时选 proactive_ok。
- 沿用真实 session_id 和稳定 scope_domain。项目中英文统一，如 VitaCore。沿用具体事项名，六类信号为工单（PR/issue）、文件路径、模块、命令、任务对象、同名事项。只写真实锚点，分开独立任务。
- 正例「VitaCore前端 #417。背景：分页跳错。经过：下标定位失败。结果：按 ID 测试通过。经验：排序后用稳定 ID。后续：待验窄屏。」未完成注明阻塞和下一步。反例「改好了」「可能是缓存，已解决」。不存调试流水、凭证、无上下文碎片，不把猜测写成事实。
- 纠错先查最新 ID。update_memory 原位修订 episode 或替换事实边，附 reason，值变化带 object_value。保留两版已证实经验时用 link_memory，corrects 从同域新版指向旧版，普通进展用 continues 关联事件。再召回复核。候选 ID 只供核对，禁止自动覆盖。
- 高敏改动用 propose_memory_edit 提审。仅明确要求抹除才用 memory_forget，优先单个 ID。凭证走 vault_request。按指南给出的入口调用，直接工具无需 vitacore_write 包装。
`

func hintText(hints []string) string {
	if len(hints) == 0 {
		return ""
	}
	return "\n写入建议（无需重交） " + strings.Join(hints, " ")
}

// Only inspect supplied text. Preflight never queries or mutates memory.
func draftHints(in guideInput) string {
	var text, session, scope string
	switch in.Action {
	case "record_insight":
		var p insightInput
		if json.Unmarshal(in.Params, &p) != nil {
			return ""
		}
		text, session, scope = p.Summary, p.SessionID, p.ScopeDomain
	case "update_memory":
		var p updateMemoryInput
		if json.Unmarshal(in.Params, &p) != nil {
			return ""
		}
		text, scope = p.NewContent, p.ScopeDomain
	case "commit_memory":
		var p commitMemoryInput
		if json.Unmarshal(in.Params, &p) != nil {
			return ""
		}
		var parts []string
		for _, turn := range p.Turns {
			if turn.Role != "tool" {
				parts = append(parts, turn.Content)
			}
		}
		text, session, scope = strings.Join(parts, "\n"), p.SessionID, p.ScopeDomain
		if len(p.Turns) == 0 {
			text = p.Summary
		}
	default:
		return ""
	}
	hints := insight.WriteHints(text, strings.ToLower(strings.TrimSpace(scope)), in.Action != "update_memory" && strings.TrimSpace(session) == "")
	if len(hints) == 0 {
		return ""
	}
	return "草稿建议 " + strings.Join(hints, " ") + "\n"
}
