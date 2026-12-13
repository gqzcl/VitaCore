package dream

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

func stageMaskLessons(ctx context.Context, tx pgx.Tx, run sqlcgen.DreamRun) error {
	_, err := tx.Exec(ctx, `INSERT INTO mask_lessons(space,dream_run_id,node_id,source_hash)
        SELECT s.space,$2,n.id,n.source_hash FROM mask_spaces s
        JOIN runtime_settings cfg ON cfg.tenant_id=s.tenant_id AND cfg.setting_key='masks.v1'
        JOIN mask_autobiography_sources n ON n.source_space=s.space
        WHERE s.tenant_id=$1 AND n.scope_domain='personal_life'
          AND n.kind IN ('lesson','event','memory')
          AND n.recorded_at >= $3 AND n.recorded_at < $4
          AND (cfg.setting_value::jsonb->'masks') @> jsonb_build_array(jsonb_build_object('id',s.mask_id,'enabled',true,'dream',true))
          AND NOT EXISTS (SELECT 1 FROM mask_lessons l JOIN dream_runs d USING(dream_run_id)
              WHERE l.space=s.space AND l.node_id=n.id AND d.status NOT IN ('discarded','rolled_back'))
        ORDER BY n.recorded_at DESC LIMIT 100 ON CONFLICT DO NOTHING`, run.TenantID, run.DreamRunID, run.WatermarkFrom, run.WatermarkTo)
	return err
}
