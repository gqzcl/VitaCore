package mcp

import (
	"context"
	"github.com/vitacore/vitacore/internal/core"
	"strings"
	"testing"
)

func TestCaptureGuidance(t *testing.T) {
	deps, _, _ := testDependencies(core.TrustAssistantDerived)
	addPhase23Services(&deps)
	s := NewServer(deps)
	plain := context.Background()
	chat := context.WithValue(plain, codexChatKey{}, true)
	for _, tc := range []struct {
		ctx  context.Context
		mode core.PersonaMode
		want string
	}{
		{chat, core.ModeCasualChat, "client_managed"},
		{plain, core.ModeCasualChat, "unconfirmed"},
		{chat, core.ModeWorkEngineering, "unconfirmed"},
		{chat, core.ModeIncognito, "disabled"},
	} {
		in := bootstrapInput{}
		in.Mode = tc.mode
		_, b, err := s.bootstrapSession(tc.ctx, nil, in)
		if err != nil || b.CaptureStatus != tc.want {
			t.Fatalf("%s %s %v", tc.mode, b.CaptureStatus, err)
		}
		text := formatBootstrapText(b, tc.want != "disabled", nil)
		if strings.Contains(text, "record_insight") != (tc.want != "disabled") {
			t.Errorf("bad memory guidance for %s", tc.mode)
		}
	}
	if yes, _ := s.AllowsCodexCapture(plain); yes {
		t.Fatal("capture without db")
	}
}

func TestCaptureRespectsStricterMode(t *testing.T) {
	for _, m := range []string{"incognito", "work_engineering", "work_analysis", "custom"} {
		if captureModeAllowed(m, "casual_chat") || captureModeAllowed("casual_chat", m) {
			t.Errorf("unexpected capture with %s", m)
		}
	}
	if !captureModeAllowed("casual_chat", "") || !captureModeAllowed("", "casual_chat") || captureModeAllowed("", "") {
		t.Fatal("bad mode fallback")
	}
}
