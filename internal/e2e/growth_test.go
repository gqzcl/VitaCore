package e2e_test

import (
	"fmt"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestGrowthLinks(t *testing.T) {
	a, tenant := setupIsolatedApp(t)
	ctx := t.Context()
	var model, rule, trial, lesson string
	for _, item := range []struct {
		sql  string
		dest *string
	}{
		{`INSERT INTO memory_episodes(tenant_id,thematic_scope,summary_text,source_session_id,source_turn_ids,occurred_at,source_trust_tier) VALUES ($1,'lesson','实践收获','s1','{}',now(),'assistant_derived') RETURNING episode_id::text`, &lesson},
		{`INSERT INTO mental_models(tenant_id,title,topic_slug,markdown_content,evidence_session_ids) VALUES ($1,'认知','model','内容','{s1}') RETURNING model_page_id::text`, &model},
		{`INSERT INTO experience_rules(tenant_id,title,trigger_condition,guidance_body,rule_kind,evidence_session_ids) VALUES ($1,'方法','条件','正文','rule','{s1}') RETURNING rule_id::text`, &rule},
		{`INSERT INTO practice_trials(tenant_id,scope_domain,occasion,method,status,ends_at) VALUES ($1,'general','resume','check_context','trying',now()) RETURNING trial_id::text`, &trial},
	} {
		if err := a.Pool.QueryRow(ctx, item.sql, tenant).Scan(item.dest); err != nil {
			t.Fatal(err)
		}
	}
	handler := a.HTTPHandler()
	call := func(source, target string, link bool, status int) string {
		t.Helper()
		method := "GET"
		body := ""
		if target != "" {
			method = "PUT"
			body = fmt.Sprintf(`{"target":%q,"linked":%t}`, target, link)
		}
		req := httptest.NewRequest(method, "/admin/api/experience?view=growth&source="+url.QueryEscape(source), strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:19000"
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("got %d %s", w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	model = "model:" + model
	rule = "rule:" + rule
	trial = "trial:" + trial
	if res := call(model, "", false, 200); !strings.Contains(res, `"shared":true`) || strings.Contains(res, `"linked":true`) {
		t.Fatal(res)
	}
	call(model, rule, true, 200)
	call(rule, model, true, 409)
	call(rule, "habit:evidence", true, 200)
	call(trial, rule, true, 200)
	call("habit:evidence", "habit:continuity", true, 409)
	call(model, "rule:"+uuid.NewString(), true, 409)
	if res := call(rule, "", false, 200); strings.Count(res, `"linked":true`) != 3 {
		t.Fatal(res)
	}
	call(rule, model, false, 200)
	if res := call(model, "", false, 200); strings.Contains(res, `"linked":true`) {
		t.Fatal(res)
	}

	call(model, "lesson:"+lesson, true, 200)
	call("lesson:"+lesson, "habit:evidence", true, 200)
	if res := call("habit:evidence", "", false, 200); !strings.Contains(res, "实践收获") {
		t.Fatal(res)
	}
	if _, err := a.Pool.Exec(ctx, "UPDATE memory_episodes SET mention_policy='explicit_ask_only' WHERE episode_id=$1", lesson); err != nil {
		t.Fatal(err)
	}
	if res := call("habit:evidence", "", false, 200); strings.Contains(res, lesson) {
		t.Fatal("hidden lesson leaked", res)
	}
	call(trial, "lesson:"+lesson, true, 409)
	_, other := setupIsolatedApp(t)
	var foreign string
	if err := a.Pool.QueryRow(ctx, `INSERT INTO mental_models(tenant_id,title,topic_slug,markdown_content) VALUES ($1,'外部','x','正文') RETURNING model_page_id::text`, other).Scan(&foreign); err != nil {
		t.Fatal(err)
	}
	call(rule, "model:"+foreign, true, 409)
}
