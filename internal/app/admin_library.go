package app

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/dream"
	"github.com/vitacore/vitacore/internal/memory"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

// Keep the session index, its counts and its reader on the same disclosure
// boundary as /sessions in the virtual filesystem. Never select raw payloads.
const visibleTurns = `t.tenant_id=@tenant AND t.scope_domain=ANY(@scopes::text[])
 AND t.erased_at IS NULL AND t.session_kind='interactive' AND t.role IN ('user','assistant')
 AND t.source_trust_tier NOT IN ('external_tool_untrusted','system_runtime')
 AND NOT EXISTS (SELECT FROM forgotten_sessions f WHERE f.tenant_id=t.tenant_id AND f.session_id=t.session_id)`

const overviewSQL = `WITH recorded(kind,stamp,scope) AS (
 SELECT 'memories',created_at,scope_domain FROM memory_episodes
 WHERE tenant_id=@tenant AND lifecycle_state<>'forgotten'
 UNION ALL SELECT 'archives',created_at,NULL FROM kb_records WHERE tenant_id=@tenant AND deleted_at IS NULL
 UNION ALL SELECT 'dreams',started_at,NULL FROM dream_runs WHERE tenant_id=@tenant
 UNION ALL SELECT 'sessions',min(t.created_at),NULL FROM conversation_turns t WHERE ` + visibleTurns + ` GROUP BY t.session_id
), daily AS (
 SELECT kind,greatest(-1,13-((now() AT TIME ZONE 'UTC' + @minutes::int * interval '1 minute')::date -
 (stamp AT TIME ZONE 'UTC' + @minutes::int * interval '1 minute')::date)) AS slot,count(*) AS n FROM recorded GROUP BY 1,2
)
SELECT kind, sum(n)::bigint AS total,jsonb_object_agg(slot,n) FILTER(WHERE slot BETWEEN 0 AND 13) AS days,
 CASE WHEN kind='memories' THEN (SELECT jsonb_object_agg(scope,n) FROM
 (SELECT scope,count(*) n FROM recorded WHERE kind='memories' GROUP BY scope) parts) END AS distribution
 FROM daily GROUP BY kind`

const sessionSQL = `WITH matched AS (
 SELECT t.session_id, max(t.created_at) AS latest,count(*) AS turns,count(*) OVER() AS matched_total FROM conversation_turns t
 WHERE ` + visibleTurns + ` AND (@scope='' OR t.scope_domain = ANY(string_to_array(@scope, ',')))
 GROUP BY t.session_id HAVING @q='' OR bool_or(strpos(lower(t.clean_content),lower(@q))>0 OR strpos(lower(t.clean_content),lower(@canonical))>0)
 ORDER BY latest DESC,t.session_id LIMIT @size OFFSET @skip
) SELECT m.session_id,m.latest,m.turns,m.matched_total,s.title,s.scope_domain,s.channel FROM matched m
 CROSS JOIN LATERAL (SELECT left(t.clean_content,220) AS title,t.scope_domain,t.channel FROM conversation_turns t
 WHERE ` + visibleTurns + ` AND t.session_id=m.session_id AND (@scope='' OR t.scope_domain = ANY(string_to_array(@scope, ',')))
 ORDER BY t.role='user' DESC,t.created_at,t.turn_id LIMIT 1) s ORDER BY m.latest DESC,m.session_id`

const turnSQL = `SELECT count(*) OVER() AS matched_total,t.role,t.channel,t.clean_content AS body,t.created_at,t.scope_domain
 FROM conversation_turns t WHERE ` + visibleTurns + ` AND t.session_id=@id
 AND (@q='' OR strpos(lower(t.clean_content),lower(@q))>0 OR strpos(lower(t.clean_content),lower(@canonical))>0)
 ORDER BY t.created_at DESC,t.turn_id DESC LIMIT @size OFFSET @skip`

