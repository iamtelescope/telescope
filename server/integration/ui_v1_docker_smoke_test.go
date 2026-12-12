package integration

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/testutil"
)

const validDockerConnData = `{"address":"unix:///var/run/docker.sock"}`

func TestUIv1Docker_AuthGate(t *testing.T) {
	s := requireStore(t)
	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)

	for _, path := range []string{
		"/ui/v1/sources/foo/data",
		"/ui/v1/sources/foo/graph-data",
		"/ui/v1/sources/foo/data-and-graph",
		"/ui/v1/sources/foo/context-column-data",
	} {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+path,
			strings.NewReader(`{}`))
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		body := readAndClose(t, resp)
		assert.Equal(t, http.StatusForbidden, resp.StatusCode,
			"cookieless POST to %s must 403: %s", path, body)
	}
}

func TestUIv1Docker_FactoryRegistered(t *testing.T) {
	s := requireStore(t)
	username := testutil.UniqueUsername(t)
	_ = testutil.CreateAdminUser(t, s, username, "p@ssword12")

	connID := testutil.CreateConnection(t, s, "docker",
		testutil.UniqueGroupName(t),

		`{"address":"unix:///nonexistent.sock"}`)
	_ = testutil.CreateSource(t, s, "docker", "src-docker", &connID)

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	client := newCookieClient(t)
	loginAsUser(t, srv, client, username, "p@ssword12")

	resp, err := client.Get(srv.URL + "/ui/v1/sources/src-docker/context-columns-data")
	require.NoError(t, err)
	body := readAndClose(t, resp)
	env := decodeEnvelope(t, body)
	assert.False(t, env.Result,
		"unreachable daemon surfaces as failure: %s", body)
	require.NotEmpty(t, env.Errors)
	assert.NotContains(t, env.Errors[0], "Unsupported source kind",
		"docker fetcher must be registered with the factory: %s", body)
}

func TestUIv1Docker_GetContextColumnData_InvalidColumn(t *testing.T) {
	s := requireStore(t)
	username := testutil.UniqueUsername(t)
	_ = testutil.CreateAdminUser(t, s, username, "p@ssword12")
	connID := testutil.CreateConnection(t, s, "docker",
		testutil.UniqueGroupName(t), validDockerConnData)
	_ = testutil.CreateSource(t, s, "docker", "src-docker-invalid", &connID)

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	client := newCookieClient(t)
	loginAsUser(t, srv, client, username, "p@ssword12")

	resp, err := postJSON(t, srv, client,
		"/ui/v1/sources/src-docker-invalid/context-column-data",
		map[string]any{"column": "not_a_real_column"})
	require.NoError(t, err)
	body := readAndClose(t, resp)
	env := decodeEnvelope(t, body)
	assert.Contains(t, env.Errors[0], "Invalid column",
		"unknown context column returns 'Invalid column': %s", body)
}
