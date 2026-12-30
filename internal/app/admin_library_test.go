package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/vitacore/vitacore/internal/config"
)

func libraryRequest(t *testing.T, a *App, path, key, body string, expected int) string {
	t.Helper()
	method := http.MethodGet
	if body != "" {
		method = http.MethodPut
	}
	req := httptest.NewRequest(method, "/admin/api/"+path, strings.NewReader(body))
	if key != "" {
		req.Header.Set("X-Admin-Api-Key", key)
	}
	res := httptest.NewRecorder()
	a.adminAPIHandler().ServeHTTP(res, req)
	if res.Code != expected || res.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("unexpected response on %s: %d %s", path, res.Code, res.Body.String())
	}
	return res.Body.String()
}

func TestLibraryAuthAndPageBounds(t *testing.T) {
	a := &App{Cfg: config.Config{AdminAPIKey: "human", MemoryAPIKey: "assistant"}}
	for _, path := range []string{"overview", "sessions", "dreams", "experience", "activity"} {
		libraryRequest(t, a, path, "", "", 401)
		libraryRequest(t, a, path, "assistant", "", 403)
		libraryRequest(t, a, path, "human", "", 503)
		for _, query := range []string{"?size=0", "?size=51", "?page=-1", "?page=huge", "?minutes=900"} {
			libraryRequest(t, a, path+query, "human", "", 400)
		}
	}
	libraryRequest(t, a, "dreams?id=no", "human", "", 400)
	libraryRequest(t, a, "dreams", "assistant", "{}", 403)
	libraryRequest(t, a, "overview", "human", "{}", 405)
}

func TestAdminLibraryPages(t *testing.T) {
	a := backgroundFixture(t)
	ctx := t.Context()
	tenant := a.Cfg.TenantID
	exec := func(stmt string, args ...any) {
		t.Helper()
		if _, err := a.Pool.Exec(ctx, stmt, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO conversation_turns(tenant_id,session_id,session_kind,scope_domain,channel,role,clean_content,turn_chain_hash,source_trust_tier,created_at)
 SELECT $1,id,kind,'work','codex',role,txt,txt,trust::source_trust_tier_enum,now() - n*interval '1 minute'
 FROM (VALUES
 (1,'a','interactive','assistant','答复 命中','assistant_derived'),
 (2,'a','interactive','user','首问','user_explicit'),
 (3,'b','interactive','user','第二个对话','user_explicit'),
 (4,'c','interactive','user','hidden-forgotten','user_explicit'),
 (5,'d','interactive','tool','hidden-tool','user_explicit'),
 (6,'e','subagent','assistant','hidden-subagent','assistant_derived'),
 (7,'f','interactive','user','hidden-runtime','system_runtime'),
 (8,'g','interactive','user','hidden-erased','user_explicit')) x(n,id,kind,role,txt,trust)`, tenant)
	exec(`UPDATE conversation_turns SET erased_at=now() WHERE tenant_id=$1 AND session_id='g'`, tenant)
	exec(`INSERT INTO forgotten_sessions(tenant_id,session_id) VALUES ($1,'c')`, tenant)
	fetch := func(path string) string {
		t.Helper()
		body := libraryRequest(t, a, path, "fixture", "", 200)
		if strings.Contains(body, "hidden-") || !json.Valid([]byte(body)) {
			t.Fatalf("unexpected output from %s", path)
		}
		return body
	}
	check := func(path string, want ...string) {
		t.Helper()
		body := fetch(path)
		for _, text := range want {
			if !strings.Contains(body, text) {
				t.Fatalf("%s missing %s: %s", path, text, body)
			}
		}
	}
	check("sessions?size=1", "首问", `"has_more":true`, `"turns":2`)
	check("sessions?page=2&size=1", "第二个对话", `"has_more":false`)
	check("sessions?q=命中", "首问", `"turns":2`)
	check("sessions?id=a&size=1", "答复", `"has_more":true`)
	check("sessions?id=a&q=首问", "首问", `"has_more":false`)
	for _, path := range []string{"sessions?scope=knowledge", "sessions?q=hidden", "sessions?id=c", "sessions?id=g", "activity", "activity?kind=tasks", "activity?kind=forgotten", "experience"} {
		check(path, `"items":[]`)
	}
	var counts struct {
		Items []struct {
			Kind  string
			Total int
			Days  map[string]int
		}
	}
	if err := json.Unmarshal([]byte(fetch("overview?minutes=480")), &counts); err != nil {
		t.Fatal(err)
	}
	totals := map[string]int{}
	for _, item := range counts.Items {
		totals[item.Kind] = item.Total
	}
	if totals["sessions"] != 2 || totals["memories"] != 3 {
		t.Fatal(totals)
	}
	run := uuid.NewString()
	exec(`INSERT INTO dream_runs(tenant_id,dream_run_id,status,watermark_from,watermark_to,rollback_snapshot)
 VALUES($1,$2,'applied',now()-interval '1 hour',now(),'[]')`, tenant, run)
	check("dreams?filter=applied", run)
	check("dreams?id="+run, `"items":[]`)
	libraryRequest(t, a, "dreams", "fixture", `{"rollback":"`+uuid.NewString()+`"}`, 409)
	libraryRequest(t, a, "dreams", "fixture", `{"rollback":"`+run+`"}`, 200)
	check("dreams?filter=rolled_back", run)
}
