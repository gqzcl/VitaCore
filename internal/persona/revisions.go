package persona

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/store"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

const revisionAssetsKey = "_vitacore_revision_assets"

func (c *Compiler) saveRevision(ctx context.Context, s *snapshot) error {
	// Keep the ordered Git documents with the revision so a restart can
	// reconstruct its exact prefix even when another tenant updates a patch.
	ir := maps.Clone(s.documents.IR)
	ir[revisionAssetsKey] = document{"style_anchors": s.documents.Anchors, "model_patches": s.documents.Patches}
	patches := slices.Clone(s.patches)
	slices.SortFunc(patches, func(a, b modelPatch) int {
		return cmp.Or(cmp.Compare(a.Family, b.Family), cmp.Compare(a.Pattern, b.Pattern))
	})

	return store.WithTx(ctx, c.pool, func(tx pgx.Tx, q *sqlcgen.Queries) error {
		// Serialize read/modify/write for the same tenant/persona, including
		// concurrent first activations from separate compiler processes.
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext($1), hashtext($2))", c.tenantID, s.personaID); err != nil {
			return fmt.Errorf("lock persona revision: %w", err)
		}
		if err := q.DeactivatePersonaRevisions(ctx, sqlcgen.DeactivatePersonaRevisionsParams{
			TenantID: c.tenantID, PersonaID: s.personaID,
		}); err != nil {
			return fmt.Errorf("deactivate persona revisions: %w", err)
		}
		if _, err := q.UpsertPersonaRevision(ctx, sqlcgen.UpsertPersonaRevisionParams{
			TenantID: c.tenantID, PersonaID: s.personaID, GitCommitSha: s.commitSHA, IrSchemaVersion: s.schema,
			IrPayload: snapshotJSON(ir), ImmutableRules: snapshotJSON(s.documents.Rules),
			ModesConfig: snapshotJSON(s.documents.Modes), CanonicalHash: s.hash, IsActive: true,
		}); err != nil {
			return fmt.Errorf("upsert persona revision: %w", err)
		}

		ids := make([]string, 0, len(s.anchors))
		for _, anchor := range s.anchors {
			ids = append(ids, anchor.ID)
			tags := anchor.TopicTags
			if tags == nil {
				tags = []string{}
			}
			quality := float32(1)
			if anchor.QualityScore != nil {
				quality = *anchor.QualityScore
			}
			if _, err := q.UpsertStyleAnchor(ctx, sqlcgen.UpsertStyleAnchorParams{
				TenantID: c.tenantID, PersonaID: s.personaID,
				GitSourceID: pgtype.Text{String: anchor.ID, Valid: true}, ModeTag: string(anchor.Mode), TopicTags: tags,
				IsStaticPrefix: anchor.Static, IsAAnchorPair: anchor.AAnchor,
				UserUtterance: anchor.UserUtterance, AssistantExemplar: anchor.AssistantExemplar,
				RationaleNote: pgtype.Text{String: anchor.Rationale, Valid: anchor.Rationale != ""},
				QualityScore:  quality, EmbeddingModel: "bge-m3", EmbeddingDim: 1024,
			}); err != nil {
				return fmt.Errorf("upsert style anchor %q: %w", anchor.ID, err)
			}
		}
		if err := q.DeactivateMissingStyleAnchors(ctx, sqlcgen.DeactivateMissingStyleAnchorsParams{
			TenantID: c.tenantID, PersonaID: s.personaID, Column3: ids,
		}); err != nil {
			return fmt.Errorf("deactivate missing style anchors: %w", err)
		}
		for _, patch := range patches {
			priority := int32(100)
			if patch.Priority != nil {
				priority = *patch.Priority
			}
			if _, err := q.UpsertModelCalibrationPatch(ctx, sqlcgen.UpsertModelCalibrationPatchParams{
				ModelFamily: patch.Family, ModelPattern: patch.Pattern, ApiWireFormat: patch.WireFormat,
				PromptSyntax: patch.PromptSyntax, ThinkingConfig: snapshotJSON(patch.Thinking), SamplingGuardrail: snapshotJSON(patch.Sampling),
				CalibrationRules: snapshotJSON(patch.Calibration), CacheMinTokens: patch.CacheMin, Priority: priority,
			}); err != nil {
				return fmt.Errorf("upsert model patch %q: %w", patch.Family, err)
			}
		}
		return nil
	})
}

func (c *Compiler) loadActiveRevision(ctx context.Context) (*snapshot, error) {
	tx, err := c.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	q := sqlcgen.New(tx)
	revision, err := q.GetLatestActivePersonaRevision(ctx, c.tenantID)
	if err != nil {
		return nil, err
	}
	var docs personaDocuments
	for _, field := range []struct {
		raw []byte
		dst *document
	}{
		{revision.IrPayload, &docs.IR}, {revision.ImmutableRules, &docs.Rules}, {revision.ModesConfig, &docs.Modes},
	} {
		if err := json.Unmarshal(field.raw, field.dst); err != nil {
			return nil, err
		}
	}
	if assets, ok := docs.IR[revisionAssetsKey].(map[string]any); ok {
		docs.Anchors, _ = assets["style_anchors"].(map[string]any)
		docs.Patches, _ = assets["model_patches"].(map[string]any)
		delete(docs.IR, revisionAssetsKey)
	} else if err := loadRevisionAssets(ctx, q, revision, &docs); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	s, err := newSnapshot(docs, revision.GitCommitSha)
	if err != nil {
		return nil, err
	}
	s.hash = revision.CanonicalHash
	return s, nil
}

func loadRevisionAssets(ctx context.Context, q *sqlcgen.Queries, revision sqlcgen.PersonaRevision, docs *personaDocuments) error {
	rows, err := q.ListActiveStyleAnchors(ctx, sqlcgen.ListActiveStyleAnchorsParams{
		TenantID: revision.TenantID, PersonaID: revision.PersonaID,
	})
	if err != nil {
		return err
	}
	anchors := make([]styleAnchor, 0, len(rows))
	for _, row := range rows {
		if row.GitSourceID.Valid {
			anchors = append(anchors, styleAnchor{
				ID: row.GitSourceID.String, Mode: core.PersonaMode(row.ModeTag), TopicTags: row.TopicTags,
				Static: row.IsStaticPrefix, AAnchor: row.IsAAnchorPair, UserUtterance: row.UserUtterance,
				AssistantExemplar: row.AssistantExemplar, Rationale: row.RationaleNote.String, QualityScore: &row.QualityScore,
			})
		}
	}
	patchRows, err := q.ListModelCalibrationPatches(ctx)
	if err != nil {
		return err
	}
	patches := make([]modelPatch, 0, len(patchRows))
	for _, row := range patchRows {
		patch := modelPatch{
			Family: row.ModelFamily, Pattern: row.ModelPattern, WireFormat: row.ApiWireFormat,
			PromptSyntax: row.PromptSyntax, CacheMin: row.CacheMinTokens, Priority: &row.Priority,
		}
		if err := json.Unmarshal(row.ThinkingConfig, &patch.Thinking); err != nil {
			return err
		}
		if err := json.Unmarshal(row.SamplingGuardrail, &patch.Sampling); err != nil {
			return err
		}
		if err := json.Unmarshal(row.CalibrationRules, &patch.Calibration); err != nil {
			return err
		}
		patches = append(patches, patch)
	}
	docs.Anchors = document{"anchors": anchors}
	docs.Patches = document{"patches": patches}
	return nil
}

// The snapshot has already passed JSON encoding in newSnapshot.
func snapshotJSON(v any) json.RawMessage {
	raw, _ := json.Marshal(v)
	return raw
}
