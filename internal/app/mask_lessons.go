package app

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/memory"
)

type maskLesson = memory.MaskLesson

func parseLessonFilter(q url.Values) (memory.MaskLessonFilter, bool) {
	filter := memory.MaskLessonFilter{Status: q.Get("status"), Mask: q.Get("mask"), Query: strings.TrimSpace(q.Get("q")), Limit: 100}
	if len(filter.Query) > 512 || strings.ContainsRune(filter.Query, 0) {
		return filter, false
	}
	if filter.Status != "" {
		for _, status := range strings.Split(filter.Status, ",") {
			if status != "pending" && status != "approved" {
				return filter, false
			}
		}
	}
	if filter.Mask != "" {
		for _, mask := range strings.Split(filter.Mask, ",") {
			if !maskID.MatchString(mask) {
				return filter, false
			}
		}
	}
	var err error
	if q.Has("limit") {
		filter.Limit, err = strconv.Atoi(q.Get("limit"))
		if err != nil || filter.Limit < 1 || filter.Limit > 100 {
			return filter, false
		}
	}
	if q.Has("offset") {
		filter.Offset, err = strconv.Atoi(q.Get("offset"))
		if err != nil || filter.Offset < 0 {
			return filter, false
		}
	}
	return filter, true
}

func (a *App) adminMaskLessons(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		filter, ok := parseLessonFilter(r.URL.Query())
		if !ok {
			writeAdminError(w, 400, "请检查课业筛选条件与页码")
			return
		}
		items, more, err := memory.ReadMaskLessons(r.Context(), a.Pool, a.Cfg.TenantID, filter)
		if err != nil {
			writeAdminError(w, 503, "候选读取失败")
			return
		}
		writeAdminJSON(w, 200, map[string]any{"items": items, "has_next": more})
		return
	}
	if r.Method != http.MethodPut {
		writeAdminError(w, 405, "GET / PUT")
		return
	}
	var input maskLesson
	if decodeAdminJSON(w, r, &input) != nil {
		writeAdminError(w, 400, "无效审核")
		return
	}
	err := memory.ReviewMaskLesson(r.Context(), a.Pool, a.Cfg.TenantID, input, true)
	switch err {
	case nil:
		writeAdminJSON(w, 200, map[string]bool{"ok": true})
	case memory.ErrLessonInvalid, memory.ErrLessonUnsafe:
		writeAdminError(w, 400, err.Error())
	case memory.ErrLessonChanged:
		writeAdminError(w, 409, err.Error())
	default:
		writeAdminError(w, 503, "审核失败")
	}
}

func (a *App) appendMaskLessons(ctx context.Context, owner string, packet *core.RecallPacket) {
	rows, err := a.Pool.Query(ctx, `SELECT l.id::text,l.lesson`+memory.MaskLessonSource+`
        AND l.status='approved' AND s.owner_hash=$2
        AND EXISTS (SELECT FROM runtime_settings cfg WHERE cfg.tenant_id=s.tenant_id AND cfg.setting_key='masks.v1'
            AND (cfg.setting_value::jsonb->'masks') @> jsonb_build_array(jsonb_build_object('id',s.mask_id,'enabled',true,'dream',true)))
        ORDER BY l.id DESC LIMIT 2`, a.Cfg.TenantID, owner)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		item := core.MemoryItem{Kind: "lesson", ScopeDomain: "personal_life", DisclosureChannel: core.ChannelExplicit}
		if rows.Scan(&item.ID, &item.Content) == nil {
			packet.ExplicitFacts = append(packet.ExplicitFacts, item)
		}
	}
}
