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
	if s.deps.Pool == nil || s.deps.Config.ForceWorkMode || s.callerTier(ctx) != core.TrustAssistantDerived {
		return false, nil
	}
	row, err := sqlcgen.New(s.deps.Pool).GetRuntimeSetting(ctx, sqlcgen.GetRuntimeSettingParams{TenantID: s.tenantID(), SettingKey: runtimeDefaultModeSettingKey})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return false, err
	}
	return captureModeAllowed(s.deps.Config.DefaultMode, row.SettingValue) && s.modeIsolation(core.ModeCasualChat) == "full" && !s.effectiveWorkForMode(ctx, false, core.ModeCasualChat), nil
}

// CaptureCodexPair deliberately reuses the agent MCP ingestion and its lineage,
// tombstone, scope, role and replay checks. Never use admin trust for a hook.
func (s *Server) CaptureCodexPair(ctx context.Context, id, prompt, answer string) (int, error) {
	if ok, err := s.AllowsCodexCapture(ctx); err != nil || !ok {
		return 0, errors.New("personal capture unavailable")
	}
	_, r, err := s.commitMemory(ctx, nil, commitMemoryInput{SessionID: id, Channel: "codex", ScopeDomain: "personal_life", Turns: []commitTurnInput{{Role: "user", Content: prompt}, {Role: "assistant", Content: answer}}})
	return r.TurnsIngested, err
}
