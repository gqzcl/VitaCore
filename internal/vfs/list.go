package vfs

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

func (s *Service) List(ctx context.Context, req core.VFSListRequest) (core.VFSListResult, error) {
	p, err := NormalizePath(req.Path)
	if err != nil {
		return core.VFSListResult{}, err
	}
	scopes := core.ResolveEffectiveScopes(req.AllowedScopes, req.ActiveMode, req.HasWorkTools)
	res := core.VFSListResult{
		Path:         p,
		ActiveScopes: scopes,
		Entries:      []core.VFSEntry{},
		Offset:       max(0, req.Offset),
	}
	if len(scopes) == 0 {
		return res, nil
	}
	limit := clampLimit(req.Limit, defaultListCap, maxListCap)
	tenant := s.tenant(req.TenantID)
	parts := splitPath(p)

	err = s.withReadTx(ctx, func(txCtx context.Context, tx pgx.Tx, q *sqlcgen.Queries) error {
		switch len(parts) {
		case 0:
			entries, err := s.listRoot(txCtx, tx, tenant, scopes)
			if err != nil {
				return err
			}
			res.Entries, res.TotalCount, res.HasMore = paginate(entries, res.Offset, limit)
			return nil

		case 1:
			switch parts[0] {
			case "INDEX.md":
				return core.ErrVFSNotDir
			case "kb":
				entries, err := s.listKBCategories(txCtx, tx, tenant, scopes)
				if err != nil {
					return err
				}
				res.Entries, res.TotalCount, res.HasMore = paginate(entries, res.Offset, limit)
				return nil
			case "models":
				entries, err := s.listModelScopes(txCtx, tx, tenant, scopes)
				if err != nil {
					return err
				}
				res.Entries, res.TotalCount, res.HasMore = paginate(entries, res.Offset, limit)
				return nil
			case "memories":
				entries, err := s.listMemoriesRoot(txCtx, tx, tenant, scopes)
				if err != nil {
					return err
				}
				res.Entries, res.TotalCount, res.HasMore = paginate(entries, res.Offset, limit)
				return nil
			case "sessions":
				entries, total, hasMore, err := s.listSessions(txCtx, tx, tenant, scopes, readParticipants(txCtx, q, tenant), res.Offset, limit)
				if err != nil {
					return err
				}
				res.Entries, res.TotalCount, res.HasMore = entries, total, hasMore
				return nil
			default:
				return core.ErrVFSNotFound
			}

		case 2:
			switch parts[0] {
			case "kb":
				if hasMDFileSuffix(parts[1]) {
					return core.ErrVFSNotDir
				}
				entries, total, hasMore, err := s.listKBRecords(txCtx, tx, tenant, scopes, parts[1], res.Offset, limit)
				if err != nil {
					return err
				}
				res.Entries, res.TotalCount, res.HasMore = entries, total, hasMore
				return nil
			case "models":
				if !slices.Contains(scopes, parts[1]) {
					return core.ErrVFSNotFound
				}
				entries, total, hasMore, err := s.listModelsInScope(txCtx, tx, tenant, parts[1], res.Offset, limit)
				if err != nil {
					return err
				}
				res.Entries, res.TotalCount, res.HasMore = entries, total, hasMore
				return nil
			case "memories":
				switch parts[1] {
				case "daily":
					entries, total, hasMore, err := s.listDailyLogs(txCtx, tx, tenant, scopes, res.Offset, limit)
					if err != nil {
						return err
					}
					res.Entries, res.TotalCount, res.HasMore = entries, total, hasMore
					return nil
				case "lessons":
					entries, err := s.listLessonsScopes(txCtx, tx, tenant, scopes)
					if err != nil {
						return err
					}
					res.Entries, res.TotalCount, res.HasMore = paginate(entries, res.Offset, limit)
					return nil
				case "impressions":
					entries, err := s.listImpressionsScopes(txCtx, tx, tenant, scopes)
					if err != nil {
						return err
					}
					res.Entries, res.TotalCount, res.HasMore = paginate(entries, res.Offset, limit)
					return nil
				case "facts":
					entries, err := s.listFactsScopes(txCtx, tx, tenant, scopes)
					if err != nil {
						return err
					}
					res.Entries, res.TotalCount, res.HasMore = paginate(entries, res.Offset, limit)
					return nil
				case "graveyard":
					entries, err := s.listGraveyardScopes(txCtx, tx, tenant, scopes)
					if err != nil {
						return err
					}
					res.Entries, res.TotalCount, res.HasMore = paginate(entries, res.Offset, limit)
					return nil
				default:
					return core.ErrVFSNotFound
				}
			case "sessions":
				if hasMDFileSuffix(parts[1]) {
					return core.ErrVFSNotDir
				}
				return core.ErrVFSNotFound
			default:
				return core.ErrVFSNotFound
			}

		case 3:
			if hasMDFileSuffix(parts[2]) && (parts[0] == "kb" || parts[0] == "models" || parts[0] == "memories") {
				return core.ErrVFSNotDir
			}
			return core.ErrVFSNotFound

		default:
			return core.ErrVFSNotFound
		}
	})
	if err != nil {
		return core.VFSListResult{}, err
	}
	return res, nil
}

