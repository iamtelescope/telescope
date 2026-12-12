package integration

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/testutil"
)

func TestUIv1SourceCombined_AuthGate(t *testing.T) {
	s := requireStore(t)
	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)

	for _, path := range []string{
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

func TestUIv1SourceDataAndGraph_ClickHouseUnsupported(t *testing.T) {
	s := requireStore(t)
	username := testutil.UniqueUsername(t)
	_ = testutil.CreateAdminUser(t, s, username, "p@ssword12")
	connID := testutil.CreateConnection(t, s, "clickhouse",
		testutil.UniqueGroupName(t),
		`{"host":"127.0.0.1","port":1,"user":"u","password":"","ssl":false,"verify":true}`)
	_ = testutil.CreateSource(t, s, "clickhouse", "src-combined", &connID)
	testutil.SetSourceConfig(t, s, "src-combined",
		"ts",
		`{"ts":{"display_name":"Timestamp","type":"DateTime64(3)","autocomplete":false,"suggest":false,"jsonstring":false,"group_by":false,"values":[]}}`,
		`{"database":"logs","table":"events"}`)

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	client := newCookieClient(t)
	loginAsUser(t, srv, client, username, "p@ssword12")

	resp, err := postJSON(t, srv, client,
		"/ui/v1/sources/src-combined/data-and-graph",
		map[string]any{
			"columns": "ts",
			"from":    "now-1h",
			"to":      "now",
			"limit":   10,
		})
	require.NoError(t, err)
	body := readAndClose(t, resp)
	env := decodeEnvelope(t, body)
	assert.False(t, env.Result)
	assert.Contains(t, env.Errors[0], "combined data/graph queries",
		"clickhouse rejects combined mode: %s", body)
}

func TestUIv1SourceContextColumnData_ClickHouseUnsupported(t *testing.T) {
	s := requireStore(t)
	username := testutil.UniqueUsername(t)
	_ = testutil.CreateAdminUser(t, s, username, "p@ssword12")
	connID := testutil.CreateConnection(t, s, "clickhouse",
		testutil.UniqueGroupName(t),
		`{"host":"127.0.0.1","port":1,"user":"u","password":"","ssl":false,"verify":true}`)
	_ = testutil.CreateSource(t, s, "clickhouse", "src-ctxcol", &connID)
	testutil.SetSourceConfig(t, s, "src-ctxcol",
		"ts",
		`{"ts":{"display_name":"Timestamp","type":"DateTime64(3)","autocomplete":false,"suggest":false,"jsonstring":false,"group_by":false,"values":[]}}`,
		`{"database":"logs","table":"events"}`)

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	client := newCookieClient(t)
	loginAsUser(t, srv, client, username, "p@ssword12")

	resp, err := postJSON(t, srv, client,
		"/ui/v1/sources/src-ctxcol/context-column-data",
		map[string]any{"column": "container", "params": map[string]any{}})
	require.NoError(t, err)
	body := readAndClose(t, resp)
	env := decodeEnvelope(t, body)
	assert.False(t, env.Result)
	assert.Contains(t, env.Errors[0], "context columns",
		"clickhouse rejects context-column lookups: %s", body)
}

func TestUIv1SourceCombined_SourceNotFound(t *testing.T) {
	s := requireStore(t)
	username := testutil.UniqueUsername(t)
	_ = testutil.CreateLocalUser(t, s, username, "p@ssword12")

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	client := newCookieClient(t)
	loginAsUser(t, srv, client, username, "p@ssword12")

	for _, path := range []string{
		"/ui/v1/sources/ghost/data-and-graph",
		"/ui/v1/sources/ghost/context-column-data",
	} {
		resp, err := postJSON(t, srv, client, path, map[string]any{})
		require.NoError(t, err)
		body := readAndClose(t, resp)
		env := decodeEnvelope(t, body)
		assert.Contains(t, env.Errors, "source not found or you have no permission to read it",
			"%s on missing source surfaces existence-masked error: %s", path, body)
	}
}
