package integration

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/testutil"
)

func TestUIConfig_ReturnsFrontendDefaults(t *testing.T) {
	s := requireStore(t)

	username := testutil.UniqueUsername(t)
	_ = testutil.CreateLocalUser(t, s, username, "p@ssword12")

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)

	client := newCookieClient(t)
	loginAsUser(t, srv, client, username, "p@ssword12")

	resp, err := client.Get(srv.URL + "/ui/v1/config")
	require.NoError(t, err)
	body := readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, "config must 200: %s", body)

	var env struct {
		Result bool `json:"result"`
		Data   struct {
			GitHubURL     string `json:"github_url"`
			ShowGitHubURL bool   `json:"show_github_url"`
			DocsURL       string `json:"docs_url"`
			ShowDocsURL   bool   `json:"show_docs_url"`
			BaseURL       string `json:"base_url"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &env))
	require.True(t, env.Result)
	assert.Equal(t, "https://github.com/iamtelescope/telescope", env.Data.GitHubURL)
	assert.Equal(t, "https://docs.iamtelescope.net", env.Data.DocsURL)
	assert.False(t, env.Data.ShowGitHubURL,
		"default for show_github_url is false")
	assert.True(t, env.Data.ShowDocsURL,
		"default for show_docs_url is true — the SPA uses this to render the docs link")
	assert.Empty(t, env.Data.BaseURL)
}

func TestUIConfig_RequiresAuth(t *testing.T) {
	s := requireStore(t)
	engine := testutil.NewRouter(t, s)
	srv, client := testutil.NewServer(t, engine)

	resp, err := client.Get(srv.URL + "/ui/v1/config")
	require.NoError(t, err)
	body := readAndClose(t, resp)

	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode,
		"/ui/v1/config must 401 without a session: %s", body)
	assert.Contains(t, resp.Header.Get("Content-Type"), "application/json")
}
