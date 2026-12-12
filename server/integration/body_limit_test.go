package integration

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/testutil"
	"github.com/iamtelescope/telescope/internal/web/middleware"
)

func bodyLimitServer(t *testing.T) (*httptest.Server, *http.Client) {
	t.Helper()
	s := requireStore(t)
	admin := testutil.CreateAdminUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	srv, _ := testutil.NewServer(t, testutil.NewRouter(t, s))
	return srv, sessionFor(t, srv, admin)
}

// Every JSON handler used to read whatever it was sent, and most of them bind
// the body before they know whether the caller may touch the object at all.
func TestBodyLimit_OversizedRequestIsRefusedUnparsed(t *testing.T) {
	srv, client := bodyLimitServer(t)

	resp, err := postJSON(t, srv, client, "/ui/v1/connections", map[string]any{
		"kind":        "clickhouse",
		"slug":        "past-the-ceiling",
		"name":        "past-the-ceiling",
		"description": strings.Repeat("x", middleware.MaxBodyBytes+1),
		"data":        json.RawMessage(validClickhouseData),
	})
	require.NoError(t, err)
	body := readAndClose(t, resp)
	env := decodeEnvelope(t, body)
	assert.False(t, env.Result, "a body past the ceiling must not be parsed: %s", body)
	assert.Contains(t, env.Errors, "invalid request body")

	resp, err = client.Get(srv.URL + "/ui/v1/connections?q=past-the-ceiling")
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.NotContains(t, string(body), "past-the-ceiling",
		"nothing from a refused body may reach the database")
}

// The ceiling is sized for a kubeconfig, so a payload of that order still has
// to be read. Left invalid on purpose: reaching validation is the proof that
// the body was parsed, and it leaves nothing behind for the next test.
func TestBodyLimit_KubeconfigSizedRequestIsStillParsed(t *testing.T) {
	srv, client := bodyLimitServer(t)

	resp, err := postJSON(t, srv, client, "/ui/v1/connections", map[string]any{
		"kind":        "clickhouse",
		"slug":        "Under_The_Ceiling",
		"name":        "under-the-ceiling",
		"description": strings.Repeat("x", middleware.MaxBodyBytes-4096),
		"data":        json.RawMessage(validClickhouseData),
	})
	require.NoError(t, err)
	body := readAndClose(t, resp)
	env := decodeEnvelope(t, body)
	assert.NotContains(t, env.Errors, "invalid request body",
		"a body under the ceiling must be read, not refused: %s", body)
	assert.Contains(t, string(body), "slug",
		"the request must have reached field validation")
}
