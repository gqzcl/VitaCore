package app

import (
	"context"
	"net/http"

	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/memory"
)

type maskLesson = memory.MaskLesson

func (a *App) adminMaskLessons(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		items, err := memory.ListMaskLessons(r.Context(), a.Pool, a.Cfg.TenantID, false)
		if err != nil {
			writeAdminError(w, 503, "候选读取失败")
			return
		}
		writeAdminJSON(w, 200, map[string]any{"items": items})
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
