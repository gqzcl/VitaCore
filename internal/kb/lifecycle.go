package kb

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/store"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

func (s *Service) DeleteRecord(ctx context.Context, in core.KBDeleteRecordInput) (core.KBDeleteRecordResult, error) {
	if in.ActiveMode == core.ModeIncognito {
		return core.KBDeleteRecordResult{}, ErrIncognitoBlocked
	}
	if in.HardDelete {
		if err := requireHumanAdmin(in.TrustTier); err != nil {
			return core.KBDeleteRecordResult{}, err
		}
	}
	if s.pool == nil {
		return core.KBDeleteRecordResult{}, errDBUnavailable
	}
	tenant := s.tenant(in.TenantID)
	ref := recordRef(in.RecordID, in.RecordCode)
	if ref == "" {
		return core.KBDeleteRecordResult{}, errors.New("record_id or record_code is required")
	}
	var result core.KBDeleteRecordResult
	err := store.WithTx(ctx, s.pool, func(tx pgx.Tx, q *sqlcgen.Queries) error {
		row, err := lockRecord(ctx, q, tenant, ref)
		if err != nil {
			return err
		}
		if err := scopeAccessError(in.ActiveMode, in.HasWorkTools, row.ScopeDomain); err != nil {
			return err
		}
		result = core.KBDeleteRecordResult{
			RecordID: row.RecordID.String(), RecordCode: row.RecordCode, HardDelete: in.HardDelete,
		}
		if in.HardDelete {
			n, err := q.HardDeleteKBRecord(ctx, sqlcgen.HardDeleteKBRecordParams{
				TenantID: tenant, RecordID: row.RecordID,
			})
			if err == nil && n == 0 {
				return pgx.ErrNoRows
			}
			return err
		}
		policy, err := categoryWritePolicy(ctx, tx, tenant, row.CategorySlug, false)
		if err != nil {
			return err
		}
		if needsReview(policy, in.TrustTier) {
			payload := core.KBDeleteRecordInput{TenantID: tenant, RecordID: row.RecordID.String(), RecordCode: row.RecordCode, TrustTier: in.TrustTier}
			id, err := stageProposal(ctx, q, sqlcgen.InsertKBWriteProposalParams{
				TenantID: tenant, ActionType: "delete", TargetRecordID: pgtype.UUID{Bytes: row.RecordID, Valid: true},
				TargetRecordCode: row.RecordCode, CategorySlug: row.CategorySlug, ProposerActor: defaultActorForTier(in.TrustTier),
				SourceTrustTier: normalizeTrustTier(in.TrustTier),
			}, payload)
			result.PendingReview, result.StagedProposalID = true, id
			return err
		}
		deleted, err := q.SoftDeleteKBRecord(ctx, sqlcgen.SoftDeleteKBRecordParams{
			TenantID: tenant, RecordID: row.RecordID,
		})
		result.DeletedAt = nullableTime(deleted.DeletedAt)
		return err
	})
	if err != nil {
		return core.KBDeleteRecordResult{}, err
	}
	return result, nil
}

func (s *Service) RestoreRecord(ctx context.Context, in core.KBRestoreRecordInput) (core.KBRecord, error) {
	if in.ActiveMode == core.ModeIncognito {
		return core.KBRecord{}, ErrIncognitoBlocked
	}
	if s.pool == nil {
		return core.KBRecord{}, errDBUnavailable
	}
	tenant := s.tenant(in.TenantID)
	ref := recordRef(in.RecordID, in.RecordCode)
	if ref == "" {
		return core.KBRecord{}, errors.New("record_id or record_code is required")
	}
	var restored sqlcgen.RestoreKBRecordRow
	err := store.WithTx(ctx, s.pool, func(tx pgx.Tx, q *sqlcgen.Queries) error {
		row, err := lockRecord(ctx, q, tenant, ref)
		if err != nil {
			return err
		}
		if err := scopeAccessError(in.ActiveMode, in.HasWorkTools, row.ScopeDomain); err != nil {
			return err
		}
		policy, err := categoryWritePolicy(ctx, tx, tenant, row.CategorySlug, false)
		if err != nil {
			return err
		}
		if needsReview(policy, in.TrustTier) {
			return ErrAdminRequired
		}
		restored, err = q.RestoreKBRecord(ctx, sqlcgen.RestoreKBRecordParams{TenantID: tenant, RecordID: row.RecordID})
		return err
	})
	if err != nil {
		return core.KBRecord{}, err
	}
	return toCoreRecordFromRow(sqlcgen.GetKBRecordByIDRow(restored)), nil
}

