package mcp

import (
	"context"
	"errors"
	"fmt"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/memory"
	"strings"
	"time"
)

type timelineInput struct {
	scopedInput
	Query  string             `json:"query,omitempty"`
	Anchor string             `json:"anchor_id,omitempty"`
	Window *core.RecallWindow `json:"time_window,omitempty"`
	Limit  int                `json:"limit,omitempty"`
}

func (s *Server) registerTimeline() {
	registerTool(s, &mcp.Tool{Name: "memory_timeline", Description: "Read dated experiences and links to memories and lessons. Supply a topic, date, time_window or anchor_id. Reported causes are claims.", InputSchema: enumSchema[timelineInput](map[string]enumProperty{"mode": modeProperty}), Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(false)}}, s.timeline)
	registerTool(s, &mcp.Tool{
		Name:        "link_memory",
		Description: "Connect two live nodes in one scope with relation derived_from, related, corrects, or reported_cause. Direction: derived/correction/stated-cause to source/old/effect. Never infer causation from sequence.",
		InputSchema: enumSchema[memory.Link](map[string]enumProperty{
			"from":     {description: "UUID of source node (derived item, correction, or stated cause)."},
			"to":       {description: "UUID of target node (origin/source, old item, or effect)."},
			"relation": {description: "Relationship type: derived_from (conclusion->source), related, corrects (new->old), or reported_cause (stated cause->effect).", values: []any{"derived_from", "related", "corrects", "reported_cause"}},
		}),
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(false)},
	}, s.linkMemory)
}
func (s *Server) timeline(ctx context.Context, _ *mcp.CallToolRequest, in timelineInput) (*mcp.CallToolResult, memory.Timeline, error) {
	var empty memory.Timeline
	svc, ok := s.deps.Memory.(*memory.Service)
	if !ok {
		return nil, empty, errors.New("timeline unavailable")
	}
	mode := s.resolveMode(ctx, in.Mode)
	scopes := core.ResolveEffectiveScopes(in.Scopes, s.effectivePolicyMode(mode), s.effectiveWorkForMode(ctx, in.HasWorkTools, mode))
	ctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	out, err := svc.Timeline(ctx, scopes, in.Query, in.Anchor, in.Limit, s.isAdmin(ctx), in.Window)
	if err != nil {
		return nil, empty, err
	}
	var b strings.Builder
	b.WriteString("经历与关联 · 先后不代表因果，reported_cause 仅表示有人明确陈述。时间区间按起点排序。\n")
	for _, n := range out.Nodes {
		fmt.Fprintf(&b, "- %s %s [%s · %s] %s · %s\n", n.OccurredAt.In(time.Local).Format(time.RFC3339), n.Basis, n.Kind, n.Scope, n.ID, n.Summary)
	}
	for _, l := range out.Links {
		fmt.Fprintf(&b, "- %s → %s → %s\n", l.From, l.Relation, l.To)
	}
	return textResult(b.String()), out, nil
}
func (s *Server) linkMemory(ctx context.Context, _ *mcp.CallToolRequest, in memory.Link) (*mcp.CallToolResult, memory.Link, error) {
	svc, ok := s.deps.Memory.(*memory.Service)
	if !ok {
		return nil, in, errors.New("memory unavailable")
	}
	mode := s.resolveMode(ctx, "")
	scopes := core.ResolveEffectiveScopes(nil, s.effectivePolicyMode(mode), s.effectiveWorkForMode(ctx, false, mode))
	if err := svc.LinkMemory(ctx, scopes, in); err != nil {
		return nil, in, err
	}
	return textResult("已关联，未改变节点内容与可信度。"), in, nil
}
