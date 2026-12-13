package dream

import (
	"strings"
	"testing"
	"time"

	"github.com/vitacore/vitacore/internal/config"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/memory"
)

func TestDreamDBSummaryWithoutOriginal(t *testing.T) {
	db := openDreamDB(t)
	engine := NewEngine(db.pool, config.Config{TenantID: db.tenant})
	src := db.turn(t, "missing", "interactive", "assistant_derived", "原始材料即将清理")
	const summary = "周二在杭州做了文档整理，因重复条目难以查询，我们改成按主题存档；核对后一共保留十二份手册。"
	episode := db.episode(t, "missing", "shared_experience", "assistant_derived", summary, db.now, false, src)
	db.exec(t, "DELETE FROM conversation_turns WHERE tenant_id=$1 AND turn_id=$2", src)
	service := memory.NewService(db.pool, nil, db.tenant)
	packet, err := service.Recall(db.ctx, core.RecallRequest{QueryText: "杭州", ActiveMode: core.ModeCasualChat, AllowedScopes: []string{"work"}, TimeWindow: &core.RecallWindow{Start: db.now.Add(-2 * time.Hour), End: db.now}, BudgetTokens: 1000})
	if err != nil || len(packet.ExplicitFacts) != 1 || packet.ExplicitFacts[0].Content != summary {
		t.Fatalf("summary not recalled without original: %v %v", packet, err)
	}
	run, err := engine.RunDry(db.ctx, db.tenant, db.now.Add(-2*time.Hour), db.now)
	if err != nil {
		t.Fatal(err)
	}
	inspect, err := engine.Inspect(db.ctx, db.tenant, run)
	if err != nil || len(inspect.Proposals) != 1 || !strings.Contains(string(inspect.Proposals[0].AfterState), "杭州") || len(inspect.Proposals[0].EvidenceQuotes) > 0 {
		t.Fatalf("missing digest or invented quote: %v %v", inspect, err)
	}
	if err := engine.ApplyDecision(db.ctx, run, "accept", nil); err != nil {
		t.Fatal(err)
	}
	if err := engine.Rollback(db.ctx, run); err != nil {
		t.Fatal(err)
	}
	run, err = engine.RunDry(db.ctx, db.tenant, db.now.Add(-2*time.Hour), db.now)
	if err != nil {
		t.Fatal(err)
	}
	db.exec(t, "UPDATE memory_episodes SET summary_text='更正后的内容' WHERE tenant_id=$1 AND episode_id=$2", episode)
	if err := engine.ApplyDecision(db.ctx, run, "accept", nil); err == nil {
		t.Fatal("applied stale summary")
	}
}

func TestDreamDBSummaryErasure(t *testing.T) {
	db := openDreamDB(t)
	engine := NewEngine(db.pool, config.Config{TenantID: db.tenant})
	ep := db.episode(t, "origin", "project", "assistant_derived", "清晨在湖边共同核对清单，确认日期已补全，后续按时间和地点整理。", db.now, false)
	run, err := engine.RunDry(db.ctx, db.tenant, db.now.Add(-2*time.Hour), db.now)
	if err != nil {
		t.Fatal(err)
	}
	if err := engine.ApplyDecision(db.ctx, run, "accept", nil); err != nil {
		t.Fatal(err)
	}
	store := memory.NewService(db.pool, nil, db.tenant)
	if _, err := store.Forget(db.ctx, core.ForgetRequest{MemoryID: ep.String(), Reason: "用户指定遗忘"}); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.pool.QueryRow(db.ctx, "SELECT count(*) FROM mental_models WHERE tenant_id=$1", db.tenant).Scan(&n); err != nil || n != 0 {
		t.Fatal("derived model survived", n, err)
	}
	latest, err := engine.Inspect(db.ctx, db.tenant, run)
	if err != nil || strings.Contains(latest.UnifiedDiffMD, "湖边") {
		t.Fatal("derived draft survived", err)
	}
}
