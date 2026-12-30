package memory

import (
	"strings"
	"testing"
	"time"

	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

func TestAdmissionUserSignal(t *testing.T) {
	for _, s := range []string{"继续吧", "嗯，继续吧～", "好的", "帮我看一下运行日志", "请帮我打开上一个页面", "谢谢！收到。好的。"} {
		if AMACFilter([]sqlcgen.ConversationTurn{{Role: "user", CleanContent: s}, {Role: "assistant", CleanContent: strings.Repeat("答复很长", 200)}}) {
			t.Errorf("accepted %q", s)
		}
	}
	if HasStandaloneContent("详见 /tmp/notes.md") || HasStandaloneContent("https://example.org/source") {
		t.Error("path as memory")
	}
}

func TestMemoryDBRoutingAndErasure(t *testing.T) {
	pool, svc, tenant := integrationMemory(t)
	ctx := t.Context()
	const archive = "把蓝月项目操作手册存入知识库：第一步清点站点，第二步核对采样时间，最后导出报告。"
	for _, test := range []struct {
		session, input, kind string
		batch                ExtractedBatch
	}{
		{"noise", "继续吧", "skip", ExtractedBatch{Summary: "not used"}},
		{"task", "今天天气怎么样呀？", "skip", ExtractedBatch{Kind: "skip", Method: "llm"}},
		{"event", "昨天晚上我们在杭州做完了绘本，保留十二页，非常开心。", "event", ExtractedBatch{Kind: "event", Method: "llm", Summary: "在杭州共同完成十二页绘本，用户表示开心。"}},
		{"lesson", "上次任务缓存过期，刷新缓存后重试成功，下次遇到同样的问题先检查缓存。", "lesson", ExtractedBatch{Kind: "lesson", Method: "llm", Summary: "任务合并时缓存过期，刷新缓存后重试成功。再次遇到相同情况先检查缓存。"}},
		{"kb", archive, "archive", ExtractedBatch{Kind: "archive", Method: "llm", ArchiveTitle: "蓝月采样手册", ArchiveBody: "蓝月项目采样时先清点站点，核对采样时间后再导出报告。", ArchiveCategory: "sop"}},
		{"tech", "我使用蓝月数据库", "fact", ExtractedBatch{Kind: "fact", Method: "llm", Summary: "用户使用蓝月数据库", Facts: []FactTriple{{Subject: "User", Predicate: "uses_tech", Object: "蓝月数据库", Sentence: "我使用蓝月数据库"}}}},
		{"pref", "我喜欢按主题整理笔记", "fact", ExtractedBatch{Kind: "fact", Method: "llm", Summary: "用户喜欢按主题整理笔记", Facts: []FactTriple{{Subject: "User", Predicate: "prefers_style", Object: "按主题整理笔记", Sentence: "我喜欢按主题整理笔记"}}}},
	} {
		worker := NewWorkerForTenant(pool, auditExtractor{test.batch}, nil, tenant)
		var turns []core.TurnIngestRecord
		for _, role := range []string{"user", "assistant"} {
			s := test.input
			if role == "assistant" {
				s = strings.Repeat("未确认的模型回答", 10)
			}
			turns = append(turns, core.TurnIngestRecord{TenantID: tenant, SessionID: test.session, ScopeDomain: "personal_life", Role: role, Channel: "codex", RawContent: s, TrustTier: core.TrustAssistantDerived})
		}
		if n, err := svc.IngestTurnsAtomic(ctx, turns, "extract_turns"); err != nil || n != 2 {
			t.Fatal(n, err)
		}
		if ok, err := worker.ProcessOnce(ctx); err != nil || !ok {
			t.Fatal(ok, err)
		}
		var got string
		if err := pool.QueryRow(ctx, "SELECT payload#>>'{routing,kind}' FROM memory_jobs WHERE tenant_id=$1 AND payload->>'session_id'=$2", tenant, test.session).Scan(&got); err != nil || got != test.kind {
			t.Fatal(test.session, got, err)
		}
	}
	snap, err := svc.ListAdminMemories(ctx, core.AdminMemoriesFilter{Limit: 20})
	if err != nil || len(snap.Routing) != 7 || snap.Counts.EpisodesTotal != 3 || snap.Counts.EdgesTotal != 2 {
		t.Fatalf("counts=%v routes=%v err=%v", snap.Counts, snap.Routing, err)
	}
	paged, err := svc.ListAdminMemories(ctx, core.AdminMemoriesFilter{View: "routing", Kind: "fact", Limit: 1, Offset: 1})
	if err != nil || len(paged.Routing) != 1 || paged.Routing[0].JobID != snap.Routing[1].JobID || paged.HasMore {
		t.Fatal(paged, err)
	}
	scopes := []string{"personal_life"}
	tl, err := svc.Timeline(ctx, scopes, "", "", 30, true, nil)
	if err != nil || len(tl.Nodes) != 6 || len(tl.Links) != 3 {
		t.Fatalf("timeline=%+v err=%v", tl, err)
	}
	for _, node := range tl.Nodes {
		if strings.Contains(node.Summary, "按主题") {
			t.Fatal("implicit preference escaped through timeline")
		}
		if node.Kind != "fact" {
			continue
		}
		chain, e := svc.Timeline(ctx, scopes, "", node.ID, 30, true, nil)
		if e != nil || len(chain.Nodes) != 3 || len(chain.Links) != 2 {
			t.Fatal(chain, e)
		}
		if svc.LinkMemory(ctx, []string{"work"}, chain.Links[0]) == nil {
			t.Fatal("scope bypass")
		}
	}
	var n int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM kb_write_proposals WHERE tenant_id=$1 AND status='pending'", tenant).Scan(&n); err != nil || n != 1 {
		t.Fatal("archive draft", n, err)
	}
	now := time.Now()
	p, err := svc.Recall(ctx, core.RecallRequest{QueryText: "昨天晚上我们一起做了什么", QueryTimestamp: &now, BudgetTokens: 1000})
	if err != nil || len(p.ExplicitFacts) != 1 || !strings.Contains(p.ExplicitFacts[0].Content, "杭州") {
		t.Fatalf("dated recall=%+v err=%v", p, err)
	}
	if _, err = svc.Forget(ctx, core.ForgetRequest{SessionID: "kb", Reason: "test"}); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM kb_write_proposals WHERE tenant_id=$1 AND (status='pending' OR proposed_payload::text like '%蓝月%')", tenant).Scan(&n); err != nil || n != 0 {
		t.Fatal("unredacted draft", n, err)
	}
}

