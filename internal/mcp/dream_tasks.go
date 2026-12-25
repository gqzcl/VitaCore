package mcp

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/dream"
)

type claimInput struct {
	HasWorkTools bool   `json:"has_work_tools,omitempty"`
	TaskID       string `json:"task_id"`
}

func (s *Server) taskEngine(ctx context.Context) (*dream.Engine, error) {
	if s.effectivePolicyMode(s.resolveMode(ctx, "")) == core.ModeIncognito {
		return nil, errors.New("dream tasks disabled in incognito")
	}
	e, ok := s.deps.Dream.(*dream.Engine)
	if !ok || e == nil || s.deps.Pool == nil {
		return nil, errDreamUnavailable
	}
	return e, nil
}
func (s *Server) registerDreamTasks() {
	registerTool(s, &mcp.Tool{Name: "dream_task_claim", Description: "Claim REM by UUID or daily. Evidence only. Use dream_task_submit.", Annotations: &mcp.ToolAnnotations{DestructiveHint: new(false)}}, s.claimTask)
	registerTool(s, &mcp.Tool{Name: "dream_task_submit", Description: "Stage REM for review. Use 1-5 points. Retry identical payload only.", Annotations: &mcp.ToolAnnotations{DestructiveHint: new(false)}}, s.submitTask)
}
func (s *Server) claimTask(ctx context.Context, _ *mcp.CallToolRequest, in claimInput) (*mcp.CallToolResult, dream.TaskClaim, error) {
	e, err := s.taskEngine(ctx)
	if err != nil {
		return nil, dream.TaskClaim{}, err
	}
	out, err := e.ClaimTaskForMode(ctx, s.tenant(ctx, ""), in.TaskID, s.effectiveHasWorkTools(ctx, in.HasWorkTools))
	if err != nil {
		return nil, out, err
	}
	data, err := json.Marshal(out)
	return textResult(string(data)), out, err
}

type submitTaskInput struct {
	dream.TaskResult
	HasWorkTools bool `json:"has_work_tools,omitempty"`
}

func (s *Server) submitTask(ctx context.Context, _ *mcp.CallToolRequest, in submitTaskInput) (*mcp.CallToolResult, dream.TaskReceipt, error) {
	e, err := s.taskEngine(ctx)
	if err != nil {
		return nil, dream.TaskReceipt{}, err
	}
	out, err := e.SubmitTaskForMode(ctx, s.tenant(ctx, ""), in.TaskResult, s.effectiveHasWorkTools(ctx, in.HasWorkTools))
	if err != nil {
		return nil, out, err
	}
	data, err := json.Marshal(out)
	return textResult(string(data)), out, err
}
