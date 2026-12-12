package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDevConfigsStillLoad(t *testing.T) {
	t.Setenv("TELESCOPE_ENCRYPTION_KEY", "3q2+796tvu/erb7v3q2+796tvu/erb7v3q2+796tvu8=")

	const devDir = "../../../dev"
	if _, err := os.Stat(devDir); err != nil {
		t.Skipf("no dev/ directory in this tree: %v", err)
	}
	paths, err := filepath.Glob(filepath.Join(devDir, "*.yaml"))
	require.NoError(t, err)
	require.NotEmpty(t, paths, "dev/ exists but holds no example configs")

	for _, p := range paths {
		t.Run(filepath.Base(p), func(t *testing.T) {
			cfg, err := Load(p)
			require.NoError(t, err)
			assert.NotEmpty(t, cfg.HTTP.Addr)
		})
	}
}
