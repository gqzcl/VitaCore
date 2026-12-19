package mcp

import (
	"fmt"
	"strings"
	"time"

	"github.com/vitacore/vitacore/internal/core"
)

func writeDeadEnds(b *strings.Builder, entries []core.GraveyardEntry) {
	for _, entry := range entries {
		title := entry.Title
		if title == "" {
			title = entry.RuleID
		} else if entry.RuleID != "" {
			title += " (" + entry.RuleID + ")"
		}
		fmt.Fprintf(b, "\n### %s", title)
		writeNamedValues(b, "触发条件", entry.TriggerCondition, "失败方案", entry.AbandonedApproach,
			"原因", entry.FailureReason, "替代方案", entry.WorkingAlternative, "指引", entry.GuidanceBody)
		b.WriteString("\n")
	}
}

func formatDeadEndsText(entries []core.GraveyardEntry) string {
	if len(entries) == 0 {
		return "未找到相关的避坑记录。"
	}
	var b strings.Builder
	b.WriteString("# 避坑记录\n")
	writeDeadEnds(&b, entries)
	return b.String()
}

func formatGraphText(result core.GraphQueryResult) string {
	if len(result.SeedEntities)+len(result.Edges)+len(result.Cooccurring) == 0 {
		return "未找到相关的知识图谱记录。"
	}
	var b strings.Builder
	b.WriteString("# 知识图谱\n")
	if len(result.SeedEntities) > 0 {
		b.WriteString("\n## 匹配实体\n\n")
		for _, node := range result.SeedEntities {
			line := fmt.Sprintf("%s (%s · %s)", node.Canonical, node.EntityType, node.ScopeDomain)
			if len(node.Aliases) > 0 {
				line += "，别名：" + strings.Join(node.Aliases, "、")
			}
			writeMarkdownBullet(&b, line)
		}
	}
	if len(result.Edges) > 0 {
		b.WriteString("\n## 事实与证据\n")
		for _, edge := range result.Edges {
			target := edge.DstName
			if target == "" {
				target = edge.LiteralValue
			}
			triple := strings.Join([]string{edge.SrcName, edge.Predicate, target}, " · ")
			fact := strings.TrimSpace(edge.FactSentence)
			if fact == "" {
				fact = triple
			}
			fmt.Fprintf(&b, "\n%s\n\n", fact)
			if fact != triple && edge.SrcName != "" && edge.Predicate != "" && target != "" {
				writeMarkdownBullet(&b, triple)
			}
			writeMarkdownBullet(&b, fmt.Sprintf("事实 ID：%s · %s · %s", edge.EdgeID, edge.ScopeDomain, edge.TrustState))
			if edge.ConflictFlag {
				writeMarkdownBullet(&b, "存在冲突证据")
			}
			if !edge.ValidFrom.IsZero() {
				period := edge.ValidFrom.Format(time.RFC3339)
				if edge.ValidTo != nil {
					period += " 至 " + edge.ValidTo.Format(time.RFC3339)
				}
				writeMarkdownBullet(&b, "有效期："+period)
			}
			if edge.StanceDelta != "" {
				writeMarkdownBullet(&b, "立场变化："+edge.StanceDelta)
			}
			for _, quote := range edge.SourceQuotes {
				writeMarkdownBullet(&b, "证据："+quote)
			}
		}
	}
	if len(result.Cooccurring) > 0 {
		writeNamedValues(&b, "共现实体", strings.Join(result.Cooccurring, "、"))
	}
	return b.String()
}

func formatDreamInspectText(result core.DreamInspectResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# 做梦运行 %s\n\n状态：%s", result.Run.DreamRunID, result.Run.Status)
	if len(result.Proposals) > 0 {
		b.WriteString("\n\n## 提案\n\n")
		for _, proposal := range result.Proposals {
			writeMarkdownBullet(&b, fmt.Sprintf("%s · %s · %s · %s · %s", proposal.ProposalID,
				proposal.ActionType, proposal.TargetTable, proposal.RiskLevel, proposal.Decision))
			for _, quote := range proposal.EvidenceQuotes {
				fmt.Fprintf(&b, "  - %s\n", strings.ReplaceAll(quote, "\n", "\n    "))
			}
		}
	}
	// The narrative diary is for human review via the structured result.
	if strings.TrimSpace(result.UnifiedDiffMD) != "" {
		b.WriteString("\n\n## 变更差异")
		writeCodeBlock(&b, "diff", result.UnifiedDiffMD)
	}
	return b.String()
}
