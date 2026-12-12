package integration

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/crypto"
	connsdomain "github.com/iamtelescope/telescope/internal/domain/connections"
	"github.com/iamtelescope/telescope/internal/domain/datasources/kubeconfig"
	"github.com/iamtelescope/telescope/internal/store"
	pgstore "github.com/iamtelescope/telescope/internal/store/postgres"
	"github.com/iamtelescope/telescope/internal/testutil"
)

const secretPassword = "s3cr3t-p4ssw0rd-do-not-leak"

func ptrTo[T any](v T) *T { return &v }

const secretKubeconfig = `apiVersion: v1
kind: Config
clusters:
- name: c1
  cluster:
    server: https://10.0.0.1
contexts:
- name: ctx
  context:
    cluster: c1
    user: u1
users:
- name: u1
  user:
    token: kube-token-do-not-leak
`

func resolvedSecrets(t *testing.T, s store.Store, connectionID int64) map[string]any {
	t.Helper()
	row, err := s.GetConnection(context.Background(), connectionID)
	require.NoError(t, err)
	merged, err := testutil.NewSecrets(t).ResolveSecrets(context.Background(), row)
	require.NoError(t, err, "the stored bag must be decryptable")
	out := map[string]any{}
	require.NoError(t, json.Unmarshal(merged, &out))
	return out
}

type connectionSecretsDetail struct {
	ID      int64           `json:"id"`
	Kind    string          `json:"kind"`
	Name    string          `json:"name"`
	Data    json.RawMessage `json:"data"`
	Secrets map[string]struct {
		Set bool `json:"set"`
	} `json:"secrets"`
}

func rawSecretsColumn(t *testing.T, s any, connectionID int64) []byte {
	t.Helper()
	ss, ok := s.(*pgstore.Store)
	if !ok {
		t.Fatalf("rawSecretsColumn: unsupported store type %T", s)
	}
	var raw []byte
	err := ss.Pool().QueryRow(context.Background(),
		`SELECT secrets FROM connections WHERE id = $1`, connectionID).Scan(&raw)
	require.NoError(t, err)
	return raw
}

func rawDataColumn(t *testing.T, s any, connectionID int64) string {
	t.Helper()
	ss, ok := s.(*pgstore.Store)
	if !ok {
		t.Fatalf("rawDataColumn: unsupported store type %T", s)
	}
	var raw string
	err := ss.Pool().QueryRow(context.Background(),
		`SELECT data::text FROM connections WHERE id = $1`, connectionID).Scan(&raw)
	require.NoError(t, err)
	return raw
}

func setSecretsColumn(t *testing.T, s any, connectionID int64, raw []byte) {
	t.Helper()
	ss, ok := s.(*pgstore.Store)
	if !ok {
		t.Fatalf("setSecretsColumn: unsupported store type %T", s)
	}
	_, err := ss.Pool().Exec(context.Background(),
		`UPDATE connections SET secrets = $2 WHERE id = $1`, connectionID, raw)
	require.NoError(t, err)
}

func cleanupConnection(t *testing.T, s any, connectionID int64) {
	t.Helper()
	ss, ok := s.(*pgstore.Store)
	if !ok {
		t.Fatalf("cleanupConnection: unsupported store type %T", s)
	}
	t.Cleanup(func() {
		_, _ = ss.Pool().Exec(context.Background(),
			`DELETE FROM connections WHERE id = $1`, connectionID)
	})
}

func createConnectionViaAPI(t *testing.T, s any, srv *httptest.Server, client *http.Client, body map[string]any) (int64, string) {
	t.Helper()
	resp, err := postJSON(t, srv, client, "/ui/v1/connections", body)
	require.NoError(t, err)
	raw := readAndClose(t, resp)
	env := decodeEnvelope(t, raw)
	require.True(t, env.Result, "create must succeed: %s", raw)
	var created struct {
		Slug string `json:"slug"`
	}
	require.NoError(t, json.Unmarshal(env.Data, &created))
	require.NotEmpty(t, created.Slug)

	st, ok := s.(*pgstore.Store)
	require.True(t, ok, "createConnectionViaAPI: unsupported store type")
	row, err := st.GetConnectionBySlug(context.Background(), created.Slug)
	require.NoError(t, err)

	cleanupConnection(t, s, row.ID)
	return row.ID, created.Slug
}

