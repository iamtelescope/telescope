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

type uiTestConnLightEnvelope struct {
	Result bool   `json:"result"`
	Error  string `json:"error"`
}

func TestUIv1TestConnection_AuthGate(t *testing.T) {
	s := requireStore(t)
	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)

	req, _ := http.NewRequest(http.MethodPost,
		srv.URL+"/ui/v1/services/test-connection/clickhouse",
		strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	body := readAndClose(t, resp)
	assert.Equal(t, http.StatusForbidden, resp.StatusCode,
		"cookieless POST must 403 via CSRF: %s", body)

	client := newCookieClient(t)
	csrf := testutil.EnsureCSRFToken(t, srv, client)
	req, _ = http.NewRequest(http.MethodPost,
		srv.URL+"/ui/v1/services/test-connection/clickhouse",
		strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRFToken", csrf)
	resp, err = client.Do(req)
	require.NoError(t, err)
	body = readAndClose(t, resp)
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode,
		"valid CSRF + no session must 401: %s", body)
}

func TestUIv1TestConnection_NonAdminForbidden(t *testing.T) {
	s := requireStore(t)
	username := testutil.UniqueUsername(t)
	_ = testutil.CreateLocalUser(t, s, username, "p@ssword12")

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	client := newCookieClient(t)
	loginAsUser(t, srv, client, username, "p@ssword12")

	resp, err := postJSON(t, srv, client,
		"/ui/v1/services/test-connection/clickhouse",
		map[string]any{"host": "127.0.0.1", "port": 8443, "user": "u", "ssl": false, "verify": true})
	require.NoError(t, err)
	body := readAndClose(t, resp)
	env := decodeEnvelope(t, body)
	assert.False(t, env.Result)
	assert.Contains(t, env.Errors, "insufficient permissions",
		"non-admin without create-connection perm must be denied: %s", body)
}

func TestUIv1TestConnection_UnsupportedKind(t *testing.T) {
	s := requireStore(t)
	username := testutil.UniqueUsername(t)

	_ = testutil.CreateAdminUser(t, s, username, "p@ssword12")

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	client := newCookieClient(t)
	loginAsUser(t, srv, client, username, "p@ssword12")

	resp, err := postJSON(t, srv, client,
		"/ui/v1/services/test-connection/redis",
		map[string]any{"host": "x"})
	require.NoError(t, err)
	body := readAndClose(t, resp)
	env := decodeEnvelope(t, body)
	assert.Contains(t, env.Errors, "Unsupported source kind: redis",
		"unknown kind must surface a recognisable error: %s", body)
}

func TestUIv1TestConnection_Validation(t *testing.T) {
	s := requireStore(t)
	username := testutil.UniqueUsername(t)

	_ = testutil.CreateAdminUser(t, s, username, "p@ssword12")

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	client := newCookieClient(t)
	loginAsUser(t, srv, client, username, "p@ssword12")

	resp, err := postJSON(t, srv, client,
		"/ui/v1/services/test-connection/clickhouse",
		map[string]any{
			"port": 8443, "user": "u",
			"ssl": false, "verify": true,
		})
	require.NoError(t, err)
	body := readAndClose(t, resp)
	env := decodeEnvelope(t, body)
	assert.False(t, env.Validation.Result)
	assert.NotEmpty(t, env.Validation.Columns["host"],
		"missing host must surface a field-level error: %s", body)

	resp, err = postJSON(t, srv, client,
		"/ui/v1/services/test-connection/clickhouse",
		map[string]any{
			"host": "127.0.0.1", "port": 8443,
			"user": "u", "password": "",
			"ssl": false, "verify": true,
		})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	env = decodeEnvelope(t, body)
	assert.True(t, env.Validation.Result,
		"connection-level test must NOT require database/table: %s", body)
}

func TestUIv1TestConnection_UnreachableHost(t *testing.T) {
	s := requireStore(t)
	username := testutil.UniqueUsername(t)

	_ = testutil.CreateAdminUser(t, s, username, "p@ssword12")

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	client := newCookieClient(t)
	loginAsUser(t, srv, client, username, "p@ssword12")

	resp, err := postJSON(t, srv, client,
		"/ui/v1/services/test-connection/clickhouse",
		map[string]any{
			"host": "127.0.0.1", "port": 1,
			"user": "u", "password": "",
			"ssl": false, "verify": true,
		})
	require.NoError(t, err)
	body := readAndClose(t, resp)
	env := decodeEnvelope(t, body)
	require.True(t, env.Result, "envelope succeeds; failure lives in data: %s", body)

	var data uiTestConnLightEnvelope
	require.NoError(t, json.Unmarshal(env.Data, &data))
	assert.False(t, data.Result,
		"unreachable host must produce data.result=false")
	assert.NotEmpty(t, data.Error,
		"unreachable host must populate data.error")
}
