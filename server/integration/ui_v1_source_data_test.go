package integration

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/testutil"
)

func TestUIv1SourceData_AuthGate(t *testing.T) {
	s := requireStore(t)
	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)

	for _, path := range []string{
		"/ui/v1/sources/foo/data",
		"/ui/v1/sources/foo/graph-data",
	} {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+path,
			strings.NewReader(`{}`))
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		body := readAndClose(t, resp)
		assert.Equal(t, http.StatusForbidden, resp.StatusCode,
			"cookieless POST to %s must 403 via CSRF: %s", path, body)

		client := newCookieClient(t)
		csrf := testutil.EnsureCSRFToken(t, srv, client)
		req, _ = http.NewRequest(http.MethodPost, srv.URL+path,
			strings.NewReader(`{}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-CSRFToken", csrf)
		resp, err = client.Do(req)
		require.NoError(t, err)
		body = readAndClose(t, resp)
		assert.Equal(t, http.StatusUnauthorized, resp.StatusCode,
			"CSRF-only on %s must 401: %s", path, body)
	}
}

func TestUIv1SourceData_SourceNotFound(t *testing.T) {
	s := requireStore(t)
	username := testutil.UniqueUsername(t)
	_ = testutil.CreateAdminUser(t, s, username, "p@ssword12")

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	client := newCookieClient(t)
	loginAsUser(t, srv, client, username, "p@ssword12")

	for _, path := range []string{
		"/ui/v1/sources/ghost/data",
		"/ui/v1/sources/ghost/graph-data",
	} {
		resp, err := postJSON(t, srv, client, path, map[string]any{})
		require.NoError(t, err)
		body := readAndClose(t, resp)
		env := decodeEnvelope(t, body)
		assert.Contains(t, env.Errors, "source not found or you have no permission to read it",
			"%s on missing source must surface 'source not found': %s", path, body)
	}
}

func TestUIv1SourceData_InsufficientPermissions(t *testing.T) {
	s := requireStore(t)
	username := testutil.UniqueUsername(t)
	_ = testutil.CreateLocalUser(t, s, username, "p@ssword12")
	connID := testutil.CreateConnection(t, s, "clickhouse",
		testutil.UniqueGroupName(t), validClickhouseData)
	_ = testutil.CreateSource(t, s, "clickhouse", "src-perm-test", &connID)

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	client := newCookieClient(t)
	loginAsUser(t, srv, client, username, "p@ssword12")

	resp, err := postJSON(t, srv, client,
		"/ui/v1/sources/src-perm-test/data",
		map[string]any{})
	require.NoError(t, err)
	body := readAndClose(t, resp)
	env := decodeEnvelope(t, body)
	assert.Contains(t, env.Errors, "source not found or you have no permission to read it",
		"non-admin without USE sees existence-masked error: %s", body)
}

func TestUIv1SourceData_ReadWithoutUse(t *testing.T) {
	s := requireStore(t)
	username := testutil.UniqueUsername(t)
	user := testutil.CreateLocalUser(t, s, username, "p@ssword12")
	connID := testutil.CreateConnection(t, s, "clickhouse",
		testutil.UniqueGroupName(t), validClickhouseData)
	srcID := testutil.CreateSource(t, s, "clickhouse", "src-read-only-test", &connID)
	testutil.GrantSourceRoleToUserFixture(t, s, srcID, user.ID, "tlsc-viewer")

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	client := newCookieClient(t)
	loginAsUser(t, srv, client, username, "p@ssword12")

	for _, path := range []string{
		"/ui/v1/sources/src-read-only-test/data",
		"/ui/v1/sources/src-read-only-test/graph-data",
	} {
		resp, err := postJSON(t, srv, client, path, map[string]any{})
		require.NoError(t, err)
		body := readAndClose(t, resp)
		env := decodeEnvelope(t, body)
		assert.Contains(t, env.Errors, "insufficient permissions",
			"%s: a viewer sees the source, so it is not 'not found': %s", path, body)
	}
}

func TestUIv1SourceData_Validation(t *testing.T) {
	s := requireStore(t)
	username := testutil.UniqueUsername(t)
	_ = testutil.CreateAdminUser(t, s, username, "p@ssword12")
	connID := testutil.CreateConnection(t, s, "clickhouse",
		testutil.UniqueGroupName(t), validClickhouseData)
	_ = testutil.CreateSource(t, s, "clickhouse", "src-validate-test", &connID)

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	client := newCookieClient(t)
	loginAsUser(t, srv, client, username, "p@ssword12")

	resp, err := postJSON(t, srv, client,
		"/ui/v1/sources/src-validate-test/data",
		map[string]any{})
	require.NoError(t, err)
	body := readAndClose(t, resp)
	env := decodeEnvelope(t, body)
	assert.False(t, env.Validation.Result)
	for _, k := range []string{"columns", "from", "to", "limit"} {
		assert.NotEmpty(t, env.Validation.Columns[k],
			"expected validation.columns.%s, got %v", k, env.Validation.Columns)
	}

	resp, err = postJSON(t, srv, client,
		"/ui/v1/sources/src-validate-test/graph-data",
		map[string]any{})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	env = decodeEnvelope(t, body)
	assert.False(t, env.Validation.Result)
	assert.NotEmpty(t, env.Validation.Columns["from"])
	assert.NotEmpty(t, env.Validation.Columns["to"])

	assert.Empty(t, env.Validation.Columns["columns"])
}

func TestUIv1SourceData_UnreachableUpstream(t *testing.T) {
	s := requireStore(t)
	username := testutil.UniqueUsername(t)
	_ = testutil.CreateAdminUser(t, s, username, "p@ssword12")

	connID := testutil.CreateConnection(t, s, "clickhouse",
		testutil.UniqueGroupName(t),
		`{"host":"127.0.0.1","port":1,"user":"u","password":"","ssl":false,"verify":true}`)
	_ = testutil.CreateSource(t, s, "clickhouse", "src-unreachable", &connID)

	testutil.SetSourceConfig(t, s, "src-unreachable",
		"ts",
		`{"ts":{"display_name":"Timestamp","type":"DateTime64(3)","autocomplete":false,"suggest":false,"jsonstring":false,"group_by":false,"values":[]},
		  "body":{"display_name":"Body","type":"String","autocomplete":false,"suggest":false,"jsonstring":false,"group_by":false,"values":[]}}`,
		`{"database":"logs","table":"events"}`)

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	client := newCookieClient(t)
	loginAsUser(t, srv, client, username, "p@ssword12")

	resp, err := postJSON(t, srv, client,
		"/ui/v1/sources/src-unreachable/data",
		map[string]any{
			"columns": "ts, body",
			"from":    "now-1h",
			"to":      "now",
			"limit":   50,
		})
	require.NoError(t, err)
	body := readAndClose(t, resp)
	env := decodeEnvelope(t, body)
	assert.False(t, env.Result,
		"unreachable upstream surfaces as result=false: %s", body)
	assert.NotEmpty(t, env.Errors)
}

func TestUIv1SourceContextColumnsData_ClickHouseEmpty(t *testing.T) {
	s := requireStore(t)
	username := testutil.UniqueUsername(t)
	_ = testutil.CreateAdminUser(t, s, username, "p@ssword12")
	connID := testutil.CreateConnection(t, s, "clickhouse",
		testutil.UniqueGroupName(t), validClickhouseData)
	_ = testutil.CreateSource(t, s, "clickhouse", "src-ctx-empty", &connID)

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	client := newCookieClient(t)
	loginAsUser(t, srv, client, username, "p@ssword12")

	resp, err := client.Get(srv.URL + "/ui/v1/sources/src-ctx-empty/context-columns-data")
	require.NoError(t, err)
	body := readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, body)
	env := decodeEnvelope(t, body)
	require.True(t, env.Result, "envelope must succeed: %s", body)

	assert.JSONEq(t, `{}`, string(env.Data),
		"clickhouse source must return data:{} (no context columns): %s", body)
}

func TestUIv1SourceData_RawQueryGate(t *testing.T) {
	s := requireStore(t)
	username := testutil.UniqueUsername(t)
	_ = testutil.CreateAdminUser(t, s, username, "p@ssword12")
	connID := testutil.CreateConnection(t, s, "clickhouse",
		testutil.UniqueGroupName(t),
		`{"host":"127.0.0.1","port":1,"user":"u","password":"","ssl":false,"verify":true}`)
	_ = testutil.CreateSource(t, s, "clickhouse", "src-no-raw", &connID)
	testutil.SetSourceConfig(t, s, "src-no-raw",
		"ts",
		`{"ts":{"display_name":"Timestamp","type":"DateTime64(3)","autocomplete":false,"suggest":false,"jsonstring":false,"group_by":false,"values":[]}}`,
		`{"database":"logs","table":"events"}`)

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	client := newCookieClient(t)
	loginAsUser(t, srv, client, username, "p@ssword12")

	resp, err := postJSON(t, srv, client,
		"/ui/v1/sources/src-no-raw/data",
		map[string]any{
			"columns":   "ts",
			"from":      "now-1h",
			"to":        "now",
			"limit":     10,
			"raw_query": "1=1",
		})
	require.NoError(t, err)
	body := readAndClose(t, resp)
	env := decodeEnvelope(t, body)
	assert.False(t, env.Validation.Result)
	assert.Contains(t, env.Validation.Columns["raw_query"],
		"does not support raw queries")
}
