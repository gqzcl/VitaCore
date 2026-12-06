-- +goose Up
CREATE TABLE IF NOT EXISTS runtime_settings (
    tenant_id     TEXT        NOT NULL,
    setting_key   TEXT        NOT NULL,
    setting_value TEXT        NOT NULL,
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, setting_key)
);

-- +goose Down
DROP TABLE IF EXISTS runtime_settings;
