package integration

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/testutil"
)

type uiSchemaCol struct {
	Name         string `json:"name"`
	DisplayName  string `json:"display_name"`
	Values       string `json:"values"`
	Type         string `json:"type"`
	JSONString   bool   `json:"jsonstring"`
	Autocomplete bool   `json:"autocomplete"`
	Suggest      bool   `json:"suggest"`
	GroupBy      bool   `json:"group_by"`
}

func TestUIv1GetSourceSchema_AuthGate(t *testing.T) {
	s := requireStore(t)
	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)

	req, _ := http.NewRequest(http.MethodPost,
		srv.URL+"/ui/v1/services/get-source-schema/clickhouse",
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
		srv.URL+"/ui/v1/services/get-source-schema/clickhouse",
		strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRFToken", csrf)
	resp, err = client.Do(req)
	require.NoError(t, err)
	body = readAndClose(t, resp)
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode,
		"valid CSRF + no session must 401: %s", body)
}

func TestUIv1GetSourceSchema_UnsupportedKind(t *testing.T) {
	s := requireStore(t)
	username := testutil.UniqueUsername(t)
	_ = testutil.CreateLocalUser(t, s, username, "p@ssword12")

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	client := newCookieClient(t)
	loginAsUser(t, srv, client, username, "p@ssword12")

	resp, err := postJSON(t, srv, client,
		"/ui/v1/services/get-source-schema/redis",
		map[string]any{"connection": "any", "database": "d", "table": "t"})
	require.NoError(t, err)
	body := readAndClose(t, resp)
	env := decodeEnvelope(t, body)
	assert.Contains(t, env.Errors, "Unsupported source kind: redis")
}

func TestUIv1GetSourceSchema_MissingConnectionID(t *testing.T) {
	s := requireStore(t)
	username := testutil.UniqueUsername(t)
	_ = testutil.CreateLocalUser(t, s, username, "p@ssword12")

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	client := newCookieClient(t)
	loginAsUser(t, srv, client, username, "p@ssword12")

	resp, err := postJSON(t, srv, client,
		"/ui/v1/services/get-source-schema/clickhouse",
		map[string]any{"database": "d", "table": "t"})
	require.NoError(t, err)
	body := readAndClose(t, resp)
	env := decodeEnvelope(t, body)
	assert.False(t, env.Validation.Result)
	assert.NotEmpty(t, env.Validation.Columns["connection"])
}

func TestUIv1GetSourceSchema_UnknownConnection(t *testing.T) {
	s := requireStore(t)
	username := testutil.UniqueUsername(t)
	_ = testutil.CreateLocalUser(t, s, username, "p@ssword12")

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	client := newCookieClient(t)
	loginAsUser(t, srv, client, username, "p@ssword12")

	resp, err := postJSON(t, srv, client,
		"/ui/v1/services/get-source-schema/clickhouse",
		map[string]any{
			"connection": "no-such-connection",
			"database":   "d",
			"table":      "t",
		})
	require.NoError(t, err)
	body := readAndClose(t, resp)
	env := decodeEnvelope(t, body)
	assert.Contains(t, env.Errors, "connection not found or you have no permission to read it")
}

func TestUIv1GetSourceSchema_HiddenAndUnusableConnection(t *testing.T) {
	s := requireStore(t)

	username := testutil.UniqueUsername(t)
	user := testutil.CreateLocalUser(t, s, username, "p@ssword12")
	connID := testutil.CreateConnection(t, s, "clickhouse",
		testutil.UniqueGroupName(t), validClickhouseData)

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	client := newCookieClient(t)
	loginAsUser(t, srv, client, username, "p@ssword12")

	resp, err := postJSON(t, srv, client,
		"/ui/v1/services/get-source-schema/clickhouse",
		map[string]any{
			"connection": testutil.ConnectionSlug(t, s, connID),
			"database":   "d",
			"table":      "t",
		})
	require.NoError(t, err)
	body := readAndClose(t, resp)
	env := decodeEnvelope(t, body)
	assert.Contains(t, env.Errors, "connection not found or you have no permission to read it",
		"without read the connection looks missing")

	testutil.GrantConnectionRoleToUserFixture(t, s, connID, user.ID, rbac.RoleConnectionViewer)
	resp, err = postJSON(t, srv, client,
		"/ui/v1/services/get-source-schema/clickhouse",
		map[string]any{
			"connection": testutil.ConnectionSlug(t, s, connID),
			"database":   "d",
			"table":      "t",
		})
	require.NoError(t, err)
	env = decodeEnvelope(t, readAndClose(t, resp))
	assert.Contains(t, env.Errors, "insufficient permissions", "visible, but not usable")
}

