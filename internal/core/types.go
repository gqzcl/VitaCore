package core

import (
	"context"
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"
)

// DefaultTenantID is the fallback tenant identifier.
const DefaultTenantID = "default"

// PersonaContext exposes read-only L0 persona metadata and compiled mode directive for MCP and CLI.
type PersonaContext struct {
	PersonaID        string      `json:"persona_id"`
	DisplayName      string      `json:"display_name"`
	PlayfulShortName string      `json:"playful_short_name"`
	GitCommitSHA     string      `json:"git_commit_sha"`
	CanonicalHash    string      `json:"canonical_hash"`
	ActiveMode       PersonaMode `json:"active_mode"`
	ModeLabel        string      `json:"mode_label"`
	StyleDirective   string      `json:"style_directive"`
	AllowedDomains   []string    `json:"allowed_domains"`
	BlockedDomains   []string    `json:"blocked_domains"`
	TildeAllowed     bool        `json:"tilde_allowed"`
	PlayfulAllowed   bool        `json:"playful_self_allowed"`
	StaticShell      string      `json:"static_shell"`
	ModelText        string      `json:"-"` // Markdown for MCP content; the wire schema retains StaticShell.
	CompactModelText string      `json:"-"`
	ImmutableRuleIDs []string    `json:"immutable_rule_ids"`
	ReadOnlyL0       bool        `json:"read_only_l0"`
}

// PersonaInspector extends PersonaCompiler for read-only persona inspection by MCP and the admin console.
type PersonaInspector interface {
	PersonaCompiler
	GetPersonaContext(ctx context.Context, mode PersonaMode) (PersonaContext, error)
}

// TurnIngestRecord represents a single turn queued for atomic storage and async extraction.
type TurnIngestRecord struct {
	TenantID         string
	SessionID        string
	SessionKind      string
	ScopeDomain      string
	Channel          string
	Role             string
	ModelFamily      string
	ModelID          string
	PersonaCommitSHA string
	RawContent       string
	ReasoningSummary string
	ToolCallsJSON    json.RawMessage
	TrustTier        TrustTier
	TokenCount       int
}

// TurnIngestor atomically writes deduplicated turns and enqueues an async extraction job.
type TurnIngestor interface {
	IngestTurnsAtomic(ctx context.Context, turns []TurnIngestRecord, jobType string) (inserted int, err error)
}

// InsightInput defines parameters for controlled memory write via MCP or CLI.
type InsightInput struct {
	Kind              string
	OccurredAt        *time.Time
	TenantID          string
	SessionID         string
	ScopeDomain       string
	ThematicScope     string
	Summary           string
	DisclosureChannel DisclosureChannel
	MentionPolicy     string
	ImportanceScore   float32
	ArousalScore      float32
	TrustTier         TrustTier // Always stamped by server/caller trust boundary
	SubjectEntity     string
	Predicate         string
	ObjectValue       string
	IsObjectEntity    bool
	ObjectEntityType  string
	ValidFrom         *time.Time
	ValidTo           *time.Time
	TimeEvidence      string
	StanceDelta       string
}

// InsightResult summarizes the persisted memory write or tombstone rejection.
type InsightResult struct {
	EventID            string   `json:"event_id,omitempty"`
	EpisodeID          string   `json:"episode_id,omitempty"`
	EdgeID             string   `json:"edge_id,omitempty"`
	TrustState         string   `json:"trust_state"`
	ConflictFlag       bool     `json:"conflict_flag,omitempty"`
	ConflictingEdgeIDs []string `json:"conflicting_edge_ids,omitempty"`
	BlockedByTombstone bool     `json:"blocked_by_tombstone"`
	TombstoneReason    string   `json:"tombstone_reason,omitempty"`
	RedactedSecrets    int      `json:"redacted_secrets"`
}

// MemoryUpdateInput defines parameters for direct agent/user correction or update of an existing memory.
type MemoryUpdateInput struct {
	TenantID          string
	MemoryID          string
	NewContent        string
	Reason            string
	ScopeDomain       string
	DisclosureChannel DisclosureChannel
	ImportanceScore   *float32
	ArousalScore      *float32
	ObjectValue       string
	IsObjectEntity    *bool
	ObjectEntityType  string
	ValidFrom         *time.Time
	ValidTo           *time.Time
	AllowedScopes     []string
	TrustTier         TrustTier
}

// MemoryUpdateResult summarizes a direct memory update or bi-temporal edge supersession.
type MemoryUpdateResult struct {
	MemoryID           string `json:"memory_id"`
	PreviousID         string `json:"previous_id,omitempty"`
	Kind               string `json:"kind"` // "episode" | "fact"
	TrustState         string `json:"trust_state"`
	SupersededCount    int    `json:"superseded_count,omitempty"`
	RedactedSecrets    int    `json:"redacted_secrets"`
	BlockedByTombstone bool   `json:"blocked_by_tombstone,omitempty"`
	TombstoneReason    string `json:"tombstone_reason,omitempty"`
}

