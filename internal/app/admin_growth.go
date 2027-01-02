package app

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/memory"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

// Match the briefing's eligibility and correction rules for lesson episodes.
const activeLesson = `e.tenant_id=@tenant AND e.scope_domain=ANY(@scopes::text[])
 AND e.thematic_scope='lesson' AND e.lifecycle_state='active'
 AND e.trust_state IN ('verified','corroborated') AND e.disclosure_channel='explicit'
 AND e.mention_policy='proactive_ok' AND e.occurred_at<=now()
 AND NOT EXISTS(SELECT FROM memory_links ml JOIN memory_episodes n ON n.episode_id=ml.from_id
 WHERE ml.tenant_id=e.tenant_id AND ml.to_id=e.episode_id AND ml.relation='corrects'
 AND n.tenant_id=e.tenant_id AND n.scope_domain=e.scope_domain AND n.thematic_scope='lesson'
 AND n.lifecycle_state='active' AND n.trust_state IN ('verified','corroborated')
 AND n.disclosure_channel='explicit' AND n.mention_policy='proactive_ok' AND n.occurred_at<=now())`

// Node identities are scoped to the signed-in admin's tenant. Both mutations
// and navigation resolve live endpoints, never titles supplied by a client.
const growthNodes = `WITH nodes(kind,key,title,scope,sessions,stamp) AS (
 SELECT 'model',model_page_id::text,title,scope_domain,evidence_session_ids,updated_at
 FROM mental_models WHERE tenant_id=@tenant AND scope_domain=ANY(@scopes::text[])
 UNION ALL
 SELECT 'rule',rule_id::text,title,scope_domain,evidence_session_ids,created_at
 FROM experience_rules WHERE tenant_id=@tenant AND scope_domain=ANY(@scopes::text[])
 AND superseded_by_id IS NULL AND trust_state NOT IN ('rejected','quarantined')
 UNION ALL
 SELECT 'lesson',episode_id::text,left(summary_text,160),scope_domain,ARRAY[source_session_id],occurred_at
 FROM memory_episodes e WHERE ` + activeLesson + `
 UNION ALL
 SELECT 'trial',trial_id::text,occasion||':'||method,scope_domain,'{}'::text[],updated_at
 FROM practice_trials WHERE tenant_id=@tenant AND scope_domain=ANY(@scopes::text[]) AND status<>'dropped'
 UNION ALL
 SELECT 'habit',h,h,'','{}'::text[],NULL::timestamptz
 FROM unnest(ARRAY['continuity','evidence','curation']) h
), pairs AS (
 SELECT b.kind,b.key,b.title,b.scope,b.stamp,
 (a.scope=b.scope AND a.scope<>'' AND array_remove(a.sessions,'') && array_remove(b.sessions,'')) AS shared,
 (CASE WHEN a.kind='model' THEN a.key WHEN b.kind='model' THEN b.key END)::uuid AS model_id,
 (CASE WHEN a.kind='rule' THEN a.key WHEN b.kind='rule' THEN b.key END)::uuid AS rule_id,
 (CASE WHEN a.kind='lesson' THEN a.key WHEN b.kind='lesson' THEN b.key END)::uuid AS lesson_id,
 (CASE WHEN a.kind='trial' THEN a.key WHEN b.kind='trial' THEN b.key END)::uuid AS trial_id,
 CASE WHEN a.kind='habit' THEN a.key WHEN b.kind='habit' THEN b.key END AS habit
 FROM nodes a JOIN nodes b ON a.kind<>b.kind
 WHERE a.kind||':'||a.key=@source
) `

const matchPair = `l.tenant_id=@tenant AND l.model_id IS NOT DISTINCT FROM p.model_id
 AND l.rule_id IS NOT DISTINCT FROM p.rule_id AND l.trial_id IS NOT DISTINCT FROM p.trial_id
 AND l.lesson_id IS NOT DISTINCT FROM p.lesson_id AND l.habit IS NOT DISTINCT FROM p.habit`

const growthList = growthNodes + `
 SELECT p.kind,p.key,p.title,p.scope,coalesce(p.shared,false) AS shared,l.link_id IS NOT NULL AS linked
 FROM pairs p LEFT JOIN growth_links l ON ` + matchPair + `
 WHERE (@kind='' OR p.kind=@kind) AND (@q='' OR strpos(lower(p.title),lower(@q))>0)
 AND (@browse::boolean OR l.link_id IS NOT NULL OR p.shared)
 ORDER BY linked DESC,shared DESC,p.stamp DESC NULLS LAST,p.kind,p.key LIMIT 21 OFFSET @skip`

const growthAdd = growthNodes + `
 INSERT INTO growth_links(tenant_id,model_id,rule_id,lesson_id,trial_id,habit)
 SELECT @tenant,model_id,rule_id,lesson_id,trial_id,habit FROM pairs WHERE kind||':'||key=@target
 ON CONFLICT DO NOTHING`

const growthRemove = growthNodes + `
 DELETE FROM growth_links l USING pairs p WHERE p.kind||':'||p.key=@target AND ` + matchPair

func (a *App) adminGrowth(w http.ResponseWriter, r *http.Request) {
	if !a.ensureAdminMemoryReady(w) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	q := r.URL.Query()
	source := q.Get("source")
	if source == "" || len(source) > 64 {
		writeAdminError(w, 400, "请选择关联来源")
		return
	}
	args := pgx.NamedArgs{"tenant": a.Cfg.TenantID, "scopes": core.ResolveEffectiveScopes(nil), "source": source}
	switch r.Method {
	case http.MethodPut:
		var req struct {
			Target string `json:"target"`
			Linked *bool  `json:"linked"`
		}
		if decodeAdminJSON(w, r, &req) != nil || req.Linked == nil || req.Target == "" || len(req.Target) > 64 {
			writeAdminError(w, 400, "请指定目标和关联状态")
			return
		}
		args["target"] = req.Target
		query := growthRemove
		if *req.Linked {
			query = growthAdd
		}
		result, err := a.Pool.Exec(ctx, query, args)
		if err != nil {
			writeAdminError(w, 500, "无法更新关联")
			return
		}
		if result.RowsAffected() != 1 {
			writeAdminError(w, 409, "关联或来源已变化，请刷新后检查")
			return
		}
		writeAdminJSON(w, 200, map[string]bool{"ok": true})
	case http.MethodGet:
		page, _ := strconv.Atoi(q.Get("page"))
		if page < 0 || page > 100000 || len(q.Get("q")) > 512 {
			writeAdminError(w, 400, "请检查页码与关键词")
			return
		}
		names, err := memory.ReadParticipants(ctx, sqlcgen.New(a.Pool), a.Cfg.TenantID)
		if err != nil {
			writeAdminError(w, 500, "无法读取称呼")
			return
		}
		args["skip"] = max(0, page-1) * 20
		args["kind"] = q.Get("kind")
		args["browse"] = q.Get("browse") == "1"
		args["q"] = strings.TrimSpace(q.Get("q"))
		rows, err := a.Pool.Query(ctx, growthList, args)
		if err != nil {
			writeAdminError(w, 500, "无法查询关联")
			return
		}
		items, err := pgx.CollectRows(rows, pgx.RowToMap)
		if err != nil {
			writeAdminError(w, 500, "无法读取关联")
			return
		}
		for _, item := range items {
			item["title"] = names.Render(item["title"].(string), item["scope"].(string))
		}
		writeAdminJSON(w, 200, map[string]any{"items": items[:min(20, len(items))], "more": len(items) > 20})
	default:
		writeAdminError(w, 405, "仅支持 GET 和 PUT")
	}
}