func TestMemoryDBLateExperience(t *testing.T) {
	_, svc, _ := integrationMemory(t)
	ctx := t.Context()
	in := core.InsightInput{SessionID: "codex:test:late", ScopeDomain: "project", Summary: "蓝月导出任务需要核对缓存有效期。", TrustTier: core.TrustAssistantDerived, MentionPolicy: "proactive_ok"}
	m := requireInsight(t, svc, in)
	in.Kind = "event"
	in.Summary = "蓝月导出失败，刷新过期缓存后重试成功。"
	e := requireInsight(t, svc, in)
	scopes := []string{"project"}
	tl, err := svc.Timeline(ctx, scopes, "", e.EventID, 10, true, nil)
	if err != nil || len(tl.Nodes) != 2 || len(tl.Links) != 1 || tl.Links[0].From != m.EpisodeID || tl.Links[0].Relation != "related" {
		t.Fatal(tl, err)
	}
	if _, err = svc.Forget(ctx, core.ForgetRequest{SessionID: in.SessionID, Reason: "test"}); err != nil {
		t.Fatal(err)
	}
	tl, err = svc.Timeline(ctx, scopes, "", e.EventID, 10, true, nil)
	if err != nil || len(tl.Nodes) != 0 || len(tl.Links) != 0 {
		t.Fatal(tl, err)
	}
}

func TestEverydayMoment(t *testing.T) {
	for _, s := range []string{"今天看到了彩虹", "昨晚我们一起听了雨", "今早喝了茶"} {
		turns := []sqlcgen.ConversationTurn{{Role: "user", Channel: "codex", CleanContent: s}}
		if !AMACFilter(turns) || disposition(turns, ExtractedBatch{Summary: s}).Kind != routeEvent {
			t.Fatal(s)
		}
		if disposition(turns, ExtractedBatch{Kind: routeSkip}).Kind != routeSkip {
			t.Fatal("skip overridden")
		}
	}
	for _, s := range []string{"今天看到了什么？", "如果今天看到了彩虹", "明天打算去散步", "帮我查一下今天有没有下雨"} {
		if everydayMoment(s) {
			t.Fatal(s)
		}
	}
}
