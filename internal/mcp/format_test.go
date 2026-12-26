package mcp

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/vitacore/vitacore/internal/core"
)

func TestFormattedMemoryBoundaries(t *testing.T) {
	text := formatRecallText(core.RecallPacket{Degraded: true})
	if strings.Contains(text, "未检索到") || !strings.Contains(text, "超时降级") {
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

func TestReviewAndCorrectionText(t *testing.T) {
	review := core.ArchiveReview{RecordCode: "NOTE-9", ScopeDomain: "project", Version: 4, Sessions: 2, HasLesson: true, SampleID: "source-id"}
	b := formatBootstrapText(core.BootstrapSessionResult{Reviews: []core.ArchiveReview{review}}, true, nil)
	if !strings.Contains(b, "NOTE-9 · v4") || !strings.Contains(b, "source-id") {
		t.Fatal(b)
	}
	s := formatRecallText(core.RecallPacket{ExplicitFacts: []core.MemoryItem{{IsLesson: true, HasCorrection: true, Content: "old"}}, Archives: []core.ArchiveRef{{Title: "手册", Semantic: true}}})
	if !strings.Contains(s, "已有修正") || !strings.Contains(s, "手册（语义相近）") {
		t.Fatal(s)
	}
}

func TestReviewBackfillAndDegradation(t *testing.T) {
	got := formatBriefingText(core.MemoryBriefing{Reviews: []core.ArchiveReview{{RecordCode: "NOTE-1", Sources: []core.ArchiveSource{{ID: "older", Kind: "event", TimeBasis: "period", PredatesVersion: true, Excerpt: "周末整理过旧照片。"}}}}})
	for _, want := range []string{"早于本版", "时段起点", "记录于", "older", "周末整理过旧照片"} {
		if !strings.Contains(got, want) {
			t.Fatal(got)
		}
	}
	if !strings.Contains(formatBriefingText(core.MemoryBriefing{ReviewDegraded: true}), "整理线索暂不可用") {
		t.Fatal("missing review error")
	}
}

func TestSharedReviewSourceKeepsPerVersionTiming(t *testing.T) {
	src := core.ArchiveSource{ID: "same", Kind: "event", Excerpt: "同一段经过"}
	first := core.ArchiveReview{RecordCode: "NOTE-1", Sources: []core.ArchiveSource{src}}
	src.PredatesVersion = true
	second := core.ArchiveReview{RecordCode: "NOTE-2", Sources: []core.ArchiveSource{src}}
	got := formatBriefingText(core.MemoryBriefing{Reviews: []core.ArchiveReview{first, second}})
	if strings.Count(got, src.Excerpt) != 1 || !strings.Contains(got, "早于本版，后补录 · 见材料 1") || strings.Count(got, "早于本版") != 1 {
		t.Fatal(got)
	}
}

func TestPracticePromptBoundaries(t *testing.T) {
	r := core.BootstrapSessionResult{CompiledShell: "静态人格", Practices: []core.Practice{{Habit: "curation", Intensity: "brief", Revision: 1, Prompt: "有空复核档案"}, {Habit: "evidence", Intensity: "off", Revision: 2}}}
	s := formatBootstrapText(r, true, nil)
	if !strings.Contains(s, "有空复核档案") || strings.Contains(s, "evidence") || strings.Contains(formatBootstrapText(r, false, nil), "复核档案") {
		t.Fatal(s)
	}
	if !strings.Contains(formatBriefingText(core.MemoryBriefing{Practices: r.Practices}), "evidence · off · v2") {
		t.Fatal("missing revision for disabled habit")
	}
}

func TestContinuitySections(t *testing.T) {
	c := core.Continuity{Recent: []core.BriefMemory{{Summary: "最近一起做的事", Tier: "hot"}}, Impressions: []core.BriefMemory{{Summary: "有待核对的看法"}}, Trials: []core.Trial{{Status: "review", ID: "review-id"}}}
	r := core.BootstrapSessionResult{Continuity: c, CompiledShell: "静态人格"}
	for _, s := range []string{formatBootstrapText(r, true, nil), formatBriefingText(core.MemoryBriefing{Continuity: c})} {
		for _, want := range []string{"最近一起做的事", "暂时判断", "有待核对的看法", "暂停待复核", "review-id"} {
			if !strings.Contains(s, want) {
				t.Fatal(s)
			}
		}
	}
	if s := formatBootstrapText(r, false, nil); strings.Contains(s, "最近一起") || strings.Contains(s, "有待核对") || strings.Contains(s, "review-id") {
		t.Fatal(s)
	}
	in := insightInput{Kind: "impression"}
	if err := in.normalizeKind(); err != nil || in.ThematicScope != "impression" || in.MentionPolicy != "explicit_ask_only" {
		t.Fatal(in, err)
	}
}

func TestRecallReferencesOnlyVisibleEvidence(t *testing.T) {
	p := core.RecallPacket{ExplicitFacts: []core.MemoryItem{{ID: "a", Kind: "episode", Content: "恢复方法", IsLesson: true}, {ID: "b", Kind: "event", Content: "实测恢复"}}, PracticeLinks: []core.MemoryLink{{From: "a", To: "b", Relation: "derived_from"}, {From: "hidden", To: "b", Relation: "corrects"}}}
	got := formatRecallText(p)
	if !strings.Contains(got, "#1 提炼自 #2") || !strings.Contains(got, "#2 经历") || strings.Contains(got, "hidden") || strings.Contains(got, "修正") {
		t.Fatal(got)
	}
}

func TestResumeBootstrapTimeline(t *testing.T) {
	result := core.BootstrapSessionResult{Continuity: core.Continuity{Timeline: []core.Observation{{Summary: "时间线 · 前端\n结果 · 仍待复测", EvidenceIDs: []string{"a", "b"}}}}}
	text := formatBootstrapText(result, true, nil)
	if !strings.Contains(text, "仍待复测") || !strings.Contains(text, "a、b") || strings.Contains(formatBootstrapText(result, false, nil), "复测") {
		t.Fatal(text)
	}
}
