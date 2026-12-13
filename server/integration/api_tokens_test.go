package integration

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/common"
	pgstore "github.com/iamtelescope/telescope/internal/store/postgres"
	"github.com/iamtelescope/telescope/internal/testutil"
)

type apiTokenEntry struct {
	Slug    string `json:"slug"`
	Token   string `json:"token"`
	Created string `json:"created"`
	Name    string `json:"name"`
}

func TestAPITokens_FullParity(t *testing.T) {
	s := requireStore(t)

	aliceU := testutil.UniqueUsername(t)
	bobU := testutil.UniqueUsername(t)
	_ = testutil.CreateLocalUser(t, s, aliceU, "p@ssword12")
	bob := testutil.CreateLocalUser(t, s, bobU, "p@ssword12")

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	aliceClient := newCookieClient(t)
	loginAsUser(t, srv, aliceClient, aliceU, "p@ssword12")

	resp, err := aliceClient.Get(srv.URL + "/ui/v1/auth/api-tokens")
	require.NoError(t, err)
	body := readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode)

	var listEnv struct {
		Result bool `json:"result"`
		Data   struct {
			Items []apiTokenEntry `json:"items"`
			Total int             `json:"total"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &listEnv))
	require.True(t, listEnv.Result)
	assert.Empty(t, listEnv.Data.Items,
		"fresh user must see an empty list (items:[], NOT null)")
	assert.Contains(t, string(body), `"items":[]`,
		"empty list must marshal as [], not null (SPA iterates it)")

	resp, err = postJSON(t, srv, aliceClient, "/ui/v1/auth/api-tokens",
		map[string]string{"name": "ci-bot"})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, "create must 200: %s", body)

	var createEnv struct {
		Result   bool          `json:"result"`
		Messages []string      `json:"messages"`
		Data     apiTokenEntry `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &createEnv))
	require.True(t, createEnv.Result)
	assert.Contains(t, createEnv.Messages, "API token ci-bot has been created",
		"Documented message wording, name interpolated")
	assert.Equal(t, "ci-bot", createEnv.Data.Name)
	assert.True(t, common.IsAPITokenFormat(createEnv.Data.Token),
		"tlsc_ followed by 40 hex chars, got %q", createEnv.Data.Token)

	assert.Len(t, createEnv.Data.Created, 20,
		"created timestamp must be format YYYY-MM-DDTHH:MM:SSZ")
	assert.Equal(t, "Z", string(createEnv.Data.Created[19]),
		"created must end in literal Z (no offset suffix)")

	aliceTokenSlug := createEnv.Data.Slug
	require.NotEmpty(t, aliceTokenSlug)
	assert.NotContains(t, string(body), `"id"`, "database keys stay inside the server")
	assert.NotContains(t, string(body), `"user"`, "the owner is the caller; no number names them")

	resp, err = postJSON(t, srv, aliceClient, "/ui/v1/auth/api-tokens",
		map[string]string{"name": ""})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	env := decodeEnvelope(t, body)
	assert.False(t, env.Validation.Result)
	assert.Equal(t, "name is required", env.Validation.Columns["name"])
	assert.Equal(t, "name is required", env.Validation.Fields["name"],
		"validation.fields mirrors columns")

	resp, err = aliceClient.Get(srv.URL + "/ui/v1/auth/api-tokens")
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.NoError(t, json.Unmarshal(body, &listEnv))
	require.Len(t, listEnv.Data.Items, 1)
	assert.Equal(t, 1, listEnv.Data.Total)
	assert.Equal(t, "ci-bot", listEnv.Data.Items[0].Name)
	assert.Equal(t, aliceTokenSlug, listEnv.Data.Items[0].Slug)
	assert.Empty(t, listEnv.Data.Items[0].Token,
		"list must not expose the token value — only a hash is stored")

	bobClient := newCookieClient(t)
	loginAsUser(t, srv, bobClient, bobU, "p@ssword12")
	resp, err = postJSON(t, srv, bobClient, "/ui/v1/auth/api-tokens",
		map[string]string{"name": "bob-only"})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	var bobCreate struct {
		Data apiTokenEntry `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &bobCreate))
	require.NotEqual(t, "", bobCreate.Data.Token,
		"create still returns the raw token once")
	bobTokenSlug := bobCreate.Data.Slug
	require.NotEmpty(t, bobTokenSlug)

	resp, err = postJSON(t, srv, aliceClient, "/ui/v1/auth/api-tokens/delete",
		map[string]any{"slugs": []string{bobTokenSlug}})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.True(t, decodeEnvelope(t, body).Result,
		"delete request must succeed even when no rows match (idempotent)")

	assert.Equal(t, 1, tokenCountForUser(t, s, bob.ID),
		"cross-user delete attempt must NOT have removed Bob's token")

	resp, err = postJSON(t, srv, aliceClient, "/ui/v1/auth/api-tokens/delete",
		map[string]any{"slugs": []string{aliceTokenSlug}})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.True(t, decodeEnvelope(t, body).Result)

	resp, err = aliceClient.Get(srv.URL + "/ui/v1/auth/api-tokens")
	require.NoError(t, err)
	body = readAndClose(t, resp)
	listEnv.Data.Items = nil
	require.NoError(t, json.Unmarshal(body, &listEnv))
	assert.Empty(t, listEnv.Data.Items)

	resp, err = postJSON(t, srv, aliceClient, "/ui/v1/auth/api-tokens/delete",
		map[string]any{"slugs": []string{}})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.True(t, decodeEnvelope(t, body).Result)
}

func TestAPITokens_UnauthGuard(t *testing.T) {
	s := requireStore(t)
	engine := testutil.NewRouter(t, s)
	srv, client := testutil.NewServer(t, engine)

	resp, err := client.Get(srv.URL + "/ui/v1/auth/api-tokens")
	require.NoError(t, err)
	body := readAndClose(t, resp)
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode, "unauth GET must 401: %s", body)

	resp, err = postJSON(t, srv, client, "/ui/v1/auth/api-tokens",
		map[string]string{"name": "x"})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode, "unauth POST must 401: %s", body)
}

func tokenCountForUser(t *testing.T, s any, userID int64) int {
	t.Helper()
	ss, ok := s.(*pgstore.Store)
	if !ok {
		t.Fatalf("tokenCountForUser: unsupported store type %T", s)
	}
	var n int
	err := ss.Pool().QueryRow(context.Background(),
		`SELECT count(*)::int FROM api_tokens WHERE user_id = $1`, userID).Scan(&n)
	require.NoError(t, err)
	return n
}