func TestUIv1GetSourceSchema_FieldValidation(t *testing.T) {
	s := requireStore(t)
	username := testutil.UniqueUsername(t)
	_ = testutil.CreateAdminUser(t, s, username, "p@ssword12")
	connID := testutil.CreateConnection(t, s, "clickhouse",
		testutil.UniqueGroupName(t), validClickhouseData)

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	client := newCookieClient(t)
	loginAsUser(t, srv, client, username, "p@ssword12")

	resp, err := postJSON(t, srv, client,
		"/ui/v1/services/get-source-schema/clickhouse",
		map[string]any{
			"connection": testutil.ConnectionSlug(t, s, connID),
		})
	require.NoError(t, err)
	body := readAndClose(t, resp)
	env := decodeEnvelope(t, body)
	assert.False(t, env.Validation.Result,
		"missing per-kind fields must surface as validation: %s", body)
	assert.NotEmpty(t, env.Validation.Columns["database"])
	assert.NotEmpty(t, env.Validation.Columns["table"])
}

func TestUIv1GetSourceSchema_UnreachableUpstream(t *testing.T) {
	s := requireStore(t)
	username := testutil.UniqueUsername(t)
	_ = testutil.CreateAdminUser(t, s, username, "p@ssword12")
	connID := testutil.CreateConnection(t, s, "clickhouse",
		testutil.UniqueGroupName(t),

		`{"host":"127.0.0.1","port":1,"user":"u","password":"","ssl":false,"verify":true}`)

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	client := newCookieClient(t)
	loginAsUser(t, srv, client, username, "p@ssword12")

	resp, err := postJSON(t, srv, client,
		"/ui/v1/services/get-source-schema/clickhouse",
		map[string]any{
			"connection": testutil.ConnectionSlug(t, s, connID),
			"database":   "d",
			"table":      "t",
		})
	require.NoError(t, err)
	body := readAndClose(t, resp)
	env := decodeEnvelope(t, body)
	assert.False(t, env.Result,
		"unreachable upstream surfaces as result=false: %s", body)
	assert.NotEmpty(t, env.Errors)
}

func TestUIv1GetSourceSchema_WireShape_RawColumnArray(t *testing.T) {
	s := requireStore(t)
	username := testutil.UniqueUsername(t)
	_ = testutil.CreateAdminUser(t, s, username, "p@ssword12")
	connID := testutil.CreateConnection(t, s, "clickhouse",
		testutil.UniqueGroupName(t),
		`{"host":"127.0.0.1","port":1,"user":"u","password":"","ssl":false,"verify":true}`)

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	client := newCookieClient(t)
	loginAsUser(t, srv, client, username, "p@ssword12")

	resp, err := postJSON(t, srv, client,
		"/ui/v1/services/get-source-schema/clickhouse",
		map[string]any{
			"connection": testutil.ConnectionSlug(t, s, connID),
			"database":   "d",
			"table":      "t",
		})
	require.NoError(t, err)
	body := readAndClose(t, resp)

	var env struct {
		Data json.RawMessage `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &env))

	trimmed := strings.TrimSpace(string(env.Data))
	if trimmed != "" && trimmed != "null" {
		assert.True(t, strings.HasPrefix(trimmed, "["),
			"data must marshal as an array (or null), got: %s", trimmed)
	}

	_ = uiSchemaCol{}
}
