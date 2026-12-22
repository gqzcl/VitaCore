package store

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// SaveModelVersion runs under the same write lock and transaction as the page.
// A pre-existing page (e.g. from reflection) may have no revision yet.
func SaveModelVersion(ctx context.Context, tx pgx.Tx, tenant string, id uuid.UUID, origin string, run *uuid.UUID) error {
	_, err := tx.Exec(ctx, `INSERT INTO mental_model_versions
 (model_page_id,version_no,title,markdown_content,is_pinned_briefing,updated_at,origin,dream_run_id)
 SELECT model_page_id,version_no,title,markdown_content,is_pinned_briefing,updated_at,$3,$4
 FROM mental_models WHERE tenant_id=$1 AND model_page_id=$2
 ON CONFLICT (model_page_id,version_no) DO NOTHING`, tenant, id, origin, run)
	return err
}
