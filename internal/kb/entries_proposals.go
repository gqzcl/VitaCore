package kb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/store"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

func (s *Service) AppendEntry(ctx context.Context, in core.KBAppendEntryInput) (core.KBAppendEntryResult, error) {
	if s.pool == nil {
		return core.KBAppendEntryResult{}, errDBUnavailable
	}
	in.TenantID = s.tenant(in.TenantID)

	var result core.KBAppendEntryResult
	err := store.WithTx(ctx, s.pool, func(tx pgx.Tx, q *sqlcgen.Queries) error {
		var err error
		result, err = s.appendEntryTx(ctx, tx, q, in)
		return err
	})
	if err != nil {
		return core.KBAppendEntryResult{}, err
	}
	return result, nil
}

func (s *Service) appendEntryTx(ctx context.Context, tx pgx.Tx, q *sqlcgen.Queries, in core.KBAppendEntryInput) (core.KBAppendEntryResult, error) {
	in.EntryKind = strings.ToLower(strings.TrimSpace(in.EntryKind))
	switch in.EntryKind {
	case "":
		in.EntryKind = core.KBEntryLog
	case core.KBEntryLog, core.KBEntryNote, core.KBEntryMilestone, core.KBEntryIncident:
	default:
		return core.KBAppendEntryResult{}, fmt.Errorf("invalid entry_kind %q", in.EntryKind)
	}

	text, redactions := s.defense.CleanText(strings.TrimSpace(in.EntryText))
	in.EntryText = strings.TrimSpace(text)
	if in.EntryText == "" {
		return core.KBAppendEntryResult{}, errors.New("entry_text must not be blank")
	}
	in.AuthorActor, _ = s.defense.CleanText(strings.TrimSpace(in.AuthorActor))
	if in.AuthorActor == "" {
		in.AuthorActor = defaultActorForTier(in.TrustTier)
	}
	ref := recordRef(in.RecordID, in.RecordCode)
	if ref == "" {
		return core.KBAppendEntryResult{}, errors.New("record_id or record_code is required")
	}
	cur, err := lockRecord(ctx, q, in.TenantID, ref)
	if err != nil {
		return core.KBAppendEntryResult{}, err
	}
	if err := scopeAccessError(cur.ScopeDomain); err != nil {
		return core.KBAppendEntryResult{}, err
	}
	if err := ensureActive(cur.DeletedAt); err != nil {
		return core.KBAppendEntryResult{}, err
	}
	policy, err := categoryWritePolicy(ctx, tx, in.TenantID, cur.CategorySlug, false)
	if err != nil {
		return core.KBAppendEntryResult{}, err
	}

	in.RecordID, in.RecordCode = cur.RecordID.String(), cur.RecordCode
	tier := normalizeTrustTier(in.TrustTier)
	result := core.KBAppendEntryResult{RecordCode: cur.RecordCode, RedactedSecrets: redactions}
	if needsReview(policy, in.TrustTier) {
		id, err := stageProposal(ctx, q, sqlcgen.InsertKBWriteProposalParams{
			TenantID: in.TenantID, ActionType: "append",
			TargetRecordID: pgtype.UUID{Bytes: cur.RecordID, Valid: true}, TargetRecordCode: cur.RecordCode,
			CategorySlug: cur.CategorySlug, ProposerActor: in.AuthorActor, SourceTrustTier: tier,
		}, in)
		result.PendingReview, result.StagedProposalID = true, id
		return result, err
	}

	entry, err := q.InsertKBRecordEntry(ctx, sqlcgen.InsertKBRecordEntryParams{
		TenantID: in.TenantID, RecordID: cur.RecordID, EntryKind: in.EntryKind,
		EntryText: in.EntryText, AuthorActor: in.AuthorActor, SourceTrustTier: tier,
	})
	if err != nil {
		return core.KBAppendEntryResult{}, err
	}
	if err := q.TouchKBRecordUpdatedAt(ctx, sqlcgen.TouchKBRecordUpdatedAtParams{
		TenantID: in.TenantID, RecordID: cur.RecordID,
	}); err != nil {
		return core.KBAppendEntryResult{}, err
	}
	mapped := toCoreEntry(entry)
	result.Entry = &mapped
	return result, nil
}

