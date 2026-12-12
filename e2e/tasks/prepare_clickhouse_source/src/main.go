package main

import (
	"context"
	"fmt"

	"github.com/iamtelescope/axon/sdk"

	"github.com/iamtelescope/telescope-e2e/internal/ch"
	prepareclickhousesourcepb "github.com/iamtelescope/telescope-e2e/tasks/prepare_clickhouse_source"
)

type prepareClickHouseSource struct{}

func (prepareClickHouseSource) Execute(ctx context.Context, in *prepareclickhousesourcepb.Input) (*prepareclickhousesourcepb.Output, error) {
	database := in.GetDatabase()
	if database == "" {
		database = "logs"
	}
	table := in.GetTable()
	if table == "" {
		table = "otel_logs"
	}
	readUsername := in.GetReadUsername()
	if readUsername == "" {
		readUsername = "telescope_read"
	}
	readPassword := in.GetReadPassword()
	if readPassword == "" {
		readPassword = "telescope_read"
	}
	writeUsername := in.GetWriteUsername()
	if writeUsername == "" {
		writeUsername = "telescope_write"
	}
	writePassword := in.GetWritePassword()
	if writePassword == "" {
		writePassword = "telescope_write"
	}

	if in.GetClickhouse().GetHost() == "" {
		return nil, fmt.Errorf("host input missing")
	}

	log := sdk.Logger()
	log.Info("provisioning clickhouse source",
		"host", in.GetClickhouse().GetHost(), "database", database, "table", table,
		"readUser", readUsername, "writeUser", writeUsername)

	queries := []string{
		fmt.Sprintf("CREATE DATABASE IF NOT EXISTS %s", database),
		fmt.Sprintf(otelLogsTableDDL, database, table),
		fmt.Sprintf("CREATE USER IF NOT EXISTS '%s' IDENTIFIED BY '%s'", readUsername, readPassword),
		fmt.Sprintf("CREATE USER IF NOT EXISTS '%s' IDENTIFIED BY '%s'", writeUsername, writePassword),
		fmt.Sprintf("GRANT SELECT ON %s.* TO '%s'", database, readUsername),
		fmt.Sprintf("GRANT SELECT ON system.query_log TO '%s'", readUsername),
		fmt.Sprintf("GRANT SELECT ON system.text_log TO '%s'", readUsername),
		fmt.Sprintf("GRANT INSERT, CREATE TABLE ON %s.* TO '%s'", database, writeUsername),
	}

	for i, q := range queries {
		log.Debug("executing query", "n", i+1, "of", len(queries), "sql", q)
		if _, err := ch.Exec(ctx, in.GetClickhouse().GetHost(), int(in.GetClickhouse().GetHttpPort()), "default", "", q); err != nil {
			return nil, fmt.Errorf("query %d failed: %w", i+1, err)
		}
	}
	log.Info("clickhouse source provisioned", "queries", len(queries), "database", database, "table", table)

	return &prepareclickhousesourcepb.Output{
		Database:      database,
		Table:         table,
		ReadUsername:  readUsername,
		ReadPassword:  readPassword,
		WriteUsername: writeUsername,
		WritePassword: writePassword,
	}, nil
}

const otelLogsTableDDL = `CREATE TABLE %s.%s
(
    Timestamp DateTime64(9) CODEC(Delta(8), ZSTD(1)),
    TimestampTime DateTime DEFAULT toDateTime(Timestamp),
    TraceId String CODEC(ZSTD(1)),
    SpanId String CODEC(ZSTD(1)),
    TraceFlags UInt8,
    SeverityText LowCardinality(String) CODEC(ZSTD(1)),
    SeverityNumber UInt8,
    ServiceName LowCardinality(String) CODEC(ZSTD(1)),
    Body String COMMENT 'The log line, as the service wrote it' CODEC(ZSTD(1)),
    ResourceSchemaUrl LowCardinality(String) CODEC(ZSTD(1)),
    ResourceAttributes Map(LowCardinality(String), String) CODEC(ZSTD(1)),
    ScopeSchemaUrl LowCardinality(String) CODEC(ZSTD(1)),
    ScopeName String CODEC(ZSTD(1)),
    ScopeVersion LowCardinality(String) CODEC(ZSTD(1)),
    ScopeAttributes Map(LowCardinality(String), String) CODEC(ZSTD(1)),
    LogAttributes Map(LowCardinality(String), String) CODEC(ZSTD(1)),
    INDEX idx_res_attr_key mapKeys(ResourceAttributes) TYPE bloom_filter(0.01) GRANULARITY 1,
    INDEX idx_res_attr_value mapValues(ResourceAttributes) TYPE bloom_filter(0.01) GRANULARITY 1,
    INDEX idx_scope_attr_key mapKeys(ScopeAttributes) TYPE bloom_filter(0.01) GRANULARITY 1,
    INDEX idx_scope_attr_value mapValues(ScopeAttributes) TYPE bloom_filter(0.01) GRANULARITY 1,
    INDEX idx_log_attr_key mapKeys(LogAttributes) TYPE bloom_filter(0.01) GRANULARITY 1,
    INDEX idx_log_attr_value mapValues(LogAttributes) TYPE bloom_filter(0.01) GRANULARITY 1,
    INDEX idx_body Body TYPE tokenbf_v1(32768, 3, 0) GRANULARITY 1
)
ENGINE = MergeTree
PARTITION BY toStartOfHour(Timestamp)
PRIMARY KEY (ServiceName, Timestamp)
ORDER BY (ServiceName, Timestamp)
SETTINGS index_granularity = 8192`

/*
No TTL, unlike the table this schema was copied from.

The container lives for one run and is destroyed by cleanup, so a week-long
retention policy can only ever delete fixture rows that were meant to be there.
It would do exactly that to the golden dump, whose timestamps are fixed and
already in the past.
*/

func main() {
	sdk.RunProto[*prepareclickhousesourcepb.Input, *prepareclickhousesourcepb.Output](prepareClickHouseSource{})
}
