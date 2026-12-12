package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/common"
	pgstore "github.com/iamtelescope/telescope/internal/store/postgres"
	"github.com/iamtelescope/telescope/internal/testutil"
)

type rbacGroupEntry struct {
	Slug      string `json:"slug"`
	Name      string `json:"name"`
	UserCount int    `json:"user_count"`
	Users     []struct {
		Username  string `json:"username"`
		FirstName string `json:"first_name"`
		LastName  string `json:"last_name"`
		IsActive  bool   `json:"is_active"`
	} `json:"users"`
	Roles []string `json:"roles"`
}

type rbacSimpleGroupEntry struct {
	Slug string `json:"slug"`
	Name string `json:"name"`
}

type rbacResponseEnvelope struct {
	Result     bool            `json:"result"`
	Data       json.RawMessage `json:"data"`
	Messages   []string        `json:"messages"`
	Errors     []string        `json:"errors"`
	Validation struct {
		Result   bool              `json:"result"`
		Fields   map[string]string `json:"fields"`
		Columns  map[string]string `json:"columns"`
		NonField []string          `json:"non_field"`
	} `json:"validation"`
}

func TestRBACGroups_FullParity(t *testing.T) {
	s := requireStore(t)

	adminUsername := testutil.UniqueUsername(t)
	nonAdminUsername := testutil.UniqueUsername(t)
	groupName := testutil.UniqueGroupName(t)

	admin := testutil.CreateAdminUser(t, s, adminUsername, "p@ssword12")
	nonAdmin := testutil.CreateLocalUser(t, s, nonAdminUsername, "p@ssword12")
	grantSubjectPicker(t, s, nonAdmin.ID)
	groupID := testutil.CreateGroup(t, s, groupName)

	testutil.AddUserToGroup(t, s, admin.ID, groupID)
	testutil.AddGlobalRoleBinding(t, s, groupID, "tlsc-admin")

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)

	nonAdminClient := newCookieClient(t)
	loginAsUser(t, srv, nonAdminClient, nonAdminUsername, "p@ssword12")

	resp, err := nonAdminClient.Get(srv.URL + "/ui/v1/rbac/simple-groups?q=" + url.QueryEscape(groupName))
	require.NoError(t, err)
	body := readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode,
		"simple-groups must be available to someone who can grant: %s", body)

	var simpleEnv struct {
		Result bool `json:"result"`
		Data   struct {
			Items []rbacSimpleGroupEntry `json:"items"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &simpleEnv))
	require.True(t, simpleEnv.Result)
	requireGroupNameInList(t, simpleEnv.Data.Items, groupName)

	resp, err = nonAdminClient.Get(srv.URL + "/ui/v1/rbac/groups")
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.Equal(t, http.StatusForbidden, resp.StatusCode,
		"global_read_group gate must 403 non-admins on /groups: %s", body)

	testutil.AddUserToGroup(t, s, nonAdmin.ID, groupID)

	adminClient := newCookieClient(t)
	loginAsUser(t, srv, adminClient, adminUsername, "p@ssword12")

	resp, err = adminClient.Get(srv.URL + "/ui/v1/rbac/groups?q=" + url.QueryEscape(groupName))
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode,
		"admin must reach /rbac/groups: %s", body)

	var listEnv struct {
		Result bool `json:"result"`
		Data   struct {
			Items []rbacGroupEntry `json:"items"`
			Total int              `json:"total"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &listEnv))
	require.True(t, listEnv.Result)

	devRow := findGroupRow(t, listEnv.Data.Items, groupName)
	assert.Equal(t, groupName, devRow.Name)
	assert.Equal(t, groupName, devRow.Slug)
	assert.Equal(t, 2, devRow.UserCount, "spec AC #1 seeds two users")
	assert.Nil(t, devRow.Users, "a list row carries the count, not the members")

	resp, err = adminClient.Get(srv.URL + "/ui/v1/rbac/groups/" + groupName)
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, "detail must 200: %s", body)

	var detailEnv struct {
		Result bool           `json:"result"`
		Data   rbacGroupEntry `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &detailEnv))
	require.True(t, detailEnv.Result)
	assert.Equal(t, groupName, detailEnv.Data.Slug)
	assert.NotContains(t, string(body), `"id"`, "database keys stay inside the server")
	assert.Equal(t, 2, detailEnv.Data.UserCount)
	assert.Nil(t, detailEnv.Data.Users, "members are paged on their own endpoint, not carried by the group")

	resp, err = adminClient.Get(srv.URL + "/ui/v1/rbac/groups/" + groupName + "/members?sort=username")
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, "members must 200: %s", body)
	var membersEnv struct {
		Result bool `json:"result"`
		Data   struct {
			Items []struct {
				Username string `json:"username"`
				IsActive bool   `json:"is_active"`
			} `json:"items"`
			Total int `json:"total"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &membersEnv))
	require.True(t, membersEnv.Result)
	assert.Equal(t, 2, membersEnv.Data.Total)
	names := []string{}
	for _, m := range membersEnv.Data.Items {
		names = append(names, m.Username)
		assert.True(t, m.IsActive, "each member carries its status")
	}
	assert.ElementsMatch(t, []string{admin.Username, nonAdmin.Username}, names)

	require.Len(t, detailEnv.Data.Roles, 1)
	assert.Equal(t, "tlsc-admin", detailEnv.Data.Roles[0],
		"role names are flat strings, not {name} objects")

	resp, err = adminClient.Get(srv.URL + "/ui/v1/rbac/groups/no-such-group")
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	env := decodeEnvelope(t, body)
	assert.False(t, env.Result)
	assert.Contains(t, env.Errors, "group not found")

	newName := "Team " + testutil.UniqueProviderID(t)
	newSlug := testutil.UniqueSlug(t, "team")
	resp, err = postJSON(t, srv, adminClient, "/ui/v1/rbac/groups",
		map[string]string{"slug": newSlug, "name": newName})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, "create must 200: %s", body)
	env = decodeEnvelope(t, body)
	require.True(t, env.Result, "envelope.result must be true on happy create: %s", body)
	var created struct {
		Slug string `json:"slug"`
	}
	require.NoError(t, json.Unmarshal(env.Data, &created))
	require.Equal(t, newSlug, created.Slug, "POST must echo the slug")
	assert.Contains(t, env.Messages, "group created")
	t.Cleanup(func() {
		req, _ := http.NewRequest(http.MethodDelete, srv.URL+"/ui/v1/rbac/groups/"+created.Slug, nil)
		_, _ = adminClient.Do(req)
	})

	twinSlug := testutil.UniqueSlug(t, "other")
	resp, err = postJSON(t, srv, adminClient, "/ui/v1/rbac/groups",
		map[string]string{"slug": twinSlug, "name": newName})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	env = decodeEnvelope(t, body)
	require.True(t, env.Result, "a second group may share a name: %s", body)
	require.True(t, env.Validation.Result, "a second group may share a name: %s", body)
	t.Cleanup(func() {
		_, _ = deleteRequest(t, srv, adminClient, "/ui/v1/rbac/groups/"+twinSlug)
	})

	resp, err = postJSON(t, srv, adminClient, "/ui/v1/rbac/groups",
		map[string]string{"name": "   "})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	env = decodeEnvelope(t, body)
	assert.False(t, env.Validation.Result)
	assert.Equal(t, "name is required", env.Validation.Columns["name"])

	resp, err = postJSON(t, srv, adminClient, "/ui/v1/rbac/groups",
		map[string]string{"slug": newSlug, "name": "Another " + testutil.UniqueProviderID(t)})
	require.NoError(t, err)
	env = decodeEnvelope(t, readAndClose(t, resp))
	assert.Equal(t, "slug already taken", env.Validation.Columns["slug"])

	renamed := "Renamed " + testutil.UniqueProviderID(t)
	resp, err = patchJSON(t, srv, adminClient, "/ui/v1/rbac/groups/"+created.Slug,
		map[string]string{"name": renamed, "slug": "ignored-" + testutil.UniqueProviderID(t)})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	env = decodeEnvelope(t, body)
	require.True(t, env.Result)
	assert.Contains(t, env.Messages, "group updated")

	resp, err = adminClient.Get(srv.URL + "/ui/v1/rbac/groups/" + created.Slug)
	require.NoError(t, err)
	var renamedEnv struct {
		Result bool           `json:"result"`
		Data   rbacGroupEntry `json:"data"`
	}
	require.NoError(t, json.Unmarshal(readAndClose(t, resp), &renamedEnv))
	require.True(t, renamedEnv.Result, "a rename keeps the address")
	assert.Equal(t, created.Slug, renamedEnv.Data.Slug)
	assert.Equal(t, renamed, renamedEnv.Data.Name)

	resp, err = patchJSON(t, srv, adminClient, "/ui/v1/rbac/groups/"+created.Slug,
		map[string]string{"name": strings.Repeat("a", 65)})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	env = decodeEnvelope(t, body)
	assert.Contains(t, env.Validation.Columns["name"], "64 chars or fewer")

	resp, err = patchJSON(t, srv, adminClient,
		"/ui/v1/rbac/groups/no-such-group",
		map[string]string{"name": testutil.UniqueGroupName(t)})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	env = decodeEnvelope(t, body)
	assert.Contains(t, env.Errors, "group not found")

	resp, err = deleteRequest(t, srv, adminClient, "/ui/v1/rbac/groups/"+created.Slug)
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	env = decodeEnvelope(t, body)
	require.True(t, env.Result)
	assert.Contains(t, env.Messages, "group deleted")

	resp, err = deleteRequest(t, srv, adminClient, "/ui/v1/rbac/groups/"+created.Slug)
	require.NoError(t, err)
	body = readAndClose(t, resp)
	env = decodeEnvelope(t, body)
	assert.Contains(t, env.Errors, "group not found")

	resp, err = patchJSON(t, srv, adminClient, "/ui/v1/rbac/groups/"+groupName,
		map[string]string{"name": "  "})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	env = decodeEnvelope(t, body)
	assert.False(t, env.Validation.Result)
	assert.Equal(t, "name is required", env.Validation.Columns["name"])

	neighbourName := testutil.UniqueGroupName(t)
	resp, err = postJSON(t, srv, adminClient, "/ui/v1/rbac/groups",
		map[string]string{"name": neighbourName})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	env = decodeEnvelope(t, body)
	var neighbour struct {
		Slug string `json:"slug"`
	}
	require.NoError(t, json.Unmarshal(env.Data, &neighbour))
	require.NotEmpty(t, neighbour.Slug, "a group created without a slug gets one: %s", env.Data)
	t.Cleanup(func() {
		_, _ = deleteRequest(t, srv, adminClient, "/ui/v1/rbac/groups/"+neighbour.Slug)
	})

	resp, err = patchJSON(t, srv, adminClient, "/ui/v1/rbac/groups/"+groupName,
		map[string]string{"name": neighbourName})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	env = decodeEnvelope(t, body)
	require.True(t, env.Result, "a rename may take a neighbour's name: %s", body)
	require.True(t, env.Validation.Result, "a rename may take a neighbour's name: %s", body)

	resp, err = deleteRequest(t, srv, adminClient, "/ui/v1/rbac/groups/"+groupName)
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	env = decodeEnvelope(t, body)
	require.True(t, env.Result, "delete-with-members must succeed (cascade): %s", body)
	assert.Contains(t, env.Messages, "group deleted")

	assertNoRowsForGroup(t, s, "user_groups", groupID)
	assertNoRowsForGroup(t, s, "global_role_bindings", groupID)
}

