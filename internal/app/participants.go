package app

import (
	"errors"
	"github.com/vitacore/vitacore/internal/memory"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
	"net/http"
)

func (a *App) handleParticipants(w http.ResponseWriter, r *http.Request) {
	if !a.ensureAdminMemoryReady(w) {
		return
	}
	var p memory.Participants
	var err error
	switch r.Method {
	case "GET":
		p, err = memory.ReadParticipants(r.Context(), sqlcgen.New(a.Pool), a.Cfg.TenantID)
	case "PUT":
		if decodeAdminJSON(w, r, &p) != nil {
			writeAdminError(w, 400, "无效的人物设置")
			return
		}
		p, err = memory.SaveParticipants(r.Context(), a.Pool, a.Cfg.TenantID, p)
	default:
		writeAdminError(w, 405, "GET or PUT")
		return
	}
	if errors.Is(err, memory.ErrInvalidNames) {
		writeAdminError(w, 400, err.Error())
		return
	}
	if errors.Is(err, memory.ErrMemoryChanged) {
		writeAdminError(w, 409, "称呼已更新，请重新打开设置")
		return
	}
	if err != nil {
		writeAdminError(w, 500, "无法读取或保存称呼")
		return
	}
	writeAdminJSON(w, 200, p)
}
