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
	registerTool(s, &mcp.Tool{
		Name:        "practice_trial",
		Description: "Test a scoped method after checking memory_briefing. Observe real results using a same-round explicit proactive_ok memory or lesson episode_id. Keep after expiry only with visible helpful evidence. Reread on conflict.",
		InputSchema: enumSchema[memory.TrialInput](map[string]enumProperty{
			"operation":   {values: []any{"start", "observe", "adjust", "keep", "drop"}, description: "Start a round, observe during trying, adjust for a new round, keep after review or drop."},
			"trial_id":    {description: "Omit for start. Otherwise copy the trial UUID from memory_briefing."},
			"occasion":    {values: []any{"resume", "decision", "finish", "correction"}, description: "Required for start and adjust only."},
			"method":      {values: []any{"check_context", "verify_result", "seek_exception", "review_impression", "find_thread"}, description: "Required for start and adjust only."},
			"result":      {values: []any{"helpful", "mixed", "unhelpful"}, description: "Observed outcome for observe only."},
			"evidence_id": {description: "For observe, use an active, verified or corroborated same-scope explicit proactive_ok memory or lesson episode_id from this round. Never use event_id."},
		}),
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(false)},
	}, s.practiceTrial)
	registerTool(s, &mcp.Tool{Name: "set_practice", Description: "Change an existing type of tenant-wide reminder using its memory_briefing revision. Use practice_trial to test a method in one scope. L0 stays read-only.", InputSchema: enumSchema[practiceInput](map[string]enumProperty{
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
