package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/auth"
	"github.com/iamtelescope/telescope/internal/store"
	pgstore "github.com/iamtelescope/telescope/internal/store/postgres"
	"github.com/iamtelescope/telescope/internal/testutil"
)

const validDockerConnectionData = `{"address":"unix:///var/run/docker.sock"}`

// Sources created through the API are not registered with the store fixtures,
// and a leftover row breaks every test that asserts on the whole table.
func cleanupSourceSlug(t *testing.T, s store.Store, slug string) {
	t.Helper()
	t.Cleanup(func() {
		_, _ = s.(*pgstore.Store).Pool().Exec(context.Background(),
			`DELETE FROM sources WHERE slug = $1`, slug)
	})
}

func clickhouseSourceBody(slug, connID string) map[string]any {
	return map[string]any{
		"kind":                   "clickhouse",
		"slug":                   slug,
		"name":                   slug,
		"description":            "",
		"time_column":            "ts",
		"date_column":            "",
		"severity_column":        "severity",
		"default_chosen_columns": []string{"ts", "body"},
		"columns":                json.RawMessage(validClickhouseColumns),
		"connection":             connID,
		"data":                   json.RawMessage(validClickhouseSourceData),
	}
}

// The connection id is a foreign key, which proves the row exists and nothing
// else. Binding a ClickHouse source to a Docker connection used to persist
// happily and then fail at query time with an error about the configuration,
// several steps away from the mistake. The wizard picks matching kinds, but
// that is the UI being careful rather than the domain holding an invariant,
// and both APIs go through this service.
func TestSources_RejectsMismatchedConnectionKind(t *testing.T) {
	s := requireStore(t)

	admin := testutil.CreateAdminUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	dockerConn := testutil.CreateConnection(t, s, "docker",
		testutil.UniqueGroupName(t), validDockerConnectionData)

	srv, _ := testutil.NewServer(t, testutil.NewRouter(t, s))
	client := sessionFor(t, srv, admin)

	cleanupSourceSlug(t, s, "mismatched-kind")
	resp, err := postJSON(t, srv, client, "/ui/v1/sources",
		clickhouseSourceBody("mismatched-kind", testutil.ConnectionSlug(t, s, dockerConn)))
	require.NoError(t, err)
	body := readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, body)

	env := decodeEnvelope(t, body)
	assert.False(t, env.Validation.Result,
		"a clickhouse source on a docker connection must be refused: %s", body)
	assert.Contains(t, env.Validation.Fields["connection"], "docker",
		"the error should name the mismatch rather than surface later as a query failure")

	_, err = s.GetSourceBySlug(context.Background(), "mismatched-kind")
	assert.ErrorIs(t, err, store.ErrNotFound, "a refused create must leave nothing behind")
}

func TestSources_AcceptsMatchingConnectionKind(t *testing.T) {
	s := requireStore(t)

	admin := testutil.CreateAdminUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	chConn := testutil.CreateConnection(t, s, "clickhouse",
		testutil.UniqueGroupName(t), validClickhouseData)

	srv, _ := testutil.NewServer(t, testutil.NewRouter(t, s))
	client := sessionFor(t, srv, admin)

	cleanupSourceSlug(t, s, "matching-kind")
	resp, err := postJSON(t, srv, client, "/ui/v1/sources",
		clickhouseSourceBody("matching-kind", testutil.ConnectionSlug(t, s, chConn)))
	require.NoError(t, err)
	body := readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, body)

	env := decodeEnvelope(t, body)
	assert.True(t, env.Result, "a matching pair must still be accepted: %s", body)
}

// GetSchema picks its adapter from the caller's `kind` and its credentials
// from a connection id, so the two have to be reconciled before the secrets
// are decrypted and handed over.
func TestServices_SchemaRejectsMismatchedConnectionKind(t *testing.T) {
	s := requireStore(t)

	admin := testutil.CreateAdminUser(t, s, testutil.UniqueUsername(t), "p@ssword12")

	dockerConn := testutil.CreateConnection(t, s, "docker",
		testutil.UniqueGroupName(t), validDockerConnectionData)

	srv, _ := testutil.NewServer(t, testutil.NewRouter(t, s))

	status, body := sessionPostJSON(t, srv, admin.Username, "p@ssword12",
		"/ui/v1/services/get-source-schema/clickhouse", map[string]any{
			"connection": testutil.ConnectionSlug(t, s, dockerConn),
			"database":   "logs",
			"table":      "events",
		})
	require.Equal(t, http.StatusOK, status, body)
	assert.Contains(t, body, `"result":false`,
		"a clickhouse schema request against a docker connection must be refused: %s", body)
	assert.Contains(t, body, "docker", "the error should name the mismatch: %s", body)
}

// /ui/v1 is session-authenticated with a CSRF header, and the integration
// package has no helper for that shape yet.
func sessionPostJSON(t *testing.T, srv *httptest.Server, username, password, path string, payload any) (int, string) {
	t.Helper()
	client := newCookieClient(t)
	csrf := testutil.EnsureCSRFToken(t, srv, client)

	form := url.Values{
		"username":         {username},
		"password":         {password},
		auth.CSRFFormField: {csrf},
	}
	req, err := http.NewRequest(http.MethodPost, srv.URL+"/login", strings.NewReader(form.Encode()))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := client.Do(req)
	require.NoError(t, err)
	resp.Body.Close()
	require.Equal(t, http.StatusSeeOther, resp.StatusCode, "login must succeed before the request under test")

	raw, err := json.Marshal(payload)
	require.NoError(t, err)
	req, err = http.NewRequest(http.MethodPost, srv.URL+path, bytes.NewReader(raw))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(auth.CSRFHeaderName, csrf)

	resp, err = client.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	out, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, string(out)
}