func createConnectionWithPassword(t *testing.T, s any, srv *httptest.Server, client *http.Client, name string) (int64, string) {
	t.Helper()
	return createConnectionViaAPI(t, s, srv, client, map[string]any{
		"kind":        "clickhouse",
		"slug":        name,
		"name":        name,
		"description": "",
		"data":        json.RawMessage(validClickhouseData),
		"secrets":     map[string]any{"password": secretPassword},
	})
}

func TestConnectionSecrets_WriteOnlyLifecycle(t *testing.T) {
	s := requireStore(t)

	adminUsername := testutil.UniqueUsername(t)
	viewerUsername := testutil.UniqueUsername(t)
	_ = testutil.CreateAdminUser(t, s, adminUsername, "p@ssword12")
	viewer := testutil.CreateLocalUser(t, s, viewerUsername, "p@ssword12")

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)

	adminClient := newCookieClient(t)
	loginAsUser(t, srv, adminClient, adminUsername, "p@ssword12")
	viewerClient := newCookieClient(t)
	loginAsUser(t, srv, viewerClient, viewerUsername, "p@ssword12")

	connID, connSlug := createConnectionWithPassword(t, s, srv, adminClient, testutil.UniqueSlug(t, "conn"))

	dataColumn := rawDataColumn(t, s, connID)
	assert.NotContains(t, dataColumn, secretPassword,
		"the plaintext must never reach the data column")
	assert.NotContains(t, dataColumn, "password",
		"the secret key must not be stored in data at all")

	sealed := rawSecretsColumn(t, s, connID)
	require.NotEmpty(t, sealed, "the secrets column must hold the sealed bag")
	assert.NotContains(t, string(sealed), secretPassword,
		"the secrets column must be ciphertext, not plaintext")

	testutil.GrantConnectionRoleToUserFixture(t, s, connID, viewer.ID, "tlsc-viewer")

	for _, tc := range []struct {
		name   string
		client *http.Client
	}{
		{"admin", adminClient},
		{"viewer", viewerClient},
	} {
		resp, err := tc.client.Get(srv.URL + "/ui/v1/connections/" + connSlug)
		require.NoError(t, err)
		body := readAndClose(t, resp)
		require.Equal(t, http.StatusOK, resp.StatusCode, body)
		assert.NotContains(t, string(body), secretPassword,
			"%s read must not carry the secret value: %s", tc.name, body)

		var detail struct {
			Data connectionSecretsDetail `json:"data"`
		}
		require.NoError(t, json.Unmarshal(body, &detail))
		require.Contains(t, detail.Data.Secrets, "password")
		require.Contains(t, detail.Data.Secrets, "client_cert_key",
			"the presence map covers every secret key the kind defines")
		assert.True(t, detail.Data.Secrets["password"].Set)
		assert.False(t, detail.Data.Secrets["client_cert_key"].Set)

		var dataObj map[string]any
		require.NoError(t, json.Unmarshal(detail.Data.Data, &dataObj))
		assert.NotContains(t, dataObj, "password",
			"%s read must not see the secret in data", tc.name)
	}

	resp, err := patchJSON(t, srv, adminClient, "/ui/v1/connections/"+connSlug,
		map[string]any{
			"kind": "clickhouse",
			"slug": connSlug,
			"name": "renamed-untouched-secrets",
			"data": json.RawMessage(validClickhouseData),
		})
	require.NoError(t, err)
	body := readAndClose(t, resp)
	require.True(t, decodeEnvelope(t, body).Result, "partial PATCH must succeed: %s", body)

	assert.Equal(t, sealed, rawSecretsColumn(t, s, connID),
		"a PATCH that omits secrets must leave the stored ciphertext byte-identical")

	resp, err = patchJSON(t, srv, adminClient, "/ui/v1/connections/"+connSlug,
		map[string]any{
			"kind":    "clickhouse",
			"slug":    connSlug,
			"name":    "rotated",
			"data":    json.RawMessage(validClickhouseData),
			"secrets": map[string]any{"password": "another-value"},
		})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.True(t, decodeEnvelope(t, body).Result, "rotating a secret must succeed: %s", body)
	rotated := rawSecretsColumn(t, s, connID)
	assert.NotEqual(t, sealed, rotated, "a supplied value replaces the stored ciphertext")
	assert.NotContains(t, string(rotated), "another-value")

	resp, err = patchJSON(t, srv, adminClient, "/ui/v1/connections/"+connSlug,
		map[string]any{
			"kind":    "clickhouse",
			"slug":    connSlug,
			"name":    "cleared",
			"data":    json.RawMessage(validClickhouseData),
			"secrets": map[string]any{"password": nil},
		})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.True(t, decodeEnvelope(t, body).Result, "clearing a secret must succeed: %s", body)
	assert.Empty(t, rawSecretsColumn(t, s, connID),
		"clearing the last secret leaves the column NULL")

	resp, err = adminClient.Get(srv.URL + "/ui/v1/connections/" + connSlug)
	require.NoError(t, err)
	body = readAndClose(t, resp)
	var detail struct {
		Data connectionSecretsDetail `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &detail))
	assert.False(t, detail.Data.Secrets["password"].Set, "a cleared secret reads back as not set")
}

func TestConnectionSecrets_ListHasNoValue(t *testing.T) {
	s := requireStore(t)

	adminUsername := testutil.UniqueUsername(t)
	_ = testutil.CreateAdminUser(t, s, adminUsername, "p@ssword12")

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)

	adminClient := newCookieClient(t)
	loginAsUser(t, srv, adminClient, adminUsername, "p@ssword12")
	_, connSlug := createConnectionWithPassword(t, s, srv, adminClient, testutil.UniqueSlug(t, "conn"))

	resp, err := adminClient.Get(srv.URL + "/ui/v1/connections?q=" + connSlug)
	require.NoError(t, err)
	body := readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
	assert.Contains(t, string(body), connSlug)
	assert.NotContains(t, string(body), secretPassword,
		"the list endpoint must not carry secrets: %s", body)
}

func TestConnectionSecrets_SecretKeyInDataIsRejected(t *testing.T) {
	s := requireStore(t)
	adminUsername := testutil.UniqueUsername(t)
	_ = testutil.CreateAdminUser(t, s, adminUsername, "p@ssword12")

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	adminClient := newCookieClient(t)
	loginAsUser(t, srv, adminClient, adminUsername, "p@ssword12")

	resp, err := postJSON(t, srv, adminClient, "/ui/v1/connections", map[string]any{
		"kind": "clickhouse",
		"slug": testutil.UniqueSlug(t, "conn"),
		"name": testutil.UniqueSlug(t, "conn"),
		"data": map[string]any{
			"host": "ch", "port": 8443, "user": "u",
			"ssl": true, "verify": true, "password": secretPassword,
		},
	})
	require.NoError(t, err)
	body := readAndClose(t, resp)
	env := decodeEnvelope(t, body)
	assert.False(t, env.Validation.Result)
	assert.Contains(t, env.Validation.Columns["password"], "must be sent in secrets")

	resp, err = postJSON(t, srv, adminClient, "/ui/v1/connections", map[string]any{
		"kind":    "clickhouse",
		"slug":    testutil.UniqueSlug(t, "conn"),
		"name":    testutil.UniqueSlug(t, "conn"),
		"data":    json.RawMessage(validClickhouseData),
		"secrets": map[string]any{"kubeconfig": "not-a-clickhouse-secret"},
	})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	env = decodeEnvelope(t, body)
	assert.False(t, env.Validation.Result)
	assert.Contains(t, env.Validation.Columns["kubeconfig"], "not a secret field")
}

func TestConnectionSecrets_DataColumnHoldsOnlyDeclaredFields(t *testing.T) {
	s := requireStore(t)
	adminUsername := testutil.UniqueUsername(t)
	_ = testutil.CreateAdminUser(t, s, adminUsername, "p@ssword12")

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	adminClient := newCookieClient(t)
	loginAsUser(t, srv, adminClient, adminUsername, "p@ssword12")

	smuggled := map[string]any{
		"host": "ch", "port": 8443, "user": "u", "ssl": true, "verify": true,
		"Password": secretPassword, "Client_Cert_Key": secretPassword, "whatever": "x",
	}
	slug := testutil.UniqueSlug(t, "conn")
	connID, _ := createConnectionViaAPI(t, s, srv, adminClient, map[string]any{
		"kind": "clickhouse", "slug": slug, "name": slug, "data": smuggled,
	})
	assert.JSONEq(t, `{"host":"ch","port":8443,"user":"u","ssl":true,"verify":true}`, rawDataColumn(t, s, connID),
		"no spelling of a secret and no unknown key may reach the readable half of the record")

	smuggled["host"] = "ch2"
	resp, err := patchJSON(t, srv, adminClient, "/ui/v1/connections/"+slug, map[string]any{
		"kind": "clickhouse", "name": slug, "data": smuggled,
	})
	require.NoError(t, err)
	body := readAndClose(t, resp)
	require.True(t, decodeEnvelope(t, body).Result, "update must succeed: %s", body)
	assert.JSONEq(t, `{"host":"ch2","port":8443,"user":"u","ssl":true,"verify":true}`, rawDataColumn(t, s, connID),
		"an update is held to the same rule")
}

func TestConnectionSecrets_TestEndpointGates(t *testing.T) {
	s := requireStore(t)

	adminUsername := testutil.UniqueUsername(t)
	viewerUsername := testutil.UniqueUsername(t)
	editorUsername := testutil.UniqueUsername(t)
	_ = testutil.CreateAdminUser(t, s, adminUsername, "p@ssword12")
	viewer := testutil.CreateLocalUser(t, s, viewerUsername, "p@ssword12")
	editor := testutil.CreateLocalUser(t, s, editorUsername, "p@ssword12")

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)

	adminClient := newCookieClient(t)
	loginAsUser(t, srv, adminClient, adminUsername, "p@ssword12")
	viewerClient := newCookieClient(t)
	loginAsUser(t, srv, viewerClient, viewerUsername, "p@ssword12")
	editorClient := newCookieClient(t)
	loginAsUser(t, srv, editorClient, editorUsername, "p@ssword12")

	connID, connSlug := createConnectionViaAPI(t, s, srv, adminClient, map[string]any{
		"kind":    "clickhouse",
		"slug":    testutil.UniqueSlug(t, "conn"),
		"name":    testutil.UniqueSlug(t, "conn"),
		"data":    json.RawMessage(`{"host":"127.0.0.1","port":1,"user":"u","ssl":false,"verify":true}`),
		"secrets": map[string]any{"password": secretPassword},
	})

	testutil.GrantConnectionRoleToUserFixture(t, s, connID, viewer.ID, "tlsc-viewer")
	testutil.GrantConnectionRoleToUserFixture(t, s, connID, editor.ID, "tlsc-editor")

	path := "/ui/v1/connections/" + connSlug + "/test"

	resp, err := postJSON(t, srv, viewerClient, path, nil)
	require.NoError(t, err)
	body := readAndClose(t, resp)
	assert.Equal(t, http.StatusOK, resp.StatusCode, string(body))
	assert.Contains(t, decodeEnvelope(t, body).Errors, "insufficient permissions",
		"the saved-connection test is gated on Connection.EDIT: %s", body)

	resp, err = postJSON(t, srv, editorClient, path, nil)
	require.NoError(t, err)
	body = readAndClose(t, resp)
	assert.Equal(t, http.StatusOK, resp.StatusCode, string(body))
	assert.NotContains(t, string(body), "insufficient permissions",
		"an EDIT holder may test a saved connection: %s", body)
	assert.NotContains(t, string(body), "internal server error",
		"secret resolution must succeed before the datasource dials: %s", body)
	assert.NotContains(t, string(body), secretPassword,
		"the test response must never echo the secret: %s", body)

	resp, err = postJSON(t, srv, viewerClient,
		"/ui/v1/services/test-connection/clickhouse",
		map[string]any{"host": "127.0.0.1", "port": 1, "user": "u", "ssl": false, "verify": true})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	assert.Contains(t, decodeEnvelope(t, body).Errors, "insufficient permissions",
		"the inline test keeps its global_create_connection gate: %s", body)
}

func TestConnectionSecrets_TestEndpointMergesBodyOverStored(t *testing.T) {
	s := requireStore(t)

	adminUsername := testutil.UniqueUsername(t)
	_ = testutil.CreateAdminUser(t, s, adminUsername, "p@ssword12")

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	adminClient := newCookieClient(t)
	loginAsUser(t, srv, adminClient, adminUsername, "p@ssword12")

	connID, connSlug := createConnectionViaAPI(t, s, srv, adminClient, map[string]any{
		"kind": "clickhouse",
		"slug": testutil.UniqueSlug(t, "conn"),
		"name": testutil.UniqueSlug(t, "conn"),
		"data": json.RawMessage(`{"host":"stored-host.invalid","port":1,"user":"u","ssl":false,"verify":true}`),
		"secrets": map[string]any{
			"password":        secretPassword,
			"client_cert_key": "stored-client-cert-key",
		},
	})
	path := "/ui/v1/connections/" + connSlug + "/test"

	testError := func(body any) string {
		t.Helper()
		resp, err := postJSON(t, srv, adminClient, path, body)
		require.NoError(t, err)
		raw := readAndClose(t, resp)
		env := decodeEnvelope(t, raw)
		require.True(t, env.Result, "envelope succeeds; reachability lives in data: %s", raw)
		assert.NotContains(t, string(raw), secretPassword,
			"the test response must never echo a secret: %s", raw)
		var data uiTestConnLightEnvelope
		require.NoError(t, json.Unmarshal(env.Data, &data))
		assert.False(t, data.Result)
		return data.Error
	}

	assert.Contains(t, testError(nil), "stored-host.invalid",
		"an absent body keeps testing the stored configuration")

	assert.Contains(t, testError(map[string]any{
		"data": json.RawMessage(`{"host":"typed-host.invalid","port":1,"user":"u","ssl":false,"verify":true}`),
	}), "typed-host.invalid",
		"the test must exercise the configuration on screen, not the stored one")

	row, err := s.GetConnection(context.Background(), connID)
	require.NoError(t, err)
	retyped := crypto.NewSecretString("retyped-password")
	typed := &connsdomain.ClickhouseData{Host: "typed-host.invalid", Port: 1, User: "u", SSL: ptrTo(false), Verify: ptrTo(true)}
	_, retargeted, fieldErrs, err := testutil.NewSecrets(t).ResolveSecretsWithOverrides(context.Background(), row,
		typed, connsdomain.SecretInput{"password": &retyped}, false)
	require.NoError(t, err)
	assert.Nil(t, retargeted)
	assert.Contains(t, fieldErrs, "client_cert_key",
		"without retarget a stored secret does not follow the connection to a new host")
	assert.NotContains(t, fieldErrs, "password", "a retyped secret is supplied")

	merged, retargeted, fieldErrs, err := testutil.NewSecrets(t).ResolveSecretsWithOverrides(context.Background(), row,
		typed, connsdomain.SecretInput{"password": &retyped}, true)
	require.NoError(t, err)
	require.Empty(t, fieldErrs)
	assert.NotNil(t, retargeted, "with retarget the stored secret is reused, and the caller is told so")
	effective := map[string]any{}
	require.NoError(t, json.Unmarshal(merged, &effective))
	assert.Equal(t, "typed-host.invalid", effective["host"],
		"supplied data replaces the stored data")
	assert.Equal(t, "retyped-password", effective["password"],
		"a retyped secret overrides the stored one")
	assert.Equal(t, "stored-client-cert-key", effective["client_cert_key"],
		"with retarget a secret the browser cannot see falls back to storage")

	assert.Equal(t, secretPassword, resolvedSecrets(t, s, connID)["password"],
		"testing must never write anything back to the stored bag")
}

func TestConnectionSecrets_TestEndpointRejectsForeignSecretKey(t *testing.T) {
	s := requireStore(t)

	adminUsername := testutil.UniqueUsername(t)
	_ = testutil.CreateAdminUser(t, s, adminUsername, "p@ssword12")

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	adminClient := newCookieClient(t)
	loginAsUser(t, srv, adminClient, adminUsername, "p@ssword12")

	_, connSlug := createConnectionWithPassword(t, s, srv, adminClient, testutil.UniqueSlug(t, "conn"))

	resp, err := postJSON(t, srv, adminClient, "/ui/v1/connections/"+connSlug+"/test",
		map[string]any{"secrets": map[string]any{"kubeconfig": "not-a-clickhouse-secret"}})
	require.NoError(t, err)
	body := readAndClose(t, resp)
	env := decodeEnvelope(t, body)
	assert.False(t, env.Validation.Result)
	assert.Contains(t, env.Validation.Columns["kubeconfig"], "not a secret field",
		"the merged test applies the same secret-key validation as a write: %s", body)
}

func TestConnectionSecrets_FetchThroughEncryptedConnection(t *testing.T) {
	s := requireStore(t)

	adminUsername := testutil.UniqueUsername(t)
	_ = testutil.CreateAdminUser(t, s, adminUsername, "p@ssword12")

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	adminClient := newCookieClient(t)
	loginAsUser(t, srv, adminClient, adminUsername, "p@ssword12")

	connID, connSlug := createConnectionViaAPI(t, s, srv, adminClient, map[string]any{
		"kind":    "clickhouse",
		"slug":    testutil.UniqueSlug(t, "conn"),
		"name":    testutil.UniqueSlug(t, "conn"),
		"data":    json.RawMessage(`{"host":"127.0.0.1","port":1,"user":"u","ssl":false,"verify":true}`),
		"secrets": map[string]any{"password": secretPassword},
	})

	slug := "src-encrypted-" + testutil.UniqueSlug(t, "conn")
	_ = testutil.CreateSource(t, s, "clickhouse", slug, &connID)
	testutil.SetSourceConfig(t, s, slug, "ts",
		`{"ts":{"display_name":"Timestamp","type":"DateTime64(3)","autocomplete":false,"suggest":false,"jsonstring":false,"group_by":false,"values":[]},
		  "body":{"display_name":"Body","type":"String","autocomplete":false,"suggest":false,"jsonstring":false,"group_by":false,"values":[]}}`,
		`{"database":"logs","table":"events"}`)

	fetchBody := map[string]any{
		"columns": "ts, body",
		"from":    "now-1h",
		"to":      "now",
		"limit":   50,
	}

	resp, err := postJSON(t, srv, adminClient, "/ui/v1/sources/"+slug+"/data", fetchBody)
	require.NoError(t, err)
	body := readAndClose(t, resp)
	assert.NotContains(t, string(body), "internal server error",
		"a decryptable connection must reach the datasource, not fail resolution: %s", body)
	assert.NotContains(t, string(body), secretPassword,
		"datasource errors must never echo the resolved secret: %s", body)

	setSecretsColumn(t, s, connID, []byte(`{"keys":["password"],"envelope":{"v":99}}`))

	resp, err = postJSON(t, srv, adminClient, "/ui/v1/sources/"+slug+"/data", fetchBody)
	require.NoError(t, err)
	body = readAndClose(t, resp)
	env := decodeEnvelope(t, body)
	assert.False(t, env.Result)
	assert.Contains(t, env.Errors, "internal server error",
		"an undecryptable row fails generically: %s", body)
	assert.NotContains(t, string(body), "envelope",
		"the real cause is logged, not returned: %s", body)

	resp, err = adminClient.Get(srv.URL + "/ui/v1/connections/" + connSlug)
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
	var detail struct {
		Data connectionSecretsDetail `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &detail))
	assert.True(t, detail.Data.Secrets["password"].Set,
		"an undecryptable row still reads back so an admin can re-enter the credential")
}

