package memory

import (
	"context"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

// Capture can propose a self-contained document only on an explicit request.
// Never copy a whole private turn into KB, grant admin trust or update an
// existing record without first reading its version and reconciling changes.
func stageArchive(ctx context.Context, tx pgx.Tx, q *sqlcgen.Queries, p jobPayload, turns []sqlcgen.ConversationTurn, b *ExtractedBatch) error {
	material := userMaterial(turns)
	if !archiveCue.MatchString(material) || strings.Contains(material, "不要归档") || strings.Contains(material, "不归档") ||
		!HasStandaloneContent(b.ArchiveBody) || !HasStandaloneContent(b.ArchiveTitle) || utf8.RuneCountInString(material) < 24 ||
		utf8.RuneCountInString(b.ArchiveBody) < 24 || len(b.ArchiveBody) > 48000 || utf8.RuneCountInString(b.ArchiveTitle) > 150 {
		return nil
	}
	for _, t := range turns {
		if !eligibleTurn(t) || !cleanProofTier(t.SourceTrustTier) || t.Role == "tool" {
			return nil
		}
	}
	claims, err := q.ListActiveTombstoneClaims(ctx, sqlcgen.ListActiveTombstoneClaimsParams{TenantID: p.TenantID, ScopeDomain: p.Scope})
	if err != nil {
		return err
	}
	if batchTombstoneMatcher(claims)(material + "\n" + b.ArchiveTitle + "\n" + b.ArchiveBody) {
		b.Kind, b.Reason = routeBlocked, "已遗忘内容，不创建档案提案"
		return nil
	}
	category := b.ArchiveCategory
	switch category {
	case "projects", "tech", "sop", "notes":
	default:
		category = "notes"
	}
	var exists bool
	err = tx.QueryRow(ctx, `SELECT EXISTS(
   SELECT 1 FROM kb_records WHERE tenant_id=$1 AND scope_domain=$2 AND lower(title)=lower($3)
   UNION ALL SELECT 1 FROM kb_write_proposals WHERE tenant_id=$1 AND status='pending'
     AND proposed_payload->>'scope_domain'=$2 AND lower(proposed_payload->>'title')=lower($3)
 )`, p.TenantID, p.Scope, b.ArchiveTitle).Scan(&exists)
	if err != nil {
		return err
	}
	if exists {
		b.Reason = "已有同名档案或待审草稿，需先阅读再合并"
		return nil
	}
	meta, _ := json.Marshal(map[string]string{"capture_session": p.SessionID})
	const actor = "vitacore-capture"
	draft := core.KBCreateRecordInput{CategorySlug: category, Title: b.ArchiveTitle, BodyMarkdown: b.ArchiveBody, ScopeDomain: p.Scope, Status: "active", Metadata: meta, ChangeNote: "从明确归档请求整理的草稿，需核实内容与重复主题", EditorActor: actor}
	data, err := json.Marshal(draft)
	if err != nil {
		return err
	}
	_, err = q.InsertKBWriteProposal(ctx, sqlcgen.InsertKBWriteProposalParams{TenantID: p.TenantID, ActionType: "create", CategorySlug: category, ProposedPayload: data, ChangeNote: draft.ChangeNote, ProposerActor: actor, SourceTrustTier: sqlcgen.SourceTrustTierEnumAssistantDerived})
	if err == nil {
		b.Reason = "已生成独立档案草稿，等待在档案库审阅"
	}
	return err
}
