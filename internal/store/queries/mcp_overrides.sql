-- name: ListMCPToolOverrides :many
SELECT target_key, custom_description, updated_at
FROM mcp_tool_overrides
WHERE tenant_id = $1
ORDER BY target_key;

-- name: UpsertMCPToolOverride :one
INSERT INTO mcp_tool_overrides (
    tenant_id, target_key, custom_description
) VALUES (
    $1, $2, $3
)
ON CONFLICT (tenant_id, target_key) DO UPDATE SET
    custom_description = EXCLUDED.custom_description,
    updated_at         = now()
RETURNING target_key, custom_description, updated_at;

-- name: DeleteMCPToolOverride :exec
DELETE FROM mcp_tool_overrides
WHERE tenant_id = $1
  AND target_key = $2;
