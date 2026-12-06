-- +goose Up
-- ============================================================================
-- VitaCore (pavo): Runtime MCP Tool Descriptions & Server Instructions Overrides
-- ============================================================================

CREATE TABLE IF NOT EXISTS mcp_tool_overrides (
    tenant_id          TEXT NOT NULL DEFAULT 'default',
    target_key         TEXT NOT NULL,
    custom_description TEXT NOT NULL,
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, target_key)
);

-- +goose Down
DROP TABLE IF EXISTS mcp_tool_overrides;