const dreamSQL = `SELECT r.dream_run_id::text AS id,r.status,r.started_at,r.decided_at,r.watermark_from,r.watermark_to,
 d.day::text AS day,d.sessions,d.turns,d.episodes,(t.task_id IS NOT NULL) AS supplemental,
 stats.proposals,stats.codex_reviewed,stats.codex_accepted,stats.reconsidered,
 (SELECT left(p.after_state->>'title',140) FROM dream_proposals p WHERE p.dream_run_id=r.dream_run_id AND p.after_state ? 'title' ORDER BY p.proposal_id LIMIT 1) AS title
 FROM dream_runs r LEFT JOIN dream_days d USING(dream_run_id,tenant_id) LEFT JOIN dream_tasks t USING(dream_run_id,tenant_id) CROSS JOIN LATERAL (
 SELECT count(*) AS proposals,count(*) FILTER(WHERE p.codex_reason<>'') AS codex_reviewed,
 count(*) FILTER(WHERE p.codex_reason<>'' AND p.decision='accepted') AS codex_accepted,
 count(p.prior_rejection_at)>0 AS reconsidered FROM dream_proposals p WHERE p.dream_run_id=r.dream_run_id
 ) stats WHERE r.tenant_id=@tenant AND (NOT @history::boolean OR r.status<>'staged') AND (NOT @review::boolean OR r.status='staged') AND (@filter='' OR r.status = ANY(string_to_array(@filter, ',')))
 AND (@q='' OR strpos(lower(r.narrative_diary),lower(@q))>0 OR EXISTS (
 SELECT FROM dream_proposals p WHERE p.dream_run_id=r.dream_run_id AND
 strpos(lower(concat_ws(' ',p.after_state->>'title',p.after_state->>'markdown_content',p.after_state->>'guidance_body',p.before_state->>'summary_text',p.codex_reason,p.evidence_quotes::text)),lower(@q))>0))
 ORDER BY r.started_at DESC,r.dream_run_id DESC LIMIT @size OFFSET @skip`

// Provide readable context for relations; identifiers and internal snapshots
// from dream_inspect are deliberately not used as display text.
const subjectsSQL = `SELECT p.proposal_id::text AS id,x.canonical_name AS first,y.canonical_name AS second,
 p.codex_reason AS reason,p.prior_rejection_at AS prior_rejection_at,
 e.summary_text AS retained,coalesce(x.scope_domain,e.scope_domain) AS scope_domain
 FROM dream_runs r JOIN dream_proposals p USING(dream_run_id)
 LEFT JOIN kg_entities x ON x.tenant_id=r.tenant_id AND x.entity_id=nullif(p.after_state->>'entity_id_1','')::uuid
 LEFT JOIN kg_entities y ON y.tenant_id=r.tenant_id AND y.entity_id=nullif(p.after_state->>'entity_id_2','')::uuid
 LEFT JOIN memory_episodes e ON e.tenant_id=r.tenant_id AND e.episode_id=nullif(p.after_state->>'canonical_episode_id','')::uuid AND e.lifecycle_state<>'forgotten'
 WHERE r.tenant_id=@tenant AND r.dream_run_id=@id::uuid AND (p.action_type IN ('update_cooccurrence','dedup_episode') OR p.codex_reason<>'')`

const experienceSQL = `SELECT * FROM (SELECT rule_id::text,rule_kind,title,trigger_condition,guidance_body,abandoned_approach,failure_reason,working_alternative,
 scope_domain,created_at,trust_state::text,recurrence_sessions
 FROM experience_rules WHERE tenant_id=@tenant AND superseded_by_id IS NULL AND scope_domain=ANY(@scopes::text[])
 UNION ALL
 SELECT episode_id::text,'lesson',left(summary_text,72),'',summary_text,NULL,NULL,NULL,
 scope_domain,occurred_at,trust_state::text,0 FROM memory_episodes e WHERE ` + activeLesson + `
 ) entries WHERE (@id='' OR rule_id=@id) AND (@scope='' OR scope_domain = ANY(string_to_array(@scope, ',')))
 AND (@filter='' OR rule_kind = ANY(string_to_array(@filter, ','))) AND (@q='' OR strpos(lower(concat_ws(' ',title,trigger_condition,guidance_body,abandoned_approach,failure_reason,working_alternative)),lower(@q))>0)
 ORDER BY created_at DESC,rule_id DESC LIMIT @size OFFSET @skip`

