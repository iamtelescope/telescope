package integration

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/testutil"
	"github.com/iamtelescope/telescope/internal/version"
)

func TestUIVersion_AnyAuthenticatedUser(t *testing.T) {
	s := requireStore(t)

	username := testutil.UniqueUsername(t)
	_ = testutil.CreateLocalUser(t, s, username, "p@ssword12")

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)

	client := newCookieClient(t)
	loginAsUser(t, srv, client, username, "p@ssword12")

	resp, err := client.Get(srv.URL + "/ui/v1/version")
	require.NoError(t, err)
	body := readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode,
		"a plain user holds no RBAC permission and must still read the version: %s", body)

	var env struct {
		Result bool `json:"result"`
		Data   struct {
			Version string `json:"version"`
			Commit  string `json:"commit"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &env))
	require.True(t, env.Result)
	assert.Equal(t, version.Version, env.Data.Version,
		"the endpoint must report what the binary was stamped with, not a literal")
	assert.Equal(t, version.Commit, env.Data.Commit)
	assert.NotEmpty(t, env.Data.Version,
		"an unstamped build still reports something -- `dev` -- rather than an empty string")
}

func TestUIVersion_RequiresASession(t *testing.T) {
	s := requireStore(t)

	engine := testutil.NewRouter(t, s)
	srv, client := testutil.NewServer(t, engine)

	resp, err := client.Get(srv.URL + "/ui/v1/version")
	require.NoError(t, err)
	body := readAndClose(t, resp)
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode,
		"the build is not something an anonymous caller may read: %s", body)
}