func listCoreEntries(ctx context.Context, q *sqlcgen.Queries, tenant string, id uuid.UUID) ([]core.KBRecordEntry, error) {
	rows, err := q.ListKBRecordEntries(ctx, sqlcgen.ListKBRecordEntriesParams{TenantID: tenant, RecordID: id})
	if err != nil {
		return nil, err
	}
	entries := make([]core.KBRecordEntry, 0, len(rows))
	for _, row := range rows {
		entries = append(entries, toCoreEntry(row))
	}
	return entries, nil
}

func toCoreEntry(row sqlcgen.KbRecordEntry) core.KBRecordEntry {
	return core.KBRecordEntry{
		EntryID: row.EntryID.String(), RecordID: row.RecordID.String(), EntryKind: row.EntryKind,
		EntryText: row.EntryText, AuthorActor: row.AuthorActor, SourceTrustTier: string(row.SourceTrustTier),
		CreatedAt: row.CreatedAt.Time,
	}
}

func stageProposal(ctx context.Context, q *sqlcgen.Queries, params sqlcgen.InsertKBWriteProposalParams, payload any) (string, error) {
	data, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	params.ProposedPayload = data
	row, err := q.InsertKBWriteProposal(ctx, params)
	if err != nil {
		return "", err
	}
	return row.ProposalID.String(), nil
}

type proposedUpdate struct {
	core.KBUpdateRecordInput
	RelatedCodes []string `json:"related_codes,omitempty"`
}

// Retain the original patch shape so unchanged fields stay out of the proposal.
func sanitizeProposedUpdate(payload *core.KBUpdateRecordInput, fields mergedFields) {
	if payload.CategorySlug != nil {
		payload.CategorySlug = &fields.category
	}
	if payload.Title != nil {
		payload.Title = &fields.title
	}
	if payload.Summary != nil {
		payload.Summary = &fields.summary
	}
	if payload.BodyMarkdown != nil {
		payload.BodyMarkdown = &fields.body
	}
	if payload.Tags != nil {
		payload.Tags = &fields.tags
	}
	if payload.Status != nil {
		payload.Status = &fields.status
	}
	if payload.ScopeDomain != nil {
		payload.ScopeDomain = &fields.scopeDomain
	}
	if payload.Metadata != nil {
		metadata := json.RawMessage(fields.metadata)
		payload.Metadata = &metadata
	}
}

func (s *Service) ListProposals(ctx context.Context, req core.KBListProposalsRequest) (core.KBListProposalsResult, error) {
	if s.pool == nil {
		return core.KBListProposalsResult{}, errDBUnavailable
	}
	tenant := s.tenant(req.TenantID)
	status := strings.ToLower(strings.TrimSpace(req.Status))
	if status != "" {
		for _, state := range strings.Split(status, ",") {
			switch state {
			case "pending", "approved", "rejected":
			default:
				return core.KBListProposalsResult{}, fmt.Errorf("invalid proposal status %q", req.Status)
			}
		}
	}
	limit := req.Limit
	if limit <= 0 {
		limit = 50
	}
	limit = min(limit, 100)
	params := sqlcgen.ListKBWriteProposalsParams{
		TenantID: tenant, Status: status, Keyword: strings.TrimSpace(req.Query), PageLimit: int32(limit + 1),
	}
	if cursor := strings.TrimSpace(req.BeforeID); cursor != "" {
		id, err := uuid.Parse(cursor)
		if err != nil {
			return core.KBListProposalsResult{}, errors.New("invalid before_id")
		}
		params.BeforeID = pgtype.UUID{Bytes: id, Valid: true}
	}
	result := core.KBListProposalsResult{TenantID: tenant, Proposals: make([]core.KBWriteProposal, 0, limit)}
	excluded := excludedKBScopes()
	err := s.withReadSnapshot(ctx, func(_ pgx.Tx, q *sqlcgen.Queries) error {
		// Page only visible rows. A hidden proposal must neither terminate a page nor
		// leak its existence through the cursor or an empty final page.
		for {
			rows, err := q.ListKBWriteProposals(ctx, params)
			if err != nil {
				return err
			}
			for _, row := range rows {
				restricted, err := proposalScopeExcluded(ctx, q, row, excluded)
				if err != nil {
					return err
				}
				if restricted {
					continue
				}
				if len(result.Proposals) == limit {
					result.NextBeforeID = result.Proposals[limit-1].ProposalID
					return nil
				}
				result.Proposals = append(result.Proposals, toCoreProposal(row))
			}
			if len(rows) < int(params.PageLimit) {
				return nil
			}
			params.BeforeID = pgtype.UUID{Bytes: rows[len(rows)-1].ProposalID, Valid: true}
		}
	})
	if err != nil {
		return core.KBListProposalsResult{}, err
	}
	return result, nil
}

