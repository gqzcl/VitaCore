package internalapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/vitacore/vitacore/internal/config"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/httpauth"
	"github.com/vitacore/vitacore/internal/memory"
)

const maxRequestBytes = 1 << 20

// Dependencies provides the same read and write services used by the gateway.
type Dependencies struct {
	Config           config.Config
	Retriever        core.Retriever
	Ingestor         core.TurnIngestor
	Defense          core.MemoryDefense
	Persona          core.PersonaInspector // Optional. Compact export requires core.PersonaExporter.
	DefaultTrustTier core.TrustTier        // User turns default to core.TrustAssistantDerived.
}

// Handler serves the lightweight recall and ingest routes.
type Handler struct {
	deps         Dependencies
	mux          *http.ServeMux
	recallSlots  chan struct{}
	personaSlots chan struct{}
	ingestSlots  chan struct{}
}

type adminContextKey struct{}
type forceWorkModeContextKey struct{}

func NewHandler(deps Dependencies) *Handler {
	if deps.DefaultTrustTier == "" {
		deps.DefaultTrustTier = core.TrustAssistantDerived
	}
	if deps.Defense == nil {
		deps.Defense = memory.Defense{}
	}
	if deps.Config.TenantID == "" {
		deps.Config.TenantID = core.DefaultTenantID
	}
	deps.Config.AllowedOrigins = slices.Clone(deps.Config.AllowedOrigins)
	h := &Handler{
		deps: deps, mux: http.NewServeMux(),
		recallSlots: make(chan struct{}, 16), personaSlots: make(chan struct{}, 16), ingestSlots: make(chan struct{}, 16),
	}
	h.mux.HandleFunc("POST /internal/recall", h.guard(h.recall))
	h.mux.HandleFunc("POST /internal/ingest", h.guard(h.ingest))
	h.mux.HandleFunc("OPTIONS /internal/recall", h.guard(nil))
	h.mux.HandleFunc("OPTIONS /internal/ingest", h.guard(nil))
	return h
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	h.mux.ServeHTTP(w, r)
}

func (h *Handler) guard(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Add("Vary", "Origin")
		origins := r.Header.Values("Origin")
		if len(origins) != 0 {
			if len(origins) != 1 || !httpauth.OriginAllowed(origins[0], h.deps.Config.AllowedOrigins) {
				http.Error(w, "Forbidden", http.StatusForbidden)
				return
			}
			w.Header().Set("Access-Control-Allow-Origin", origins[0])
		}
		if r.Method == http.MethodOptions {
			if len(origins) == 0 {
				http.Error(w, "Forbidden", http.StatusForbidden)
				return
			}
			w.Header().Set("Access-Control-Allow-Methods", "POST, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Memory-Api-Key, X-Admin-Api-Key, X-Pavo-Force-Work-Mode")
			w.Header().Set("Access-Control-Max-Age", "600")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		credentials := httpauth.RequestCredentials(r.Header)
		admin := h.deps.Config.AdminAPIKey != "" && httpauth.CredentialsMatch(credentials, h.deps.Config.AdminAPIKey)
		memory := h.deps.Config.MemoryAPIKey != "" && httpauth.CredentialsMatch(credentials, h.deps.Config.MemoryAPIKey)
		if (h.deps.Config.AdminAPIKey != "" || h.deps.Config.MemoryAPIKey != "") && !admin && !memory {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		ctx := context.WithValue(r.Context(), adminContextKey{}, admin)
		force := h.deps.Config.ForceWorkMode || strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Pavo-Force-Work-Mode")), "true") ||
			strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Pavo-Force-Work-Mode")), "1")
		ctx = context.WithValue(ctx, forceWorkModeContextKey{}, force)
		r = r.WithContext(ctx)
		next(w, r)
	}
}

func isAdminFromCtx(ctx context.Context) bool {
	admin, _ := ctx.Value(adminContextKey{}).(bool)
	return admin
}

func forceWorkModeFromCtx(ctx context.Context) bool {
	force, _ := ctx.Value(forceWorkModeContextKey{}).(bool)
	return force
}

func readJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBytes)
	data, err := io.ReadAll(r.Body)
	var limit *http.MaxBytesError
	switch {
	case errors.As(err, &limit):
		http.Error(w, "Request body too large", http.StatusRequestEntityTooLarge)
	case err != nil || json.Unmarshal(data, dst) != nil:
		http.Error(w, "Invalid JSON body", http.StatusBadRequest)
	default:
		return true
	}
	return false
}

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(value)
}
