package mcp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vitacore/vitacore/internal/core"
)

func formatTaxonomyText(result core.KBTaxonomyResult) string {
	if len(result.Categories)+len(result.TopTags) == 0 {
		return "暂无档案分类或标签。"
	}
	var b strings.Builder
	b.WriteString("# 档案分类")
	for _, category := range result.Categories {
		fmt.Fprintf(&b, "\n\n## %s（%s）\n\n编号前缀：%s · %d 条档案 · 写入策略：%s",
			category.Name, category.Slug, category.CodePrefix, category.RecordCount, category.AgentWritePolicy)
		if category.Description != "" {
			b.WriteString("\n\n" + category.Description)
		}
		if len(category.FieldSchema) > 0 {
			b.WriteString("\n\n自定义字段\n\n")
			for _, field := range category.FieldSchema {
				line := fmt.Sprintf("%s（%s，%s）", field.Label, field.Key, field.Type)
				if field.Required {
					line += " · 必填"
				}
				if len(field.Options) > 0 {
					line += " · " + strings.Join(field.Options, "、")
				}
				writeMarkdownBullet(&b, line)
			}
		}
	}
	if len(result.TopTags) > 0 {
		b.WriteString("\n\n## 常用标签\n\n")
		for _, tag := range result.TopTags {
			writeMarkdownBullet(&b, fmt.Sprintf("%s（%d）", tag.Tag, tag.Count))
		}
	}
	return b.String()
}

func writeArchiveCard(b *strings.Builder, record core.KBRecord) {
	fmt.Fprintf(b, "## %s · %s\n\n分类：%s · 状态：%s · 适用域：%s · 版本：v%d",
		record.RecordCode, record.Title, record.CategorySlug, record.Status, record.ScopeDomain, record.CurrentVersion)
	if len(record.Tags) > 0 {
		fmt.Fprintf(b, "\n\n标签：%s", strings.Join(record.Tags, "、"))
	}
	writeNamedValues(b, "摘要", record.Summary)
	if metadata := bytes.TrimSpace(record.Metadata); len(metadata) > 0 &&
		!bytes.Equal(metadata, []byte("null")) && !bytes.Equal(metadata, []byte("{}")) {
		var formatted bytes.Buffer
		if json.Indent(&formatted, metadata, "", "  ") == nil && formatted.String() != "{}" {
			b.WriteString("\n\n**档案自定义字段**")
			writeCodeBlock(b, "json", formatted.String())
		}
	}
	if strings.TrimSpace(record.BodyMarkdown) != "" {
		b.WriteString("\n\n" + record.BodyMarkdown)
	}
}

func formatKBSearchText(result core.KBSearchResult, offset int) string {
	var b strings.Builder
	b.WriteString("# 档案搜索\n\n")
	if result.TotalIsExact {
		fmt.Fprintf(&b, "返回 %d 条，共 %d 条。", len(result.Items), result.TotalCount)
	} else {
		fmt.Fprintf(&b, "返回 %d 条，已找到至少 %d 条。", len(result.Items), result.TotalCount)
	}
	if result.SearchModeUsed != "" {
		fmt.Fprintf(&b, " 检索方式 %s。", result.SearchModeUsed)
	}
	if result.DegradedSemantic {
		b.WriteString(" 语义检索不可用，结果已降级。")
	}
	for _, hit := range result.Items {
		b.WriteString("\n\n")
		writeArchiveCard(&b, hit.Record)
		if hit.Record.BodyMarkdown == "" && hit.Snippet != hit.Record.Summary {
			writeNamedValues(&b, "命中片段", hit.Snippet)
		}
	}
	if result.DegradedSemantic && offset > 0 {
		b.WriteString("\n\n本页排序可能与前页不同。保留筛选条件，固定 search_mode=lexical，从 offset=0 重新查询。")
	} else if result.HasMore && len(result.Items) > 0 {
		fmt.Fprintf(&b, "\n\n保留当前筛选条件，用 offset=%d", max(offset, 0)+len(result.Items))
		if result.SearchModeUsed != "" && result.SearchModeUsed != "browse" {
			fmt.Fprintf(&b, "、search_mode=%s", result.SearchModeUsed)
		}
		b.WriteString(" 查看下一页。")
	} else if !result.TotalIsExact && len(result.Items) == 0 {
		b.WriteString("\n\n当前页无可用结果。可缩小检索范围并从 offset=0 重新查询。")
	}
	return b.String()
}

func formatKBRecordText(detail core.KBRecordDetail) string {
	var b strings.Builder
	if detail.Record.CurrentVersion > 0 {
		fmt.Fprintf(&b, "更新时传 expected_version=%d。若版本冲突，请重读后合并。\n\n", detail.Record.CurrentVersion)
	}
	writeArchiveCard(&b, detail.Record)
	writeNamedValues(&b, "原查询编号", detail.RedirectedFrom, "别名", strings.Join(detail.CodeAliases, "、"))
	if len(detail.Entries) > 0 {
		b.WriteString("\n\n## 时间线\n\n")
		for _, entry := range detail.Entries {
			writeMarkdownBullet(&b, fmt.Sprintf("%s · %s · %s", entry.CreatedAt.Format(time.RFC3339), entry.EntryKind, entry.EntryText))
		}
	}
	writeKBLinks(&b, "出站关联", detail.OutgoingLinks)
	writeKBLinks(&b, "入站关联", detail.IncomingLinks)
	writeKBVersions(&b, detail.Versions)
	for _, version := range detail.Versions {
		if version.VersionNo != detail.Record.CurrentVersion && strings.TrimSpace(version.BodyMarkdown) != "" {
			fmt.Fprintf(&b, "\n\n## v%d 正文\n\n%s", version.VersionNo, version.BodyMarkdown)
		}
	}
	return b.String()
}

