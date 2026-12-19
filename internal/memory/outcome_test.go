package memory

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

type outcomeStub struct {
	auditExtractor
	seen   []OutcomeInput
	review OutcomeReview
	err    error
}

func (s *outcomeStub) ReviewOutcome(_ context.Context, in OutcomeInput) (OutcomeReview, error) {
	s.seen = append(s.seen, in)
	return s.review, s.err
}

func TestOutcomeBoundaries(t *testing.T) {
	u := sqlcgen.ConversationTurn{Role: "user", Channel: "antigravity", ScopeDomain: "work", CleanContent: "继续"}
	a := sqlcgen.ConversationTurn{Role: "assistant", Channel: u.Channel, ScopeDomain: u.ScopeDomain, CleanContent: "已完成数据导出。"}
	if !outcomeCandidate([]sqlcgen.ConversationTurn{u, a}) {
		t.Fatal("short approval")
	}
	for _, mutate := range []func(*sqlcgen.ConversationTurn, *sqlcgen.ConversationTurn){
		func(u, a *sqlcgen.ConversationTurn) { u.CleanContent = "#不记录 继续" },
		func(u, a *sqlcgen.ConversationTurn) { a.Channel = "other" },
		func(u, a *sqlcgen.ConversationTurn) { u.ScopeDomain = "personal_life"; a.ScopeDomain = u.ScopeDomain },
		func(u, a *sqlcgen.ConversationTurn) { a.Role = "tool" },
		func(u, a *sqlcgen.ConversationTurn) { u.SessionKind = "subagent" },
		func(u, a *sqlcgen.ConversationTurn) { a.SourceTrustTier = "external_tool_untrusted" },
		func(u, a *sqlcgen.ConversationTurn) { u.SourceTrustTier = "system_runtime" },
	} {
		x, y := u, a
		mutate(&x, &y)
		if outcomeCandidate([]sqlcgen.ConversationTurn{x, y}) {
			t.Fatal("ineligible outcome admitted", x, y)
		}
	}
}

func TestMemoryDBOutcomeReview(t *testing.T) {
	pool, svc, tenant := integrationMemory(t)
	ctx := t.Context()
	stub := &outcomeStub{auditExtractor: auditExtractor{ExtractedBatch{Kind: routeSkip, Method: "llm"}}}
	w := NewWorkerForTenant(pool, stub, nil, tenant)
	pair := func(session, scope, channel, question, answer string) {
		t.Helper()
		u := core.TurnIngestRecord{TenantID: tenant, SessionID: session, ScopeDomain: scope, Role: "user", Channel: channel, TrustTier: core.TrustUserExplicit, RawContent: question}
		a := u
		a.Role = "assistant"
		a.TrustTier = core.TrustAssistantDerived
		a.RawContent = answer
		if n, err := svc.IngestTurnsAtomic(ctx, []core.TurnIngestRecord{u, a}, "extract_turns"); err != nil || n != 2 {
			t.Fatal(n, err)
		}
		if ok, err := w.ProcessOnce(ctx); err != nil || !ok {
			t.Fatal(ok, err)
		}
	}
	send := func(q, a string) { t.Helper(); pair("thread", "work", "antigravity", q, a) }
	send("你知道 Skills over MCP 吗？", "可以按需加载。")
	pair("thread", "personal_life", "antigravity", "私域内容", "收到")
	pair("thread", "work", "other", "其他来源", "收到")
	pair("another", "work", "antigravity", "其他会话", "收到")
	send("继续吧", "我接下来准备开发。")
	if len(stub.seen) != 0 {
		t.Fatal("ordinary dialogue sent for review")
	}
	stub.review = OutcomeReview{Kind: routeEvent, Line: 1, Result: "助手报告，Skills over MCP 扩展已提交，客户端未验证。"}
	send("是的呀小薇，那要不试一试", "扩展已经提交了（abc1234）。")
	if len(stub.seen) != 1 || !slices.Equal(stub.seen[0].Previous, []string{"你知道 Skills over MCP 吗？", "继续吧"}) || !slices.Equal(stub.seen[0].Candidates, []string{"扩展已经提交了（abc1234）。"}) {
		t.Fatalf("bad context: %+v", stub.seen)
	}
	stub.review.Result = "技能目录热更新已完成。"
	send("继续", "热更新已经改好了。")
	stub.review.Line = 2
	send("试试", "已完成无效引文测试。")
	stub.review = OutcomeReview{Kind: routeFact, Result: "用户喜欢蓝色。", Line: 1}
	send("好", "已完成用户事实测试。")
	stub.err = errors.New("offline")
	send("好", "已完成模型不可用测试。")
	if len(stub.seen) != 5 {
		t.Fatal(len(stub.seen))
	}
	var events, episodes, edges, reviewed int
	var text string
	err := pool.QueryRow(ctx, `SELECT count(*),string_agg(process_text,' '),
	(SELECT count(*) FROM memory_episodes WHERE tenant_id=$1),
	(SELECT count(*) FROM kg_edges WHERE tenant_id=$1),
	(SELECT count(*) FROM memory_jobs WHERE tenant_id=$1 AND payload#>>'{routing,kind}'='event' AND payload#>>'{routing,reason}' LIKE '会话复核%')
	FROM experience_events WHERE tenant_id=$1 AND cardinality(source_turn_ids)=2`, tenant).Scan(&events, &text, &episodes, &edges, &reviewed)
	if err != nil || events != 2 || reviewed != 2 || episodes+edges != 0 || !strings.Contains(text, "{{agent}}报告，Skills over MCP") || !strings.Contains(text, "热更新") {
		t.Fatal(events, reviewed, text, episodes, edges, err)
	}
	if _, err := svc.Forget(ctx, core.ForgetRequest{SessionID: "thread", Reason: "test"}); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM experience_events WHERE tenant_id=$1", tenant).Scan(&events); err != nil || events != 0 {
		t.Fatal(events, err)
	}
}

func TestPreserveReportedRevision(t *testing.T) {
	const answer = "已经提交了（\x60aff9f74\x60）。"
	for _, test := range []struct{ process, answer, want string }{
		{"完成 aﬀ9f74。", answer, "完成 aff9f74。"},
		{"完成 aff9f74。", answer, "完成 aff9f74。"},
		{"完成。", answer, "完成。（本轮回复中的提交号为 aff9f74）"},
		{"完成。", answer + "另有提交 c123456", "完成。"},
		{"完成。", "有 1234567 条记录", "完成。"},
	} {
		if got := preserveReportedRevision(test.process, test.answer); got != test.want {
			t.Errorf("%q want %q", got, test.want)
		}
	}
}
