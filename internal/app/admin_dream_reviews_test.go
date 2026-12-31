package app

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// Exercise the real process boundary without using a login or sending test
// database content outside the machine.
func TestCodexReviewAll(t *testing.T) {
	a := backgroundFixture(t)
	tenant := a.Cfg.TenantID
	dir := t.TempDir()
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("PAVO_ADMIN_API_KEY", "never-pass-this")
	script := `#!/bin/sh
set -eu
test -z "${PAVO_ADMIN_API_KEY-}"
base=$(dirname "$0")
while [ "$1" != "--output-last-message" ]; do shift; done
prompt=$(cat)
case "$prompt" in *PRIVATE*|*OLD-work*|*never-pass-this*) exit 4;; esac
case "$prompt" in
 *CHUNK*)
 if test -f "$base/part"; then touch "$base/second";exit 2;fi
 touch "$base/part"
 printf '{"items":[' >"$2"
 for i in 1 2 3 4 5 6; do
 if test "$i" -gt 1;then printf ',' >>"$2";fi
 printf '{"number":%s,"decision":"reject","reason":"证据不足"}' "$i" >>"$2"
 done
 echo ']}' >>"$2";;
 *MIXED*) touch "$base/started"
 while [ ! -f "$base/go" ]; do sleep .02; done
 echo '{"items":[{"number":2,"decision":"reject","reason":"证据不足"},{"number":1,"decision":"accept","reason":"符合记录"}]}' >"$2";;
 *DUPLICATE*) echo '{"items":[{"number":1,"decision":"accept","reason":"一"},{"number":1,"decision":"reject","reason":"二"}]}' >"$2";;
 *OFFLINE*) exit 3;;
 *ACCEPT*) echo '{"items":[{"number":1,"decision":"accept","reason":"符合记录"}]}' >"$2";;
 *CHANGED*) touch "$base/changed"
 while [ ! -f "$base/changed-ok" ]; do sleep .02; done
 echo '{"items":[{"number":1,"decision":"reject","reason":"不符"}]}' >"$2";;
 *) echo '{"items":[{"number":1,"decision":"reject","reason":"证据不足"}]}' >"$2";;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "codex"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := a.Pool.Exec(t.Context(), sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	seed := func(marker string, scopes ...string) string {
		id := uuid.NewString()
		exec(`INSERT INTO dream_runs(tenant_id,dream_run_id,status,watermark_from,watermark_to,narrative_diary) VALUES($1,$2,'staged',now()-interval '1 hour',now(),'PRIVATE_DIARY')`, tenant, id)
		for _, scope := range scopes {
			exec(`INSERT INTO dream_proposals(dream_run_id,operation_hash,phase,action_type,risk_level,target_table,target_id,before_state,after_state,evidence_quotes)
 SELECT $2,$3,'deep','lifecycle_demote','high_review','memory_episodes',e.episode_id,to_jsonb(e),
 '{"target_state":"deprioritised","retention_score":0.32,"private":"PRIVATE_ID"}',jsonb_build_array($4::text)
 FROM memory_episodes e WHERE e.tenant_id=$1 AND e.scope_domain=$3`, tenant, id, scope, marker)
		}
		return id
	}
	mixed := seed("MIXED", "work", "project")
	accepted := seed("ACCEPT", "personal_life")
	rejected := seed("REJECT", "work")
	invalid := seed("DUPLICATE", "work", "project")
	changed := seed("CHANGED", "work")
	offline := seed("OFFLINE", "project")
	chunk := seed("CHUNK")
	exec(`INSERT INTO dream_proposals(dream_run_id,operation_hash,phase,action_type,risk_level,target_table,after_state,evidence_quotes)
 SELECT $1,i::text,'rem','create_l3_rule','high_review','experience_rules','{"title":"CHUNK"}','[]' FROM generate_series(1,7) i`, chunk)
	for range 6 {
		seed("EMPTY")
	}
	request := func(method, path, key, body string, want int) reviewReport {
		t.Helper()
		req := httptest.NewRequest(method, "/admin/api/dreams/review-all"+path, strings.NewReader(body))
		req.Header.Set("X-Admin-Api-Key", key)
		res := httptest.NewRecorder()
		a.adminAPIHandler().ServeHTTP(res, req)
		if res.Code != want {
			t.Fatalf("status %d, want %d", res.Code, want)
		}
		var report reviewReport
		if want < 300 {
			if err := json.Unmarshal(res.Body.Bytes(), &report); err != nil {
				t.Fatal(err)
			}
		}
		return report
	}
	const start = `{"reviewer":"codex"}`
	request("POST", "", "agent", start, 403)
	request("POST", "", "fixture", "{}", 400)
	request("GET", "", "agent", "", 403)
	first := request("POST", "?q=not-matched", "fixture", start, 202)
	if first.Total != 13 || !first.Running {
		t.Fatal(first)
	}
	await := func(marker string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(filepath.Join(dir, marker)); err == nil {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("missing marker %s", marker)
	}
	release := func(marker string) {
		if err := os.WriteFile(filepath.Join(dir, marker), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	await("started")
	later := seed("LATER", "project")
	second := request("POST", "", "fixture", start, 202)
	if second.StartedAt != first.StartedAt || second.Total != 13 {
		t.Fatal("replayed click started another job")
	}
	release("go")
	await("changed")
	exec(`UPDATE dream_proposals SET evidence_quotes='["updated"]' WHERE dream_run_id=$1`, changed)
	release("changed-ok")
	select {
	case <-a.dreamReviews.done:
	case <-time.After(8 * time.Second):
		t.Fatal("review timed out")
	}
	await("second")
	final := request("GET", "", "fixture", "", 200)
	if final.Running || final.Total != 13 || final.Completed != 13 || final.Accepted != 2 || final.Rejected != 2 || final.Skipped != 4 || len(final.Results) != 6 {
		t.Fatalf("unexpected results: %+v", final)
	}
	if len(request("GET", "?page=3", "fixture", "", 200).Results) != 1 {
		t.Fatal("missing last result")
	}
	history := libraryRequest(t, a, "dreams?queue=history&q=符合记录", "fixture", "", 200)
	if !strings.Contains(history, mixed) || !strings.Contains(history, `"codex_reviewed":2`) || !strings.Contains(history, `"codex_accepted":1`) {
		t.Fatal("review history missing")
	}
	if details := libraryRequest(t, a, "dreams?id="+mixed, "fixture", "", 200); !strings.Contains(details, "符合记录") || !strings.Contains(details, "证据不足") {
		t.Fatal("missing review reasons")
	}
	for id, want := range map[string]string{later: "staged", mixed: "partial_applied", accepted: "applied", rejected: "discarded", invalid: "staged", changed: "staged", offline: "staged", chunk: "staged"} {
		r, err := a.Dream.InspectWithOptions(t.Context(), tenant, id, false)
		if err != nil || r.Run.Status != want {
			t.Errorf("want %s got %s (%v)", want, r.Run.Status, err)
		}
		for _, p := range r.Proposals {
			var saved string
			if err := a.Pool.QueryRow(t.Context(), "SELECT codex_reason FROM dream_proposals WHERE proposal_id=$1", p.ProposalID).Scan(&saved); err != nil {
				t.Fatal(err)
			}
			if (saved != "") != (want != "staged") {
				t.Fatal("review reason and decision must be atomic")
			}
		}
		if want == "staged" {
			for _, p := range r.Proposals {
				if p.Decision != "pending" {
					t.Error("partial write on failed review")
				}
			}
		}
	}
	var n int
	if err := a.Pool.QueryRow(context.Background(), `SELECT count(*) FROM memory_episodes WHERE tenant_id=$1 AND lifecycle_state='deprioritised'`, tenant).Scan(&n); err != nil || n != 2 {
		t.Fatal("incorrect writes", n, err)
	}
}