func TestRBACGroups_UnauthGuard(t *testing.T) {
	s := requireStore(t)
	engine := testutil.NewRouter(t, s)
	srv, client := testutil.NewServer(t, engine)

	for _, path := range []string{
		"/ui/v1/rbac/simple-groups",
		"/ui/v1/rbac/groups",
		"/ui/v1/rbac/groups/admins",
	} {
		resp, err := client.Get(srv.URL + path)
		require.NoError(t, err, "GET %s", path)
		body := readAndClose(t, resp)
		assert.Equal(t, http.StatusUnauthorized, resp.StatusCode,
			"unauthenticated GET %s must 401: %s", path, body)
	}
}

func newCookieClient(t *testing.T) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	require.NoError(t, err)
	return &http.Client{
		Jar:           jar,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func loginAsUser(t *testing.T, srv *httptest.Server, client *http.Client, username, password string) {
	t.Helper()
	resp, err := testutil.PostForm(t, srv, client, "/login",
		url.Values{"username": {username}, "password": {password}})
	require.NoError(t, err)
	resp.Body.Close()
	require.Equal(t, http.StatusSeeOther, resp.StatusCode,
		"login must 303-redirect on success (got %d)", resp.StatusCode)
}

func postJSON(t *testing.T, srv *httptest.Server, client *http.Client, path string, body any) (*http.Response, error) {
	t.Helper()
	return mutateJSON(t, srv, client, http.MethodPost, path, body)
}

func patchJSON(t *testing.T, srv *httptest.Server, client *http.Client, path string, body any) (*http.Response, error) {
	t.Helper()
	return mutateJSON(t, srv, client, http.MethodPatch, path, body)
}

func deleteRequest(t *testing.T, srv *httptest.Server, client *http.Client, path string) (*http.Response, error) {
	t.Helper()
	return mutateJSON(t, srv, client, http.MethodDelete, path, nil)
}

func mutateJSON(t *testing.T, srv *httptest.Server, client *http.Client, method, path string, body any) (*http.Response, error) {
	t.Helper()
	csrf := testutil.EnsureCSRFToken(t, srv, client)
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		require.NoError(t, err)
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, srv.URL+path, rdr)
	require.NoError(t, err)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("X-CSRFToken", csrf)
	return client.Do(req)
}

