-- +goose Up
ALTER TABLE api_tokens
    DROP CONSTRAINT api_tokens_grant_set_check,
    ADD CONSTRAINT api_tokens_grant_set_check CHECK (grant_set IN ('explore', 'manage', 'full')),
    ADD COLUMN pair_used_at TIMESTAMPTZ NULL,
    DROP CONSTRAINT api_tokens_origin_fields,
    ADD CONSTRAINT api_tokens_origin_fields CHECK (
        (origin = 'key' AND client_id IS NULL AND resource IS NULL AND refresh_hash IS NULL
            AND access_expires_at IS NULL AND refresh_expires_at IS NULL AND refreshed_at IS NULL
            AND grant_set IS NULL AND pair_used_at IS NULL) OR
        (origin = 'oauth' AND client_id IS NOT NULL AND resource IS NOT NULL
            AND refresh_hash IS NOT NULL AND access_expires_at IS NOT NULL
            AND refresh_expires_at IS NOT NULL AND refreshed_at IS NOT NULL
            AND grant_set IS NOT NULL
            AND (mode = 'full') = (grant_set = 'full'))
    );

-- +goose Down
DELETE FROM api_tokens WHERE origin = 'oauth' AND mode = 'full';

ALTER TABLE api_tokens
    DROP CONSTRAINT api_tokens_origin_fields,
    DROP COLUMN pair_used_at,
    DROP CONSTRAINT api_tokens_grant_set_check,
    ADD CONSTRAINT api_tokens_grant_set_check CHECK (grant_set IN ('explore', 'manage')),
    ADD CONSTRAINT api_tokens_origin_fields CHECK (
        (origin = 'key' AND client_id IS NULL AND resource IS NULL AND refresh_hash IS NULL
            AND access_expires_at IS NULL AND refresh_expires_at IS NULL AND refreshed_at IS NULL
            AND grant_set IS NULL) OR
        (origin = 'oauth' AND mode = 'scoped' AND client_id IS NOT NULL AND resource IS NOT NULL
            AND refresh_hash IS NOT NULL AND access_expires_at IS NOT NULL
            AND refresh_expires_at IS NOT NULL AND refreshed_at IS NOT NULL
            AND grant_set IS NOT NULL)
    );
