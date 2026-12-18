package config

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoad_PoolDefaults(t *testing.T) {
	cfg, err := Load(writeYAML(t, grpcTestBase))
	require.NoError(t, err)
	want := SourcePoolConfig{MaxOpenConns: 100, MaxIdleConns: 2, IdleTimeout: time.Minute}
	assert.Equal(t, want, cfg.Datasources.ClickHouse.Pool)
	assert.Equal(t, want, cfg.Datasources.StarRocks.Pool)
	assert.Zero(t, cfg.Database.Pool.MaxConns, "0 leaves the size of the Postgres pool to the server")
}

func TestLoad_PoolsAreSetForEachKind(t *testing.T) {
	cfg, err := Load(writeYAML(t, grpcTestBase+`  pool:
    max_conns: 40
datasources:
  clickhouse:
    pool:
      max_open_conns: 30
      max_idle_conns: 5
      idle_timeout: 10m
  starrocks:
    pool:
      max_open_conns: 1
`))
	require.NoError(t, err)
	assert.Equal(t, 40, cfg.Database.Pool.MaxConns)
	assert.Equal(t, SourcePoolConfig{MaxOpenConns: 30, MaxIdleConns: 5, IdleTimeout: 10 * time.Minute}, cfg.Datasources.ClickHouse.Pool)
	assert.Equal(t, SourcePoolConfig{MaxOpenConns: 1, MaxIdleConns: 1, IdleTimeout: time.Minute}, cfg.Datasources.StarRocks.Pool,
		"the default number of idle connections is not more than the open ones")
}

func TestLoad_ClickHouseQueriesAreLoggedOnlyWhenAskedFor(t *testing.T) {
	cfg, err := Load(writeYAML(t, grpcTestBase+`
log:
  level: debug
`))
	require.NoError(t, err)
	assert.False(t, cfg.Datasources.ClickHouse.LogQueries)

	cfg, err = Load(writeYAML(t, grpcTestBase+`
datasources:
  clickhouse:
    log_queries: true
`))
	require.NoError(t, err)
	assert.True(t, cfg.Datasources.ClickHouse.LogQueries)

	_, err = Load(writeYAML(t, grpcTestBase+`
datasources:
  starrocks:
    log_queries: true
`))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "datasources.starrocks.log_queries: unknown key")
}

func TestLoad_PoolValuesAreChecked(t *testing.T) {
	for block, want := range map[string]string{
		"max_open_conns: -1":                         "datasources.clickhouse.pool.max_open_conns must be at least 1",
		"max_idle_conns: -1":                         "datasources.clickhouse.pool.max_idle_conns must be at least 1",
		"max_open_conns: 2\n      max_idle_conns: 3": "must not be more than max_open_conns",
		"idle_timeout: 10ms":                         "datasources.clickhouse.pool.idle_timeout must be at least 1s",
		"max_conns: 5":                               "datasources.clickhouse.pool.max_conns: unknown key",
	} {
		_, err := Load(writeYAML(t, grpcTestBase+`
datasources:
  clickhouse:
    pool:
      `+block+`
`))
		require.Error(t, err, block)
		assert.Contains(t, err.Error(), want, block)
	}

	_, err := Load(writeYAML(t, grpcTestBase+`  pool:
    max_conns: -1
`))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "database.pool.max_conns")
}
