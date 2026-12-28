-- +goose Up
SET LOCAL lock_timeout = '10s';
ALTER TABLE k8s_container
    ADD COLUMN state                TEXT        NOT NULL DEFAULT '',
    ADD COLUMN finished_at          TIMESTAMPTZ NULL,
    ADD COLUMN previous_finished_at TIMESTAMPTZ NULL;

-- +goose Down
SET LOCAL lock_timeout = '10s';
ALTER TABLE k8s_container
    DROP COLUMN state,
    DROP COLUMN finished_at,
    DROP COLUMN previous_finished_at;