func decodeEnvelope(t *testing.T, body []byte) rbacResponseEnvelope {
	t.Helper()
	var env rbacResponseEnvelope
	require.NoError(t, json.Unmarshal(body, &env))
	return env
}

func findGroupRow(t *testing.T, rows []rbacGroupEntry, slug string) rbacGroupEntry {
	t.Helper()
	for _, r := range rows {
		if r.Slug == slug {
			return r
		}
	}
	t.Fatalf("group %q not found in /rbac/groups response (%d rows)", slug, len(rows))
	return rbacGroupEntry{}
}

func assertNoRowsForGroup(t *testing.T, s any, table string, groupID int64) {
	t.Helper()
	ss, ok := s.(*pgstore.Store)
	if !ok {
		t.Fatalf("assertNoRowsForGroup: unsupported store type %T", s)
	}
	var n int64
	err := ss.Pool().QueryRow(context.Background(),
		"SELECT count(*) FROM "+table+" WHERE group_id = $1", groupID).Scan(&n)
	require.NoError(t, err)
	assert.Zero(t, n, "expected zero rows in %s for group_id=%d after DELETE (cascade)", table, groupID)
}

func requireGroupNameInList(t *testing.T, rows []rbacSimpleGroupEntry, name string) {
	t.Helper()
	for _, r := range rows {
		if r.Name == name {
			return
		}
	}
	t.Fatalf("group name %q not present in /rbac/simple-groups response (%d rows)", name, len(rows))
}

