package memory

import (
	"bytes"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/insight"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

// This golden file is consumed by MCP, internalapi and Vitest. It begins
// at the database row boundary, with deterministic source IDs and dates.
func TestResumeContract(t *testing.T) {
	type row = sqlcgen.HybridRecallRow
	texts := []string{
		"背景是翻页后会丢失定位。",
		"尝试缓存索引。第一次尝试失败，排序后跳错位置。",
		"尝试按记录 ID 定位。",
		"旧方案甲：保存列表下标。",
		"旧方案乙：保存页码。",
		"经验是按稳定 ID 重新定位。",
		"最终结论：定位测试通过。",
		"下一步：待部署后验证窄屏。",
	}
	var rows []row
	for i, text := range texts {
		id := uuid.UUID{15: byte(i + 1)}
		at := time.Date(2026, 12, 10+i, 9, 0, 0, 0, time.UTC)
		rows = append(rows, row{ItemID: id, ItemKind: "episode", ScopeDomain: "project", Content: insight.NormalizeSummary([]string{" vita-core", "VITA CORE", "vitacore"}[i%3] + "前端 #417。" + text), SourceSessionID: id.String(), TimeStart: timestamp(at), DisclosureChannel: "explicit", MentionPolicy: "proactive_ok", LexicalRank: int32(i + 1), Modulation: 1, IsLesson: i >= 3 && i <= 5, HasCorrection: i == 3 || i == 4})
	}
	a, b, c := rows[3], rows[4], rows[5]
	rows = replaceCorrected(rows, []correctionEdge{{a.ItemID, a.ItemID, b}, {a.ItemID, b.ItemID, c}, {b.ItemID, b.ItemID, c}}, map[string]bool{})
	for _, query := range []string{"上次VitaCore做到哪", "vitacore前端怎么改的", "上回Pavo前端如何改"} {
		req := core.RecallRequest{QueryText: query, AccessTrack: "mcp", BudgetTokens: 1500}
		p, _ := packRecall(req, []string{"project"}, rankRecall(rows, req, false), nil, nil, nil, nil)
		observeRecall(&p, rows, nil, req.BudgetTokens)
		raw, _ := json.Marshal(p)
		if len(p.Observations) != 1 || bytes.Contains(raw, []byte("旧方案")) || !bytes.Contains(raw, []byte("稳定 ID")) || !bytes.Contains(raw, []byte("待部署")) {
			t.Fatal(query, string(raw))
		}
	}
	var recent []recentCandidate
	for i := len(rows) - 1; i >= 0; i-- {
		r := rows[i]
		kind := "memory"
		if r.IsLesson {
			kind = "lesson"
		}
		recent = append(recent, recentCandidate{BriefMemory: core.BriefMemory{ID: r.ItemID.String(), Occurred: r.TimeStart.Time, Kind: kind, Scope: r.ScopeDomain, Tier: "hot", Summary: r.Content}, session: r.SourceSessionID})
	}
	snapshot := map[string]any{"brief": selectContinuity(recent, map[string]bool{})}
	ref := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name   string
		tokens int
	}{{"full", 1500}, {"tight", 210}, {"hook", 720}} {
		req := core.RecallRequest{QueryText: "上次VitaCore前端做到哪", BudgetTokens: tc.tokens, Automatic: tc.name == "hook", AccessTrack: "mcp", QueryTimestamp: &ref}
		p, _ := packRecall(req, []string{"project"}, rankRecall(rows, req, false), nil, nil, nil, nil)
		observeRecall(&p, rows, nil, tc.tokens)
		if p.IncludedTokens > tc.tokens {
			t.Fatal(tc.name, p.IncludedTokens)
		}
		raw, _ := json.Marshal(p.ExplicitFacts)
		if !bytes.Contains(raw, []byte("定位测试通过")) || !bytes.Contains(raw, []byte("待部署")) || bytes.Contains(raw, []byte("旧方案")) {
			t.Fatal(tc.name, string(raw))
		}
		if tc.name == "full" {
			if len(p.Observations) != 1 {
				t.Fatal(p)
			}
			o := p.Observations[0]
			if !slices.Equal(o.EvidenceIDs, uniqueReplayIDs(rows)) || strings.Count(o.Summary, "经过 · ") != 3 {
				t.Fatal(o)
			}
		}
		snapshot[tc.name] = p
	}
	actual, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	actual = append(actual, '\n')
	const path = "../../web/testdata/resume.json"
	if os.Getenv("VITACORE_UPDATE_REPLAY") == "1" {
		if err := os.WriteFile(path, actual, 0644); err != nil {
			t.Fatal(err)
		}
	}
	expected, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(actual, expected) {
		t.Fatalf("resume contract changed: %v", err)
	}
}
func uniqueReplayIDs(rows []sqlcgen.HybridRecallRow) []string {
	var ids []string
	for _, row := range rows {
		ids = append(ids, row.ItemID.String())
	}
	return ids
}

func TestResumeCompactOutcome(t *testing.T) {
	text := "VitaCore前端 #417。" + strings.Repeat("日志。", 100) + "最终结论：失败，未发布。后续：等待修正。" + strings.Repeat("日志。", 100)
	brief := briefSummary(text)
	if len([]rune(brief)) > 360 || !strings.Contains(brief, "失败，未发布") || !strings.Contains(brief, "等待修正") {
		t.Fatal(brief)
	}
	at := time.Now()
	m := core.MemoryItem{ID: uuid.NewString(), Kind: "episode", Content: text, ScopeDomain: "project", OccurredAt: &at, DisclosureChannel: core.ChannelExplicit, MentionPolicy: "proactive_ok"}
	p, _ := packRecall(core.RecallRequest{BudgetTokens: 180, QueryText: "上次VitaCore前端做到哪"}, []string{"project"}, []core.MemoryItem{m}, nil, nil, nil, nil)
	if len(p.ExplicitFacts) != 1 || p.IncludedTokens > 180 || !strings.Contains(p.ExplicitFacts[0].Content, "失败，未发布") || !strings.Contains(p.ExplicitFacts[0].Content, "等待修正") {
		t.Fatal(p)
	}
}

func TestWriteCandidateSimilarity(t *testing.T) {
	at := time.Now()
	a := "VitaCore前端 #417。经验：按页码。"
	if !similarLesson(a, "VitaCore前端 #417。经验：按 ID。", at, at.AddDate(0, 0, -5)) || similarLesson(a, "VitaCore前端 #418。经验：按 ID。", at, at) || similarLesson(a, "VitaCore前端仅讨论样式。", at, at) {
		t.Fatal("candidate grouping mismatch")
	}
}
