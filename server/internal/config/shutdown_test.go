package config

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoad_ShutdownDelay(t *testing.T) {
	cfg, err := Load(writeYAML(t, minimalDatabase))
	require.NoError(t, err)
	assert.Zero(t, cfg.HTTP.ShutdownDelay, "no delay unless one is set")

	body := strings.Replace(minimalDatabase, `addr: ":9899"`, "addr: \":9899\"\n  shutdown_delay: 10s", 1)
	cfg, err = Load(writeYAML(t, body))
	require.NoError(t, err)
	assert.Equal(t, 10*time.Second, cfg.HTTP.ShutdownDelay)

	body = strings.Replace(minimalDatabase, `addr: ":9899"`, "addr: \":9899\"\n  shutdown_delay: -1s", 1)
	_, err = Load(writeYAML(t, body))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "http.shutdown_delay must not be negative")
}
