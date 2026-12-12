package mcp

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/vitacore/vitacore/internal/core"
)

func TestFormattedMemoryBoundaries(t *testing.T) {
	text := formatRecallText(core.RecallPacket{Degraded: true})
	if !strings.Contains(text, "未检索到") || !strings.Contains(text, "超时降级") {
		t.Fatal(text)
	}
	text = formatRecallText(core.RecallPacket{SubconsciousHints: []core.MemoryItem{{ID: "hidden-id", Content: "第一行\n第二行"}}})
	if strings.Contains(text, "hidden-id") || !strings.Contains(text, "第一行\n  第二行") {
		t.Fatal(text)
	}
	if !strings.Contains(formatGraphText(core.GraphQueryResult{}), "未找到") {
		t.Fatal("missing empty graph message")
	}
	edge := core.GraphEdgeDetail{SrcName: "用户", Predicate: "使用", LiteralValue: "中文", ConflictFlag: true}
	text = formatGraphText(core.GraphQueryResult{Edges: []core.GraphEdgeDetail{edge}})
	if !strings.Contains(text, "用户 · 使用 · 中文") || !strings.Contains(text, "存在冲突证据") {
		t.Fatal(text)
	}
}

func TestArchiveFormattingPreservesChineseAndPagination(t *testing.T) {
	body := strings.Repeat("中文🪶", 3000) + "末尾"
	r := core.KBSearchResult{HasMore: true, TotalCount: 12, DegradedSemantic: true, Items: []core.KBSearchHit{{Record: core.KBRecord{Title: "档案", BodyMarkdown: body}}}}
	got := formatKBSearchText(r, 10)
	for _, want := range []string{body, "search_mode=lexical", "offset=0", "至少 12", "降级"} {
		if !utf8.ValidString(got) || !strings.Contains(got, want) {
			t.Fatal("archive lost content or pagination metadata")
		}
	}
	if got := formatTaxonomyText(core.KBTaxonomyResult{}); !strings.Contains(got, "暂无") {
		t.Fatal(got)
	}
}
