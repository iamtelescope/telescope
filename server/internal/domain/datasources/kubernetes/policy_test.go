package kubernetes

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/domain/datasources/kubeconfig"
)

func withKubeconfigPolicy(t *testing.T, p kubeconfig.Policy) {
	t.Helper()
	before := kubeconfig.CurrentPolicy()
	kubeconfig.SetPolicy(p)
	t.Cleanup(func() { kubeconfig.SetPolicy(before) })
}

func TestNewConfigFromConn_FollowsThePolicy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config")
	require.NoError(t, os.WriteFile(path, []byte(sampleKubeconfig), 0o600))

	withKubeconfigPolicy(t, kubeconfig.Policy{Enabled: true, AllowedPaths: []string{path}})
	cfg, err := newConfigFromConn(connData{KubeconfigPath: path})
	require.NoError(t, err)
	assert.Len(t, cfg.listContexts(), 2)
	_, err = newConfigFromConn(connData{Kubeconfig: sampleKubeconfig})
	require.NoError(t, err)

	withKubeconfigPolicy(t, kubeconfig.Policy{Enabled: false, AllowedPaths: []string{path}})
	_, err = newConfigFromConn(connData{KubeconfigPath: path})
	assert.ErrorIs(t, err, kubeconfig.ErrDisabled)
	_, err = newConfigFromConn(connData{Kubeconfig: sampleKubeconfig})
	assert.ErrorIs(t, err, kubeconfig.ErrDisabled, "the switch closes pasted content too")

	_, err = newConfigFromConn(connData{AuthMode: authCredentials, Server: "https://k8s.example.com", Token: "t"})
	assert.NoError(t, err, "the switch is about kubeconfig only")
}
