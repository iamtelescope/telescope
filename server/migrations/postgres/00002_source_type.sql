-- +goose Up
ALTER TABLE sources
    ADD COLUMN type TEXT NOT NULL DEFAULT 'logs',
    ADD CONSTRAINT sources_type_check CHECK (type IN ('logs', 'generic'));

-- +goose Down
ALTER TABLE sources
    DROP CONSTRAINT sources_type_check,
    DROP COLUMN type;
