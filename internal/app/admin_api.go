package app

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/mcp"
	"github.com/vitacore/vitacore/internal/memory"
	"github.com/vitacore/vitacore/internal/oauth"
	"github.com/vitacore/vitacore/internal/persona"
)

const maxAdminBodyBytes = 2 << 20 // 2 MiB

func (a *App) adminAPIHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		headers := w.Header()
		headers.Set("Cache-Control", "private, no-store")
		headers.Set("X-Content-Type-Options", "nosniff")
		headers.Add("Vary", "Origin")

		origins := r.Header.Values("Origin")
		if len(origins) > 0 {
			if len(origins) != 1 || !adminOriginAllowed(origins[0], a.Cfg.AllowedOrigins) {
				http.Error(w, "Forbidden", http.StatusForbidden)
				return
			}
			headers.Set("Access-Control-Allow-Origin", origins[0])
			headers.Set("Access-Control-Allow-Methods", "GET, PUT, DELETE, OPTIONS")
			headers.Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Admin-Api-Key, X-Memory-Api-Key")
			headers.Set("Access-Control-Max-Age", "600")
		}
		if r.Method == http.MethodOptions {
			if len(origins) == 0 {
				http.Error(w, "Forbidden", http.StatusForbidden)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}

		isReadOverview := r.Method == http.MethodGet &&
			(r.URL.Path == "/admin/api/persona/overview" || r.URL.Path == "/admin/api/runtime-mode")
		var status int
		var msg string
		if isReadOverview {
			status, msg = a.authorizeReadAdminAPI(r)
		} else {
			status, msg = a.authorizeAdminAPI(r)
		}
		if status != http.StatusOK {
			http.Error(w, msg, status)
			return
		}

		switch r.URL.Path {
		case "/admin/api/oauth-owner":
			a.oauthOwner(w, r)
		case "/admin/api/masks", "/admin/api/mask-lessons":
			if a.Cfg.AdminAPIKey == "" || a.Pool == nil {
				writeAdminError(w, 403, "假面管理需要管理员密钥与数据库")
				return
			}
			if r.URL.Path == "/admin/api/masks" {
				a.adminMasks(w, r)
			} else {
				a.adminMaskLessons(w, r)
			}
		case "/admin/api/persona":
			a.handleAdminPersona(w, r)
		case "/admin/api/persona/overview":
			a.handleAdminPersonaOverview(w, r)
		case "/admin/api/runtime-mode":
			a.handleAdminRuntimeMode(w, r)
		case "/admin/api/participants/event":
			if r.Method != "PUT" {
				writeAdminError(w, 405, "PUT")
				return
			}
			if !a.ensureAdminMemoryReady(w) {
				return
			}
			var edit memory.EventMention
			if decodeAdminJSON(w, r, &edit) != nil {
				writeAdminError(w, 400, "无效的人物引用")
				return
			}
			if err := a.Memory.BindEvent(r.Context(), edit); err != nil {
				if errors.Is(err, memory.ErrMention) {
					writeAdminError(w, 400, err.Error())
				} else {
					writeAdminMemoryError(w, err)
				}
				return
			}
			writeAdminJSON(w, 200, map[string]bool{"ok": true})
		case "/admin/api/participants":
			a.handleParticipants(w, r)
		case "/admin/api/extraction", "/admin/api/extraction/test":
			a.handleExtraction(w, r)
		case "/admin/api/mcp-tools":
			a.handleAdminMCPTools(w, r)
		case "/admin/api/mental-models":
			a.handleAdminModels(w, r)
		case "/admin/api/memories":
			a.handleAdminMemories(w, r)
		case "/admin/api/timeline":
			a.handleAdminTimeline(w, r)
		case "/admin/api/memories/episode":
			a.handleAdminMemoryEpisode(w, r)
		case "/admin/api/memories/edge":
			a.handleAdminMemoryEdge(w, r)
		case "/admin/api/memories/proposal":
			a.handleAdminMemoryProposal(w, r)
		default:
			http.NotFound(w, r)
		}
	})
}

