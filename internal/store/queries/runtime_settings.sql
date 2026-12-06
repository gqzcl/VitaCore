-- name: GetRuntimeSetting :one
SELECT setting_key, setting_value, updated_at
FROM runtime_settings
WHERE tenant_id = $1
  AND setting_key = $2;

-- name: UpsertRuntimeSetting :one
INSERT INTO runtime_settings (
    tenant_id, setting_key, setting_value
) VALUES (
    $1, $2, $3
)
ON CONFLICT (tenant_id, setting_key) DO UPDATE SET
    setting_value = EXCLUDED.setting_value,
    updated_at    = now()
RETURNING setting_key, setting_value, updated_at;

-- name: DeleteRuntimeSetting :exec
DELETE FROM runtime_settings
WHERE tenant_id = $1
  AND setting_key = $2;
