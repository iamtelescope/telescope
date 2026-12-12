---
title: How to setup demo logs with Vector agent & ClickHouse?
description: A ClickHouse table and a Vector config that fill it with generated web server logs, to try Telescope without logs of your own.
---

Although setting up and configuring ClickHouse is beyond the scope of this document, the following configuration can be suggested for demo logs.

## 1. Prepare database & table

```sql
CREATE DATABASE logs;
CREATE TABLE logs.logs
(
    `timestamp` DateTime64(9, 'UTC') CODEC(Delta(8), ZSTD(1)),
    `host` String CODEC(ZSTD(7)),
    `service` String CODEC(ZSTD(7)),
    `message` String CODEC(ZSTD(7)),
    `source_type` String CODEC(ZSTD(7)),
    `level` Enum8('UNKNOWN' = 0, 'FATAL' = 1, 'ERROR' = 2, 'WARN' = 3, 'INFO' = 4, 'DEBUG' = 5, 'TRACE' = 6),
    `rest` String CODEC(ZSTD(7))
)
ENGINE = MergeTree
PARTITION BY toStartOfHour(timestamp)
PRIMARY KEY (service, timestamp)
ORDER BY (service, timestamp)
TTL toDateTime(timestamp) + toIntervalWeek(1)
SETTINGS index_granularity = 1024;
```

## 2. Configure Vector to provide demo logs

Install Vector as its [quickstart](https://vector.dev/docs/setup/quickstart/)
says, and start it with this config. It writes one generated access log line
per second to the table above:

```yaml
api:
  enabled: true
sources:
  access:
    type: demo_logs
    format: json
    interval: 1
transforms:
  prepare_level:
    type: remap
    inputs:
      - access
    source: |
      .service = "web-server"
      .level = "UNKNOWN"
      .rest = parse_json!(.message)
      .message, _ = "[" + .rest.datetime + "] " + .rest.host + " " + .rest.method + " " + .rest.request + " " + .rest.referer
      code = parse_int!(.rest.status)
      if code < 200 {
        .level = "TRACE"
      } else if code >= 200 && code < 300 {
        .level = "DEBUG"
      } else if code >= 300 && code < 400 {
        .level = "INFO"
      } else if code >= 400  && code < 500 {
        .level = "WARN"
      } else {
        .level = "ERROR"
      }
      .rest.status = code
  prepare_timestamp:
    type: remap
    inputs:
      - prepare_level
    source: |
      .timestamp = format_timestamp!(.timestamp, "%s%f")

sinks:
  clickhouse:
    type: clickhouse
    endpoint: http://localhost:8123
    database: logs
    table: logs
    auth:
      strategy: basic
      user: default
      password: ''
    inputs:
      - prepare_timestamp
    encoding:
      timestamp_format: rfc3339
```
