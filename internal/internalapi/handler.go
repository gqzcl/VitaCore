package internalapi

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/vitacore/vitacore/internal/config"
	"github.com/vitacore/vitacore/internal/core"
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
}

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
		recallSlots: make(chan struct{}, 16), personaSlots: make(chan struct{}, 16),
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
			if len(origins) != 1 || !originAllowed(origins[0], h.deps.Config.AllowedOrigins) {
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
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Memory-Api-Key")
			w.Header().Set("Access-Control-Max-Age", "600")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if key := h.deps.Config.MemoryAPIKey; key != "" && !authenticated(r.Header, key) {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		next(w, r)
	}
}

func originAllowed(origin string, allowedOrigins []string) bool {
	actual := parseOrigin(origin)
	if actual == nil {
		return false
	}
	for _, value := range allowedOrigins {
		allowed := parseOrigin(value)
		if allowed == nil || actual.Scheme != allowed.Scheme {
			continue
		}
		if strings.EqualFold(actual.Host, allowed.Host) {
			return true
		}
		// A bare loopback origin permits arbitrary ports, as it does for MCP.
		switch strings.ToLower(allowed.Host) {
		case "localhost", "127.0.0.1", "[::1]":
			if port := actual.Port(); port != "" && strings.EqualFold(strings.TrimSuffix(actual.Host, ":"+port), allowed.Host) {
				return true
			}
		}
	}
	return false
}

func parseOrigin(value string) *url.URL {
	u, err := url.Parse(value)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		u.User != nil || u.Path != "" || u.ForceQuery || u.RawQuery != "" ||
		strings.ContainsAny(value, "#,%") || strings.HasSuffix(u.Host, ":") {
		return nil
	}
	host := u.Hostname()
	if strings.HasPrefix(u.Host, "[") {
		addr, err := netip.ParseAddr(host)
		if err != nil || !addr.Is6() {
			return nil
		}
	} else if strings.Contains(host, ":") {
		return nil
	}
	if port := u.Port(); port != "" {
		if _, err := strconv.ParseUint(port, 10, 16); err != nil {
			return nil
		}
	}
	return u
}

func authenticated(headers http.Header, key string) bool {
	if subtle.ConstantTimeCompare([]byte(headers.Get("X-Memory-Api-Key")), []byte(key)) == 1 {
		return true
	}
	scheme, token, ok := strings.Cut(headers.Get("Authorization"), " ")
	return ok && strings.EqualFold(scheme, "Bearer") && subtle.ConstantTimeCompare([]byte(token), []byte(key)) == 1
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
