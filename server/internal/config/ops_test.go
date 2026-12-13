package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoad_OpsIsOffByDefault(t *testing.T) {
	cfg, err := Load(writeYAML(t, minimalDatabase))
	require.NoError(t, err)
	assert.Empty(t, cfg.Ops.Addr)
}

func TestLoad_OpsAddr(t *testing.T) {
	cfg, err := Load(writeYAML(t, minimalDatabase+"ops:\n  addr: \":9901\"\n"))
	require.NoError(t, err)
	assert.Equal(t, ":9901", cfg.Ops.Addr)
}

func TestLoad_OpsAddrMustNotShareAPort(t *testing.T) {
	_, err := Load(writeYAML(t, minimalDatabase+"ops:\n  addr: \":9899\"\n"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), `ops.addr ":9899" is the same as http.addr`)

	_, err = Load(writeYAML(t, minimalDatabase+"grpc:\n  addr: \":9900\"\nops:\n  addr: \":9900\"\n"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), `ops.addr ":9900" is the same as grpc.addr`)
}
