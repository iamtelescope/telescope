-- +goose Up
-- Limits on live log streams (tails). NULL means no limit. A stream lease is
-- a guardrail_leases row with operation 'tail': it does not count toward
-- max_concurrent, and query leases do not count toward these.
ALTER TABLE guardrails
    ADD COLUMN max_streams                 INTEGER NULL,
    ADD COLUMN max_streams_per_user        INTEGER NULL,
    ADD COLUMN max_stream_bytes_per_minute INTEGER NULL,
    ADD COLUMN max_stream_targets          INTEGER NULL,
    ADD CONSTRAINT guardrails_streams_chk CHECK (
        coalesce(max_streams, 1) > 0 AND
        coalesce(max_streams_per_user, 1) > 0 AND
        coalesce(max_stream_bytes_per_minute, 1) > 0 AND
        coalesce(max_stream_targets, 1) > 0);

UPDATE guardrails
   SET max_streams_per_user = 3, max_stream_targets = 50
 WHERE source_id IS NOT NULL;

-- As the other per-user values: NULL = as on the entity, 0 = no limit.
ALTER TABLE guardrail_overrides
    ADD COLUMN max_streams_per_user        INTEGER NULL,
    ADD COLUMN max_stream_bytes_per_minute INTEGER NULL,
    ADD COLUMN max_stream_targets          INTEGER NULL,
    ADD CONSTRAINT guardrail_overrides_streams_chk CHECK (
        coalesce(max_streams_per_user, 0) >= 0 AND
        coalesce(max_stream_bytes_per_minute, 0) >= 0 AND
        coalesce(max_stream_targets, 0) >= 0);

-- +goose Down
DELETE FROM guardrail_leases WHERE operation = 'tail';

ALTER TABLE guardrail_overrides
    DROP CONSTRAINT guardrail_overrides_streams_chk,
    DROP COLUMN max_streams_per_user,
    DROP COLUMN max_stream_bytes_per_minute,
    DROP COLUMN max_stream_targets;

ALTER TABLE guardrails
    DROP CONSTRAINT guardrails_streams_chk,
    DROP COLUMN max_streams,
    DROP COLUMN max_streams_per_user,
    DROP COLUMN max_stream_bytes_per_minute,
    DROP COLUMN max_stream_targets;