func TestRBACGroups_SlugRules(t *testing.T) {
	s := requireStore(t)
	admin := testutil.CreateAdminUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	srv, _ := testutil.NewServer(t, testutil.NewRouter(t, s))
	client := newCookieClient(t)
	loginAsUser(t, srv, client, admin.Username, "p@ssword12")

	for _, bad := range []string{"Nginx", "my_source", "1abc", "abc-", "-", strings.Repeat("a", 64)} {
		resp, err := postJSON(t, srv, client, "/ui/v1/rbac/groups", map[string]string{"slug": bad, "name": "Bad " + bad})
		require.NoError(t, err)
		env := decodeEnvelope(t, readAndClose(t, resp))
		assert.False(t, env.Validation.Result, bad)
		assert.Contains(t, env.Validation.Columns["slug"], "must be 1 to 63", bad)
	}

	create := func(slug, name string) string {
		t.Helper()
		resp, err := postJSON(t, srv, client, "/ui/v1/rbac/groups", map[string]string{"slug": slug, "name": name})
		require.NoError(t, err)
		env := decodeEnvelope(t, readAndClose(t, resp))
		require.True(t, env.Result, "%v %v", env.Errors, env.Validation.Columns)
		var out struct {
			Slug string `json:"slug"`
		}
		require.NoError(t, json.Unmarshal(env.Data, &out))
		t.Cleanup(func() { _, _ = deleteRequest(t, srv, client, "/ui/v1/rbac/groups/"+out.Slug) })
		return out.Slug
	}

	base := "Platform " + testutil.UniqueProviderID(t)
	first := create("", base)
	assert.Equal(t, common.SlugFromName(base), first, "an empty slug is built from the name")

	clash := "Ops " + testutil.UniqueProviderID(t)
	create(common.SlugFromName(clash), "Held by someone else")
	assert.Equal(t, common.SlugFromName(clash)+"-2", create("", clash), "a taken slug gets a numbered suffix")

	cyrillic := create("", "Разработчики")
	assert.Regexp(t, `^grp-[a-z0-9]{5}$`, cyrillic, "a name with nothing latin falls back to a prefix and a random tail")

	assert.Equal(t, "new", create("new", "New hires "+testutil.UniqueProviderID(t)), "new is an ordinary slug")
	resp, err := client.Get(srv.URL + "/ui/v1/rbac/groups/new")
	require.NoError(t, err)
	var got struct {
		Result bool           `json:"result"`
		Data   rbacGroupEntry `json:"data"`
	}
	require.NoError(t, json.Unmarshal(readAndClose(t, resp), &got))
	require.True(t, got.Result)
	assert.Equal(t, "new", got.Data.Slug)
}
