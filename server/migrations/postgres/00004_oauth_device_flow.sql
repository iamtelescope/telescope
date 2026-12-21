-- +goose Up
CREATE TABLE oauth_device_requests (
    id              BIGINT      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    uid             TEXT        NOT NULL CONSTRAINT oauth_device_requests_uid_key UNIQUE,
    device_hash     TEXT        NOT NULL CONSTRAINT oauth_device_requests_device_hash_key UNIQUE,
    user_code_hash  TEXT        NOT NULL CONSTRAINT oauth_device_requests_user_code_hash_key UNIQUE,
    client_id       TEXT        NOT NULL,
    client_name     TEXT        NOT NULL,
    resource        TEXT        NOT NULL,
    name_hint       TEXT        NULL,
    client_addr     TEXT        NOT NULL,
    created_at      TIMESTAMPTZ NOT NULL,
    expires_at      TIMESTAMPTZ NOT NULL,
    poll_interval   INTEGER     NOT NULL,
    polled_at       TIMESTAMPTZ NULL,
    user_id         BIGINT      NULL REFERENCES users(id) ON DELETE CASCADE,
    decided_at      TIMESTAMPTZ NULL,
    approved        BOOLEAN     NULL,
    scopes          JSONB       NULL,
    access_until    TIMESTAMPTZ NULL,
    grant_set       TEXT        NULL,
    connection_name TEXT        NULL,
    consumed_at     TIMESTAMPTZ NULL,
    token_id        BIGINT      NULL REFERENCES api_tokens(id) ON DELETE SET NULL,
    CONSTRAINT oauth_device_requests_decision CHECK (
        (decided_at IS NULL AND approved IS NULL) OR
        (decided_at IS NOT NULL AND approved IS NOT NULL AND user_id IS NOT NULL)
    )
);

CREATE INDEX oauth_device_requests_created_at_idx ON oauth_device_requests (created_at);
CREATE INDEX oauth_device_requests_user_id_idx ON oauth_device_requests (user_id);
CREATE INDEX oauth_device_requests_token_id_idx ON oauth_device_requests (token_id);

ALTER TABLE api_tokens
    ADD COLUMN max_expires_at TIMESTAMPTZ NULL,
    ADD CONSTRAINT api_tokens_max_expires_at CHECK (
        max_expires_at IS NULL OR (origin = 'oauth' AND expires_at IS NOT NULL AND expires_at <= max_expires_at)
    );

-- +goose Down
DELETE FROM api_tokens WHERE max_expires_at IS NOT NULL;

ALTER TABLE api_tokens
    DROP CONSTRAINT api_tokens_max_expires_at,
    DROP COLUMN max_expires_at;

DROP TABLE oauth_device_requests;
