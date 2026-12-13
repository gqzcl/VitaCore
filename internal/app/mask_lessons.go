package app

import (
	"context"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/vitacore/vitacore/internal/core"
)

const maskLessonSource = ` FROM mask_lessons l
 JOIN mask_spaces s ON s.space=l.space
 JOIN dream_runs d ON d.dream_run_id=l.dream_run_id AND d.tenant_id=s.tenant_id
 JOIN mask_autobiography_sources n ON n.source_space=l.space AND n.id=l.node_id AND n.source_hash=l.source_hash
 WHERE s.tenant_id=$1 AND d.status IN ('applied','partial_applied') `

type maskLesson struct {
	ID      string `json:"id"`
	MaskID  string `json:"mask_id"`
	Kind    string `json:"kind"`
	Summary string `json:"summary"`
	Status  string `json:"status"`
	Lesson  string `json:"lesson"`
}

func (a *App) adminMaskLessons(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		rows, err := a.Pool.Query(r.Context(), `SELECT l.id::text,s.mask_id,n.kind,n.summary,l.status,l.lesson`+maskLessonSource+
			" AND l.status!='rejected' ORDER BY (l.status='pending') DESC,l.id DESC LIMIT 100", a.Cfg.TenantID)
		if err != nil {
			writeAdminError(w, 503, "候选读取失败")
			return
		}
		defer rows.Close()
		items := []maskLesson{}
		for rows.Next() {
			var item maskLesson
			if rows.Scan(&item.ID, &item.MaskID, &item.Kind, &item.Summary, &item.Status, &item.Lesson) != nil {
				writeAdminError(w, 503, "候选读取失败")
				return
			}
			items = append(items, item)
		}
		if rows.Err() != nil {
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
	if decodeAdminJSON(w, r, &input) != nil || uuid.Validate(input.ID) != nil || (input.Status != "approved" && input.Status != "rejected") {
		writeAdminError(w, 400, "无效审核")
		return
	}
	input.Lesson = strings.TrimSpace(input.Lesson)
	if input.Status == "rejected" {
		input.Lesson = ""
	} else {
		clean, count := a.Defense.CleanText(input.Lesson)
		if count > 0 || clean != input.Lesson || utf8.RuneCountInString(clean) < 10 || utf8.RuneCountInString(clean) > 500 {
			writeAdminError(w, 400, "请手动提炼 10–500 字不含隐私和凭证的经验")
			return
		}
	}
	result, err := a.Pool.Exec(r.Context(), `UPDATE mask_lessons SET status=$3,lesson=$4
        WHERE id=$2 AND (status='pending' OR (status='approved' AND $3='rejected'))
        AND id IN (SELECT l.id`+maskLessonSource+` AND l.id=$2 AND ($3='rejected' OR btrim(n.summary)<>$4))`,
		a.Cfg.TenantID, input.ID, input.Status, input.Lesson)
	if err != nil {
		writeAdminError(w, 503, "审核失败")
		return
	}
	if result.RowsAffected() != 1 {
		writeAdminError(w, 409, "候选已变化或仍是原文")
		return
	}
	writeAdminJSON(w, 200, map[string]bool{"ok": true})
}

func (a *App) appendMaskLessons(ctx context.Context, owner string, packet *core.RecallPacket) {
	rows, err := a.Pool.Query(ctx, `SELECT l.id::text,l.lesson`+maskLessonSource+`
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
