package insight

import (
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// Only normalize a prose project heading. Paths, command names, quotations
// and actual conversation turns must survive verbatim.
var projectHeading = regexp.MustCompile(`(?i)^((?:项目[：:]\s*)?)vita[ _-]?core\b([\s，。:：#]|[\p{Han}]|$)`)
var outcome = regexp.MustCompile(`结果|结论|最终|已完成|已修复|已验证|验证通过|测试通过|成功|失败|未完成|未解决|仍待|未定|未验证`)
var followUp = regexp.MustCompile(`下一步|后续|待办|待部署|待验证|无需跟进`)

func NormalizeSummary(text string) string {
	return projectHeading.ReplaceAllString(strings.TrimSpace(text), "${1}VitaCore${2}")
}

// WriteHints never transforms the evidence or makes an acceptance decision.
func WriteHints(text, scope string, missingSession bool) []string {
	var hints []string
	if scope == "project" || ((scope == "work" || scope == "" && aliases.MatchString(text)) && (feature.MatchString(text) || taskLabel.MatchString(text))) {
		// A repeated identical account must at least qualify for grouping.
		f := identify(Moment{Source: Source{Text: text}, At: time.Unix(0, 0)})
		project := projectToken.FindString(aliases.ReplaceAllString(text, "VitaCore"))
		if project == "" || !strings.ContainsAny(project, "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789") {
			hints = append(hints, "补标准项目名（如 VitaCore），中英文沿用同一拼写。")
		}
		if f.isolated {
			hints = append(hints, "按独立事项拆分，勿把多个工单拼在一起。")
		} else if compareTasks(f, f).score == 0 {
			hints = append(hints, "补具体事项与实体锚点，如「事项：前端分页定位。」和真实工单或文件路径。")
		}
		if !outcome.MatchString(text) || !followUp.MatchString(text) {
			hints = append(hints, "写清结果（成功、失败或未完成）和后续待办，未知勿猜。")
		}
		if missingSession {
			hints = append(hints, "跨会话记录请带宿主 session_id 或启动回执中的 fallback_session_id。")
		}
	}
	if utf8.RuneCountInString(text) > 360 {
		hints = append(hints, "超过启动简报 360 字摘录预算，提炼结论和后续，省略调试流水。")
	}
	return hints
}
