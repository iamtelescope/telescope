-- +goose Up
SET LOCAL lock_timeout = '10s';
ALTER TABLE users ADD COLUMN provider_login TEXT NOT NULL DEFAULT '';
ALTER TABLE k8s_context_state
    ADD COLUMN watch_failures BIGINT      NOT NULL DEFAULT 0,
    ADD COLUMN write_failures BIGINT      NOT NULL DEFAULT 0,
    ADD COLUMN last_event_at  TIMESTAMPTZ NULL;

-- +goose Down
SET LOCAL lock_timeout = '10s';
ALTER TABLE k8s_context_state
    DROP COLUMN watch_failures,
    DROP COLUMN write_failures,
    DROP COLUMN last_event_at;
ALTER TABLE users DROP COLUMN provider_login;