const jobSQL = `SELECT job_type,status::text,created_at,completed_at,run_after,attempt_count
 FROM memory_jobs WHERE tenant_id=@tenant AND (@filter='' OR status::text = ANY(string_to_array(@filter, ',')))
 ORDER BY created_at DESC,job_id DESC LIMIT @size OFFSET @skip`

const taskSQL = `SELECT created_at,submitted_at,expires_at,lease_until,cardinality(turn_ids) AS turns,dream_run_id::text AS dream
 FROM dream_tasks WHERE tenant_id=@tenant ORDER BY created_at DESC,task_id DESC LIMIT @size OFFSET @skip`

const forgottenSQL = `SELECT target_kind,scope_domain,created_at FROM memory_tombstones
 WHERE tenant_id=@tenant AND (@scope='' OR scope_domain = ANY(string_to_array(@scope, ','))) ORDER BY created_at DESC,tombstone_id DESC LIMIT @size OFFSET @skip`

func (a *App) adminLibrary(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	if path == "/admin/api/experience" && r.URL.Query().Get("view") == "growth" {
		a.adminGrowth(w, r)
		return
	}
	if path == "/admin/api/dreams" && r.Method == http.MethodPut {
		var req struct {
			Run string `json:"rollback"`
		}
		if a.Cfg.AdminAPIKey == "" || a.Dream == nil {
			writeAdminError(w, 403, "撤回梦境需要管理员权限")
			return
		}
		if decodeAdminJSON(w, r, &req) != nil || uuid.Validate(req.Run) != nil {
			writeAdminError(w, 400, "请选择要撤回的梦境")
			return
		}
		if err := a.Dream.RollbackForTenant(r.Context(), a.Cfg.TenantID, req.Run); err != nil {
			writeAdminError(w, 409, "梦境已改变或无法安全撤回")
			return
		}
		writeAdminJSON(w, 200, map[string]bool{"ok": true})
		return
	}
	if r.Method != http.MethodGet {
		writeAdminError(w, 405, "请使用查询操作")
		return
	}
	query := r.URL.Query()
	readInt := func(key string, defaultVal, min, max int) int {
		if !query.Has(key) {
			return defaultVal
		}
		v, err := strconv.Atoi(query.Get(key))
		if err != nil || v < min || v > max {
			return min - 1
		}
		return v
	}
	page, size, minutes := readInt("page", 1, 1, 1000000), readInt("size", 10, 1, 50), readInt("minutes", 0, -840, 840)
	id, keyword := query.Get("id"), strings.TrimSpace(query.Get("q"))
	if page < 1 || size < 1 || minutes < -840 || len(keyword) > 1024 || len(id) > 4096 {
		writeAdminError(w, 400, "请检查页码和筛选条件")
		return
	}
	sql := ""
	switch path {
	case "/admin/api/overview":
		sql = overviewSQL
	case "/admin/api/sessions":
		sql = sessionSQL
		if id != "" {
			sql = turnSQL
		}
	case "/admin/api/dreams":
		sql = dreamSQL
		if query.Get("kind") == "daily" {
			sql = `SELECT d.day::text AS day,d.turns,d.episodes,d.sessions,r.dream_run_id::text AS id
 FROM dream_days d JOIN dream_runs r USING(tenant_id,dream_run_id)
 WHERE d.tenant_id=@tenant AND r.status IN ('staged','applied','partial_applied') AND r.watermark_to<=now()
 ORDER BY d.day DESC,r.started_at DESC LIMIT 1`
		}
		if id != "" {
			if uuid.Validate(id) != nil {
				writeAdminError(w, 400, "请选择梦境")
				return
			}
			sql = subjectsSQL
		}
	case "/admin/api/experience":
		sql = experienceSQL
	case "/admin/api/activity":
		sql = jobSQL
		switch query.Get("kind") {
		case "tasks":
			sql = taskSQL
		case "forgotten":
			sql = forgottenSQL
		}
	default:
		http.NotFound(w, r)
		return
	}
	if !a.ensureAdminMemoryReady(w) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	names, err := memory.ReadParticipants(ctx, sqlcgen.New(a.Pool), a.Cfg.TenantID)
	if err != nil {
		writeAdminError(w, 500, "无法读取称呼")
		return
	}
	scopes := core.ResolveEffectiveScopes(nil)
	args := pgx.NamedArgs{
		"history": query.Get("queue") == "history", "review": query.Get("queue") == "review",
		"tenant": a.Cfg.TenantID, "scopes": scopes, "minutes": minutes,
		"q": keyword, "canonical": names.CanonicalQuery(keyword, scopes), "id": id,
		"scope": query.Get("scope"), "filter": query.Get("filter"),
		"size": size + 1, "skip": (page - 1) * size,
	}
	rows, err := a.Pool.Query(ctx, sql, args)
	if err != nil {
		writeAdminError(w, 500, "查询失败")
		return
	}
	items, err := pgx.CollectRows(rows, pgx.RowToMap)
	if err != nil {
		writeAdminError(w, 500, "读取失败")
		return
	}
	more := sql != overviewSQL && sql != subjectsSQL && len(items) > size
	if more {
		items = items[:size]
	}
	for _, item := range items {
		scope, _ := item["scope_domain"].(string)
		for _, field := range []string{"title", "body", "first", "second", "retained", "reason", "trigger_condition", "guidance_body", "abandoned_approach", "failure_reason", "working_alternative"} {
			if val, ok := item[field].(string); ok {
				item[field] = names.Render(val, scope)
			}
		}
	}
	response := map[string]any{"items": items, "has_more": more}
	if sql == sessionSQL || sql == turnSQL {
		response["total"] = 0
		// The last session on a page may have been forgotten since it was opened.
		if len(items) == 0 && page > 1 {
			args["size"], args["skip"] = 1, 0
			var total int64
			if err := a.Pool.QueryRow(ctx, "SELECT coalesce(max(matched_total),0) FROM ("+sql+") first_page", args).Scan(&total); err != nil {
				writeAdminError(w, 500, "统计失败")
				return
			}
			response["total"] = total
		}
		for _, item := range items {
			response["total"] = item["matched_total"]
			delete(item, "matched_total")
		}
	}
	writeAdminJSON(w, 200, response)
}

func (a *App) reviewDream(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAdminError(w, 405, "请使用审核操作")
		return
	}
	if a.Cfg.AdminAPIKey == "" || a.Dream == nil {
		writeAdminError(w, 403, "模型审核需要管理员权限与数据库")
		return
	}
	var req struct {
		Run string   `json:"run"`
		IDs []string `json:"ids"`
	}
	if decodeAdminJSON(w, r, &req) != nil || uuid.Validate(req.Run) != nil || len(req.IDs) == 0 || len(req.IDs) > 6 {
		writeAdminError(w, 400, "请选择待审核的提案")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	advice, err := a.Dream.ReviewPending(ctx, a.Cfg.TenantID, req.Run, req.IDs)
	switch {
	case errors.Is(err, dream.ErrReviewDisabled):
		writeAdminError(w, 422, "请在「系统设置 → 记忆提炼」中配置并启用模型。")
	case errors.Is(err, dream.ErrReviewChanged):
		writeAdminError(w, 409, "梦境已更新，请刷新后重试。")
	case err != nil:
		writeAdminError(w, 502, "模型未完成审核，原有选择保持不变。")
	default:
		writeAdminJSON(w, 200, map[string]any{"items": advice})
	}
}
