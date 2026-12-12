-- Schema for the local log-generation stack. Deliberately the same OTel shape
-- the e2e suite provisions (e2e/tasks/prepare_clickhouse_source), so a source
-- configured against this dev table behaves like one against a real collector.
--
-- Runs once, on first start of an empty data volume. `make dev-logs-reset`
-- drops the volume and replays it.

CREATE DATABASE IF NOT EXISTS logs;

CREATE TABLE IF NOT EXISTS logs.otel_logs
(
    Timestamp DateTime64(9) CODEC(Delta(8), ZSTD(1)),
    TimestampTime DateTime DEFAULT toDateTime(Timestamp),
    TraceId String CODEC(ZSTD(1)),
    SpanId String CODEC(ZSTD(1)),
    TraceFlags UInt8,
    SeverityText LowCardinality(String) CODEC(ZSTD(1)),
    SeverityNumber UInt8,
    ServiceName LowCardinality(String) CODEC(ZSTD(1)),
    Body String CODEC(ZSTD(1)),
    ResourceSchemaUrl LowCardinality(String) CODEC(ZSTD(1)),
    ResourceAttributes Map(LowCardinality(String), String) CODEC(ZSTD(1)),
    ScopeSchemaUrl LowCardinality(String) CODEC(ZSTD(1)),
    ScopeName String CODEC(ZSTD(1)),
    ScopeVersion LowCardinality(String) CODEC(ZSTD(1)),
    ScopeAttributes Map(LowCardinality(String), String) CODEC(ZSTD(1)),
    LogAttributes Map(LowCardinality(String), String) CODEC(ZSTD(1)),
    INDEX idx_log_attr_key mapKeys(LogAttributes) TYPE bloom_filter(0.01) GRANULARITY 1,
    INDEX idx_log_attr_value mapValues(LogAttributes) TYPE bloom_filter(0.01) GRANULARITY 1,
    INDEX idx_body Body TYPE tokenbf_v1(32768, 3, 0) GRANULARITY 1
)
ENGINE = MergeTree
PARTITION BY toStartOfHour(Timestamp)
PRIMARY KEY (ServiceName, Timestamp)
ORDER BY (ServiceName, Timestamp)
-- Short TTL: this is a scratch table fed continuously, and nobody wants a dev
-- volume growing without bound.
TTL toDateTime(Timestamp) + toIntervalDay(1)
SETTINGS index_granularity = 8192;

-- Telescope connects as this user. Read-only, so a misconfigured source cannot
-- damage the table Vector is writing to.
CREATE USER IF NOT EXISTS telescope IDENTIFIED WITH plaintext_password BY 'telescope';
GRANT SELECT ON logs.* TO telescope;
GRANT SHOW TABLES ON logs.* TO telescope;
