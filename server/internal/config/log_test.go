package config

import (
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const minimalDatabase = `
http:
  addr: ":9899"
database:
  host: localhost
  port: 5432
  user: u
  name: n
  sslmode: disable
`

func TestLoad_LogDefaultsToInfoJSON(t *testing.T) {
	cfg, err := Load(writeYAML(t, minimalDatabase))
	require.NoError(t, err)
	assert.Equal(t, "info", cfg.Log.Level)
	assert.Equal(t, LogFormatJSON, cfg.Log.Format)
	assert.Equal(t, slog.LevelInfo, cfg.Log.SlogLevel())
}

func TestLoad_LogLevelAndFormat(t *testing.T) {
	cfg, err := Load(writeYAML(t, minimalDatabase+"log:\n  level: debug\n  format: text\n"))
	require.NoError(t, err)
	assert.Equal(t, slog.LevelDebug, cfg.Log.SlogLevel())
	assert.Equal(t, LogFormatText, cfg.Log.Format)
}

func TestLoad_LogRejectsUnknownValues(t *testing.T) {
	for _, tc := range []struct{ body, want string }{
		{"log:\n  level: trace\n", "log.level must be one of debug, info, warn, error"},
		{"log:\n  level: INFO+2\n", "log.level must be one of"},
		{"log:\n  format: logfmt\n", `log.format must be "json" or "text"`},
	} {
		_, err := Load(writeYAML(t, minimalDatabase+tc.body))
		require.Error(t, err, tc.body)
		assert.Contains(t, err.Error(), tc.want)
	}
}