func (s *Service) listRoot(ctx context.Context, tx pgx.Tx, tenant string, scopes []string) ([]core.VFSEntry, error) {
	var kbCount, modelCount, memCount, sessCount int
	offsetSec := localOffsetSeconds()
	err := tx.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM kb_records WHERE tenant_id=$1 AND deleted_at IS NULL AND scope_domain=ANY($2::text[])),
		(SELECT count(*) FROM mental_models WHERE tenant_id=$1 AND scope_domain=ANY($2::text[])),
		(
			(SELECT count(*) FROM (
				SELECT ((occurred_at AT TIME ZONE 'UTC') + make_interval(secs => $3))::date AS d
				FROM experience_events WHERE tenant_id=$1 AND scope_domain=ANY($2::text[])
				UNION
				SELECT ((occurred_at AT TIME ZONE 'UTC') + make_interval(secs => $3))::date AS d
				FROM memory_episodes WHERE tenant_id=$1 AND scope_domain=ANY($2::text[])
				  AND lifecycle_state IN ('active','deprioritised') AND trust_state IN ('verified','corroborated')
				  AND disclosure_channel='explicit' AND mention_policy IN ('proactive_ok','explicit_ask_only')
			) days)
			+ (SELECT count(DISTINCT scope_domain) FROM (
				SELECT scope_domain FROM memory_episodes WHERE tenant_id=$1 AND scope_domain=ANY($2::text[])
				  AND thematic_scope='lesson' AND lifecycle_state IN ('active','deprioritised')
				  AND trust_state IN ('verified','corroborated') AND disclosure_channel='explicit'
				  AND mention_policy IN ('proactive_ok','explicit_ask_only')
				UNION
				SELECT scope_domain FROM experience_rules WHERE tenant_id=$1 AND scope_domain=ANY($2::text[])
				  AND trust_state IN ('verified','corroborated') AND superseded_by_id IS NULL AND rule_kind<>'graveyard'
			) lessons)
			+ (SELECT count(DISTINCT scope_domain) FROM memory_episodes WHERE tenant_id=$1 AND scope_domain=ANY($2::text[])
				  AND thematic_scope='impression' AND lifecycle_state IN ('active','deprioritised')
				  AND trust_state IN ('verified','corroborated') AND disclosure_channel='explicit'
				  AND mention_policy IN ('proactive_ok','explicit_ask_only'))
			+ (SELECT count(DISTINCT scope_domain) FROM kg_edges WHERE tenant_id=$1 AND scope_domain=ANY($2::text[])
				  AND upper_inf(system_period) AND valid_period @> now()
				  AND trust_state IN ('verified','corroborated') AND disclosure_channel='explicit'
				  AND mention_policy IN ('proactive_ok','explicit_ask_only'))
			+ (SELECT count(DISTINCT scope_domain) FROM experience_rules WHERE tenant_id=$1 AND scope_domain=ANY($2::text[])
				  AND trust_state IN ('verified','corroborated') AND superseded_by_id IS NULL AND rule_kind='graveyard')
		),
		(SELECT count(DISTINCT t.session_id) FROM conversation_turns t
		 WHERE t.tenant_id=$1 AND t.scope_domain=ANY($2::text[])
		   AND t.erased_at IS NULL AND t.session_kind='interactive' AND t.role IN ('user','assistant')
		   AND t.source_trust_tier NOT IN ('external_tool_untrusted','system_runtime')
		   AND NOT EXISTS (SELECT 1 FROM forgotten_sessions fs WHERE fs.tenant_id=t.tenant_id AND fs.session_id=t.session_id))`,
		tenant, scopes, float64(offsetSec),
	).Scan(&kbCount, &modelCount, &memCount, &sessCount)
	if err != nil {
		return nil, err
	}
	return []core.VFSEntry{
		{Path: "/INDEX.md", Name: "INDEX.md", Kind: "file", Summary: "实时总览地图（目录统计、心智模型、近期档案、每日日志、主动可见要点与最近会话）"},
		{Path: "/kb", Name: "kb", Kind: "dir", ItemCount: kbCount, Summary: "知识档案库分类与 Markdown 档案"},
		{Path: "/models", Name: "models", Kind: "dir", ItemCount: modelCount, Summary: "已沉淀的 L1 心智模型页面"},
		{Path: "/memories", Name: "memories", Kind: "dir", ItemCount: memCount, Summary: "每日日志、经验规则、印象、双时态事实与死胡同墓地"},
		{Path: "/sessions", Name: "sessions", Kind: "dir", ItemCount: sessCount, Summary: "脱敏后的交互式原始对话记录（只读）"},
	}, nil
}

func (s *Service) listKBCategories(ctx context.Context, tx pgx.Tx, tenant string, scopes []string) ([]core.VFSEntry, error) {
	rows, err := tx.Query(ctx, `SELECT c.slug, c.name, c.code_prefix, c.description,
			count(r.record_id)::int AS cnt, max(r.updated_at) AS latest
		FROM kb_categories c
		LEFT JOIN kb_records r ON r.tenant_id=c.tenant_id AND r.category_slug=c.slug
			AND r.deleted_at IS NULL AND r.scope_domain=ANY($2::text[])
		WHERE c.tenant_id=$1
		GROUP BY c.slug, c.name, c.code_prefix, c.description
		ORDER BY c.slug ASC`, tenant, scopes)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var entries []core.VFSEntry
	for rows.Next() {
		var slug, name, prefix, desc string
		var cnt int
		var latest *time.Time
		if err := rows.Scan(&slug, &name, &prefix, &desc, &cnt, &latest); err != nil {
			return nil, err
		}
		summary := fmt.Sprintf("%s (%s)", name, prefix)
		if strings.TrimSpace(desc) != "" {
			summary += " · " + compactPreview(desc, 64)
		}
		var updated *time.Time
		if latest != nil {
			updated = timePtr(*latest)
		}
		entries = append(entries, core.VFSEntry{
			Path:      "/kb/" + slug,
			Name:      slug,
			Kind:      "dir",
			ItemCount: cnt,
			Summary:   summary,
			UpdatedAt: updated,
		})
	}
	return entries, rows.Err()
}

func (s *Service) listKBRecords(ctx context.Context, tx pgx.Tx, tenant string, scopes []string, category string, offset, limit int) ([]core.VFSEntry, int, bool, error) {
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM kb_categories WHERE tenant_id=$1 AND slug=$2)`, tenant, category).Scan(&exists); err != nil {
		return nil, 0, false, err
	}
	if !exists {
		return nil, 0, false, core.ErrVFSNotFound
	}
	var total int
	if err := tx.QueryRow(ctx, `SELECT count(*)::int FROM kb_records
		WHERE tenant_id=$1 AND category_slug=$2 AND deleted_at IS NULL AND scope_domain=ANY($3::text[])`,
		tenant, category, scopes).Scan(&total); err != nil {
		return nil, 0, false, err
	}
	rows, err := tx.Query(ctx, `SELECT record_code, title, summary, status, scope_domain, current_version, updated_at
		FROM kb_records
		WHERE tenant_id=$1 AND category_slug=$2 AND deleted_at IS NULL AND scope_domain=ANY($3::text[])
		ORDER BY updated_at DESC, record_code ASC
		LIMIT $4 OFFSET $5`, tenant, category, scopes, limit, offset)
	if err != nil {
		return nil, 0, false, err
	}
	defer rows.Close()
	entries := []core.VFSEntry{}
	for rows.Next() {
		var code, title, summary, status, scope string
		var ver int
		var updated time.Time
		if err := rows.Scan(&code, &title, &summary, &status, &scope, &ver, &updated); err != nil {
			return nil, 0, false, err
		}
		desc := fmt.Sprintf("[v%d · %s] %s", ver, status, title)
		if strings.TrimSpace(summary) != "" {
			desc += " — " + compactPreview(summary, 64)
		}
		entries = append(entries, core.VFSEntry{
			Path:        "/kb/" + category + "/" + code + ".md",
			Name:        code + ".md",
			Kind:        "file",
			ScopeDomain: scope,
			Summary:     desc,
			UpdatedAt:   timePtr(updated),
		})
	}
	if err := rows.Err(); err != nil {
		return nil, 0, false, err
	}
	return entries, total, offset+len(entries) < total, nil
}

