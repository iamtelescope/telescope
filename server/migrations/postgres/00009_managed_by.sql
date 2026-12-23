-- +goose Up
SET LOCAL lock_timeout = '10s';
UPDATE connections SET data = data - 'kubeconfig_hash' WHERE data ? 'kubeconfig_hash';
ALTER TABLE connections ADD COLUMN managed_by TEXT NOT NULL DEFAULT '' CONSTRAINT connections_managed_by_len CHECK (char_length(managed_by) <= 128);
ALTER TABLE sources ADD COLUMN managed_by TEXT NOT NULL DEFAULT '' CONSTRAINT sources_managed_by_len CHECK (char_length(managed_by) <= 128);
ALTER TABLE roles ADD COLUMN managed_by TEXT NOT NULL DEFAULT '' CONSTRAINT roles_managed_by_len CHECK (char_length(managed_by) <= 128);
ALTER TABLE groups ADD COLUMN managed_by TEXT NOT NULL DEFAULT '' CONSTRAINT groups_managed_by_len CHECK (char_length(managed_by) <= 128);
ALTER TABLE users ADD COLUMN managed_by TEXT NOT NULL DEFAULT '' CONSTRAINT users_managed_by_len CHECK (char_length(managed_by) <= 128);
ALTER TABLE saved_views ADD COLUMN managed_by TEXT NOT NULL DEFAULT '' CONSTRAINT saved_views_managed_by_len CHECK (char_length(managed_by) <= 128);
ALTER TABLE guardrails ADD COLUMN managed_by TEXT NOT NULL DEFAULT '' CONSTRAINT guardrails_managed_by_len CHECK (char_length(managed_by) <= 128);
ALTER TABLE guardrail_overrides ADD COLUMN managed_by TEXT NOT NULL DEFAULT '' CONSTRAINT guardrail_overrides_managed_by_len CHECK (char_length(managed_by) <= 128);
ALTER TABLE system_guardrails ADD COLUMN managed_by TEXT NOT NULL DEFAULT '' CONSTRAINT system_guardrails_managed_by_len CHECK (char_length(managed_by) <= 128);
ALTER TABLE system_guardrail_overrides ADD COLUMN managed_by TEXT NOT NULL DEFAULT '' CONSTRAINT system_guardrail_overrides_managed_by_len CHECK (char_length(managed_by) <= 128);
ALTER TABLE system_settings ADD COLUMN managed_by TEXT NOT NULL DEFAULT '' CONSTRAINT system_settings_managed_by_len CHECK (char_length(managed_by) <= 128);
ALTER TABLE global_role_bindings ADD COLUMN managed_by TEXT NOT NULL DEFAULT '' CONSTRAINT global_role_bindings_managed_by_len CHECK (char_length(managed_by) <= 128);
ALTER TABLE connection_role_bindings ADD COLUMN managed_by TEXT NOT NULL DEFAULT '' CONSTRAINT connection_role_bindings_managed_by_len CHECK (char_length(managed_by) <= 128);
ALTER TABLE source_role_bindings ADD COLUMN managed_by TEXT NOT NULL DEFAULT '' CONSTRAINT source_role_bindings_managed_by_len CHECK (char_length(managed_by) <= 128);
ALTER TABLE service_account_role_bindings ADD COLUMN managed_by TEXT NOT NULL DEFAULT '' CONSTRAINT service_account_role_bindings_managed_by_len CHECK (char_length(managed_by) <= 128);

-- +goose Down
SET LOCAL lock_timeout = '10s';
ALTER TABLE service_account_role_bindings DROP COLUMN managed_by;
ALTER TABLE source_role_bindings DROP COLUMN managed_by;
ALTER TABLE connection_role_bindings DROP COLUMN managed_by;
ALTER TABLE global_role_bindings DROP COLUMN managed_by;
ALTER TABLE system_settings DROP COLUMN managed_by;
ALTER TABLE system_guardrail_overrides DROP COLUMN managed_by;
ALTER TABLE system_guardrails DROP COLUMN managed_by;
ALTER TABLE guardrail_overrides DROP COLUMN managed_by;
ALTER TABLE guardrails DROP COLUMN managed_by;
ALTER TABLE saved_views DROP COLUMN managed_by;
ALTER TABLE users DROP COLUMN managed_by;
ALTER TABLE groups DROP COLUMN managed_by;
ALTER TABLE roles DROP COLUMN managed_by;
ALTER TABLE sources DROP COLUMN managed_by;
ALTER TABLE connections DROP COLUMN managed_by;
