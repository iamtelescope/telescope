-- +goose Up
-- A scoped OAuth grant whose chosen sources were all deleted has no source
-- scope left. Such a grant is now revoked together with its last source; this
-- revokes the ones left from before.
DELETE FROM api_tokens t
WHERE t.origin = 'oauth' AND t.mode = 'scoped'
    AND NOT EXISTS (
        SELECT 1 FROM api_token_scopes sc
        WHERE sc.token_id = t.id AND sc.kind = 'source'
    );

-- +goose Down
SELECT 1;
