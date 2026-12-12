package integration

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

type uiV1RoleBinding struct {
	User *struct {
		Username  string `json:"username"`
		FirstName string `json:"first_name"`
		LastName  string `json:"last_name"`
		IsActive  bool   `json:"is_active"`
	} `json:"user"`
	Group *struct {
		Slug string `json:"slug"`
		Name string `json:"name"`
	} `json:"group"`
	Role string `json:"role"`
}

func TestUIv1Connections_AuthGate(t *testing.T) {
	s := requireStore(t)
	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)

	resp, err := http.Get(srv.URL + "/ui/v1/connections")
	require.NoError(t, err)
	body := readAndClose(t, resp)
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode,
		"unauthenticated /ui/v1/connections must 401: %s", body)
}

func TestUIv1Connections_FullParity(t *testing.T) {
	s := requireStore(t)

	adminUsername := testutil.UniqueUsername(t)
	nonAdminUsername := testutil.UniqueUsername(t)
	groupName := testutil.UniqueGroupName(t)
	admin := testutil.CreateAdminUser(t, s, adminUsername, "p@ssword12")
	nonAdmin := testutil.CreateLocalUser(t, s, nonAdminUsername, "p@ssword12")
	_ = admin
	_ = nonAdmin
	groupID := testutil.CreateGroup(t, s, groupName)
	_ = groupID

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)

	adminClient := newCookieClient(t)
	loginAsUser(t, srv, adminClient, adminUsername, "p@ssword12")

	nonAdminClient := newCookieClient(t)
	loginAsUser(t, srv, nonAdminClient, nonAdminUsername, "p@ssword12")

	resp, err := adminClient.Get(srv.URL + "/ui/v1/connections")
	require.NoError(t, err)
	body := readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, "list must 200: %s", body)
	var listEnv struct {
		Data struct {
			Items []connectionListEntry `json:"items"`
			Total int                   `json:"total"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &listEnv))
	assert.Empty(t, listEnv.Data.Items, "fresh DB has zero connections")
	assert.Zero(t, listEnv.Data.Total)
	assert.Contains(t, string(body), `"items":[]`,
		"empty list must marshal as [] not null (SPA iterates the array)")

	resp, err = postJSON(t, srv, adminClient, "/ui/v1/connections",
		map[string]any{
			"kind":        "clickhouse",
			"slug":        "prod-ch",
			"name":        "prod-ch",
			"description": "primary",
			"data":        json.RawMessage(validClickhouseData),
		})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, "create must 200: %s", body)
	env := decodeEnvelope(t, body)
	require.True(t, env.Result, "create envelope must succeed: %s", body)
	var created struct {
		Slug string `json:"slug"`
	}
	require.NoError(t, json.Unmarshal(env.Data, &created))
	require.Equal(t, "prod-ch", created.Slug, "create must echo the new slug")

	connRow, err := s.GetConnectionBySlug(context.Background(), created.Slug)
	require.NoError(t, err)

	req, err := http.NewRequest(http.MethodPost, srv.URL+"/ui/v1/connections", nil)
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	resp, err = adminClient.Do(req)
	require.NoError(t, err)
	body = readAndClose(t, resp)
	assert.Equal(t, http.StatusForbidden, resp.StatusCode,
		"POST without X-CSRFToken must 403 via CSRF middleware: %s", body)

	resp, err = adminClient.Get(srv.URL + "/ui/v1/connections")
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.NoError(t, json.Unmarshal(body, &listEnv))
	require.Len(t, listEnv.Data.Items, 1)
	for _, expected := range []string{"read", "edit", "delete", "use", "grant"} {
		assert.Contains(t, listEnv.Data.Items[0].Permissions, expected,
			"admin gets full perms via global → connection mapping")
	}

	usable := func(client *http.Client) []connectionListEntry {
		resp, err := client.Get(srv.URL + "/ui/v1/connections?access=use")
		require.NoError(t, err)
		body := readAndClose(t, resp)
		require.Equal(t, http.StatusOK, resp.StatusCode, "access=use must 200: %s", body)
		var env struct {
			Data struct {
				Items []connectionListEntry `json:"items"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(body, &env))
		return env.Data.Items
	}
	adminUsable := usable(adminClient)
	require.Len(t, adminUsable, 1)
	assert.Contains(t, adminUsable[0].Permissions, "use",
		"access=use rows must include `use` in per-row perms")
	assert.Empty(t, usable(nonAdminClient),
		"non-admin without USE bindings must see no usable connections")

	resp, err = nonAdminClient.Get(srv.URL + "/ui/v1/connections")
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.NoError(t, json.Unmarshal(body, &listEnv))
	assert.Empty(t, listEnv.Data.Items,
		"non-admin without READ bindings must see no connections")

	resp, err = adminClient.Get(srv.URL + "/ui/v1/connections/" + created.Slug)
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var detail struct {
		Data connectionDetail `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &detail))
	assert.Equal(t, "prod-ch", detail.Data.Name)
	assert.JSONEq(t, validClickhouseData, string(detail.Data.Data))

	resp, err = nonAdminClient.Get(srv.URL + "/ui/v1/connections/" + created.Slug)
	require.NoError(t, err)
	body = readAndClose(t, resp)
	env = decodeEnvelope(t, body)
	assert.Contains(t, env.Errors, "connection not found or you have no permission to read it")

	resp, err = patchJSON(t, srv, nonAdminClient,
		"/ui/v1/connections/"+created.Slug,
		map[string]any{
			"kind": "clickhouse", "slug": "prod-ch", "name": "renamed",
			"data": json.RawMessage(validClickhouseData),
		})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	env = decodeEnvelope(t, body)
	assert.Contains(t, env.Errors, "connection not found or you have no permission to read it",
		"a connection the caller cannot read looks missing to an edit too")

	resp, err = patchJSON(t, srv, adminClient,
		"/ui/v1/connections/"+created.Slug,
		map[string]any{
			"kind": "clickhouse", "slug": "prod-ch", "name": "prod-ch-renamed",
			"data": json.RawMessage(validClickhouseData),
		})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	env = decodeEnvelope(t, body)
	require.True(t, env.Result, "admin PATCH must succeed: %s", body)

	resp, err = patchJSON(t, srv, adminClient,
		"/ui/v1/connections/"+created.Slug,
		map[string]any{
			"kind": "clickhouse", "slug": "prod-ch-moved", "name": "prod-ch-renamed",
			"data": json.RawMessage(validClickhouseData),
		})
	require.NoError(t, err)
	env = decodeEnvelope(t, readAndClose(t, resp))
	assert.False(t, env.Validation.Result, "a connection slug never changes")
	assert.Equal(t, "slug cannot be changed", env.Validation.Columns["slug"])
	_, err = s.GetConnectionBySlug(context.Background(), "prod-ch-moved")
	assert.ErrorIs(t, err, store.ErrNotFound)

	resp, err = patchJSON(t, srv, adminClient,
		"/ui/v1/connections/"+created.Slug,
		map[string]any{
			"kind": "clickhouse", "name": "prod-ch-renamed",
			"data": json.RawMessage(validClickhouseData),
		})
	require.NoError(t, err)
	env = decodeEnvelope(t, readAndClose(t, resp))
	require.True(t, env.Result, "a PATCH that leaves the slug out keeps it")

	resp, err = nonAdminClient.Get(srv.URL +
		"/ui/v1/connections/" + created.Slug + "/role-bindings")
	require.NoError(t, err)
	body = readAndClose(t, resp)
	env = decodeEnvelope(t, body)
	assert.Contains(t, env.Errors, "connection not found or you have no permission to read it")

	resp, err = adminClient.Get(srv.URL +
		"/ui/v1/connections/" + created.Slug + "/role-bindings?subject=user")
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, body)
	var rbEnv struct {
		Data struct {
			Items []uiV1RoleBinding `json:"items"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &rbEnv))
	require.NotEmpty(t, rbEnv.Data.Items, "creator's owner binding must be present")
	found := false
	for _, b := range rbEnv.Data.Items {
		if b.User != nil && b.User.Username == adminUsername && b.Role == "tlsc-owner" {
			found = true
			assert.Equal(t, adminUsername, b.User.Username)
			assert.Equal(t, admin.FirstName, b.User.FirstName)
			assert.Equal(t, admin.LastName, b.User.LastName)
			assert.True(t, b.User.IsActive)
		}
	}
	assert.True(t, found, "owner binding for admin must be in the list")

	resp, err = postJSON(t, srv, adminClient,
		"/ui/v1/connections/"+created.Slug+"/grant-role",
		map[string]any{
			"subject": map[string]string{"kind": "user", "name": "nobody-user"},
			"role":    "tlsc-viewer",
		})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	env = decodeEnvelope(t, body)
	assert.False(t, env.Validation.Result)
	assert.Contains(t, env.Validation.Columns["subject"], "user")
	assert.Contains(t, env.Validation.Columns["subject"], "not found")

	resp, err = postJSON(t, srv, adminClient,
		"/ui/v1/connections/"+created.Slug+"/grant-role",
		map[string]any{
			"subject": map[string]string{"kind": "user", "name": nonAdminUsername},
			"role":    "superuser",
		})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	env = decodeEnvelope(t, body)
	assert.False(t, env.Validation.Result)
	assert.Contains(t, env.Validation.Columns["role"], "unknown connection role")

	resp, err = postJSON(t, srv, adminClient,
		"/ui/v1/connections/"+created.Slug+"/grant-role",
		map[string]any{
			"subject": map[string]string{"kind": "user", "name": nonAdminUsername},
			"role":    "tlsc-viewer",
		})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	env = decodeEnvelope(t, body)
	require.True(t, env.Result, "grant-role must succeed: %s", body)
	assert.Contains(t, env.Messages, "Role has been granted")

	resp, err = postJSON(t, srv, adminClient,
		"/ui/v1/connections/"+created.Slug+"/grant-role",
		map[string]any{
			"subject": map[string]string{"kind": "user", "name": nonAdminUsername},
			"role":    "tlsc-viewer",
		})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	env = decodeEnvelope(t, body)
	require.True(t, env.Result)

	assert.NotEmpty(t, env.Messages, "second grant must still emit a message")

	resp, err = nonAdminClient.Get(srv.URL +
		"/ui/v1/connections/" + created.Slug)
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.NoError(t, json.Unmarshal(body, &detail))
	assert.Equal(t, "prod-ch-renamed", detail.Data.Name)

	resp, err = postJSON(t, srv, adminClient,
		"/ui/v1/connections/"+created.Slug+"/grant-role",
		map[string]any{
			"subject": map[string]string{"kind": "group", "name": groupName},
			"role":    "tlsc-user",
		})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	env = decodeEnvelope(t, body)
	require.True(t, env.Result, "group grant must succeed: %s", body)

	resp, err = adminClient.Get(srv.URL +
		"/ui/v1/connections/" + created.Slug + "/role-bindings?subject=group")
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.NoError(t, json.Unmarshal(body, &rbEnv))
	groupFound := false
	for _, b := range rbEnv.Data.Items {
		assert.Nil(t, b.User, "subject=group lists group bindings only")
		if b.Group != nil && b.Group.Slug == groupName && b.Role == "tlsc-user" {
			groupFound = true
			assert.Equal(t, groupName, b.Group.Name)
		}
	}
	assert.True(t, groupFound, "group binding must surface in /role-bindings list")

	resp, err = postJSON(t, srv, adminClient,
		"/ui/v1/connections/"+created.Slug+"/revoke-role",
		map[string]any{
			"subject": map[string]string{"kind": "user", "name": nonAdminUsername},
			"role":    "tlsc-viewer",
		})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	env = decodeEnvelope(t, body)
	require.True(t, env.Result, "revoke-role must succeed: %s", body)
	assert.Contains(t, env.Messages, "Grant has been revoked")

	resp, err = postJSON(t, srv, adminClient,
		"/ui/v1/connections/"+created.Slug+"/revoke-role",
		map[string]any{
			"subject": map[string]string{"kind": "user", "name": nonAdminUsername},
			"role":    "tlsc-viewer",
		})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	env = decodeEnvelope(t, body)
	require.True(t, env.Result)
	assert.Contains(t, env.Messages, "Grant does not exist")

	resp, err = postJSON(t, srv, nonAdminClient,
		"/ui/v1/connections/"+created.Slug+"/revoke-role",
		map[string]any{
			"subject": map[string]string{"kind": "user", "name": nonAdminUsername},
			"role":    "tlsc-viewer",
		})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	env = decodeEnvelope(t, body)
	assert.Contains(t, env.Errors, "connection not found or you have no permission to read it")

	resp, err = deleteRequest(t, srv, adminClient,
		"/ui/v1/connections/"+created.Slug)
	require.NoError(t, err)
	body = readAndClose(t, resp)
	env = decodeEnvelope(t, body)
	require.True(t, env.Result, "admin DELETE must succeed: %s", body)
	assert.Contains(t, env.Messages, "connection deleted")
	assert.Zero(t, connectionsCount(t, s, connRow.ID),
		"row must be gone after admin DELETE")
}

func TestUIv1Connections_UnknownSlug(t *testing.T) {
	s := requireStore(t)
	username := testutil.UniqueUsername(t)
	_ = testutil.CreateAdminUser(t, s, username, "p@ssword12")

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)

	client := newCookieClient(t)
	loginAsUser(t, srv, client, username, "p@ssword12")

	for _, path := range []string{
		"/ui/v1/connections/no-such-connection",
		"/ui/v1/connections/no-such-connection/role-bindings",
	} {
		resp, err := client.Get(srv.URL + path)
		require.NoError(t, err)
		body := readAndClose(t, resp)
		env := decodeEnvelope(t, body)
		assert.Contains(t, env.Errors, "connection not found or you have no permission to read it",
			"an unknown slug on %s must surface as an error envelope, not a 4xx, got: %s", path, body)
	}
}

var _ = func(t *testing.T, srv *httptest.Server, c *http.Client, p string, b any) (*http.Response, error) {
	return postJSON(t, srv, c, p, b)
}
