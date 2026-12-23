-- +goose Up
SET LOCAL lock_timeout = '10s';
ALTER TABLE global_role_bindings ADD COLUMN uid UUID NOT NULL DEFAULT gen_random_uuid() CONSTRAINT global_role_bindings_uid_key UNIQUE;
ALTER TABLE connection_role_bindings ADD COLUMN uid UUID NOT NULL DEFAULT gen_random_uuid() CONSTRAINT connection_role_bindings_uid_key UNIQUE;
ALTER TABLE source_role_bindings ADD COLUMN uid UUID NOT NULL DEFAULT gen_random_uuid() CONSTRAINT source_role_bindings_uid_key UNIQUE;
ALTER TABLE service_account_role_bindings ADD COLUMN uid UUID NOT NULL DEFAULT gen_random_uuid() CONSTRAINT service_account_role_bindings_uid_key UNIQUE;
ALTER TABLE user_groups ADD COLUMN uid UUID NOT NULL DEFAULT gen_random_uuid() CONSTRAINT user_groups_uid_key UNIQUE;

-- +goose Down
SET LOCAL lock_timeout = '10s';
ALTER TABLE user_groups DROP COLUMN uid;
ALTER TABLE service_account_role_bindings DROP COLUMN uid;
ALTER TABLE source_role_bindings DROP COLUMN uid;
ALTER TABLE connection_role_bindings DROP COLUMN uid;
ALTER TABLE global_role_bindings DROP COLUMN uid;
