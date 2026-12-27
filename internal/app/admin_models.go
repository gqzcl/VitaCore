package app

import (
	"github.com/vitacore/vitacore/internal/core"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/vitacore/vitacore/internal/memory"
)

func (a *App) handleAdminModels(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" && r.Method != "PUT" {
		writeAdminError(w, 405, "GET, PUT")
		return
	}
	if !a.ensureAdminMemoryReady(w) {
		return
	}
	q := r.URL.Query()
	tenant := strings.TrimSpace(q.Get("tenant_id"))
	scopes := core.ResolveEffectiveScopes(nil)
	if r.Method == "PUT" {
		var edit memory.ModelEdit
		if decodeAdminJSON(w, r, &edit) != nil {
			writeAdminError(w, 400, "无效的心智模型修改")
			return
		}
		if err := a.Memory.EditAdminModel(r.Context(), tenant, scopes, edit); err != nil {
			writeAdminMemoryError(w, err)
			return
		}
		writeAdminJSON(w, 200, map[string]bool{"ok": true})
		return
	}
	var run *uuid.UUID
	if raw := q.Get("dream_run_id"); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			writeAdminError(w, 400, "无效的梦境编号")
			return
		}
		run = &id
	}
	items, err := a.Memory.AdminModels(r.Context(), tenant, scopes, run)
	if err != nil {
		writeAdminMemoryError(w, err)
		return
	}
	writeAdminJSON(w, 200, map[string]any{"items": items})
}
