package incluster

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func fakePod(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(d, "token"), []byte("t"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(d, "ca.crt"), []byte("CA"), 0o600))
	t.Cleanup(SetServiceAccountDir(d))
	t.Setenv("KUBERNETES_SERVICE_HOST", "10.0.0.1")
	t.Setenv("KUBERNETES_SERVICE_PORT", "443")
	return d
}

func TestDetect_InAPod(t *testing.T) {
	d := fakePod(t)
	pod, err := Detect()
	require.NoError(t, err)
	assert.Equal(t, Pod{Host: "https://10.0.0.1:443", CAFile: filepath.Join(d, "ca.crt"), TokenFile: filepath.Join(d, "token")}, pod)
	assert.True(t, Available())
}

func TestDetect_IPv6Host(t *testing.T) {
	fakePod(t)
	t.Setenv("KUBERNETES_SERVICE_HOST", "fd00::1")
	pod, err := Detect()
	require.NoError(t, err)
	assert.Equal(t, "https://[fd00::1]:443", pod.Host)
}

func TestDetect_OutsideAPod(t *testing.T) {
	d := fakePod(t)
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	_, err := Detect()
	assert.ErrorIs(t, err, ErrUnavailable)
	assert.False(t, Available())

	t.Setenv("KUBERNETES_SERVICE_HOST", "10.0.0.1")
	require.NoError(t, os.Remove(filepath.Join(d, "token")))
	_, err = Detect()
	assert.ErrorIs(t, err, ErrUnavailable, "no token is mounted")
	assert.Contains(t, err.Error(), "token cannot be read")
}

func TestDetect_NeedsTheCA(t *testing.T) {
	d := fakePod(t)
	require.NoError(t, os.Remove(filepath.Join(d, "ca.crt")))
	_, err := Detect()
	assert.ErrorIs(t, err, ErrUnavailable)
}