// ReviewProposal requires human admin privileges (TrustUserExplicit) before applying or rejecting a proposal.
func (s *Service) ReviewProposal(ctx context.Context, in core.KBReviewProposalInput) (core.KBReviewProposalResult, error) {
	if err := requireHumanAdmin(in.TrustTier); err != nil {
		return core.KBReviewProposalResult{}, err
	}
	if s.pool == nil {
		return core.KBReviewProposalResult{}, errDBUnavailable
	}
	tenant := s.tenant(in.TenantID)
	id, err := uuid.Parse(strings.TrimSpace(in.ProposalID))
	if err != nil {
		return core.KBReviewProposalResult{}, fmt.Errorf("invalid proposal_id: %w", err)
	}
	var status string
	switch strings.ToLower(strings.TrimSpace(in.Action)) {
	case "approve":
		status = "approved"
	case "reject":
		status = "rejected"
	default:
		return core.KBReviewProposalResult{}, errors.New("action must be approve or reject")
	}
	note, _ := s.defense.CleanText(strings.TrimSpace(in.ReviewNote))

	var result core.KBReviewProposalResult
	err = s.withWriteEmbedding(ctx, func(tx pgx.Tx, q *sqlcgen.Queries, embedding writeEmbedding) error {
		row, err := q.GetKBWriteProposalByIDForUpdate(ctx, sqlcgen.GetKBWriteProposalByIDForUpdateParams{
			TenantID: tenant, ProposalID: id,
		})
		if err != nil {
			return err
		}
		if row.Status != "pending" {
			return fmt.Errorf("proposal %s has already been %s", id, row.Status)
		}
		if status == "approved" {
			result, err = s.applyProposal(ctx, tx, q, row, embedding)
			if err != nil {
				return err
			}
		}
		decided, err := q.UpdateKBWriteProposalDecision(ctx, sqlcgen.UpdateKBWriteProposalDecisionParams{
			TenantID: tenant, ProposalID: id, Status: status, ReviewNote: note,
		})
		if err != nil {
			return err
		}
		result.Proposal = toCoreProposal(decided)
		return nil
	})
	if err != nil {
		return core.KBReviewProposalResult{}, err
	}
	return result, nil
}