// ForgetRequest targets a single memory ID, claim phrase, or an entire session lineage.
type ForgetRequest struct {
	TenantID    string
	ScopeDomain string
	MemoryID    string
	Claim       string
	SessionID   string
	Reason      string
}

// ForgetResult reports affected records and created tombstones.
type ForgetResult struct {
	EpisodesForgotten      int64  `json:"episodes_forgotten"`
	EdgesRejected          int64  `json:"edges_rejected"`
	RulesQuarantined       int64  `json:"rules_quarantined"`
	TurnsErased            int64  `json:"turns_erased"`
	JobsCancelled          int64  `json:"jobs_cancelled"`
	ModelsDeleted          int64  `json:"models_deleted,omitempty"`
	DreamProposalsRedacted int64  `json:"dream_proposals_redacted,omitempty"`
	TombstoneID            string `json:"tombstone_id,omitempty"`
	SessionForgotten       bool   `json:"session_forgotten"`
}

// GraveyardEntry represents a verified L3 dead-end graveyard record.
type GraveyardEntry struct {
	RuleID             string  `json:"rule_id"`
	Title              string  `json:"title"`
	TriggerCondition   string  `json:"trigger_condition"`
	GuidanceBody       string  `json:"guidance_body"`
	AbandonedApproach  string  `json:"abandoned_approach"`
	FailureReason      string  `json:"failure_reason"`
	EffortBurned       int16   `json:"effort_burned"`
	WorkingAlternative string  `json:"working_alternative"`
	Similarity         float64 `json:"similarity"`
}

// MemoryService provides read/write/update/forget operations shared across MCP, Proxy, and CLI.
type MemoryService interface {
	Retriever
	TurnIngestor
	RecordInsight(ctx context.Context, in InsightInput) (InsightResult, error)
	UpdateMemory(ctx context.Context, in MemoryUpdateInput) (MemoryUpdateResult, error)
	Forget(ctx context.Context, req ForgetRequest) (ForgetResult, error)
	SearchGraveyard(ctx context.Context, tenantID string, scopes []string, query string, maxResults int) ([]GraveyardEntry, error)
}

// DetectModelFamily maps a model ID string to one of the five supported model families.
func DetectModelFamily(modelID string) string {
	m := strings.ToLower(strings.TrimSpace(modelID))
	switch {
	case strings.Contains(m, "claude"):
		return "claude"
	case strings.Contains(m, "gemini"):
		return "gemini"
	case strings.Contains(m, "deepseek"):
		return "deepseek"
	case strings.Contains(m, "qwen"):
		return "qwen"
	case strings.Contains(m, "gpt"), strings.HasPrefix(m, "o1"), strings.HasPrefix(m, "o3"), strings.HasPrefix(m, "o4"), strings.Contains(m, "codex"):
		return "openai"
	default:
		return "openai"
	}
}

// ResolveEffectiveScopes enforces Scope Before Ranking and MemDrift hard domain isolation.
func ResolveEffectiveScopes(requested []string, mode PersonaMode, hasWorkTools bool) []string {
	if mode == ModeIncognito {
		return nil
	}
	base := requested
	if len(base) == 0 {
		switch mode {
		case ModeWorkEngineering:
			base = []string{"work", "project", "general"}
		case ModeWorkAnalysis:
			base = []string{"work", "project", "knowledge", "general"}
		default:
			base = []string{"general", "personal_life", "knowledge", "work", "project"}
		}
	}

	blockPersonal := hasWorkTools || strings.HasPrefix(string(mode), "work_")
	seen := make(map[string]struct{}, len(base))
	out := make([]string, 0, len(base))
	for _, raw := range base {
		s := strings.TrimSpace(strings.ToLower(raw))
		if s == "" {
			continue
		}
		if blockPersonal && (s == "personal_life" || s == "diary") {
			continue
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

// EstimateTokens provides a fast deterministic token estimate for CJK + ASCII mixed text.
func EstimateTokens(s string) int {
	if s == "" {
		return 0
	}
	asciiBytes := 0
	nonASCII := 0
	for i := 0; i < len(s); {
		r, w := utf8.DecodeRuneInString(s[i:])
		if r < 128 {
			asciiBytes++
		} else {
			nonASCII++
		}
		i += w
	}
	// ~4 ASCII chars per token, ~1.3 CJK runes per token (conservative ceiling)
	est := (asciiBytes+3)/4 + (nonASCII*3+1)/2
	if est < 1 {
		return 1
	}
	return est
}
