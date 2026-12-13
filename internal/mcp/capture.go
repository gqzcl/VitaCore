package mcp

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

// Personal capture requires agreement between the local configuration and
// runtime setting. A casual override cannot lift an explicit private mode.
func captureModeAllowed(configured, runtime string) bool {
	configured = strings.TrimSpace(configured)
	runtime = strings.TrimSpace(runtime)
	casual := string(core.ModeCasualChat)
	return (configured == casual || runtime == casual) && (configured == "" || configured == casual) && (runtime == "" || runtime == casual)
}

// AllowsCodexCapture fails closed when the runtime privacy setting cannot be
// checked. Only the local hook uses this path, never a caller-supplied mode.
func (s *Server) AllowsCodexCapture(ctx context.Context) (bool, error) {
	return s.AllowsCodexScope(ctx, false)
}

func (s *Server) AllowsCodexScope(ctx context.Context, project bool) (bool, error) {
	if s.deps.Pool == nil || (!project && s.deps.Config.ForceWorkMode) || s.callerTier(ctx) != core.TrustAssistantDerived {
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
