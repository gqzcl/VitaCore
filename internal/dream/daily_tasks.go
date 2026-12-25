package dream

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vitacore/vitacore/internal/memory"
)

// Daily selection and leasing share a transaction. A second caller can only
// retry an expired lease on the same day's bundle, never drain the backlog.
func dailyTask(ctx context.Context, tx pgx.Tx, tenant string, personal bool) (string, error) {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('daily-rem:'||$1,0))`, tenant); err != nil {
		return "", err
	}
	var task string
	var busy bool
	err := tx.QueryRow(ctx, `SELECT task_id::text,submitted_at IS NOT NULL OR coalesce(lease_until>now(),false)
 FROM dream_tasks WHERE tenant_id=$1 AND daily_date=(now() AT TIME ZONE 'Asia/Shanghai')::date`, tenant).Scan(&task, &busy)
	if err == nil {
		if busy {
			return "", nil
		}
		return task, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	rows, err := tx.Query(ctx, `SELECT turn_id,session_id,clean_content FROM conversation_turns t
 WHERE tenant_id=$1 AND created_at>=now()-interval '24 hours' AND created_at<now()
 AND (scope_domain='work' OR ($2 AND scope_domain='personal_life')) AND session_kind='interactive' AND role='user' AND erased_at IS NULL
 AND source_trust_tier IN ('user_explicit','user_implicit','assistant_derived')
 AND char_length(clean_content) BETWEEN 16 AND 600
 AND NOT EXISTS(SELECT FROM dream_tasks d WHERE d.tenant_id=$1 AND t.turn_id=ANY(d.turn_ids))
 ORDER BY created_at DESC,turn_id DESC LIMIT 40`, tenant, personal)
	if err != nil {
		return "", err
	}
	type candidate struct {
		ID            uuid.UUID
		Session, Text string
	}
	candidates, err := pgx.CollectRows(rows, pgx.RowToStructByPos[candidate])
	if err != nil {
		return "", err
	}
	var ids []uuid.UUID
	var session, scope string
	for _, v := range candidates {
		key := v.Session
		if stream := streamOf(v.Session); stream != "" {
			key = stream
		}
		if len(ids) > 0 && session != key {
			continue
		}
		if _, n := (memory.Defense{}).CleanText(v.Text); n > 0 {
			continue
		}
		sc, _, _, err := taskSources(ctx, tx, tenant, []uuid.UUID{v.ID}, personal)
		if errors.Is(err, errSource) {
			continue
		}
		if err != nil {
			return "", err
		}
		if len(ids) > 0 && scope != sc.Scope {
			continue
		}
		session, scope = key, sc.Scope
		ids = append([]uuid.UUID{v.ID}, ids...)
		if len(ids) == 5 {
			break
		}
	}
	if len(ids) == 0 {
		return "", nil
	}
	_, _, hash, err := taskSources(ctx, tx, tenant, ids, personal)
	if err != nil {
		return "", err
	}
	err = tx.QueryRow(ctx, `INSERT INTO dream_tasks(tenant_id,turn_ids,source_digest,daily_date)
 VALUES($1,$2,$3,(now() AT TIME ZONE 'Asia/Shanghai')::date) RETURNING task_id::text`, tenant, ids, hash).Scan(&task)
	return task, err
}