func (a *App) authorizeReadAdminAPI(r *http.Request) (int, string) {
	creds := adminRequestCredentials(r.Header)
	if a.Cfg.AdminAPIKey != "" || a.Cfg.MemoryAPIKey != "" {
		if len(creds) == 0 {
			return http.StatusUnauthorized, "unauthorized: supply X-Admin-Api-Key or X-Memory-Api-Key"
		}
		if a.Cfg.AdminAPIKey != "" && adminCredentialsMatch(creds, a.Cfg.AdminAPIKey) {
			return http.StatusOK, ""
		}
		if a.Cfg.MemoryAPIKey != "" && adminCredentialsMatch(creds, a.Cfg.MemoryAPIKey) {
			return http.StatusOK, ""
		}
		return http.StatusForbidden, "forbidden: invalid API key"
	}
	if !isLoopbackRemote(r.RemoteAddr) {
		return http.StatusForbidden, "forbidden: /admin/api/* requires loopback or API key"
	}
	return http.StatusOK, ""
}

func (a *App) authorizeAdminAPI(r *http.Request) (int, string) {
	creds := adminRequestCredentials(r.Header)
	if a.Cfg.AdminAPIKey != "" {
		if len(creds) == 0 {
			return http.StatusUnauthorized, "unauthorized: supply PAVO_ADMIN_API_KEY via X-Admin-Api-Key or Authorization Bearer"
		}
		if !adminCredentialsMatch(creds, a.Cfg.AdminAPIKey) {
			return http.StatusForbidden, "forbidden: valid PAVO_ADMIN_API_KEY required (agent memory keys cannot edit L0 or MCP tools)"
		}
		return http.StatusOK, ""
	}
	if a.Cfg.MemoryAPIKey != "" {
		return http.StatusForbidden, "forbidden: configure PAVO_ADMIN_API_KEY to enable human-only /admin/api/* editing"
	}
	if !isLoopbackRemote(r.RemoteAddr) {
		return http.StatusForbidden, "forbidden: /admin/api/* requires loopback or PAVO_ADMIN_API_KEY"
	}
	return http.StatusOK, ""
}

