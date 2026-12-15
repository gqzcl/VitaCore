package mcp

import (
	"context"
	"errors"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/memory"
)

type practiceInput struct {
	Habit     string `json:"habit"`
	Intensity string `json:"intensity"`
	Expected  int    `json:"expected_revision" jsonschema:"Current revision from memory_briefing, zero only for a new setting."`
}

func (s *Server) registerPractice() {
	registerTool(s, &mcp.Tool{Name: "practice_trial", Description: "Compose a scoped habit trial. Start for 1-30 days, observe real outcomes, then keep after expiry with helpful evidence, adjust for a fresh round, or drop. Read memory_briefing for IDs and revisions.", Annotations: &mcp.ToolAnnotations{DestructiveHint: new(false)}}, s.practiceTrial)
	registerTool(s, &mcp.Tool{Name: "set_practice", Description: "Choose a tenant-wide routine for future memory briefings. Read memory_briefing first. No changes to L0.", InputSchema: enumSchema[practiceInput](map[string]enumProperty{
		"habit":     {description: "Method reminder", values: []any{"continuity", "evidence", "curation"}},
		"intensity": {description: "Disable, short reminder, or steps", values: []any{"off", "brief", "guided"}}}), Annotations: &mcp.ToolAnnotations{DestructiveHint: new(false)}}, s.setPractice)
}

func (s *Server) setPractice(ctx context.Context, _ *mcp.CallToolRequest, in practiceInput) (*mcp.CallToolResult, core.Practice, error) {
	svc, ok := s.deps.Memory.(*memory.Service)
	if !ok || s.effectivePolicyMode(s.resolveMode(ctx, "")) == core.ModeIncognito {
		return nil, core.Practice{}, errors.New("practice settings unavailable")
	}
	p, err := svc.SetPractice(ctx, in.Habit, in.Intensity, in.Expected)
	if err != nil {
		return nil, core.Practice{}, err
	}
	return textResult(fmt.Sprintf("习惯 %s · %s · v%d %s", p.Habit, p.Intensity, p.Revision, p.Prompt)), p, nil
}

func (s *Server) practiceTrial(ctx context.Context, _ *mcp.CallToolRequest, in memory.TrialInput) (*mcp.CallToolResult, core.Trial, error) {
	svc, ok := s.deps.Memory.(*memory.Service)
	if !ok {
		return nil, core.Trial{}, errors.New("trials unavailable")
	}
	mode := s.resolveMode(ctx, "")
	scopes := core.ResolveEffectiveScopes(nil, s.effectivePolicyMode(mode), s.effectiveWorkForMode(ctx, false, mode))
	t, err := svc.Trial(ctx, scopes, in)
	if err != nil {
		return nil, core.Trial{}, err
	}
	return textResult(trialLine(t)), t, nil
}