func (s *Service) listModelScopes(ctx context.Context, tx pgx.Tx, tenant string, scopes []string) ([]core.VFSEntry, error) {
	rows, err := tx.Query(ctx, `SELECT scope_domain, count(*)::int, max(updated_at)
		FROM mental_models
		WHERE tenant_id=$1 AND scope_domain=ANY($2::text[])
		GROUP BY scope_domain
		ORDER BY scope_domain ASC`, tenant, scopes)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var entries []core.VFSEntry
	for rows.Next() {
		var scope string
		var cnt int
		var latest time.Time
		if err := rows.Scan(&scope, &cnt, &latest); err != nil {
			return nil, err
		}
		entries = append(entries, core.VFSEntry{
			Path:        "/models/" + scope,
			Name:        scope,
			Kind:        "dir",
			ScopeDomain: scope,
			ItemCount:   cnt,
			Summary:     fmt.Sprintf("%s 域心智模型", scope),
			UpdatedAt:   timePtr(latest),
		})
	}
	return entries, rows.Err()
}

func (s *Service) listModelsInScope(ctx context.Context, tx pgx.Tx, tenant, scope string, offset, limit int) ([]core.VFSEntry, int, bool, error) {
	var total int
	if err := tx.QueryRow(ctx, `SELECT count(*)::int FROM mental_models WHERE tenant_id=$1 AND scope_domain=$2`, tenant, scope).Scan(&total); err != nil {
		return nil, 0, false, err
	}
	rows, err := tx.Query(ctx, `SELECT topic_slug, title, version_no, evidence_count, is_pinned_briefing, updated_at
		FROM mental_models
		WHERE tenant_id=$1 AND scope_domain=$2
		ORDER BY is_pinned_briefing DESC, updated_at DESC, topic_slug ASC
		LIMIT $3 OFFSET $4`, tenant, scope, limit, offset)
	if err != nil {
		return nil, 0, false, err
	}
	defer rows.Close()
	entries := []core.VFSEntry{}
	for rows.Next() {
		var slug, title string
		var ver, evCnt int
		var pinned bool
		var updated time.Time
		if err := rows.Scan(&slug, &title, &ver, &evCnt, &pinned, &updated); err != nil {
			return nil, 0, false, err
		}
		tag := ""
		if pinned {
			tag = "置顶 · "
		}
		name := EncodeSegment(slug) + ".md"
		entries = append(entries, core.VFSEntry{
			Path:        "/models/" + scope + "/" + name,
			Name:        name,
			Kind:        "file",
			ScopeDomain: scope,
			Summary:     fmt.Sprintf("%s[v%d · %d条证据] %s", tag, ver, evCnt, title),
			UpdatedAt:   timePtr(updated),
		})
	}
	if err := rows.Err(); err != nil {
		return nil, 0, false, err
	}
	return entries, total, offset+len(entries) < total, nil
}