func (s *Service) applyProposal(ctx context.Context, tx pgx.Tx, q *sqlcgen.Queries, row sqlcgen.KbWriteProposal, embedding writeEmbedding) (core.KBReviewProposalResult, error) {
	var targetID string
	if row.TargetRecordID.Valid {
		targetID = uuid.UUID(row.TargetRecordID.Bytes).String()
	}
	switch row.ActionType {
	case "create":
		var in core.KBCreateRecordInput
		if err := json.Unmarshal(row.ProposedPayload, &in); err != nil {
			return core.KBReviewProposalResult{}, err
		}
		in.TenantID, in.TrustTier = row.TenantID, core.TrustUserExplicit
		in.RecordCode, in.CategorySlug, in.EditorActor = row.TargetRecordCode, row.CategorySlug, row.ProposerActor
		prepared, redactions, err := s.prepareCreate(in)
		if err != nil {
			return core.KBReviewProposalResult{}, err
		}
		applied, err := s.createRecordTx(ctx, tx, q, prepared, embedding, false)
		applied.RedactedSecrets = redactions
		return core.KBReviewProposalResult{Applied: &applied}, err
	case "update":
		if targetID == "" {
			return core.KBReviewProposalResult{}, errors.New("update proposal has no target record")
		}
		var payload proposedUpdate
		if err := json.Unmarshal(row.ProposedPayload, &payload); err != nil {
			return core.KBReviewProposalResult{}, err
		}
		in := payload.KBUpdateRecordInput
		in.TenantID, in.TrustTier = row.TenantID, core.TrustUserExplicit
		in.RecordID, in.EditorActor = targetID, row.ProposerActor
		applied, err := s.updateRecordTx(ctx, tx, q, in, embedding, nil)
		if err != nil {
			return core.KBReviewProposalResult{}, err
		}
		applied.LinksCreated, err = addRecordLinks(ctx, q, in.TenantID, uuid.UUID(row.TargetRecordID.Bytes), payload.RelatedCodes)
		return core.KBReviewProposalResult{Applied: &applied}, err
	case "append":
		if targetID == "" {
			return core.KBReviewProposalResult{}, errors.New("append proposal has no target record")
		}
		var in core.KBAppendEntryInput
		if err := json.Unmarshal(row.ProposedPayload, &in); err != nil {
			return core.KBReviewProposalResult{}, err
		}
		in.TenantID, in.TrustTier = row.TenantID, core.TrustUserExplicit
		in.RecordID, in.AuthorActor = targetID, row.ProposerActor
		applied, err := s.appendEntryTx(ctx, tx, q, in)
		return core.KBReviewProposalResult{AppliedLog: &applied}, err
	case "rollback":
		var in core.KBRollbackInput
		if err := json.Unmarshal(row.ProposedPayload, &in); err != nil {
			return core.KBReviewProposalResult{}, err
		}
		in.TenantID, in.TrustTier, in.EditorActor = row.TenantID, core.TrustUserExplicit, row.ProposerActor
		in.RecordID = targetID
		if in.RecordCode == "" {
			in.RecordCode = row.TargetRecordCode
		}
		applied, err := s.rollbackRecordTx(ctx, tx, q, in, row.ChangeNote, 0, row.ProposerActor, sqlcgen.SourceTrustTierEnumUserExplicit, embedding)
		return core.KBReviewProposalResult{Applied: &applied}, err
	case "delete":
		if targetID == "" {
			return core.KBReviewProposalResult{}, errors.New("delete proposal has no target record")
		}
		deleted, err := q.SoftDeleteKBRecord(ctx, sqlcgen.SoftDeleteKBRecordParams{TenantID: row.TenantID, RecordID: uuid.UUID(row.TargetRecordID.Bytes)})
		if err != nil {
			return core.KBReviewProposalResult{}, err
		}
		record, err := q.GetKBRecordByID(ctx, sqlcgen.GetKBRecordByIDParams{TenantID: row.TenantID, RecordID: uuid.UUID(row.TargetRecordID.Bytes)})
		if err != nil {
			return core.KBReviewProposalResult{}, err
		}
		applied := core.KBRecordWriteResult{Record: toCoreRecordFromRow(record)}
		_ = deleted
		return core.KBReviewProposalResult{Applied: &applied}, nil
	case "link":
		var in core.KBLinkInput
		if err := json.Unmarshal(row.ProposedPayload, &in); err != nil {
			return core.KBReviewProposalResult{}, err
		}
		in.TenantID, in.TrustTier = row.TenantID, core.TrustUserExplicit
		applied, err := s.manageLinkTx(ctx, tx, q, in)
		if err != nil {
			return core.KBReviewProposalResult{}, err
		}
		result := core.KBReviewProposalResult{AppliedLink: &applied}
		if targetID != "" {
			r, err := q.GetKBRecordByID(ctx, sqlcgen.GetKBRecordByIDParams{TenantID: row.TenantID, RecordID: uuid.UUID(row.TargetRecordID.Bytes)})
			if err != nil {
				return core.KBReviewProposalResult{}, err
			}
			result.Applied = &core.KBRecordWriteResult{Record: toCoreRecordFromRow(r)}
		}
		return result, nil
	default:
		return core.KBReviewProposalResult{}, fmt.Errorf("unsupported proposal action %q", row.ActionType)
	}
}

