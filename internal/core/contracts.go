package core

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// PersonaMode 定义四大情境切档模态。
type PersonaMode string

const (
	ModeWorkEngineering PersonaMode = "work_engineering"
	ModeWorkAnalysis    PersonaMode = "work_analysis"
	ModeCasualChat      PersonaMode = "casual_chat"
	ModeIncognito       PersonaMode = "incognito"
)

// TrustTier 定义不可伪造的写入来源信任等级。
type TrustTier string

const (
	TrustUserExplicit      TrustTier = "user_explicit"
	TrustUserImplicit      TrustTier = "user_implicit"
	TrustAssistantDerived  TrustTier = "assistant_derived"
	TrustExternalUntrusted TrustTier = "external_tool_untrusted"
	TrustSystemRuntime     TrustTier = "system_runtime"
)

// DisclosureChannel 定义双通道防跟踪狂隔离输出槽位。
type DisclosureChannel string

const (
	ChannelExplicit     DisclosureChannel = "explicit"
	ChannelSubconscious DisclosureChannel = "subconscious"
)

// MemoryItem 表示经四路混合检索与衰减调制后的统一召回单元。
type MemoryItem struct {
	HasCorrection     bool              `json:"has_correction,omitempty"`
	IsLesson          bool              `json:"is_lesson,omitempty"`
	ID                string            `json:"id"`
	Kind              string            `json:"kind"` // "fact" | "episode" | "rule" | "graveyard" | "mental_model"
	Content           string            `json:"content"`
	ScopeDomain       string            `json:"scope_domain"`
	DisclosureChannel DisclosureChannel `json:"disclosure_channel"`
	MentionPolicy     string            `json:"mention_policy"`
	Score             float64           `json:"score"`
	TokenEstimate     int               `json:"token_estimate"`
	OccurredAt        *time.Time        `json:"occurred_at,omitempty"`
	ValidFrom         *time.Time        `json:"valid_from,omitempty"`
	ValidTo           *time.Time        `json:"valid_to,omitempty"`
	Trace             *RecallTrace      `json:"trace,omitempty"`
}

type RecallTrace struct {
	LexicalRank  int32   `json:"lexical_rank,omitempty"`
	SemanticRank int32   `json:"semantic_rank,omitempty"`
	GraphRank    int32   `json:"graph_rank,omitempty"`
	TemporalRank int32   `json:"temporal_rank,omitempty"`
	RRF          float64 `json:"rrf"`
	Modulation   float64 `json:"modulation"`
}

func (trace RecallTrace) String() string {
	var ranks string
	for _, hit := range []struct {
		name string
		rank int32
	}{{"词法", trace.LexicalRank}, {"语义", trace.SemanticRank}, {"图谱", trace.GraphRank}, {"时间", trace.TemporalRank}} {
		if hit.rank > 0 {
			ranks += fmt.Sprintf("%s #%d · ", hit.name, hit.rank)
		}
	}
	return fmt.Sprintf("%sRRF %.6f × %.4f", ranks, trace.RRF, trace.Modulation)
}

type RecallWindow struct {
	Start time.Time `json:"start" jsonschema:"Inclusive RFC3339 timestamp"`
	End   time.Time `json:"end" jsonschema:"Exclusive RFC3339 timestamp"`
}

func (window *RecallWindow) Valid() bool {
	return window == nil || (!window.Start.IsZero() && !window.End.IsZero() && window.Start.Before(window.End))
}

func (item MemoryItem) DatedContent() string {
	if item.OccurredAt != nil {
		return "[发生于 " + item.OccurredAt.Format(time.RFC3339) + "] " + item.Content
	}
	if item.ValidFrom != nil || item.ValidTo != nil {
		start, end := "不限", "未定"
		if item.ValidFrom != nil {
			start = item.ValidFrom.Format(time.RFC3339)
		}
		if item.ValidTo != nil {
			end = item.ValidTo.Format(time.RFC3339)
		}
		return "[有效期 " + start + " 至 " + end + "，不含终点] " + item.Content
	}
	return item.Content
}

// RecallRequest 约束 Scope Before Ranking 检索入参。
type RecallRequest struct {
	IncludeArchives  bool
	Automatic        bool // Conservative relevance cutoff for proactive context.
	TenantID         string
	QueryText        string
	AllowedScopes    []string
	ActiveMode       PersonaMode
	HasWorkTools     bool // 客户端工作场景提示，不限制记忆标签
	AsOfTime         *time.Time
	TimeWindow       *RecallWindow
	QueryTimestamp   *time.Time
	Trace            bool
	BudgetTokens     int
	IncludeGraveyard bool
	RequestID        string
	AccessTrack      string // "mcp" | "internal" (DB column also retains historical proxy values)
	TargetModel      string
	PersonaCommitSHA string
	PrefixCacheKey   string
}

// ArchiveRef points to a current dossier, never to historical evidence.
type ArchiveRef struct {
	Semantic    bool   `json:"semantic,omitempty"`
	RecordCode  string `json:"record_code"`
	Title       string `json:"title"`
	ScopeDomain string `json:"scope_domain"`
	Version     int32  `json:"version"`
}

