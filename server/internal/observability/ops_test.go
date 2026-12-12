package observability

import (
	"context"
	"io"
	"net"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestListenOps_NothingWithoutAnAddress(t *testing.T) {
	ops, err := ListenOps("")
	require.NoError(t, err)
	assert.Nil(t, ops)
	assert.NoError(t, ops.Shutdown(context.Background()), "a missing ops server shuts down as a no-op")
}

func TestListenOps_ServesMetricsAndNothingElse(t *testing.T) {
	ops, err := ListenOps("127.0.0.1:0")
	require.NoError(t, err)
	go func() { _ = ops.Serve() }()
	t.Cleanup(func() { _ = ops.Shutdown(context.Background()) })

	resp, err := http.Get("http://" + ops.Addr() + "/metrics")
	require.NoError(t, err)
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, string(body), "telescope_build_info")
	assert.Contains(t, string(body), "go_goroutines")

	for _, path := range []string{"/healthz", "/readyz", "/"} {
		resp, err := http.Get("http://" + ops.Addr() + path)
		require.NoError(t, err)
		_ = resp.Body.Close()
		assert.Equal(t, http.StatusNotFound, resp.StatusCode, path)
	}
}

func TestListenOps_ABusyPortFailsAtOnce(t *testing.T) {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer lis.Close()
	_, err = ListenOps(lis.Addr().String())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "ops.addr")
}