func writeKBLinks(b *strings.Builder, heading string, links []core.KBRecordLink) {
	if len(links) == 0 {
		return
	}
	fmt.Fprintf(b, "\n\n## %s\n\n", heading)
	for _, link := range links {
		line := fmt.Sprintf("%s · %s (%s)", link.PeerRecordCode, link.PeerTitle, link.RelationType)
		if link.Note != "" {
			line += " · " + link.Note
		}
		writeMarkdownBullet(b, line)
	}
}

func writeKBVersions(b *strings.Builder, versions []core.KBRecordVersion) {
	if len(versions) == 0 {
		return
	}
	b.WriteString("\n\n## 版本时间线\n\n")
	for _, version := range versions {
		line := fmt.Sprintf("v%d · %s · %s", version.VersionNo, version.CreatedAt.Format(time.RFC3339), version.Title)
		if version.RolledBackFromVersion != nil {
			line += fmt.Sprintf(" · 回滚自 v%d", *version.RolledBackFromVersion)
		}
		if version.ChangeNote != "" {
			line += "\n" + version.ChangeNote
		}
		writeMarkdownBullet(b, line)
	}
}

func formatKBHistoryText(result core.KBRecordHistoryResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s 的版本历史\n\n当前版本：v%d", result.RecordCode, result.CurrentVersion)
	writeKBVersions(&b, result.Versions)
	if result.CompareFrom != 0 && result.CompareTo != 0 {
		fmt.Fprintf(&b, "\n\n## 版本差异（v%d → v%d）", result.CompareFrom, result.CompareTo)
		if strings.TrimSpace(result.UnifiedDiff) == "" {
			b.WriteString("\n\n所选版本没有内容差异。")
		} else {
			writeCodeBlock(&b, "diff", result.UnifiedDiff)
		}
	}
	return b.String()
}

func formatKBProposalsText(result core.KBListProposalsResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# 档案写入提案\n\n返回 %d 条。", len(result.Proposals))
	for _, proposal := range result.Proposals {
		fmt.Fprintf(&b, "\n\n## %s\n\n操作：%s · 分类：%s · 状态：%s",
			proposal.ProposalID, proposal.ActionType, proposal.CategorySlug, proposal.Status)
		writeNamedValues(&b, "档案编号", proposal.TargetRecordCode, "变更说明", proposal.ChangeNote, "审阅意见", proposal.ReviewNote)
		var payload bytes.Buffer
		if json.Indent(&payload, proposal.ProposedPayload, "", "  ") == nil {
			b.WriteString("\n\n**提案内容**")
			writeCodeBlock(&b, "json", payload.String())
		}
	}
	return b.String()
}

func formatKBGraphText(result core.KBGraphResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# 档案关联图\n\n%d 个档案，%d 条关联。", len(result.Nodes), len(result.Edges))
	if len(result.Nodes) > 0 {
		b.WriteString("\n\n## 档案\n\n")
		for _, node := range result.Nodes {
			writeMarkdownBullet(&b, fmt.Sprintf("%s · %s (%s)", node.RecordCode, node.Title, node.CategorySlug))
		}
	}
	if len(result.Edges) > 0 {
		b.WriteString("\n\n## 关联\n\n")
		for _, edge := range result.Edges {
			line := fmt.Sprintf("%s → %s (%s)", edge.SrcCode, edge.DstCode, edge.RelationType)
			if edge.Note != "" {
				line += " · " + edge.Note
			}
			writeMarkdownBullet(&b, line)
		}
	}
	return b.String()
}

func formatKBImportText(result core.KBImportResult) string {
	var b strings.Builder
	verb := "导入"
	if result.DryRun {
		verb = "导入预检"
	}
	fmt.Fprintf(&b, "# 档案%s\n\n分类 %d 个 · 新建 %d 条 · 更新 %d 条 · 跳过 %d 条 · 失败 %d 条",
		verb, result.CategoriesUpserted, result.Created, result.Updated, result.Skipped, result.Failed)
	if len(result.Items) > 0 {
		b.WriteString("\n\n")
		for _, item := range result.Items {
			line := fmt.Sprintf("[%d] %s · %s", item.Index, item.RecordCode, item.Action)
			if item.Error != "" {
				line += " · " + item.Error
			}
			writeMarkdownBullet(&b, line)
		}
	}
	return b.String()
}

func archiveWriteReceipt(summary string, redacted int) *mcp.CallToolResult {
	if redacted > 0 {
		summary += fmt.Sprintf(" Redacted %d secrets.", redacted)
	}
	return textResult(summary)
}
