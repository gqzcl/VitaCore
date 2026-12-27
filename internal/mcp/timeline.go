package mcp

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/memory"
)

type timelineInput struct {
	scopedInput
	EventsOnly bool               `json:"events_only,omitempty" jsonschema:"Only experiences in chronological order, without related nodes. Supply a date range or topic."`
	Query      string             `json:"query,omitempty"`
	Anchor     string             `json:"anchor_id,omitempty"`
	Window     *core.RecallWindow `json:"time_window,omitempty"`
	Limit      int                `json:"limit,omitempty"`
}

func (s *Server) registerTimeline() {
	s.registerPractice()
	registerTool(s, &mcp.Tool{Name: "memory_timeline", Description: "Reconstruct the sequence after recall_memory. Use query or time_window for a period, anchor_id for linked evidence. events_only hides links. Recording time may differ from occurrence.", InputSchema: enumSchema[timelineInput](map[string]enumProperty{"mode": modeProperty}), Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(false)}}, s.timeline)
	registerTool(s, &mcp.Tool{
		Name:        "link_memory",
		Description: "Connect distinct live IDs from memory_timeline across context tags. Link later to earlier for continues, observed event to tested lesson for supports/challenges, revised to prior for corrects. Verify direction in the timeline. For documents use kb_manage_links.",
		InputSchema: enumSchema[memory.Link](map[string]enumProperty{
			"from":     {description: "UUID of source node (derived item, correction, or stated cause)."},
			"to":       {description: "UUID of target node (origin/source, old item, or effect)."},
			"relation": {description: "Relationship type: derived_from (conclusion->source), related, corrects (new->old), reported_cause (stated cause->effect), continues (event->previous event), supports/challenges (event->lesson).", values: []any{"derived_from", "related", "corrects", "reported_cause", "continues", "supports", "challenges"}},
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
	out, err := svc.ReadTimeline(ctx, scopes, in.Query, in.Anchor, in.Limit, s.isAdmin(ctx), in.Window, in.EventsOnly)
	if err != nil {
		return nil, empty, err
	}
	var b strings.Builder
	if in.EventsOnly {
		b.WriteString("经历时间线 · 按发生时间从早到晚排列，时间区间按起点排列。\n")
	} else {
		b.WriteString("经历与关联 · 按时间从早到晚排列，先后不代表因果，reported_cause 仅表示有人明确陈述。时间区间按起点排序。\n")
	}
	for _, n := range out.Nodes {
		basis := n.Basis
		switch basis {
		case "recorded":
			basis = "发生时间未知，按记录时间"
		case "period":
			basis = "时段起点"
		case "explicit":
			basis = "发生时间"
		}
		fmt.Fprintf(&b, "- %s %s [%s · %s] %s · %s\n", n.OccurredAt.In(time.Local).Format(time.RFC3339), basis, n.Kind, n.Scope, n.ID, n.Summary)
		if n.Supports+n.Challenges > 0 {
			fmt.Fprintf(&b, "  本次可见实践中有 %d 条支持，%d 条反例。核对条件和结果，不能按票数认定经验有效。\n", n.Supports, n.Challenges)
		}
	}
	for _, l := range out.Links {
		fmt.Fprintf(&b, "- %s → %s → %s\n", l.From, l.Relation, l.To)
	}
	writeArchiveRefs(&b, out.Archives)
	return textResult(b.String()), out, nil
}
func (s *Server) linkMemory(ctx context.Context, _ *mcp.CallToolRequest, in memory.Link) (*mcp.CallToolResult, memory.Link, error) {
	svc, ok := s.deps.Memory.(interface {
		LinkMemory(context.Context, []string, memory.Link) error
	})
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