func (s *Service) DeleteCategory(ctx context.Context, in core.KBDeleteCategoryInput) (core.KBDeleteCategoryResult, error) {
	if err := requireHumanAdmin(in.TrustTier); err != nil {
		return core.KBDeleteCategoryResult{}, err
	}
	if s.pool == nil {
		return core.KBDeleteCategoryResult{}, errDBUnavailable
	}
	tenant := s.tenant(in.TenantID)
	slug := strings.ToLower(strings.TrimSpace(in.Slug))
	target := strings.ToLower(strings.TrimSpace(in.TargetSlug))
	if !slugPattern.MatchString(slug) {
		return core.KBDeleteCategoryResult{}, fmt.Errorf("invalid category slug %q", in.Slug)
	}
	if target == slug {
		return core.KBDeleteCategoryResult{}, errors.New("target_slug must differ from slug")
	}
	result := core.KBDeleteCategoryResult{DeletedSlug: slug, TargetSlug: target}
	err := store.WithTx(ctx, s.pool, func(tx pgx.Tx, q *sqlcgen.Queries) error {
		records, err := q.ListKBRecordsByCategoryForMigration(ctx, sqlcgen.ListKBRecordsByCategoryForMigrationParams{
			TenantID: tenant, CategorySlug: slug,
		})
		if err != nil {
			return err
		}
		if target == "" && len(records) > 0 {
			return fmt.Errorf("category %q contains records and requires target_slug", slug)
		}

		// Keep the source and destination stable and block new FK references
		// to the source before checking whether the locked record set changed.
		slugs := []string{slug}
		if target != "" {
			slugs = append(slugs, target)
			slices.Sort(slugs)
		}
		for _, category := range slugs {
			var locked string
			if err := tx.QueryRow(ctx, `
				SELECT slug FROM kb_categories WHERE tenant_id = $1 AND slug = $2 FOR UPDATE`,
				tenant, category).Scan(&locked); err != nil {
				return fmt.Errorf("lock category %q: %w", category, err)
			}
		}
		count, err := q.CountKBRecordsInCategory(ctx, sqlcgen.CountKBRecordsInCategoryParams{
			TenantID: tenant, CategorySlug: slug,
		})
		if err != nil {
			return err
		}
		if int(count) != len(records) {
			return fmt.Errorf("records in category %q changed during migration, retry the operation", slug)
		}

		for _, record := range records {
			code := record.RecordCode
			if in.Renumber {
				code, err = allocateRecordCode(ctx, q, tenant, target)
				if err != nil {
					return err
				}
				if err := q.UpsertKBCodeAlias(ctx, sqlcgen.UpsertKBCodeAliasParams{
					TenantID: tenant, Upper: record.RecordCode, RecordID: record.RecordID,
				}); err != nil {
					return err
				}
				result.AliasesCreated++
			}
			if err := q.MigrateKBRecordCategoryAndCode(ctx, sqlcgen.MigrateKBRecordCategoryAndCodeParams{
				TenantID: tenant, RecordID: record.RecordID, CategorySlug: target, RecordCode: code,
			}); err != nil {
				return err
			}
			result.MigratedRecords++
		}

		n, err := q.DeleteKBCategory(ctx, sqlcgen.DeleteKBCategoryParams{TenantID: tenant, Slug: slug})
		if err == nil && n == 0 {
			return pgx.ErrNoRows
		}
		return err
	})
	if err != nil {
		return core.KBDeleteCategoryResult{}, err
	}
	return result, nil
}
