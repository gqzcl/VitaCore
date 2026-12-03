-- name: InsertTurnIdempotent :one
INSERT INTO conversation_turns (
    tenant_id, session_id, session_kind, scope_domain, channel, role,
    model_family, model_id, persona_commit_sha, clean_content,
    reasoning_summary, tool_calls_json, source_trust_tier, turn_chain_hash, token_count
) VALUES (
    $1, $2, $3, $4, $5, $6,
    $7, $8, $9, $10,
    $11, $12, $13, $14, $15
)
ON CONFLICT (tenant_id, turn_chain_hash) DO NOTHING
RETURNING turn_id;

-- name: ListSessionTurns :many
SELECT *
FROM conversation_turns
WHERE tenant_id = $1
  AND session_id = $2
  AND erased_at IS NULL
ORDER BY created_at ASC, turn_id ASC
LIMIT $3;

-- name: GetTurnsByIDs :many
SELECT *
FROM conversation_turns
WHERE tenant_id = $1
  AND turn_id = ANY($2::UUID[])
  AND erased_at IS NULL
ORDER BY created_at ASC, turn_id ASC;

-- name: UpdateTurnOneSentenceSum :exec
UPDATE conversation_turns
SET one_sentence_sum = $3
WHERE tenant_id = $1
  AND turn_id = $2;

-- name: CountSessionTurns :one
SELECT COUNT(*)
FROM conversation_turns
WHERE tenant_id = $1
  AND session_id = $2
  AND erased_at IS NULL;

-- name: EraseTurnsBySession :execrows
UPDATE conversation_turns
SET
    erased_at         = now(),
    clean_content     = '[ERASED]',
    reasoning_summary = NULL,
    one_sentence_sum  = NULL,
    tool_calls_json   = NULL
WHERE tenant_id = $1
  AND session_id = $2
  AND erased_at IS NULL;

-- name: EnqueueMemoryJob :one
INSERT INTO memory_jobs (
    tenant_id, job_type, idempotency_key, payload, priority, run_after
) VALUES (
    $1, $2, $3, $4, $5, COALESCE($6, now())
)
ON CONFLICT (tenant_id, idempotency_key) DO NOTHING
RETURNING job_id;

-- name: NotifyMemoryJobsWakeup :exec
SELECT pg_notify('memory_jobs_wakeup', $1::TEXT);

-- name: ClaimNextJob :one
WITH next_job AS (
    SELECT job_id
    FROM memory_jobs
    WHERE status = 'pending'
      AND run_after <= now()
    ORDER BY priority ASC, run_after ASC
    FOR UPDATE SKIP LOCKED
    LIMIT 1
)
UPDATE memory_jobs j
SET
    status = 'leased',
    attempt_count = j.attempt_count + 1,
    fencing_token = j.fencing_token + 1,
    lease_expires_at = now() + ($1::INT * INTERVAL '1 second')
FROM next_job
WHERE j.job_id = next_job.job_id
RETURNING j.*;

-- name: ClaimNextJobForTenant :one
WITH next_job AS (
    SELECT mj.job_id
    FROM memory_jobs mj
    WHERE mj.tenant_id = sqlc.arg(tenant_id)::TEXT
      AND mj.status = 'pending'
      AND mj.run_after <= now()
    ORDER BY mj.priority ASC, mj.run_after ASC
    FOR UPDATE SKIP LOCKED
    LIMIT 1
)
UPDATE memory_jobs j
SET
    status = 'leased',
    attempt_count = j.attempt_count + 1,
    fencing_token = j.fencing_token + 1,
    lease_expires_at = now() + (sqlc.arg(lease_seconds)::INT * INTERVAL '1 second')
FROM next_job
WHERE j.job_id = next_job.job_id
RETURNING j.*;

-- name: CompleteJob :execrows
UPDATE memory_jobs
SET
    status = 'completed',
    completed_at = now(),
    lease_expires_at = NULL
WHERE job_id = $1
  AND fencing_token = $2
  AND status = 'leased';

-- name: FailJob :execrows
UPDATE memory_jobs
SET
    status = CASE WHEN attempt_count >= max_attempts THEN 'dead_letter'::job_status_enum ELSE 'pending'::job_status_enum END,
    last_error = $3,
    lease_expires_at = NULL,
    run_after = now() + (POWER(2, LEAST(attempt_count, 6)) * INTERVAL '10 seconds')
WHERE job_id = $1
  AND fencing_token = $2
  AND status = 'leased';

-- name: ReapExpiredLeases :execrows
UPDATE memory_jobs
SET
    status = CASE WHEN attempt_count >= max_attempts THEN 'dead_letter'::job_status_enum ELSE 'pending'::job_status_enum END,
    last_error = 'lease_expired_reaped',
    lease_expires_at = NULL
WHERE status = 'leased'
  AND lease_expires_at < now();

-- name: CancelJobsBySession :execrows
UPDATE memory_jobs
SET
    status = 'completed',
    last_error = 'forgotten_session',
    completed_at = now(),
    lease_expires_at = NULL
WHERE tenant_id = $1
  AND payload->>'session_id' = sqlc.arg(session_id)::TEXT
  AND status IN ('pending', 'leased');

-- name: CountJobsByTenant :one
SELECT COUNT(*)
FROM memory_jobs
WHERE tenant_id = $1;

-- name: InsertProxyBypassFingerprint :exec
INSERT INTO proxy_bypass_fingerprints (
    tenant_id, session_id, turn_fingerprint
) VALUES (
    $1, $2, $3
)
ON CONFLICT (tenant_id, session_id, turn_fingerprint) DO NOTHING;

-- name: ListProxyBypassFingerprints :many
SELECT turn_fingerprint
FROM proxy_bypass_fingerprints
WHERE tenant_id = $1
  AND session_id = $2
ORDER BY created_at DESC
LIMIT $3;

-- name: DeleteProxyBypassFingerprint :exec
DELETE FROM proxy_bypass_fingerprints
WHERE tenant_id = $1
  AND session_id = $2
  AND turn_fingerprint = $3;