func TestConnectionSecrets_UnparseableColumnReadsAsUnreadable(t *testing.T) {
	s := requireStore(t)

	adminUsername := testutil.UniqueUsername(t)
	_ = testutil.CreateAdminUser(t, s, adminUsername, "p@ssword12")

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	adminClient := newCookieClient(t)
	loginAsUser(t, srv, adminClient, adminUsername, "p@ssword12")

	connID, connSlug := createConnectionWithPassword(t, s, srv, adminClient, testutil.UniqueSlug(t, "conn"))
	setSecretsColumn(t, s, connID, []byte("this is not the secrets column shape"))

	resp, err := adminClient.Get(srv.URL + "/ui/v1/connections/" + connSlug)
	require.NoError(t, err)
	body := readAndClose(t, resp)
	var detail struct {
		Data struct {
			Secrets map[string]struct {
				Set        bool `json:"set"`
				Unreadable bool `json:"unreadable"`
			} `json:"secrets"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &detail))
	assert.True(t, detail.Data.Secrets["password"].Unreadable,
		"a corrupt column must not read back as a plain 'Not set': %s", body)
	assert.True(t, detail.Data.Secrets["client_cert_key"].Unreadable)
}

func TestConnectionSecrets_AKubeconfigPathReplacesTheContent(t *testing.T) {
	s := requireStore(t)
	adminUsername := testutil.UniqueUsername(t)
	_ = testutil.CreateAdminUser(t, s, adminUsername, "p@ssword12")

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	adminClient := newCookieClient(t)
	loginAsUser(t, srv, adminClient, adminUsername, "p@ssword12")

	allowed := filepath.Join(t.TempDir(), "config")
	require.NoError(t, os.WriteFile(allowed, []byte("apiVersion: v1"), 0o600))
	withKubeconfigPolicy(t, kubeconfig.Policy{Enabled: true, AllowedPaths: []string{allowed}})

	name := testutil.UniqueSlug(t, "conn")
	connID, connSlug := createConnectionViaAPI(t, s, srv, adminClient, map[string]any{
		"kind":    "kubernetes",
		"slug":    name,
		"name":    name,
		"data":    json.RawMessage(`{"auth_mode":"kubeconfig","kubeconfig_hash":"sent-by-client"}`),
		"secrets": map[string]any{"kubeconfig": secretKubeconfig},
	})
	path := "/ui/v1/connections/" + connSlug
	assert.Equal(t, sha256Hex(secretKubeconfig), storedKubeconfigHash(t, s, connID),
		"the server computes the hash and ignores the one sent")

	patch := func(data string, secrets map[string]any) (rbacResponseEnvelope, string) {
		t.Helper()
		body := map[string]any{"kind": "kubernetes", "slug": name, "name": name, "data": json.RawMessage(data)}
		if secrets != nil {
			body["secrets"] = secrets
		}
		resp, err := patchJSON(t, srv, adminClient, path, body)
		require.NoError(t, err)
		raw := readAndClose(t, resp)
		return decodeEnvelope(t, raw), string(raw)
	}

	env, body := patch(`{"auth_mode":"kubeconfig","kubeconfig_path":"/etc/hosts"}`, nil)
	assert.False(t, env.Validation.Result, body)
	assert.Contains(t, env.Validation.Columns["kubeconfig_path"], "outside the allowed paths: "+allowed)
	assert.NotContains(t, body, "kube-token-do-not-leak")
	assert.Equal(t, secretKubeconfig, resolvedSecrets(t, s, connID)["kubeconfig"],
		"the refused PATCH leaves the stored kubeconfig as it was")

	env, body = patch(`{"auth_mode":"kubeconfig","kubeconfig_path":"`+allowed+`"}`,
		map[string]any{"kubeconfig": "apiVersion: v1"})
	assert.False(t, env.Validation.Result, body)
	assert.Contains(t, env.Validation.Columns["kubeconfig"], "not both")

	env, body = patch(`{"auth_mode":"kubeconfig","kubeconfig_path":"`+allowed+`"}`, nil)
	require.True(t, env.Result && env.Validation.Result, body)
	resolved := resolvedSecrets(t, s, connID)
	assert.NotContains(t, resolved, "kubeconfig", "a move to a path deletes the stored content")
	assert.Equal(t, allowed, resolved["kubeconfig_path"])
	assert.Empty(t, storedKubeconfigHash(t, s, connID))

	withKubeconfigPolicy(t, kubeconfig.Policy{Enabled: false, AllowedPaths: []string{allowed}})
	env, body = patch(`{"auth_mode":"kubeconfig","kubeconfig_path":"`+allowed+`"}`, nil)
	assert.False(t, env.Validation.Result, body)
	assert.Contains(t, env.Validation.Columns["auth_mode"], "switched off in the server config")
}

func withKubeconfigPolicy(t *testing.T, p kubeconfig.Policy) {
	t.Helper()
	before := kubeconfig.CurrentPolicy()
	kubeconfig.SetPolicy(p)
	t.Cleanup(func() { kubeconfig.SetPolicy(before) })
}

func sha256Hex(v string) string {
	sum := sha256.Sum256([]byte(v))
	return hex.EncodeToString(sum[:])
}

func storedKubeconfigHash(t *testing.T, s store.Store, connID int64) string {
	t.Helper()
	row, err := s.GetConnection(context.Background(), connID)
	require.NoError(t, err)
	var data struct {
		Hash string `json:"kubeconfig_hash"`
	}
	require.NoError(t, json.Unmarshal(row.Data, &data))
	return data.Hash
}

func TestConnectionSecrets_UndecryptableRowIsRepairable(t *testing.T) {
	s := requireStore(t)

	adminUsername := testutil.UniqueUsername(t)
	_ = testutil.CreateAdminUser(t, s, adminUsername, "p@ssword12")

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	adminClient := newCookieClient(t)
	loginAsUser(t, srv, adminClient, adminUsername, "p@ssword12")

	name := testutil.UniqueSlug(t, "conn")
	connID, connSlug := createConnectionWithPassword(t, s, srv, adminClient, name)
	path := "/ui/v1/connections/" + connSlug

	setSecretsColumn(t, s, connID, []byte(`{"keys":["password"],"envelope":{"v":99}}`))

	resp, err := patchJSON(t, srv, adminClient, path, map[string]any{
		"kind":    "clickhouse",
		"slug":    name,
		"name":    name,
		"data":    json.RawMessage(validClickhouseData),
		"secrets": map[string]any{"password": "partial-only"},
	})
	require.NoError(t, err)
	body := readAndClose(t, resp)
	assert.False(t, decodeEnvelope(t, body).Result,
		"a partial patch still needs the stored bag, so it must keep failing loudly: %s", body)

	resp, err = patchJSON(t, srv, adminClient, path, map[string]any{
		"kind": "clickhouse",
		"slug": name,
		"name": name,
		"data": json.RawMessage(validClickhouseData),
		"secrets": map[string]any{
			"password":        "repaired-password",
			"client_cert_key": "repaired-key",
		},
	})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.True(t, decodeEnvelope(t, body).Result,
		"a patch supplying every secret key must reseal from the patch alone: %s", body)

	resolved := resolvedSecrets(t, s, connID)
	assert.Equal(t, "repaired-password", resolved["password"])
	assert.Equal(t, "repaired-key", resolved["client_cert_key"])
}

func TestConnectionSecrets_ConcurrentPatchKeepsBothSecrets(t *testing.T) {
	s := requireStore(t)

	adminUsername := testutil.UniqueUsername(t)
	_ = testutil.CreateAdminUser(t, s, adminUsername, "p@ssword12")

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	adminClient := newCookieClient(t)
	loginAsUser(t, srv, adminClient, adminUsername, "p@ssword12")

	name := testutil.UniqueSlug(t, "conn")
	connID, connSlug := createConnectionViaAPI(t, s, srv, adminClient, map[string]any{
		"kind": "clickhouse",
		"slug": name,
		"name": name,
		"data": json.RawMessage(validClickhouseData),
		"secrets": map[string]any{
			"password":        "password-initial",
			"client_cert_key": "key-initial",
		},
	})
	path := "/ui/v1/connections/" + connSlug
	csrf := testutil.EnsureCSRFToken(t, srv, adminClient)

	patch := func(secrets map[string]any) ([]byte, error) {
		payload, err := json.Marshal(map[string]any{
			"kind":    "clickhouse",
			"slug":    name,
			"name":    name,
			"data":    json.RawMessage(validClickhouseData),
			"secrets": secrets,
		})
		if err != nil {
			return nil, err
		}
		req, err := http.NewRequest(http.MethodPatch, srv.URL+path, bytes.NewReader(payload))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-CSRFToken", csrf)
		resp, err := adminClient.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		return io.ReadAll(resp.Body)
	}

	specs := []map[string]any{
		{"password": "password-rotated"},
		{"client_cert_key": "key-rotated"},
	}
	bodies := make([][]byte, len(specs))
	errs := make([]error, len(specs))
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range specs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			bodies[i], errs[i] = patch(specs[i])
		}(i)
	}
	close(start)
	wg.Wait()

	for i := range specs {
		require.NoError(t, errs[i])
		require.True(t, decodeEnvelope(t, bodies[i]).Result,
			"concurrent PATCH %d must succeed: %s", i, bodies[i])
	}

	resolved := resolvedSecrets(t, s, connID)
	assert.Equal(t, "password-rotated", resolved["password"],
		"a concurrent PATCH of a sibling key must not silently discard this one")
	assert.Equal(t, "key-rotated", resolved["client_cert_key"],
		"a concurrent PATCH of a sibling key must not silently discard this one")
}

func TestConnectionSecrets_UpdateTakesRowLock(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()

	slug := testutil.UniqueSlug(t, "conn")
	row, err := s.CreateConnection(ctx, store.CreateConnectionParams{
		Kind: "clickhouse",
		Slug: slug,
		Name: slug,
		Data: json.RawMessage(validClickhouseData),
	})
	require.NoError(t, err)
	cleanupConnection(t, s, row.ID)

	locked := make(chan struct{})
	release := make(chan struct{})
	held := make(chan error, 1)
	go func() {
		held <- s.WithTx(ctx, func(tx store.Store) error {
			if _, err := tx.GetConnectionForUpdate(ctx, row.ID); err != nil {
				return err
			}
			close(locked)
			<-release
			return nil
		})
	}()
	<-locked

	waitCtx, cancel := context.WithTimeout(ctx, 750*time.Millisecond)
	defer cancel()
	err = s.WithTx(waitCtx, func(tx store.Store) error {
		_, err := tx.GetConnectionForUpdate(waitCtx, row.ID)
		return err
	})
	assert.Error(t, err,
		"a second updater must block on the row lock instead of reading a stale row")

	close(release)
	require.NoError(t, <-held)
}
