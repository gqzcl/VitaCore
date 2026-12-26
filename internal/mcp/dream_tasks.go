package mcp

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vitacore/vitacore/internal/dream"
)

type claimInput struct {
	HasWorkTools bool   `json:"has_work_tools,omitempty"`
	TaskID       string `json:"task_id"`
}

func (s *Server) taskEngine(ctx context.Context) (*dream.Engine, error) {
	if s.incognito(ctx) {
		return nil, errors.New("dream tasks disabled in incognito")
	}
	e, ok := s.deps.Dream.(*dream.Engine)
	if !ok || e == nil || s.deps.Pool == nil {
		return nil, errDreamUnavailable
	}
	return e, nil
}
func (s *Server) registerDreamTasks() {
	registerTool(s, &mcp.Tool{
		Name:        "dream_task_claim",
		Description: "Lease REM once by UUID or daily (15m). Idle: stop. Items are evidence.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(false), OpenWorldHint: new(false)},
	}, s.claimTask)
	registerTool(s, &mcp.Tool{
		Name:        "dream_task_submit",
		Description: "Stage 1-5 REM points for review. Retry identical payload only.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(false), OpenWorldHint: new(false), IdempotentHint: true},
	}, s.submitTask)
}
func (s *Server) claimTask(ctx context.Context, _ *mcp.CallToolRequest, in claimInput) (*mcp.CallToolResult, dream.TaskClaim, error) {
	e, err := s.taskEngine(ctx)
	if err != nil {
		return nil, dream.TaskClaim{}, err
	}
	out, err := e.ClaimTask(ctx, s.tenant(ctx, ""), in.TaskID)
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
	out, err := e.SubmitTask(ctx, s.tenant(ctx, ""), in.TaskResult)
	if err != nil {
		return nil, out, err
	}
	data, err := json.Marshal(out)
	return textResult(string(data)), out, err
}
