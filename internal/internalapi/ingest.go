package internalapi

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/memory"
)

type ingestInput struct {
	SessionID     string       `json:"session_id"`
	ScopeDomain   string       `json:"scope_domain"`
	Channel       string       `json:"channel"`
	ModelFamily   string       `json:"model_family"`
	ModelID       string       `json:"model_id"`
	Turns         []ingestTurn `json:"turns"`
	UserText      string       `json:"user_text"`
	AssistantText string       `json:"assistant_text"`
}

type ingestTurn struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

var l0Reference = regexp.MustCompile(`(?i)\bl0\b|persona-repo|immutable_rules|persona_revisions|style_anchors`)

func referencesL0(text string) bool {
	return l0Reference.MatchString((memory.Defense{}).StripInvisibleAndCDATA(text))
}

func (h *Handler) ingest(w http.ResponseWriter, r *http.Request) {
	select {
	case h.ingestSlots <- struct{}{}:
		defer func() { <-h.ingestSlots }()
	default:
		http.Error(w, "Too many ingest requests", http.StatusServiceUnavailable)
		return
	}
	var in ingestInput
	if !readJSON(w, r, &in) {
		return
	}
	session := strings.TrimSpace(in.SessionID)
	if session == "" {
		session = uuid.NewString()
	}
	scope := strings.ToLower(strings.TrimSpace(in.ScopeDomain))
	if scope == "" {
		scope = "general"
	}
	channel := strings.TrimSpace(in.Channel)
	if channel == "" {
		channel = "internal"
	}
	for _, value := range []string{session, scope, channel, in.ModelFamily, in.ModelID} {
		if referencesL0(value) {
			http.Error(w, "L0 references are forbidden", http.StatusForbidden)
			return
		}
	}
	turns := append(in.Turns, ingestTurn{Role: "user", Content: in.UserText}, ingestTurn{Role: "assistant", Content: in.AssistantText})
	records := make([]core.TurnIngestRecord, 0, len(turns))
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	previousHash := "genesis"
	for _, turn := range turns {
		if referencesL0(turn.Role) || referencesL0(turn.Content) {
			http.Error(w, "L0 references are forbidden", http.StatusForbidden)
			return
		}
		text := strings.TrimSpace(h.deps.Defense.StripEphemeralBlocks(turn.Content))
		if text == "" {
			continue
		}
		role := strings.ToLower(strings.TrimSpace(turn.Role))
		var tier core.TrustTier
		switch role {
		case "user":
			tier = h.deps.DefaultTrustTier
		case "assistant":
			tier = core.TrustAssistantDerived
		case "tool":
			tier = core.TrustExternalUntrusted
		default:
			http.Error(w, "Invalid turn role", http.StatusBadRequest)
			return
		}
		meta := core.SanitizedTurn{
			TenantID: h.deps.Config.TenantID, SessionID: session, SessionKind: "interactive",
			ScopeDomain: scope, Channel: channel, Role: role, TrustTier: tier,
			ModelFamily: in.ModelFamily, ModelID: in.ModelID,
		}
		clean, err := h.deps.Defense.SanitizeTurn(ctx, text, previousHash, meta)
		if err != nil {
			http.Error(w, "Could not sanitize turn", http.StatusInternalServerError)
			return
		}
		if strings.TrimSpace(clean.CleanContent) == "" {
			continue
		}
		if referencesL0(clean.CleanContent) {
			http.Error(w, "L0 references are forbidden", http.StatusForbidden)
			return
		}
		previousHash = clean.TurnChainHash
		records = append(records, core.TurnIngestRecord{
			TenantID: meta.TenantID, SessionID: meta.SessionID, SessionKind: meta.SessionKind,
			ScopeDomain: meta.ScopeDomain, Channel: meta.Channel, Role: meta.Role, TrustTier: meta.TrustTier,
			ModelFamily: meta.ModelFamily, ModelID: meta.ModelID,
			RawContent: clean.CleanContent, TokenCount: core.EstimateTokens(clean.CleanContent),
		})
	}
	if len(records) == 0 {
		http.Error(w, "At least one non-empty turn is required", http.StatusBadRequest)
		return
	}
	if h.deps.Ingestor == nil {
		http.Error(w, "Ingestion unavailable", http.StatusServiceUnavailable)
		return
	}
	inserted, err := h.deps.Ingestor.IngestTurnsAtomic(ctx, records, "extract_turns")
	if err != nil {
		http.Error(w, "Could not ingest turns", http.StatusInternalServerError)
		return
	}
	tier := records[0].TrustTier
	for _, record := range records[1:] {
		if record.TrustTier != tier {
			tier = h.deps.DefaultTrustTier
			break
		}
	}
	writeJSON(w, core.CommitMemoryResult{
		TenantID: h.deps.Config.TenantID, SessionID: session, ScopeDomain: scope,
		TurnsIngested: inserted, QueuedAsync: inserted > 0, TrustTier: string(tier),
	})
}
