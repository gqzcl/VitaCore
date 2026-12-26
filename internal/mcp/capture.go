package mcp

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vitacore/vitacore/internal/codexcapture"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

// The server sees tool calls, not the host's conversation or per-turn hook.
// A fallback ID groups writes from clients without their own conversation ID.
// It is neither proof of capture nor an authorization token.
func (s *Server) addWritebackGuidance(ctx context.Context, in bootstrapInput, result *core.BootstrapSessionResult) {
	result.CaptureStatus = "unconfirmed"
	status := "未确认自动采集。"
	if ctx.Value(codexChatKey{}) == true && in.Mode == core.ModeCasualChat && !s.effectiveWorkForMode(ctx, in.HasWorkTools, in.Mode) {
		result.CaptureStatus = "client_managed"
		status = "Codex 目录已配置，以本轮钩子为准。"
	}
	result.FallbackSessionID = "mcp:" + uuid.NewString()
	result.RecommendedNext = status + "无痕或要求不记录时不写，跳过寒暄和密钥。已托管或暂存的轮次不要重交。\n\n" +
		"每轮答复前，若宿主未接管，主动保存值得接续的新内容，不等提醒。讨论即使未定案，也用 commit_memory 提交一次，按角色保留必要原话、关键词和未决点。单条偏好、决定或经历查重后用 record_insight，勿重复写。按实际情境打标签，生活记忆用 personal_life。\n\n" +
		"优先沿用宿主 session_id，缺失时本会话复用 " + result.FallbackSessionID + "。明确纠正即使有采集也要先召回、update_memory、再召回复核。\n\n" +
		result.RecommendedNext
}

// Personal capture requires agreement between the local configuration and
// runtime setting. A casual override cannot lift an explicit private mode.
func captureModeAllowed(configured, runtime string) bool {
	configured = strings.TrimSpace(configured)
	runtime = strings.TrimSpace(runtime)
	casual := string(core.ModeCasualChat)
	return (configured == casual || runtime == casual) && (configured == "" || configured == casual) && (runtime == "" || runtime == casual)
}

// AllowsCodexCapture fails closed if the runtime policy cannot be checked.
func (s *Server) AllowsCodexCapture(ctx context.Context) (bool, error) {
	return s.AllowsCodexScope(ctx, false)
}

func (s *Server) AllowsCodexScope(ctx context.Context, project bool) (bool, error) {
	if s.deps.Pool == nil || s.callerTier(ctx) != core.TrustAssistantDerived ||
		s.effectivePolicyMode(s.resolveMode(ctx, "")) == core.ModeIncognito {
		return false, nil
	}
	row, err := sqlcgen.New(s.deps.Pool).GetRuntimeSetting(ctx, sqlcgen.GetRuntimeSettingParams{TenantID: s.tenantID(), SettingKey: runtimeDefaultModeSettingKey})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return false, err
	}
	if project {
		for _, mode := range []string{s.deps.Config.DefaultMode, row.SettingValue} {
			switch core.PersonaMode(mode) {
			case "", core.ModeCasualChat, core.ModeWorkEngineering, core.ModeWorkAnalysis:
			default:
				return false, nil
			}
		}
		return s.deps.Config.DefaultMode != "" || row.SettingValue != "", nil
	}
	return captureModeAllowed(s.deps.Config.DefaultMode, row.SettingValue) && s.modeIsolation(core.ModeCasualChat) == "full" && !s.effectiveWorkForMode(ctx, false, core.ModeCasualChat), nil
}

// An opt-in hook uses MCP metadata to request a stricter check than ordinary
// tool calls. The probe carries no transcript. Repeat the check on delivery.
func (s *Server) remoteCapturePolicy(ctx context.Context, req *mcp.CallToolRequest, workTools bool) (scope string, allowed bool, err error) {
	if req == nil || req.Params == nil {
		return "", false, nil
	}
	value, ok := req.Params.Meta[codexcapture.CaptureMeta]
	if !ok {
		return "", false, nil
	}
	scope, _ = value.(string)
	if scope != "personal_life" && scope != "work" {
		return "", false, errors.New("invalid capture scope")
	}
	if req.GetExtra() == nil || s.deps.Config.MemoryAPIKey == "" || s.deps.Pool == nil {
		return "", false, errors.New("authenticated remote capture unavailable")
	}
	if workTools && scope == "personal_life" {
		return scope, false, nil
	}
	allowed, err = s.AllowsCodexScope(ctx, scope == "work")
	return scope, allowed, err
}

// CaptureCodexPair deliberately reuses the agent MCP ingestion and its lineage,
// tombstone, scope, role and replay checks. Never use admin trust for a hook.
func (s *Server) CaptureCodexPair(ctx context.Context, id, prompt, answer string) (int, error) {
	return s.CaptureCodexTurn(ctx, id, prompt, answer, false)
}

func (s *Server) CaptureCodexTurn(ctx context.Context, id, prompt, answer string, project bool) (int, error) {
	if ok, err := s.AllowsCodexScope(ctx, project); err != nil || !ok {
		return 0, errors.New("capture unavailable")
	}
	scope := "personal_life"
	if project {
		scope = "work"
	}
	_, r, err := s.commitMemory(ctx, nil, commitMemoryInput{SessionID: id, Channel: "codex", ScopeDomain: scope, Turns: []commitTurnInput{{Role: "user", Content: prompt}, {Role: "assistant", Content: answer}}})
	return r.TurnsIngested, err
}
