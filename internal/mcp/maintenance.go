package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vitacore/vitacore/internal/memory"
)

// One tenant snapshot, independent of the page limits on individual queues.
// Never include raw candidate or quarantined content in the overview.
type maintenanceStatus struct {
	DreamRuns         int64    `json:"dream_runs"`
	MaskLessons       int64    `json:"mask_lessons"`
	ArchiveProposals  int64    `json:"archive_proposals"`
	MemoryEdits       int64    `json:"memory_edits"`
	CandidateEpisodes int64    `json:"candidate_episodes"`
	CandidateFacts    int64    `json:"candidate_facts"`
	NextReads         []string `json:"next_reads"`
	NeedsAdminReview  bool     `json:"needs_admin_review"`
}

type maintenanceInput struct {
	TenantID string `json:"tenant_id,omitempty"`
}

func (s *Server) maintenance(ctx context.Context, _ *mcp.CallToolRequest, in maintenanceInput) (*mcp.CallToolResult, maintenanceStatus, error) {
	var out maintenanceStatus
	if s.incognito(ctx) {
		return nil, out, errors.New("maintenance disabled in incognito")
	}
	if s.deps.Pool == nil {
		return nil, out, errGovernanceUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	err := s.deps.Pool.QueryRow(ctx, `SELECT
 (SELECT count(*) FROM dream_runs WHERE tenant_id=$1 AND status='staged'),
 (SELECT count(*)`+memory.MaskLessonSource+` AND l.status='pending'),
 (SELECT count(*) FROM kb_write_proposals WHERE tenant_id=$1 AND status='pending'),
 (SELECT count(*) FROM memory_edit_proposals WHERE tenant_id=$1 AND status='pending'),
 (SELECT count(*) FROM memory_episodes WHERE tenant_id=$1 AND lifecycle_state<>'forgotten' AND trust_state='candidate'),
 (SELECT count(*) FROM kg_edges WHERE tenant_id=$1 AND upper_inf(system_period) AND trust_state='candidate')`, s.tenant(ctx, in.TenantID)).Scan(
		&out.DreamRuns, &out.MaskLessons, &out.ArchiveProposals,
		&out.MemoryEdits, &out.CandidateEpisodes, &out.CandidateFacts,
	)
	if err != nil {
		return nil, maintenanceStatus{}, errors.New("cannot read maintenance queues")
	}
	out.NextReads = []string{}
	if out.DreamRuns > 0 {
		out.NextReads = append(out.NextReads, "dream_list_pending")
	}
	if out.MaskLessons > 0 {
		out.NextReads = append(out.NextReads, "mask_list_lessons")
	}
	if out.ArchiveProposals > 0 {
		out.NextReads = append(out.NextReads, "kb_list_proposals")
	}
	out.NeedsAdminReview = out.ArchiveProposals+out.MemoryEdits+out.CandidateEpisodes+out.CandidateFacts > 0
	data, err := json.Marshal(out)
	return textResult(string(data)), out, err
}