type MemoryLink struct {
	From     string `json:"from"`
	To       string `json:"to"`
	Relation string `json:"relation"`
}

// Reference uses positions in the disclosed packet. Never expose a missing endpoint.
func (link MemoryLink) Reference(items []MemoryItem) string {
	var from, to int
	for i, item := range items {
		if item.ID == link.From {
			from = i + 1
		}
		if item.ID == link.To {
			to = i + 1
		}
	}
	verb := map[string]string{"continues": "接续", "supports": "支持", "challenges": "提供反例，需复核", "corrects": "修正", "reported_cause": "被报告为原因，关联", "derived_from": "提炼自"}[link.Relation]
	if from == 0 || to == 0 || verb == "" {
		return ""
	}
	return fmt.Sprintf("- #%d %s #%d\n", from, verb, to)
}

// RecallPacket 包含双通道预算打包后的记忆结果与省略诊断。
type RecallPacket struct {
	PracticeLinks      []MemoryLink   `json:"practice_links,omitempty"`
	Archives           []ArchiveRef   `json:"archives,omitempty"`
	Observations       []Observation  `json:"observations,omitempty"`
	TimeWindow         *RecallWindow  `json:"time_window,omitempty"`
	ExplicitFacts      []MemoryItem   `json:"explicit_facts"`
	SubconsciousHints  []MemoryItem   `json:"subconscious_hints"`
	GraveyardWarnings  []MemoryItem   `json:"graveyard_warnings"`
	PinnedMentalModels []string       `json:"pinned_mental_models"`
	IncludedTokens     int            `json:"included_tokens"`
	OmittedDiagnostics map[string]int `json:"omitted_diagnostics"`
	LatencyMS          int64          `json:"latency_ms"`
	Degraded           bool           `json:"degraded"` // 200ms 熔断降级标记
}

// RecallTelemetry 记录服务端最近一次真实召回的内部耗时与熔断降级状态（不含客户端网络往返）。
type RecallTelemetry struct {
	LimitMS     int64      `json:"limit_ms"`
	LatencyMS   *int64     `json:"last_latency_ms,omitempty"`
	Degraded    bool       `json:"last_degraded,omitempty"`
	ObservedAt  *time.Time `json:"last_observed_at,omitempty"`
	AccessTrack string     `json:"last_access_track,omitempty"`
}

// CompiledPrompt 表示 Split-Prefix + Ephemeral-Tail 编译产物。
type CompiledPrompt struct {
	TargetModelFamily string          `json:"target_model_family"`
	PersonaCommitSHA  string          `json:"persona_commit_sha"`
	ActiveMode        PersonaMode     `json:"active_mode"`
	PrefixCacheKey    string          `json:"prefix_cache_key"`
	StaticSystemShell string          `json:"static_system_shell"` // Bucket 2 + 3（锁死在缓存断点前）
	EphemeralTailText string          `json:"ephemeral_tail_text"` // Bucket 5（附着于最新 user 消息尾部）
	WireOverrides     json.RawMessage `json:"wire_overrides"`      // 各模型厂商专有参数（effort/store/sampling）
}

// SanitizedTurn 表示经 Memory Defense 清洗后的对话轮次。
type SanitizedTurn struct {
	TenantID        string
	SessionID       string
	SessionKind     string
	ScopeDomain     string
	Channel         string
	Role            string
	ModelFamily     string
	ModelID         string
	CleanContent    string
	ReasoningText   string
	TurnChainHash   string // NFC 完整 UTF-8 SHA-256
	TrustTier       TrustTier
	RedactedSecrets int
}

// MemoryDefense 负责隐形字符剥离、密钥脱敏、回环块剥离与 UTF-8 链式哈希。
type MemoryDefense interface {
	SanitizeTurn(ctx context.Context, raw string, prevChainHash string, meta SanitizedTurn) (SanitizedTurn, error)
	StripEphemeralBlocks(text string) string
}

// Retriever 负责四路并行召回、显式标签过滤、6 桶预算打包与 200ms 熔断。
type Retriever interface {
	Recall(ctx context.Context, req RecallRequest) (RecallPacket, error)
}

// PersonaCompiler 负责从 Git Persona IR + 纠偏补丁 + 语料锚点编译异构模型请求。
type PersonaCompiler interface {
	SyncFromGit(ctx context.Context, repoDir string) (commitSHA string, err error)
	Compile(ctx context.Context, modelID string, mode PersonaMode, turnCount int, switchedModel bool, packet RecallPacket) (CompiledPrompt, error)
}

// DreamEngine 负责夜间 Light -> REM -> Deep 三阶段只读暂存巩固与审阅应用。
type DreamEngine interface {
	RunDry(ctx context.Context, tenantID string, from, to time.Time) (dreamRunID string, err error)
	ApplyDecision(ctx context.Context, dreamRunID string, action string, excludeProposalIDs []string) error
	Rollback(ctx context.Context, dreamRunID string) error
}