func proposalScopeExcluded(ctx context.Context, q *sqlcgen.Queries, row sqlcgen.KbWriteProposal, excluded []string) (bool, error) {
	if len(excluded) == 0 {
		return false, nil
	}
	var payload struct {
		ScopeDomain   string   `json:"scope_domain"`
		RelatedCodes  []string `json:"related_codes"`
		SrcCode       string   `json:"src_code"`
		DstCode       string   `json:"dst_code"`
		TargetVersion int32    `json:"target_version"`
	}
	if err := json.Unmarshal(row.ProposedPayload, &payload); err != nil {
		return true, nil
	}
	if slices.Contains(excluded, normalizeScope(payload.ScopeDomain, "")) {
		return true, nil
	}
	if row.TargetRecordID.Valid {
		targetID := uuid.UUID(row.TargetRecordID.Bytes)
		target, err := q.GetKBRecordByID(ctx, sqlcgen.GetKBRecordByIDParams{TenantID: row.TenantID, RecordID: targetID})
		if errors.Is(err, pgx.ErrNoRows) {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		if slices.Contains(excluded, target.ScopeDomain) {
			return true, nil
		}
		if row.ActionType == "rollback" {
			version, err := q.GetKBRecordVersion(ctx, sqlcgen.GetKBRecordVersionParams{
				TenantID: row.TenantID, RecordID: targetID, VersionNo: payload.TargetVersion,
			})
			if errors.Is(err, pgx.ErrNoRows) {
				return true, nil
			}
			if err != nil {
				return false, err
			}
			return slices.Contains(excluded, version.ScopeDomain), nil
		}
	}
	refs := payload.RelatedCodes
	if row.ActionType == "link" {
		refs = []string{payload.SrcCode, payload.DstCode}
	}
	for _, ref := range refs {
		ref = strings.TrimSpace(ref)
		if ref == "" {
			continue
		}
		rec, err := resolveRecordReadOnly(ctx, q, row.TenantID, ref)
		if errors.Is(err, pgx.ErrNoRows) {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		if slices.Contains(excluded, rec.ScopeDomain) {
			return true, nil
		}
	}
	return false, nil
}

func (s *Service) manageLinkTx(ctx context.Context, tx pgx.Tx, q *sqlcgen.Queries, in core.KBLinkInput) (core.KBLinkResult, error) {
	action := strings.ToLower(strings.TrimSpace(in.Action))
	src, err := lockLinkRecord(ctx, tx, q, in.TenantID, in.SrcCode)
	if err != nil {
		return core.KBLinkResult{}, err
	}
	dst, err := lockLinkRecord(ctx, tx, q, in.TenantID, in.DstCode)
	if err != nil {
		return core.KBLinkResult{}, err
	}
	if src.RecordID == dst.RecordID {
		return core.KBLinkResult{}, errors.New("cannot link a record to itself")
	}
	rel := strings.ToLower(strings.TrimSpace(in.RelationType))
	if action == "add" && rel == "" {
		rel = core.KBRelRelated
	}
	out := core.KBLinkResult{Action: action, SrcCode: src.RecordCode, DstCode: dst.RecordCode, RelationType: rel}
	if action == "add" {
		note, _ := s.defense.CleanText(strings.TrimSpace(in.Note))
		_, err = q.UpsertKBRecordLink(ctx, sqlcgen.UpsertKBRecordLinkParams{TenantID: in.TenantID, SrcRecordID: src.RecordID, DstRecordID: dst.RecordID, RelationType: rel, Note: note})
		out.Affected = 1
	} else {
		out.Affected, err = q.DeleteKBRecordLink(ctx, sqlcgen.DeleteKBRecordLinkParams{TenantID: in.TenantID, SrcRecordID: src.RecordID, DstRecordID: dst.RecordID, RelationType: rel})
	}
	return out, err
}

func toCoreProposal(row sqlcgen.KbWriteProposal) core.KBWriteProposal {
	var targetID string
	if row.TargetRecordID.Valid {
		targetID = uuid.UUID(row.TargetRecordID.Bytes).String()
	}
	return core.KBWriteProposal{
		ProposalID: row.ProposalID.String(), TenantID: row.TenantID, ActionType: row.ActionType,
		TargetRecordID: targetID, TargetRecordCode: row.TargetRecordCode, CategorySlug: row.CategorySlug,
		ProposedPayload: row.ProposedPayload, ChangeNote: row.ChangeNote, ProposerActor: row.ProposerActor,
		SourceTrustTier: string(row.SourceTrustTier), Status: row.Status, ReviewNote: row.ReviewNote,
		CreatedAt: row.CreatedAt.Time, DecidedAt: nullableTime(row.DecidedAt),
	}
}
