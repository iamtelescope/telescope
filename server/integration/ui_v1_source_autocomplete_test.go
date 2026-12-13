package integration

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/testutil"
)

func TestUIv1SourceAutocomplete_AuthAndGate(t *testing.T) {
	s := requireStore(t)
	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)

	for _, path := range []string{
		"/ui/v1/sources/foo/autocomplete",
		"/ui/v1/sources/foo/json-keys",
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

func TestUIv1SourceAutocomplete_Validation(t *testing.T) {
	s := requireStore(t)
	username := testutil.UniqueUsername(t)
	_ = testutil.CreateAdminUser(t, s, username, "p@ssword12")
	connID := testutil.CreateConnection(t, s, "clickhouse",
		testutil.UniqueGroupName(t), validClickhouseData)
	_ = testutil.CreateSource(t, s, "clickhouse", "src-ac", &connID)
	testutil.SetSourceConfig(t, s, "src-ac",
		"ts",
		`{"ts":{"display_name":"Timestamp","type":"DateTime64(3)","autocomplete":false,"suggest":false,"jsonstring":false,"group_by":false,"values":[]},
		  "body":{"display_name":"Body","type":"String","autocomplete":true,"suggest":true,"jsonstring":false,"group_by":false,"values":[]}}`,
		`{"database":"logs","table":"events"}`)

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	client := newCookieClient(t)
	loginAsUser(t, srv, client, username, "p@ssword12")

	for _, path := range []string{"autocomplete", "json-keys"} {
		resp, err := postJSON(t, srv, client, "/ui/v1/sources/src-ac/"+path, map[string]any{})
		require.NoError(t, err)
		body := readAndClose(t, resp)
		env := decodeEnvelope(t, body)
		assert.False(t, env.Validation.Result)
		assert.Equal(t, map[string]string{
			"from": "This field may not be blank.",
			"to":   "This field may not be blank.",
		}, env.Validation.Columns, "/%s checks the window before anything else", path)
	}

	resp, err := postJSON(t, srv, client,
		"/ui/v1/sources/src-ac/autocomplete",
		map[string]any{"from": "now-1h", "to": "now"})
	require.NoError(t, err)
	env := decodeEnvelope(t, readAndClose(t, resp))
	assert.False(t, env.Validation.Result)
	assert.NotEmpty(t, env.Validation.Columns["column"], "%v", env.Validation.Columns)

	resp, err = postJSON(t, srv, client,
		"/ui/v1/sources/src-ac/json-keys",
		map[string]any{"from": "now-1h", "to": "now"})
	require.NoError(t, err)
	env = decodeEnvelope(t, readAndClose(t, resp))
	assert.False(t, env.Validation.Result)
	for _, k := range []string{"column", "segments"} {
		assert.NotEmpty(t, env.Validation.Columns[k],
			"/json-keys missing %s should validate: %v", k, env.Validation.Columns)
	}
}

func TestUIv1SourceAutocomplete_InvalidColumn(t *testing.T) {
	s := requireStore(t)
	username := testutil.UniqueUsername(t)
	_ = testutil.CreateAdminUser(t, s, username, "p@ssword12")
	connID := testutil.CreateConnection(t, s, "clickhouse",
		testutil.UniqueGroupName(t),
		`{"host":"127.0.0.1","port":1,"user":"u","password":"","ssl":false,"verify":true}`)
	_ = testutil.CreateSource(t, s, "clickhouse", "src-ac-invalid", &connID)
	testutil.SetSourceConfig(t, s, "src-ac-invalid",
		"ts",
		`{"ts":{"display_name":"Timestamp","type":"DateTime64(3)","autocomplete":false,"suggest":false,"jsonstring":false,"group_by":false,"values":[]}}`,
		`{"database":"logs","table":"events"}`)

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	client := newCookieClient(t)
	loginAsUser(t, srv, client, username, "p@ssword12")

	resp, err := postJSON(t, srv, client,
		"/ui/v1/sources/src-ac-invalid/autocomplete",
		map[string]any{
			"column": "missing",
			"value":  "",
			"from":   "now-1h",
			"to":     "now",
		})
	require.NoError(t, err)
	body := readAndClose(t, resp)
	env := decodeEnvelope(t, body)
	assert.Contains(t, env.Errors[0], "Invalid column",
		"unknown column surfaces envelope-level error: %s", body)
}

func TestUIv1SourceJSONKeys_NonJSONColumnReturnsEmpty(t *testing.T) {
	s := requireStore(t)
	username := testutil.UniqueUsername(t)
	_ = testutil.CreateAdminUser(t, s, username, "p@ssword12")
	connID := testutil.CreateConnection(t, s, "clickhouse",
		testutil.UniqueGroupName(t),
		`{"host":"127.0.0.1","port":1,"user":"u","password":"","ssl":false,"verify":true}`)
	_ = testutil.CreateSource(t, s, "clickhouse", "src-jk", &connID)
	testutil.SetSourceConfig(t, s, "src-jk",
		"ts",
		`{"ts":{"display_name":"Timestamp","type":"DateTime64(3)","autocomplete":false,"suggest":false,"jsonstring":false,"group_by":false,"values":[]},
		  "body":{"display_name":"Body","type":"String","autocomplete":false,"suggest":false,"jsonstring":false,"group_by":false,"values":[]}}`,
		`{"database":"logs","table":"events"}`)

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	client := newCookieClient(t)
	loginAsUser(t, srv, client, username, "p@ssword12")

	resp, err := postJSON(t, srv, client,
		"/ui/v1/sources/src-jk/json-keys",
		map[string]any{
			"column":   "body",
			"segments": []string{"body"},
			"from":     "now-1h",
			"to":       "now",
		})
	require.NoError(t, err)
	body := readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, body)
	env := decodeEnvelope(t, body)
	require.True(t, env.Result, body)
	var data struct {
		Keys []any `json:"keys"`
	}
	require.NoError(t, json.Unmarshal(env.Data, &data))
	assert.Empty(t, data.Keys,
		"non-JSON column must return empty keys without upstream call")
}
