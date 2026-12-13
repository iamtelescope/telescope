package integration

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/observability"
	pgstore "github.com/iamtelescope/telescope/internal/store/postgres"
	"github.com/iamtelescope/telescope/internal/testutil"
	"github.com/iamtelescope/telescope/internal/version"
)

func get(t *testing.T, client *http.Client, url string) (int, string) {
	t.Helper()
	resp, err := client.Get(url)
	require.NoError(t, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, string(body)
}

func TestMetrics_NotOnTheMainPort(t *testing.T) {
	s := requireStore(t)
	ts, client := testutil.NewServer(t, testutil.NewRouter(t, s))
	_, body := get(t, client, ts.URL+"/metrics")
	assert.NotContains(t, body, "go_goroutines", "the main port no longer serves metrics")
	assert.NotContains(t, body, "telescope_build_info")
}

func TestMetrics_OnTheOpsAddress(t *testing.T) {
	s := requireStore(t)
	observability.ExportPoolMetrics(s.(*pgstore.Store).Pool())
	ts, client := testutil.NewServer(t, testutil.NewRouter(t, s))
	code, _ := get(t, client, ts.URL+"/healthz")
	require.Equal(t, http.StatusOK, code)

	ops, err := observability.ListenOps("127.0.0.1:0")
	require.NoError(t, err)
	go func() { _ = ops.Serve() }()
	t.Cleanup(func() { _ = ops.Shutdown(context.Background()) })

	code, body := get(t, http.DefaultClient, "http://"+ops.Addr()+"/metrics")
	require.Equal(t, http.StatusOK, code)
	for _, needle := range []string{
		"go_goroutines",
		"go_gc_duration_seconds",
		"process_cpu_seconds_total",
		"process_start_time_seconds",
		"telescope_db_pool_max_connections",
		"telescope_db_pool_acquires_total",
		`telescope_http_requests_total{code="200",method="GET",route="/healthz"}`,
		`telescope_http_request_duration_seconds_bucket{method="GET",route="/healthz"`,
	} {
		assert.Contains(t, body, needle)
	}
	if runtime.GOOS == "linux" {
		assert.Contains(t, body, "process_resident_memory_bytes",
			"process memory metrics must be exposed on the platform we ship")
	}
	assert.Contains(t, body,
		fmt.Sprintf(`telescope_build_info{commit="%s",version="%s"} 1`, version.Commit, version.Version),
		"the build must be identifiable from monitoring alone, without shelling into the container")
}