func (s *Service) listMemoriesRoot(ctx context.Context, tx pgx.Tx, tenant string, scopes []string) ([]core.VFSEntry, error) {
	var dailyCnt, lessonCnt, impCnt, factCnt, graveCnt int
	offsetSec := localOffsetSeconds()
	err := tx.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM (
			SELECT ((occurred_at AT TIME ZONE 'UTC') + make_interval(secs => $3))::date AS d
			FROM experience_events WHERE tenant_id=$1 AND scope_domain=ANY($2::text[])
			UNION
			SELECT ((occurred_at AT TIME ZONE 'UTC') + make_interval(secs => $3))::date AS d
			FROM memory_episodes WHERE tenant_id=$1 AND scope_domain=ANY($2::text[])
			  AND lifecycle_state IN ('active','deprioritised') AND trust_state IN ('verified','corroborated')
			  AND disclosure_channel='explicit' AND mention_policy IN ('proactive_ok','explicit_ask_only')
		) days),
		(SELECT count(DISTINCT scope_domain) FROM (
			SELECT scope_domain FROM memory_episodes WHERE tenant_id=$1 AND scope_domain=ANY($2::text[])
			  AND thematic_scope='lesson' AND lifecycle_state IN ('active','deprioritised')
			  AND trust_state IN ('verified','corroborated') AND disclosure_channel='explicit'
			  AND mention_policy IN ('proactive_ok','explicit_ask_only')
			UNION
			SELECT scope_domain FROM experience_rules WHERE tenant_id=$1 AND scope_domain=ANY($2::text[])
			  AND trust_state IN ('verified','corroborated') AND superseded_by_id IS NULL AND rule_kind<>'graveyard'
		) lessons),
		(SELECT count(DISTINCT scope_domain) FROM memory_episodes WHERE tenant_id=$1 AND scope_domain=ANY($2::text[])
			  AND thematic_scope='impression' AND lifecycle_state IN ('active','deprioritised')
			  AND trust_state IN ('verified','corroborated') AND disclosure_channel='explicit'
			  AND mention_policy IN ('proactive_ok','explicit_ask_only')),
		(SELECT count(DISTINCT scope_domain) FROM kg_edges WHERE tenant_id=$1 AND scope_domain=ANY($2::text[])
			  AND upper_inf(system_period) AND valid_period @> now()
			  AND trust_state IN ('verified','corroborated') AND disclosure_channel='explicit'
			  AND mention_policy IN ('proactive_ok','explicit_ask_only')),
		(SELECT count(DISTINCT scope_domain) FROM experience_rules WHERE tenant_id=$1 AND scope_domain=ANY($2::text[])
			  AND trust_state IN ('verified','corroborated') AND superseded_by_id IS NULL AND rule_kind='graveyard')`,
		tenant, scopes, float64(offsetSec),
	).Scan(&dailyCnt, &lessonCnt, &impCnt, &factCnt, &graveCnt)
	if err != nil {
		return nil, err
	}
	return []core.VFSEntry{
		{Path: "/memories/daily", Name: "daily", Kind: "dir", ItemCount: dailyCnt, Summary: "按本地日期组织的每日经历与情景记忆日志"},
		{Path: "/memories/lessons", Name: "lessons", Kind: "dir", ItemCount: lessonCnt, Summary: "按域整理的 L3 经验规则与 L2 已验证经验"},
		{Path: "/memories/impressions", Name: "impressions", Kind: "dir", ItemCount: impCnt, Summary: "按域整理的可修正暂时印象"},
		{Path: "/memories/facts", Name: "facts", Kind: "dir", ItemCount: factCnt, Summary: "按域整理的当前有效双时态图谱事实"},
		{Path: "/memories/graveyard", Name: "graveyard", Kind: "dir", ItemCount: graveCnt, Summary: "按域整理的死胡同墓地（失败方案与替代做法）"},
	}, nil
}

func (s *Service) listDailyLogs(ctx context.Context, tx pgx.Tx, tenant string, scopes []string, offset, limit int) ([]core.VFSEntry, int, bool, error) {
	offsetSec := float64(localOffsetSeconds())
	var total int
	if err := tx.QueryRow(ctx, `WITH items AS (
		SELECT ((occurred_at AT TIME ZONE 'UTC') + make_interval(secs => $3))::date AS day
		FROM experience_events WHERE tenant_id=$1 AND scope_domain=ANY($2::text[])
		UNION ALL
		SELECT ((occurred_at AT TIME ZONE 'UTC') + make_interval(secs => $3))::date AS day
		FROM memory_episodes WHERE tenant_id=$1 AND scope_domain=ANY($2::text[])
		  AND lifecycle_state IN ('active','deprioritised') AND trust_state IN ('verified','corroborated')
		  AND disclosure_channel='explicit' AND mention_policy IN ('proactive_ok','explicit_ask_only')
	) SELECT count(DISTINCT day)::int FROM items`, tenant, scopes, offsetSec).Scan(&total); err != nil {
		return nil, 0, false, err
	}
	rows, err := tx.Query(ctx, `WITH items AS (
		SELECT ((occurred_at AT TIME ZONE 'UTC') + make_interval(secs => $3))::date AS day,
			occurred_at, 1 AS is_event
		FROM experience_events WHERE tenant_id=$1 AND scope_domain=ANY($2::text[])
		UNION ALL
		SELECT ((occurred_at AT TIME ZONE 'UTC') + make_interval(secs => $3))::date AS day,
			occurred_at, 0 AS is_event
		FROM memory_episodes WHERE tenant_id=$1 AND scope_domain=ANY($2::text[])
		  AND lifecycle_state IN ('active','deprioritised') AND trust_state IN ('verified','corroborated')
		  AND disclosure_channel='explicit' AND mention_policy IN ('proactive_ok','explicit_ask_only')
	)
	SELECT day::text, count(*)::int AS total_items, sum(is_event)::int AS ev_cnt, max(occurred_at)
	FROM items
	GROUP BY day
	ORDER BY day DESC
	LIMIT $4 OFFSET $5`, tenant, scopes, offsetSec, limit, offset)
	if err != nil {
		return nil, 0, false, err
	}
	defer rows.Close()
	entries := []core.VFSEntry{}
	for rows.Next() {
		var day string
		var cnt, evCnt int
		var latest time.Time
		if err := rows.Scan(&day, &cnt, &evCnt, &latest); err != nil {
			return nil, 0, false, err
		}
		epCnt := cnt - evCnt
		name := day + ".md"
		entries = append(entries, core.VFSEntry{
			Path:      "/memories/daily/" + name,
			Name:      name,
			Kind:      "file",
			ItemCount: cnt,
			Summary:   fmt.Sprintf("%d 条经历 · %d 条记忆", evCnt, epCnt),
			UpdatedAt: timePtr(latest),
		})
	}
	if err := rows.Err(); err != nil {
		return nil, 0, false, err
	}
	return entries, total, offset+len(entries) < total, nil
}

func (s *Service) listLessonsScopes(ctx context.Context, tx pgx.Tx, tenant string, scopes []string) ([]core.VFSEntry, error) {
	rows, err := tx.Query(ctx, `WITH combined AS (
		SELECT scope_domain, occurred_at AS ts, 0 AS is_rule
		FROM memory_episodes
		WHERE tenant_id=$1 AND scope_domain=ANY($2::text[]) AND thematic_scope='lesson'
		  AND lifecycle_state IN ('active','deprioritised') AND trust_state IN ('verified','corroborated')
		  AND disclosure_channel='explicit' AND mention_policy IN ('proactive_ok','explicit_ask_only')
		UNION ALL
		SELECT scope_domain, created_at AS ts, 1 AS is_rule
		FROM experience_rules
		WHERE tenant_id=$1 AND scope_domain=ANY($2::text[])
		  AND trust_state IN ('verified','corroborated') AND superseded_by_id IS NULL AND rule_kind<>'graveyard'
	)
	SELECT scope_domain, count(*)::int, sum(is_rule)::int, max(ts)
	FROM combined GROUP BY scope_domain ORDER BY scope_domain ASC`, tenant, scopes)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var entries []core.VFSEntry
	for rows.Next() {
		var scope string
		var cnt, ruleCnt int
		var latest time.Time
		if err := rows.Scan(&scope, &cnt, &ruleCnt, &latest); err != nil {
			return nil, err
		}
		name := scope + ".md"
		entries = append(entries, core.VFSEntry{
			Path:        "/memories/lessons/" + name,
			Name:        name,
			Kind:        "file",
			ScopeDomain: scope,
			ItemCount:   cnt,
			Summary:     fmt.Sprintf("%d 条 L3 规则 · %d 条 L2 经验", ruleCnt, cnt-ruleCnt),
			UpdatedAt:   timePtr(latest),
		})
	}
	return entries, rows.Err()
}

func (s *Service) listImpressionsScopes(ctx context.Context, tx pgx.Tx, tenant string, scopes []string) ([]core.VFSEntry, error) {
	rows, err := tx.Query(ctx, `SELECT scope_domain, count(*)::int, max(occurred_at)
		FROM memory_episodes
		WHERE tenant_id=$1 AND scope_domain=ANY($2::text[]) AND thematic_scope='impression'
		  AND lifecycle_state IN ('active','deprioritised') AND trust_state IN ('verified','corroborated')
		  AND disclosure_channel='explicit' AND mention_policy IN ('proactive_ok','explicit_ask_only')
		GROUP BY scope_domain ORDER BY scope_domain ASC`, tenant, scopes)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var entries []core.VFSEntry
	for rows.Next() {
		var scope string
		var cnt int
		var latest time.Time
		if err := rows.Scan(&scope, &cnt, &latest); err != nil {
			return nil, err
		}
		name := scope + ".md"
		entries = append(entries, core.VFSEntry{
			Path:        "/memories/impressions/" + name,
			Name:        name,
			Kind:        "file",
			ScopeDomain: scope,
			ItemCount:   cnt,
			Summary:     fmt.Sprintf("%d 条可修正印象", cnt),
			UpdatedAt:   timePtr(latest),
		})
	}
	return entries, rows.Err()
}

func (s *Service) listFactsScopes(ctx context.Context, tx pgx.Tx, tenant string, scopes []string) ([]core.VFSEntry, error) {
	rows, err := tx.Query(ctx, `SELECT scope_domain, count(*)::int, max(created_at)
		FROM kg_edges
		WHERE tenant_id=$1 AND scope_domain=ANY($2::text[])
		  AND upper_inf(system_period) AND valid_period @> now()
		  AND trust_state IN ('verified','corroborated') AND disclosure_channel='explicit'
		  AND mention_policy IN ('proactive_ok','explicit_ask_only')
		GROUP BY scope_domain ORDER BY scope_domain ASC`, tenant, scopes)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var entries []core.VFSEntry
	for rows.Next() {
		var scope string
		var cnt int
		var latest time.Time
		if err := rows.Scan(&scope, &cnt, &latest); err != nil {
			return nil, err
		}
		name := scope + ".md"
		entries = append(entries, core.VFSEntry{
			Path:        "/memories/facts/" + name,
			Name:        name,
			Kind:        "file",
			ScopeDomain: scope,
			ItemCount:   cnt,
			Summary:     fmt.Sprintf("%d 条有效事实", cnt),
			UpdatedAt:   timePtr(latest),
		})
	}
	return entries, rows.Err()
}

func (s *Service) listGraveyardScopes(ctx context.Context, tx pgx.Tx, tenant string, scopes []string) ([]core.VFSEntry, error) {
	rows, err := tx.Query(ctx, `SELECT scope_domain, count(*)::int, max(created_at)
		FROM experience_rules
		WHERE tenant_id=$1 AND scope_domain=ANY($2::text[])
		  AND trust_state IN ('verified','corroborated') AND superseded_by_id IS NULL AND rule_kind='graveyard'
		GROUP BY scope_domain ORDER BY scope_domain ASC`, tenant, scopes)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var entries []core.VFSEntry
	for rows.Next() {
		var scope string
		var cnt int
		var latest time.Time
		if err := rows.Scan(&scope, &cnt, &latest); err != nil {
			return nil, err
		}
		name := scope + ".md"
		entries = append(entries, core.VFSEntry{
			Path:        "/memories/graveyard/" + name,
			Name:        name,
			Kind:        "file",
			ScopeDomain: scope,
			ItemCount:   cnt,
			Summary:     fmt.Sprintf("%d 条死胡同避坑记录", cnt),
			UpdatedAt:   timePtr(latest),
		})
	}
	return entries, rows.Err()
}

func (s *Service) listSessions(ctx context.Context, tx pgx.Tx, tenant string, scopes []string, names interface{ Render(string, string) string }, offset, limit int) ([]core.VFSEntry, int, bool, error) {
	var total int
	if err := tx.QueryRow(ctx, `SELECT count(DISTINCT t.session_id)::int
		FROM conversation_turns t
		WHERE t.tenant_id=$1 AND t.scope_domain=ANY($2::text[])
		  AND t.erased_at IS NULL AND t.session_kind='interactive' AND t.role IN ('user','assistant')
		  AND t.source_trust_tier NOT IN ('external_tool_untrusted','system_runtime')
		  AND NOT EXISTS (SELECT 1 FROM forgotten_sessions fs WHERE fs.tenant_id=t.tenant_id AND fs.session_id=t.session_id)`,
		tenant, scopes).Scan(&total); err != nil {
		return nil, 0, false, err
	}
	rows, err := tx.Query(ctx, `WITH visible_turns AS (
		SELECT t.session_id, t.scope_domain, t.channel, t.role, t.clean_content, t.created_at, t.turn_id
		FROM conversation_turns t
		WHERE t.tenant_id=$1 AND t.scope_domain=ANY($2::text[])
		  AND t.erased_at IS NULL AND t.session_kind='interactive' AND t.role IN ('user','assistant')
		  AND t.source_trust_tier NOT IN ('external_tool_untrusted','system_runtime')
		  AND NOT EXISTS (SELECT 1 FROM forgotten_sessions fs WHERE fs.tenant_id=t.tenant_id AND fs.session_id=t.session_id)
	), grouped AS (
		SELECT session_id,
			count(*)::int AS turn_count,
			max(created_at) AS latest_at,
			(array_agg(scope_domain ORDER BY created_at DESC, turn_id DESC))[1] AS scope_domain,
			(array_agg(channel ORDER BY created_at DESC, turn_id DESC))[1] AS channel
		FROM visible_turns
		GROUP BY session_id
		ORDER BY latest_at DESC, session_id DESC
		LIMIT $3 OFFSET $4
	)
	SELECT g.session_id, g.turn_count, g.latest_at, g.scope_domain, g.channel,
		COALESCE((SELECT v.clean_content FROM visible_turns v
		          WHERE v.session_id=g.session_id AND v.role='user'
		          ORDER BY v.created_at ASC, v.turn_id ASC LIMIT 1), '') AS preview
	FROM grouped g
	ORDER BY g.latest_at DESC, g.session_id DESC`, tenant, scopes, limit, offset)
	if err != nil {
		return nil, 0, false, err
	}
	defer rows.Close()
	entries := []core.VFSEntry{}
	for rows.Next() {
		var sessID, scope, channel, preview string
		var turnCnt int
		var latest time.Time
		if err := rows.Scan(&sessID, &turnCnt, &latest, &scope, &channel, &preview); err != nil {
			return nil, 0, false, err
		}
		clean := s.defense.StripEphemeralBlocks(preview)
		clean = names.Render(clean, scope)
		summary := fmt.Sprintf("[%s · %s] %d 轮", scope, channel, turnCnt)
		if prefix := formatQQPrefix(sessID); prefix != "" {
			summary = prefix + " " + summary
		}
		if cp := compactPreview(clean, 60); cp != "" {
			summary += " · " + cp
		}
		name := EncodeSegment(sessID) + ".md"
		entries = append(entries, core.VFSEntry{
			Path:        "/sessions/" + name,
			Name:        name,
			Kind:        "file",
			ScopeDomain: scope,
			ItemCount:   turnCnt,
			Summary:     summary,
			UpdatedAt:   timePtr(latest),
		})
	}
	if err := rows.Err(); err != nil {
		return nil, 0, false, err
	}
	return entries, total, offset+len(entries) < total, nil
}