func (a *App) handleAdminPersona(w http.ResponseWriter, r *http.Request) {
	if a.Persona == nil {
		writeAdminError(w, http.StatusServiceUnavailable, "persona compiler is unavailable")
		return
	}
	switch r.Method {
	case http.MethodGet:
		state, err := a.Persona.ReadRepoState(r.Context(), a.Cfg.PersonaRepoDir)
		if err != nil {
			writeAdminError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeAdminJSON(w, http.StatusOK, state)
	case http.MethodPut:
		var req persona.SavePersonaRequest
		if err := decodeAdminJSON(w, r, &req); err != nil {
			writeAdminError(w, http.StatusBadRequest, err.Error())
			return
		}
		res, err := a.Persona.SaveRepoFiles(r.Context(), a.Cfg.PersonaRepoDir, req)
		if err != nil {
			status := http.StatusBadRequest
			if errors.Is(err, persona.ErrPersonaReadOnly) {
				status = http.StatusForbidden
			}
			writeAdminError(w, status, err.Error())
			return
		}
		writeAdminJSON(w, http.StatusOK, res)
	default:
		w.Header().Set("Allow", "GET, PUT")
		writeAdminError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (a *App) handleAdminPersonaOverview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		writeAdminError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if a.Persona == nil {
		writeAdminError(w, http.StatusServiceUnavailable, "persona compiler is unavailable")
		return
	}
	writeAdminJSON(w, http.StatusOK, a.Persona.Overview())
}

type runtimeModeResponse struct {
	ConfiguredMode string                    `json:"configured_mode"`
	EffectiveMode  string                    `json:"effective_mode"`
	Modes          []persona.PersonaModeView `json:"modes"`
	Overview       persona.PersonaOverview   `json:"overview"`
	RecallFuse     *core.RecallTelemetry     `json:"recall_fuse,omitempty"`
}

func (a *App) buildRuntimeModeResponse(r *http.Request) runtimeModeResponse {
	var configured string
	if a.MCPHTTP != nil {
		configured = string(a.MCPHTTP.RuntimeDefaultMode())
	}
	tenant := a.Cfg.TenantID
	if reqTenant := strings.TrimSpace(r.URL.Query().Get("tenant_id")); reqTenant != "" {
		if status, _ := a.authorizeAdminAPI(r); status == http.StatusOK {
			tenant = reqTenant
		}
	}
	var fuse *core.RecallTelemetry
	if a.Memory != nil {
		t := a.Memory.LatestRecallTelemetry(r.Context(), tenant)
		if ms := int64(a.Cfg.RecallTimeoutMS); ms > 0 && ms < t.LimitMS {
			t.LimitMS = ms
		}
		fuse = &t
	}
	return runtimeModeResponse{
		ConfiguredMode: configured,
		EffectiveMode:  string(a.Persona.ActiveDefaultMode()),
		Modes:          a.Persona.Overview().Modes,
		Overview:       a.Persona.Overview(),
		RecallFuse:     fuse,
	}
}

func (a *App) handleAdminRuntimeMode(w http.ResponseWriter, r *http.Request) {
	if a.Persona == nil || a.MCPHTTP == nil {
		writeAdminError(w, http.StatusServiceUnavailable, "persona or MCP server is unavailable")
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeAdminJSON(w, http.StatusOK, a.buildRuntimeModeResponse(r))
	case http.MethodPut:
		var req struct {
			Mode string `json:"mode"`
		}
		if err := decodeAdminJSON(w, r, &req); err != nil {
			writeAdminError(w, http.StatusBadRequest, err.Error())
			return
		}
		mode := core.PersonaMode(strings.TrimSpace(req.Mode))
		if err := a.Persona.SetActiveDefaultMode(mode); err != nil {
			writeAdminError(w, http.StatusBadRequest, err.Error())
			return
		}
		if err := a.MCPHTTP.SetRuntimeDefaultMode(r.Context(), mode); err != nil {
			writeAdminError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if a.MCPStdio != nil {
			a.MCPStdio.SyncRuntimeDefaultMode(mode)
		}
		writeAdminJSON(w, http.StatusOK, a.buildRuntimeModeResponse(r))
	default:
		w.Header().Set("Allow", "GET, PUT")
		writeAdminError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (a *App) handleAdminMCPTools(w http.ResponseWriter, r *http.Request) {
	if a.MCPHTTP == nil {
		writeAdminError(w, http.StatusServiceUnavailable, "MCP server is unavailable")
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeAdminJSON(w, http.StatusOK, a.MCPHTTP.ListToolCatalog())
	case http.MethodPut:
		var req struct {
			TargetKey   string `json:"target_key"`
			Description string `json:"description"`
		}
		if err := decodeAdminJSON(w, r, &req); err != nil {
			writeAdminError(w, http.StatusBadRequest, err.Error())
			return
		}
		catalog, err := a.MCPHTTP.SetToolOverride(r.Context(), req.TargetKey, req.Description)
		if err != nil {
			writeAdminError(w, http.StatusBadRequest, err.Error())
			return
		}
		if a.MCPStdio != nil {
			reset := strings.TrimSpace(req.Description) == ""
			if !reset && req.TargetKey == mcp.ServerInstructionsKey && strings.TrimSpace(req.Description) == strings.TrimSpace(catalog.DefaultInstructions) {
				reset = true
			}
			a.MCPStdio.SyncOverrideMemory(strings.TrimSpace(req.TargetKey), strings.TrimSpace(req.Description), reset)
		}
		writeAdminJSON(w, http.StatusOK, catalog)
	case http.MethodDelete:
		targetKey := strings.TrimSpace(r.URL.Query().Get("target_key"))
		if targetKey == "" {
			writeAdminError(w, http.StatusBadRequest, "target_key query parameter is required")
			return
		}
		catalog, err := a.MCPHTTP.ResetToolOverride(r.Context(), targetKey)
		if err != nil {
			writeAdminError(w, http.StatusBadRequest, err.Error())
			return
		}
		if a.MCPStdio != nil {
			a.MCPStdio.SyncOverrideMemory(targetKey, "", true)
		}
		writeAdminJSON(w, http.StatusOK, catalog)
	default:
		w.Header().Set("Allow", "GET, PUT, DELETE")
		writeAdminError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (a *App) ensureAdminMemoryReady(w http.ResponseWriter) bool {
	if a.Memory == nil || a.Pool == nil || a.DegradedDB {
		writeAdminError(w, http.StatusServiceUnavailable, "memory database is unavailable")
		return false
	}
	return true
}

func (a *App) handleAdminMemories(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		writeAdminError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	q := r.URL.Query()
	limit := 50
	var err error
	if q.Has("limit") {
		limit, err = strconv.Atoi(strings.TrimSpace(q.Get("limit")))
		if err != nil || limit < 1 || limit > 200 {
			writeAdminError(w, http.StatusBadRequest, "limit must be between 1 and 200")
			return
		}
	}
	includeQuarantined := false
	if q.Has("include_quarantined") {
		includeQuarantined, err = strconv.ParseBool(strings.TrimSpace(q.Get("include_quarantined")))
		if err != nil {
			writeAdminError(w, http.StatusBadRequest, "invalid include_quarantined")
			return
		}
	}
	switch strings.ToLower(strings.TrimSpace(q.Get("trust_state"))) {
	case "", "candidate", "verified", "corroborated", "quarantined", "rejected":
	default:
		writeAdminError(w, http.StatusBadRequest, "invalid trust_state")
		return
	}
	if !a.ensureAdminMemoryReady(w) {
		return
	}
	snap, err := a.Memory.ListAdminMemories(r.Context(), core.AdminMemoriesFilter{
		Channel:            strings.TrimSpace(q.Get("channel")),
		TenantID:           strings.TrimSpace(q.Get("tenant_id")),
		Scope:              strings.TrimSpace(q.Get("scope")),
		TrustState:         strings.TrimSpace(q.Get("trust_state")),
		Query:              strings.TrimSpace(q.Get("q")),
		Limit:              limit,
		IncludeQuarantined: includeQuarantined,
	})
	if err != nil {
		writeAdminError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeAdminJSON(w, http.StatusOK, snap)
}

func (a *App) resolveAdminTimelineScopes(r *http.Request, requestedMode string) []string {
	mode := core.PersonaMode(strings.TrimSpace(requestedMode))
	if mode == "" && a.Persona != nil {
		mode = a.Persona.ActiveDefaultMode()
	}
	if mode == "" {
		mode = core.PersonaMode(strings.TrimSpace(a.Cfg.DefaultMode))
	}
	var isolation string
	if a.Persona != nil {
		isolation = a.Persona.ModeIsolation(mode)
	}
	if isolation == "" {
		switch {
		case mode == core.ModeIncognito:
			isolation = "incognito"
		case string(mode) == "work" || strings.HasPrefix(string(mode), "work_"):
			isolation = "work_isolated"
		default:
			isolation = "full"
		}
	}
	forceHeader := strings.TrimSpace(r.Header.Get("X-Pavo-Force-Work-Mode"))
	forceWork := a.Cfg.ForceWorkMode || strings.EqualFold(forceHeader, "true") || forceHeader == "1"
	policyMode := mode
	if isolation == "incognito" {
		policyMode = core.ModeIncognito
	}
	hasWork := forceWork || isolation == "work_isolated"
	return core.ResolveEffectiveScopes(nil, policyMode, hasWork)
}

func (a *App) handleAdminTimeline(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		writeAdminError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	q := r.URL.Query()
	limit := 20
	if q.Has("limit") {
		parsed, err := strconv.Atoi(strings.TrimSpace(q.Get("limit")))
		if err != nil || parsed < 1 || parsed > 50 {
			writeAdminError(w, http.StatusBadRequest, "limit must be between 1 and 50")
			return
		}
		limit = parsed
	}
	order := strings.ToLower(strings.TrimSpace(q.Get("order")))
	switch order {
	case "", "desc", "asc":
	default:
		writeAdminError(w, http.StatusBadRequest, "order must be desc or asc")
		return
	}
	kind := strings.ToLower(strings.TrimSpace(q.Get("kind")))
	switch kind {
	case "", "event", "memory", "lesson", "fact", "rule":
	default:
		writeAdminError(w, http.StatusBadRequest, "invalid kind")
		return
	}
	anchor := strings.TrimSpace(q.Get("anchor_id"))
	if anchor != "" {
		if _, err := uuid.Parse(anchor); err != nil {
			writeAdminError(w, http.StatusBadRequest, "anchor_id must be a valid UUID")
			return
		}
	}
	cursorAtRaw := strings.TrimSpace(q.Get("cursor_at"))
	cursorIDRaw := strings.TrimSpace(q.Get("cursor_id"))
	var cursor *memory.TimelineCursor
	if cursorAtRaw != "" || cursorIDRaw != "" {
		if cursorAtRaw == "" || cursorIDRaw == "" {
			writeAdminError(w, http.StatusBadRequest, "cursor_at and cursor_id must be provided together")
			return
		}
		cursorAt, err := time.Parse(time.RFC3339Nano, cursorAtRaw)
		if err != nil {
			writeAdminError(w, http.StatusBadRequest, "cursor_at must be valid RFC3339 timestamp")
			return
		}
		if _, err := uuid.Parse(cursorIDRaw); err != nil {
			writeAdminError(w, http.StatusBadRequest, "cursor_id must be a valid UUID")
			return
		}
		cursor = &memory.TimelineCursor{OccurredAt: cursorAt, ID: cursorIDRaw}
	}
	query := strings.TrimSpace(q.Get("q"))
	if len(query) > 512 {
		writeAdminError(w, http.StatusBadRequest, "q exceeds 512 bytes")
		return
	}
	if !a.ensureAdminMemoryReady(w) {
		return
	}
	scopes := a.resolveAdminTimelineScopes(r, q.Get("mode"))
	page, err := a.Memory.ReadAdminTimeline(r.Context(), memory.AdminTimelineFilter{
		Scopes: scopes,
		Query:  query,
		Anchor: anchor,
		Kind:   kind,
		Order:  order,
		Limit:  limit,
		Cursor: cursor,
	})
	if err != nil {
		writeAdminError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeAdminJSON(w, http.StatusOK, page)
}

func (a *App) handleAdminMemoryEpisode(w http.ResponseWriter, r *http.Request) {
	if !a.ensureAdminMemoryReady(w) {
		return
	}
	switch r.Method {
	case http.MethodPut:
		var req core.AdminEpisodeUpdateRequest
		if err := decodeAdminJSON(w, r, &req); err != nil {
			writeAdminMemoryError(w, err)
			return
		}
		rec, err := a.Memory.AdminUpdateEpisode(r.Context(), req)
		if err != nil {
			writeAdminMemoryError(w, err)
			return
		}
		writeAdminJSON(w, http.StatusOK, rec)
	case http.MethodDelete:
		q := r.URL.Query()
		id := strings.TrimSpace(q.Get("episode_id"))
		if id == "" {
			writeAdminError(w, http.StatusBadRequest, "episode_id query parameter is required")
			return
		}
		tombstone := false
		if q.Has("tombstone") {
			var err error
			tombstone, err = strconv.ParseBool(q.Get("tombstone"))
			if err != nil {
				writeAdminError(w, http.StatusBadRequest, "invalid tombstone")
				return
			}
		}
		res, err := a.Memory.AdminDeleteEpisode(r.Context(), strings.TrimSpace(q.Get("tenant_id")), id, tombstone, strings.TrimSpace(q.Get("reason")))
		if err != nil {
			writeAdminMemoryError(w, err)
			return
		}
		writeAdminJSON(w, http.StatusOK, res)
	default:
		w.Header().Set("Allow", "PUT, DELETE")
		writeAdminError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (a *App) handleAdminMemoryEdge(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		w.Header().Set("Allow", "PUT")
		writeAdminError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !a.ensureAdminMemoryReady(w) {
		return
	}
	var req struct {
		TenantID             string     `json:"tenant_id,omitempty"`
		EdgeID               string     `json:"edge_id"`
		Action               string     `json:"action"` // "approve" | "reject" | "update"
		Reason               string     `json:"reason,omitempty"`
		AllowUntrustedBypass bool       `json:"allow_untrusted_bypass,omitempty"`
		FactSentence         string     `json:"fact_sentence,omitempty"`
		ObjectValue          string     `json:"object_value,omitempty"`
		IsObjectEntity       *bool      `json:"is_object_entity,omitempty"`
		ScopeDomain          string     `json:"scope_domain,omitempty"`
		ValidFrom            *time.Time `json:"valid_from,omitempty"`
		ValidTo              *time.Time `json:"valid_to,omitempty"`
	}
	if err := decodeAdminJSON(w, r, &req); err != nil {
		writeAdminError(w, http.StatusBadRequest, err.Error())
		return
	}
	switch strings.ToLower(strings.TrimSpace(req.Action)) {
	case "approve", "reject":
		res, err := a.Memory.AdminReviewFact(r.Context(), core.FactReviewRequest{
			TenantID:             req.TenantID,
			EdgeID:               req.EdgeID,
			Action:               strings.ToLower(strings.TrimSpace(req.Action)),
			Reason:               req.Reason,
			AllowUntrustedBypass: req.AllowUntrustedBypass,
		})
		if err != nil {
			writeAdminMemoryError(w, err)
			return
		}
		writeAdminJSON(w, http.StatusOK, res)
	case "update":
		res, err := a.Memory.UpdateFact(r.Context(), core.MemoryUpdateInput{
			TenantID:       req.TenantID,
			MemoryID:       req.EdgeID,
			NewContent:     req.FactSentence,
			Reason:         req.Reason,
			ScopeDomain:    req.ScopeDomain,
			ObjectValue:    req.ObjectValue,
			IsObjectEntity: req.IsObjectEntity,
			ValidFrom:      req.ValidFrom,
			ValidTo:        req.ValidTo,
			TrustTier:      core.TrustUserExplicit,
		})
		if err != nil {
			writeAdminMemoryError(w, err)
			return
		}
		if res.BlockedByTombstone {
			writeAdminMemoryError(w, memory.ErrMemoryBlocked)
			return
		}
		writeAdminJSON(w, http.StatusOK, res)
	default:
		writeAdminError(w, http.StatusBadRequest, "action must be approve, reject, or update")
	}
}

func (a *App) handleAdminMemoryProposal(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		w.Header().Set("Allow", "PUT")
		writeAdminError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !a.ensureAdminMemoryReady(w) {
		return
	}
	var req struct {
		TenantID   string `json:"tenant_id,omitempty"`
		ProposalID string `json:"proposal_id"`
		Action     string `json:"action"` // "approve" | "reject"
	}
	if err := decodeAdminJSON(w, r, &req); err != nil {
		writeAdminError(w, http.StatusBadRequest, err.Error())
		return
	}
	rec, err := a.Memory.AdminReviewEditProposal(r.Context(), req.TenantID, req.ProposalID, req.Action)
	if err != nil {
		writeAdminMemoryError(w, err)
		return
	}
	writeAdminJSON(w, http.StatusOK, rec)
}

func writeAdminMemoryError(w http.ResponseWriter, err error) {
	var dbErr *pgconn.PgError
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		writeAdminError(w, http.StatusNotFound, "memory record not found")
	case errors.Is(err, memory.ErrMemoryChanged), errors.Is(err, memory.ErrMemoryBlocked):
		writeAdminError(w, http.StatusConflict, err.Error())
	case errors.As(err, &dbErr):
		writeAdminError(w, http.StatusInternalServerError, "database operation failed")
	default:
		writeAdminError(w, http.StatusBadRequest, err.Error())
	}
}
func decodeAdminJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	limited := http.MaxBytesReader(w, r.Body, maxAdminBodyBytes)
	raw, err := io.ReadAll(limited)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return errors.New("invalid JSON request body")
	}
	return nil
}

func writeAdminJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeAdminError(w http.ResponseWriter, status int, msg string) {
	writeAdminJSON(w, status, map[string]string{"error": msg})
}

func adminRequestCredentials(header http.Header) []string {
	creds := append([]string{}, header.Values("X-Admin-Api-Key")...)
	creds = append(creds, header.Values("X-Memory-Api-Key")...)
	for _, auth := range header.Values("Authorization") {
		fields := strings.Fields(auth)
		if len(fields) == 2 && strings.EqualFold(fields[0], "Bearer") {
			creds = append(creds, fields[1])
		}
	}
	return creds
}

func adminCredentialsMatch(creds []string, expected string) bool {
	for _, c := range creds {
		if subtle.ConstantTimeCompare([]byte(c), []byte(expected)) == 1 {
			return true
		}
	}
	return false
}

func isLoopbackRemote(remoteAddr string) bool {
	if strings.TrimSpace(remoteAddr) == "" {
		// httptest.NewRequest leaves RemoteAddr empty unless set.
		return true
	}
	host := remoteAddr
	if h, _, err := net.SplitHostPort(remoteAddr); err == nil {
		host = h
	}
	ip := net.ParseIP(strings.TrimSpace(host))
	return ip != nil && ip.IsLoopback()
}

func adminOriginAllowed(origin string, allowedOrigins []string) bool {
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		strings.ContainsAny(origin, "*, \t\r\n") {
		return false
	}
	for _, candidate := range allowedOrigins {
		allowed, err := url.Parse(candidate)
		if err != nil || allowed.Scheme != u.Scheme || !strings.EqualFold(allowed.Hostname(), u.Hostname()) {
			continue
		}
		if allowed.Port() == u.Port() {
			return true
		}
		switch strings.ToLower(allowed.Hostname()) {
		case "localhost", "127.0.0.1", "::1":
			if allowed.Port() == "" {
				return true
			}
		}
	}
	return false
}

func (a *App) oauthOwner(w http.ResponseWriter, r *http.Request) {
	if a.Cfg.AdminAPIKey == "" || a.Cfg.OAuthIssuer == "" || a.Pool == nil || !isLoopbackRemote(r.RemoteAddr) {
		writeAdminError(w, 403, "需要本机管理员密钥、数据库及已启用的 OAuth")
		return
	}
	var err error
	switch r.Method {
	case "GET":
	case "PUT":
		var body struct{ Username, Password string }
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		if decodeAdminJSON(w, r, &body) != nil {
			writeAdminError(w, 400, "请求格式错误")
			return
		}
		err = oauth.ConfigureLogin(r.Context(), a.Pool, a.Cfg, body.Username, body.Password)
		if errors.Is(err, oauth.ErrCredentials) {
			writeAdminError(w, 400, err.Error())
			return
		}
	case "DELETE":
		err = oauth.DisableLogin(r.Context(), a.Pool, a.Cfg)
	default:
		writeAdminError(w, 405, "GET, PUT, DELETE")
		return
	}
	if err != nil {
		writeAdminError(w, 503, "账号设置失败")
		return
	}
	name, err := oauth.Username(r.Context(), a.Pool, a.Cfg)
	if err != nil {
		writeAdminError(w, 503, "无法读取账号设置")
		return
	}
	writeAdminJSON(w, 200, map[string]string{"username": name, "issuer": a.Cfg.OAuthIssuer})
}
