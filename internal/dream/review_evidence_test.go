package dream

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/vitacore/vitacore/internal/config"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

func TestCodexEvidenceLookup(t *testing.T) {
	db := openDreamDB(t)
	ctx := db.ctx
	e := NewEngine(db.pool, config.Config{TenantID: db.tenant})
	user := db.turn(t, "fixture", "interactive", "user_explicit", "请重新设计")
	agent := db.turn(t, "fixture", "interactive", "assistant_derived", strings.Repeat("正文", 500)+"验收完成")
	db.exec(t, "UPDATE conversation_turns SET role='assistant' WHERE tenant_id=$1 AND turn_id=$2", agent)
	question := db.turn(t, "paired", "interactive", "user_explicit", "请验证")
	reply := db.turn(t, "paired", "interactive", "assistant_derived", "同轮回复")
	later := db.turn(t, "paired", "interactive", "assistant_derived", "PRIVATE")
	db.exec(t, "UPDATE conversation_turns SET role='assistant' WHERE tenant_id=$1 AND turn_id IN ($2,$3)", reply, later)
	hidden := db.turn(t, "hidden", "interactive", "user_explicit", "PRIVATE")
	db.exec(t, "UPDATE conversation_turns SET erased_at=now() WHERE tenant_id=$1 AND turn_id=$2", hidden)
	unrelated := db.turn(t, "wrong", "cron", "assistant_derived", "PRIVATE")
	ep := db.episode(t, "fixture", "work", "user_explicit", "可用的相关摘要", db.now, false, user)
	db.exec(t, "UPDATE memory_episodes SET disclosure_channel='explicit',mention_policy='proactive_ok',trust_state='verified' WHERE tenant_id=$1 AND episode_id=$2", ep)
	db.exec(t, `INSERT INTO mental_models(tenant_id,scope_domain,title,topic_slug,markdown_content,evidence_turn_ids)
 VALUES($1,'work','旧记录','old','已有资料',ARRAY[$2::uuid]),($1,'general','其他','else','PRIVATE',ARRAY[$2::uuid])`, user)
	id := db.insert(t, `INSERT INTO dream_runs(tenant_id,watermark_from,watermark_to,status) VALUES($1,now()-interval '1 hour',now(),'staged') RETURNING dream_run_id`)
	change, err := json.Marshal(modelChange{Title: "新记录", TopicSlug: "new", Markdown: "验收完成", Evidence: evidence{Scope: "work", Turns: []uuid.UUID{user, agent, hidden, unrelated, question}}})
	if err != nil {
		t.Fatal(err)
	}
	db.exec(t, `INSERT INTO dream_proposals(dream_run_id,operation_hash,phase,action_type,risk_level,target_table,after_state,evidence_quotes)
 SELECT dream_run_id,'demo','rem','upsert_mental_model','high_review','mental_models',$3,'[]' FROM dream_runs WHERE tenant_id=$1 AND dream_run_id=$2`, id, change)
	dir := t.TempDir()
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	script := `#!/bin/sh
set -eu
while [ "$1" != "--output-last-message" ];do shift;done
payload=$(tail -n 1)
case "$payload" in *PRIVATE*) exit 1;; esac
case "$payload" in *'"kind":"assistant"'*) ;; *) exit 2;; esac
case "$payload" in
 *'"expanded":true'*)
 for word in 验收完成 可用的相关摘要 已有资料 同轮回复; do
 case "$payload" in *"$word"*) ;; *) exit 3;; esac
 done
 echo '{"items":[{"number":1,"decision":"reject","reason":"补查后存在重复"}]}' >"$2";;
 *可用的相关摘要*|*已有资料*|*同轮回复*) exit 4;;
 *) echo '{"items":[{"number":1,"decision":"lookup","reason":"补查"}]}' >"$2";;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "codex"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	q := sqlcgen.New(db.pool)
	ps, err := q.ListDreamProposalsByRun(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	a, err := e.assess(ctx, db.tenant, ps)
	if err != nil {
		t.Fatal(err)
	}
	action, excluded, counts := a.decision()
	if counts.Rejected != 1 || a.votes[ps[0].ProposalID].Reason != "补查后存在重复" {
		t.Fatal("missing final review")
	}
	db.exec(t, "UPDATE conversation_turns SET clean_content='已更正' WHERE tenant_id=$1 AND turn_id=$2", agent)
	if err := e.applyDecision(ctx, db.tenant, id.String(), action, excluded, a); !errors.Is(err, ErrReviewChanged) {
		t.Fatalf("changed source accepted: %v", err)
	}
	got, err := q.ListDreamProposalsByRun(ctx, id)
	if err != nil || got[0].Decision != "pending" || got[0].CodexReason != "" {
		t.Fatal("stale decision persisted")
	}
}
