package integration

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

type saFixture struct {
	srv     *httptest.Server
	manager store.User
	client  *http.Client
}

func newSAFixture(t *testing.T, s store.Store) saFixture {
	t.Helper()
	manager := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	require.NoError(t, s.GrantGlobalRoleToUser(t.Context(), manager.ID, rbac.RoleGlobalServiceAccountManager))
	srv, _ := testutil.NewServer(t, testutil.NewRouter(t, s))
	client := newCookieClient(t)
	loginAsUser(t, srv, client, manager.Username, "p@ssword12")
	return saFixture{srv: srv, manager: manager, client: client}
}

func sessionFor(t *testing.T, srv *httptest.Server, u store.User) *http.Client {
	t.Helper()
	client := newCookieClient(t)
	loginAsUser(t, srv, client, u.Username, "p@ssword12")
	return client
}

func uiCall(t *testing.T, srv *httptest.Server, client *http.Client, method, path string, body any) (int, rbacResponseEnvelope) {
	t.Helper()
	var resp *http.Response
	var err error
	if method == http.MethodGet {
		resp, err = client.Get(srv.URL + path)
	} else {
		resp, err = mutateJSON(t, srv, client, method, path, body)
	}
	require.NoError(t, err)
	raw := readAndClose(t, resp)
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode, rbacResponseEnvelope{}
	}
	return resp.StatusCode, decodeEnvelope(t, raw)
}

type saRow struct {
	Slug           string   `json:"slug"`
	Description    string   `json:"description"`
	IsActive       bool     `json:"is_active"`
	CreatedBy      string   `json:"created_by"`
	TokenCount     int      `json:"token_count"`
	HasActiveOwner *bool    `json:"has_active_owner"`
	Permissions    []string `json:"permissions"`
	OwnerUsers     int      `json:"owner_users"`
	OwnerGroups    int      `json:"owner_groups"`
	OwnerAccounts  int      `json:"owner_accounts"`
}

func createSAViaAPI(t *testing.T, f saFixture, s store.Store, name string) saRow {
	t.Helper()
	code, env := uiCall(t, f.srv, f.client, http.MethodPost, "/ui/v1/service-accounts",
		map[string]string{"slug": name, "description": "ships logs"})
	require.Equal(t, http.StatusOK, code)
	require.True(t, env.Result, "%v", env.Errors)
	require.True(t, env.Validation.Result, "%v", env.Validation.Fields)
	var row saRow
	require.NoError(t, json.Unmarshal(env.Data, &row))
	stored, err := s.GetServiceAccountByUsername(t.Context(), row.Slug)
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.DeleteUser(t.Context(), stored.ID) })
	return row
}

func TestUIServiceAccounts_Lifecycle(t *testing.T) {
	s := requireStore(t)
	f := newSAFixture(t, s)
	name := "bot-" + testutil.UniqueProviderID(t)
	created := createSAViaAPI(t, f, s, name)

	assert.Equal(t, name, created.Slug)
	assert.Equal(t, "ships logs", created.Description)
	assert.Equal(t, f.manager.Username, created.CreatedBy)
	require.NotNil(t, created.HasActiveOwner, "an account's own page says whether anyone active stands behind it")
	assert.True(t, *created.HasActiveOwner)
	assert.Equal(t, 1, created.OwnerUsers)
	assert.Zero(t, created.OwnerGroups)
	assert.Contains(t, created.Permissions, rbac.PermServiceAccountManageTokens)

	outsider := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	outsiderClient := sessionFor(t, f.srv, outsider)
	page := getRBACPage(t, f.srv.URL, outsiderClient, "/ui/v1/service-accounts", url.Values{"q": {name}})
	assert.Zero(t, page.Data.Total, "an account is invisible to someone with no role on it")
	_, env := uiCall(t, f.srv, outsiderClient, http.MethodGet, "/ui/v1/service-accounts/"+name, nil)
	assert.Contains(t, env.Errors, "service account not found")

	code, env := uiCall(t, f.srv, f.client, http.MethodPost, "/ui/v1/service-accounts/"+name+"/grant-role",
		map[string]any{"subject": map[string]string{"kind": "user", "name": outsider.Username}, "role": rbac.RoleServiceAccountViewer})
	require.Equal(t, http.StatusOK, code)
	require.True(t, env.Validation.Result, "%v", env.Validation.Fields)

	_, env = uiCall(t, f.srv, outsiderClient, http.MethodGet, "/ui/v1/service-accounts/"+name, nil)
	assert.True(t, env.Result, "a viewer can read it")
	code, _ = uiCall(t, f.srv, outsiderClient, http.MethodGet, "/ui/v1/service-accounts/"+name+"/role-bindings?subject=user", nil)
	assert.Equal(t, http.StatusForbidden, code, "but not see who holds roles on it")
	code, _ = uiCall(t, f.srv, outsiderClient, http.MethodPatch, "/ui/v1/service-accounts/"+name, map[string]any{"is_active": false})
	assert.Equal(t, http.StatusForbidden, code, "but not edit it")

	_, env = uiCall(t, f.srv, f.client, http.MethodPatch, "/ui/v1/service-accounts/"+name,
		map[string]any{"description": "  new words ", "is_active": false})
	require.True(t, env.Result, "%v", env.Errors)
	var updated saRow
	require.NoError(t, json.Unmarshal(env.Data, &updated))
	assert.Equal(t, "new words", updated.Description)
	assert.False(t, updated.IsActive)

	_, env = uiCall(t, f.srv, f.client, http.MethodDelete, "/ui/v1/service-accounts/"+name, nil)
	require.True(t, env.Result, "%v", env.Errors)
	_, err := s.GetServiceAccountByUsername(t.Context(), name)
	assert.ErrorIs(t, err, store.ErrNotFound)
}

func TestUIServiceAccounts_CreateIsGatedAndValidated(t *testing.T) {
	s := requireStore(t)
	f := newSAFixture(t, s)

	nobody := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	code, _ := uiCall(t, f.srv, sessionFor(t, f.srv, nobody), http.MethodPost, "/ui/v1/service-accounts",
		map[string]string{"slug": "bot-" + testutil.UniqueProviderID(t)})
	assert.Equal(t, http.StatusForbidden, code, "creating needs global_create_service_account")

	taken := createSAViaAPI(t, f, s, "bot-"+testutil.UniqueProviderID(t))
	for slug, want := range map[string]string{
		"":                      "slug is required",
		"has space":             "must be 1 to 63",
		"has/slash":             "must be 1 to 63",
		"-leading":              "must be 1 to 63",
		"Nginx":                 "must be 1 to 63",
		"my_source":             "must be 1 to 63",
		"1abc":                  "must be 1 to 63",
		"abc-":                  "must be 1 to 63",
		"-":                     "must be 1 to 63",
		"bot.with.dots":         "must be 1 to 63",
		strings.Repeat("a", 64): "must be 1 to 63",
		taken.Slug:              "already taken",
	} {
		_, env := uiCall(t, f.srv, f.client, http.MethodPost, "/ui/v1/service-accounts", map[string]string{"slug": slug})
		assert.Contains(t, env.Validation.Fields["slug"], want, "slug %q", slug)
	}
}

func TestUIServiceAccounts_ListPagesAndSearches(t *testing.T) {
	s := requireStore(t)
	f := newSAFixture(t, s)
	prefix := "page-" + testutil.UniqueProviderID(t)[:8]
	for _, suffix := range []string{"a", "b", "c"} {
		createSAViaAPI(t, f, s, prefix+"-"+suffix)
	}

	first := getRBACPage(t, f.srv.URL, f.client, "/ui/v1/service-accounts", url.Values{"q": {prefix}, "limit": {"2"}})
	assert.Equal(t, 3, first.Data.Total)
	require.Len(t, first.Data.Items, 2)
	second := getRBACPage(t, f.srv.URL, f.client, "/ui/v1/service-accounts", url.Values{"q": {prefix}, "limit": {"2"}, "offset": {"2"}})
	require.Len(t, second.Data.Items, 1)
	assert.Equal(t, prefix+"-c", second.Data.Items[0].Slug)

	desc := getRBACPage(t, f.srv.URL, f.client, "/ui/v1/service-accounts", url.Values{"q": {prefix}, "sort": {"name"}, "order": {"desc"}})
	assert.Equal(t, prefix+"-c", desc.Data.Items[0].Slug)

	resp, err := f.client.Get(f.srv.URL + "/ui/v1/service-accounts?sort=password")
	require.NoError(t, err)
	assert.False(t, decodeEnvelope(t, readAndClose(t, resp)).Result, "unknown sort keys are refused")
}

func TestUIServiceAccounts_OwnersArePeopleGroupsOrAccounts(t *testing.T) {
	s := requireStore(t)
	f := newSAFixture(t, s)
	name := "own-" + testutil.UniqueProviderID(t)
	createSAViaAPI(t, f, s, name)
	other := createSAViaAPI(t, f, s, "own2-"+testutil.UniqueProviderID(t))
	group := testutil.UniqueGroupName(t)
	testutil.CreateGroup(t, s, group)
	grant := func(account, kind, subject, role string) rbacResponseEnvelope {
		_, env := uiCall(t, f.srv, f.client, http.MethodPost, "/ui/v1/service-accounts/"+account+"/grant-role",
			map[string]any{"subject": map[string]string{"kind": kind, "name": subject}, "role": role})
		return env
	}

	env := grant(name, "service_account", other.Slug, rbac.RoleServiceAccountOwner)
	require.True(t, env.Validation.Result, "%v", env.Validation.Fields)

	env = grant(other.Slug, "service_account", name, rbac.RoleServiceAccountViewer)
	assert.Contains(t, env.Validation.Fields["subject"], "already holds a role on "+name, "the reverse grant would close a cycle")
	env = grant(name, "service_account", name, rbac.RoleServiceAccountViewer)
	assert.Contains(t, env.Validation.Fields["subject"], "cannot hold a role on itself")

	env = grant(name, "user", other.Slug, rbac.RoleServiceAccountOwner)
	assert.Contains(t, env.Validation.Fields["subject"], "not found", "a user lookup never finds an account")

	env = grant(name, "group", group, rbac.RoleServiceAccountEditor)
	require.True(t, env.Validation.Result, "%v", env.Validation.Fields)

	for subject, want := range map[string]int{"group": 1, "user": 1, "service_account": 1} {
		page := getRBACPage(t, f.srv.URL, f.client, "/ui/v1/service-accounts/"+name+"/role-bindings", url.Values{"subject": {subject}})
		assert.Equal(t, want, page.Data.Total, subject)
	}
	_, env = uiCall(t, f.srv, f.client, http.MethodGet, "/ui/v1/service-accounts/"+name, nil)
	var row saRow
	require.NoError(t, json.Unmarshal(env.Data, &row))
	assert.Equal(t, 1, row.OwnerUsers)
	assert.Equal(t, 1, row.OwnerAccounts)
	assert.Zero(t, row.OwnerGroups, "the group is an editor, not an owner")
}

type tokenRow struct {
	Slug      string  `json:"slug"`
	Token     string  `json:"token"`
	Prefix    string  `json:"prefix"`
	Mode      string  `json:"mode"`
	ExpiresAt *string `json:"expires_at"`
	Scopes    []struct {
		Kind   string `json:"kind"`
		Object *struct {
			Slug string `json:"slug"`
		} `json:"object"`
		Permissions []string `json:"permissions"`
	} `json:"scopes"`
}

func TestUIServiceAccounts_TokensReachOnlyWhatTheAccountHolds(t *testing.T) {
	s := requireStore(t)
	f := newSAFixture(t, s)
	name := "tok-" + testutil.UniqueProviderID(t)
	createSAViaAPI(t, f, s, name)

	granted := "granted-" + testutil.UniqueProviderID(t)
	other := "other-" + testutil.UniqueProviderID(t)
	grantedID := testutil.CreateSource(t, s, "clickhouse", granted, nil)
	testutil.CreateSource(t, s, "clickhouse", other, nil)
	testutil.GrantSourceRoleToUserFixture(t, s, grantedID, f.manager.ID, rbac.RoleSourceOwner)

	_, env := uiCall(t, f.srv, f.client, http.MethodPost, "/ui/v1/sources/"+granted+"/grant-role",
		map[string]any{"subject": map[string]string{"kind": "service_account", "name": name}, "role": rbac.RoleSourceUser})
	require.True(t, env.Validation.Result, "%v", env.Validation.Fields)

	bindings := getRBACPage(t, f.srv.URL, f.client, "/ui/v1/sources/"+granted+"/role-bindings", url.Values{"subject": {"service_account"}, "q": {name}})
	require.Equal(t, 1, bindings.Data.Total)
	people := getRBACPage(t, f.srv.URL, f.client, "/ui/v1/sources/"+granted+"/role-bindings", url.Values{"subject": {"user"}, "q": {name}})
	assert.Zero(t, people.Data.Total, "accounts are listed apart from people")
	resp, err := f.client.Get(f.srv.URL + "/ui/v1/sources/" + granted + "/role-bindings?subject=service_account&q=" + name)
	require.NoError(t, err)
	assert.Contains(t, string(readAndClose(t, resp)), `"kind":"service_account"`)

	simple := getRBACPage(t, f.srv.URL, f.client, "/ui/v1/rbac/simple-users", url.Values{"kind": {"service_account"}, "q": {name}})
	require.Equal(t, 1, simple.Data.Total)
	assert.Equal(t, name, simple.Data.Items[0].Username)
	simple = getRBACPage(t, f.srv.URL, f.client, "/ui/v1/rbac/simple-users", url.Values{"q": {name}})
	assert.Zero(t, simple.Data.Total, "the people picker never offers an account")

	_, env = uiCall(t, f.srv, f.client, http.MethodPost, "/ui/v1/service-accounts/"+name+"/tokens", map[string]any{
		"name": "too-wide", "mode": "scoped",
		"scopes": []map[string]any{{"kind": "source", "object": granted, "permissions": []string{"read", "edit"}}},
	})
	assert.Contains(t, env.Validation.Fields["scopes"], `does not hold "edit"`, "the account itself only uses the source")

	expires := time.Now().Add(90 * 24 * time.Hour).UTC().Format(time.RFC3339)
	_, env = uiCall(t, f.srv, f.client, http.MethodPost, "/ui/v1/service-accounts/"+name+"/tokens", map[string]any{
		"name": "deploy", "mode": "scoped", "expires_at": expires,
		"scopes": []map[string]any{{"kind": "source", "object": granted, "permissions": []string{"read", "use"}}},
	})
	require.True(t, env.Validation.Result, "%v", env.Validation.Fields)
	var tok tokenRow
	require.NoError(t, json.Unmarshal(env.Data, &tok))
	assert.True(t, common.IsAPITokenFormat(tok.Token))
	assert.Equal(t, common.APITokenDisplayPrefix(tok.Token), tok.Prefix)
	require.Len(t, tok.Scopes, 1)
	require.NotNil(t, tok.Scopes[0].Object)
	assert.Equal(t, granted, tok.Scopes[0].Object.Slug)
	require.NotNil(t, tok.ExpiresAt)

	c := newTokenClients(t, s)
	assert.Equal(t, []string{granted}, c.listedSourceSlugs(t, tok.Token, telescopev1.SourceAccess_SOURCE_ACCESS_READ))

	resp, err = f.client.Get(f.srv.URL + "/ui/v1/service-accounts/" + name + "/tokens")
	require.NoError(t, err)
	listBody := string(readAndClose(t, resp))
	assert.Contains(t, listBody, tok.Prefix)
	assert.NotContains(t, listBody, tok.Token, "the secret is shown once, at creation")

	_, env = uiCall(t, f.srv, f.client, http.MethodPost, "/ui/v1/service-accounts/"+name+"/tokens/delete", map[string]any{"slugs": []string{tok.Slug}})
	require.True(t, env.Result)
	_, err = c.whoAmi(tok.Token)
	assert.Equal(t, codes.Unauthenticated, status.Code(err), "a deleted token stops working")
}

func TestUIServiceAccounts_GrantsListWhatTheAccountHolds(t *testing.T) {
	s := requireStore(t)
	f := newSAFixture(t, s)
	name := "grants-" + testutil.UniqueProviderID(t)
	createSAViaAPI(t, f, s, name)
	created, lookupErr := s.GetServiceAccountByUsername(t.Context(), name)
	require.NoError(t, lookupErr)

	srcSlug := "gsrc-" + testutil.UniqueProviderID(t)
	srcID := testutil.CreateSource(t, s, "clickhouse", srcSlug, nil)
	testutil.GrantSourceRoleToUserFixture(t, s, srcID, created.ID, rbac.RoleSourceViewer)
	require.NoError(t, s.GrantGlobalRoleToUser(t.Context(), created.ID, rbac.RoleGlobalSourceManager))
	group := testutil.UniqueGroupName(t)
	groupID := testutil.CreateGroup(t, s, group)
	testutil.AddUserToGroup(t, s, created.ID, groupID)

	resp, err := f.client.Get(f.srv.URL + "/ui/v1/service-accounts/" + name + "/grants?limit=200")
	require.NoError(t, err)
	var page struct {
		Data struct {
			Items []struct {
				Kind string `json:"kind"`
				Slug string `json:"slug"`
				Name string `json:"name"`
				Role string `json:"role"`
			} `json:"items"`
			Total int `json:"total"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(readAndClose(t, resp), &page))
	assert.Equal(t, 3, page.Data.Total)
	kinds := map[string]string{}
	for _, g := range page.Data.Items {
		kinds[g.Kind] = g.Name + "/" + g.Role
	}
	assert.Equal(t, "/"+rbac.RoleGlobalSourceManager, kinds["global"])
	assert.Equal(t, srcSlug+"/"+rbac.RoleSourceViewer, kinds["source"])
	assert.Equal(t, group+"/", kinds["group"])

	limited := getRBACPage(t, f.srv.URL, f.client, "/ui/v1/service-accounts/"+name+"/grants", url.Values{"q": {srcSlug}})
	assert.Equal(t, 1, limited.Data.Total)
}

func TestUIAPITokens_PersonalScopedTokenAndCatalog(t *testing.T) {
	s := requireStore(t)
	f := newSAFixture(t, s)

	resp, err := f.client.Get(f.srv.URL + "/ui/v1/auth/api-tokens/permissions")
	require.NoError(t, err)
	var catalog struct {
		Data map[string][]struct {
			Name        string `json:"name"`
			Description string `json:"description"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(readAndClose(t, resp), &catalog))
	assert.Contains(t, catalog.Data, rbac.RoleKindSource)
	assert.Contains(t, catalog.Data, rbac.RoleKindServiceAccount)
	for _, p := range catalog.Data[rbac.RoleKindGlobal] {
		assert.NotEmpty(t, p.Description)
	}

	_, env := uiCall(t, f.srv, f.client, http.MethodPost, "/ui/v1/auth/api-tokens", map[string]any{
		"name": "creator", "mode": "scoped",
		"scopes": []map[string]any{{"kind": "global", "permissions": []string{rbac.PermGlobalCreateServiceAccount}}},
	})
	require.True(t, env.Validation.Result, "a token may carry what its owner holds: %v", env.Validation.Fields)

	account := createSAViaAPI(t, f, s, "scoped-"+testutil.UniqueProviderID(t))
	_, env = uiCall(t, f.srv, f.client, http.MethodPost, "/ui/v1/auth/api-tokens", map[string]any{
		"name": "rotator", "mode": "scoped",
		"scopes": []map[string]any{{"kind": "service_account", "object": account.Slug, "permissions": []string{rbac.PermServiceAccountManageTokens}}},
	})
	require.True(t, env.Validation.Result, "%v", env.Validation.Fields)
	var rotator tokenRow
	require.NoError(t, json.Unmarshal(env.Data, &rotator))
	require.Len(t, rotator.Scopes, 1)
	require.NotNil(t, rotator.Scopes[0].Object)
	assert.Equal(t, account.Slug, rotator.Scopes[0].Object.Slug)

	stranger := createSAViaAPI(t, f, s, "stranger-"+testutil.UniqueProviderID(t))
	strangerRow, err := s.GetServiceAccountByUsername(t.Context(), stranger.Slug)
	require.NoError(t, err)
	require.NoError(t, s.DeleteUser(t.Context(), strangerRow.ID))
	_, env = uiCall(t, f.srv, f.client, http.MethodPost, "/ui/v1/auth/api-tokens", map[string]any{
		"name": "nope", "mode": "scoped",
		"scopes": []map[string]any{{"kind": "service_account", "object": stranger.Slug, "permissions": []string{rbac.PermServiceAccountRead}}},
	})
	assert.Contains(t, env.Validation.Fields["scopes"], "not found")

	_, env = uiCall(t, f.srv, f.client, http.MethodPost, "/ui/v1/auth/api-tokens", map[string]any{
		"name": "reader", "mode": "scoped",
		"scopes": []map[string]any{{"kind": "source", "permissions": []string{"read"}}},
	})
	require.True(t, env.Validation.Result, "%v", env.Validation.Fields)
	var tok tokenRow
	require.NoError(t, json.Unmarshal(env.Data, &tok))
	assert.Equal(t, "scoped", tok.Mode)
	require.Len(t, tok.Scopes, 1)
	assert.Nil(t, tok.Scopes[0].Object, "no object means every source")

	req, err := http.NewRequest(http.MethodGet, f.srv.URL+"/ui/v1/service-accounts", nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+tok.Token)
	resp, err = http.DefaultClient.Do(req)
	require.NoError(t, err)
	readAndClose(t, resp)
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode, "a token never reaches the UI API")
}

type orphanList struct {
	ServiceAccounts []string `json:"service_accounts"`
	Hidden          int      `json:"hidden"`
}

func getOrphans(t *testing.T, srv *httptest.Server, client *http.Client, path string) orphanList {
	t.Helper()
	_, env := uiCall(t, srv, client, http.MethodGet, path, nil)
	require.True(t, env.Result, "%v", env.Errors)
	var out orphanList
	require.NoError(t, json.Unmarshal(env.Data, &out))
	return out
}

func TestUIServiceAccounts_RevokingTheLastOwnerIsWarnedNotRefused(t *testing.T) {
	s := requireStore(t)
	f := newSAFixture(t, s)
	name := "last-" + testutil.UniqueProviderID(t)
	createSAViaAPI(t, f, s, name)
	child := createSAViaAPI(t, f, s, "child-"+testutil.UniqueProviderID(t))
	_, env := uiCall(t, f.srv, f.client, http.MethodPost, "/ui/v1/service-accounts/"+child.Slug+"/grant-role",
		map[string]any{"subject": map[string]string{"kind": "service_account", "name": name}, "role": rbac.RoleServiceAccountOwner})
	require.True(t, env.Validation.Result, "%v", env.Validation.Fields)
	_, env = uiCall(t, f.srv, f.client, http.MethodPost, "/ui/v1/service-accounts/"+child.Slug+"/revoke-role",
		map[string]any{"subject": map[string]string{"kind": "user", "name": f.manager.Username}, "role": rbac.RoleServiceAccountOwner})
	require.True(t, env.Validation.Result, "%v", env.Validation.Fields)

	query := "/ui/v1/service-accounts/" + name + "/orphaned-service-accounts?owner=user:" + f.manager.Username
	warned := getOrphans(t, f.srv, f.client, query)
	assert.Equal(t, []string{name}, warned.ServiceAccounts, "the child is not the manager's to see any more")
	assert.Equal(t, 1, warned.Hidden, "but it is counted")
	_, env = uiCall(t, f.srv, f.client, http.MethodGet, "/ui/v1/service-accounts/"+name+"/orphaned-service-accounts?owner=user:nobody-at-all", nil)
	assert.False(t, env.Result, "an unknown owner is refused")

	disabling := getOrphans(t, f.srv, f.client, "/ui/v1/service-accounts/"+name+"/orphaned-service-accounts?disable=true")
	assert.Empty(t, disabling.ServiceAccounts)
	assert.Equal(t, 1, disabling.Hidden, "disabling the account strands what it owns")

	_, env = uiCall(t, f.srv, f.client, http.MethodPost, "/ui/v1/service-accounts/"+name+"/revoke-role",
		map[string]any{"subject": map[string]string{"kind": "user", "name": f.manager.Username}, "role": rbac.RoleServiceAccountOwner})
	require.True(t, env.Validation.Result, "%v", env.Validation.Fields)
	assert.Contains(t, env.Messages, "Grant has been revoked")

	admin := testutil.CreateAdminUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	_, env = uiCall(t, f.srv, sessionFor(t, f.srv, admin), http.MethodGet, "/ui/v1/service-accounts/"+child.Slug, nil)
	require.True(t, env.Result, "the global permissions still reach it: %v", env.Errors)
	var row saRow
	require.NoError(t, json.Unmarshal(env.Data, &row))
	require.NotNil(t, row.HasActiveOwner)
	assert.False(t, *row.HasActiveOwner)
}

func TestUIServiceAccounts_DisabledAccountGetsNoTokens(t *testing.T) {
	s := requireStore(t)
	f := newSAFixture(t, s)
	name := "off-" + testutil.UniqueProviderID(t)
	createSAViaAPI(t, f, s, name)
	_, env := uiCall(t, f.srv, f.client, http.MethodPatch, "/ui/v1/service-accounts/"+name, map[string]any{"is_active": false})
	require.True(t, env.Result)

	_, env = uiCall(t, f.srv, f.client, http.MethodPost, "/ui/v1/service-accounts/"+name+"/tokens", map[string]any{"name": "nope"})
	assert.False(t, env.Result)
	assert.Contains(t, strings.Join(env.Errors, " "), "disabled")
}

func TestUIServiceAccounts_OrphanWarnings(t *testing.T) {
	s := requireStore(t)
	admin := testutil.CreateAdminUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	srv, _ := testutil.NewServer(t, testutil.NewRouter(t, s))
	client := sessionFor(t, srv, admin)

	alice := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	bob := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	teamSlug := testutil.UniqueGroupName(t)
	team := testutil.CreateGroup(t, s, teamSlug)
	testutil.AddUserToGroup(t, s, alice.ID, team)

	mk := func(prefix string) store.ServiceAccount {
		sa, err := s.CreateServiceAccount(t.Context(), store.CreateServiceAccountParams{
			Username: prefix + "-" + testutil.UniqueProviderID(t), CreatedBy: alice.ID, OwnerRole: rbac.RoleServiceAccountOwner,
		})
		require.NoError(t, err)
		t.Cleanup(func() { _ = s.DeleteUser(t.Context(), sa.ID) })
		return sa
	}
	soleOwner := mk("sole")
	shared := mk("shared")
	require.NoError(t, s.GrantServiceAccountRoleToUser(t.Context(), shared.ID, bob.ID, rbac.RoleServiceAccountOwner))
	viaGroup := mk("group")
	_, err := s.RevokeServiceAccountRoleFromUser(t.Context(), viaGroup.ID, alice.ID, rbac.RoleServiceAccountOwner)
	require.NoError(t, err)
	require.NoError(t, s.GrantServiceAccountRoleToGroup(t.Context(), viaGroup.ID, team, rbac.RoleServiceAccountOwner))

	chained, err := s.CreateServiceAccount(t.Context(), store.CreateServiceAccountParams{
		Username: "chained-" + testutil.UniqueProviderID(t), CreatedBy: soleOwner.ID, OwnerRole: rbac.RoleServiceAccountOwner,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.DeleteUser(t.Context(), chained.ID) })

	orphans := func(path string) []string {
		return getOrphans(t, srv, client, path).ServiceAccounts
	}
	byAlice := orphans("/ui/v1/rbac/users/" + url.PathEscape(alice.Username) + "/orphaned-service-accounts")
	assert.ElementsMatch(t, []string{soleOwner.Username, viaGroup.Username, chained.Username}, byAlice,
		"deactivating alice strands what only she owns, directly, as the group's only active member, or down a chain")
	assert.Empty(t, orphans("/ui/v1/rbac/users/"+url.PathEscape(bob.Username)+"/orphaned-service-accounts"))
	assert.Equal(t, []string{viaGroup.Username}, orphans("/ui/v1/rbac/groups/"+teamSlug+"/orphaned-service-accounts"))

	nobody := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	code, _ := uiCall(t, srv, sessionFor(t, srv, nobody), http.MethodGet, "/ui/v1/rbac/users/"+url.PathEscape(alice.Username)+"/orphaned-service-accounts", nil)
	assert.Equal(t, http.StatusForbidden, code)

	_, env := uiCall(t, srv, client, http.MethodDelete, "/ui/v1/rbac/groups/"+teamSlug, nil)
	require.True(t, env.Result, "deleting the last owning group is warned about, not refused: %v", env.Errors)
	acc, err := s.GetServiceAccountByUsername(t.Context(), viaGroup.Username)
	require.NoError(t, err)
	bindings, err := s.ListServiceAccountRoleBindingsByAccount(t.Context(), acc.ID)
	require.NoError(t, err)
	assert.Empty(t, bindings, "the account survives, ownerless")

	for account, want := range map[string]bool{viaGroup.Username: false, shared.Username: true, chained.Username: true} {
		_, env := uiCall(t, srv, client, http.MethodGet, "/ui/v1/service-accounts/"+account, nil)
		require.True(t, env.Result, "%v", env.Errors)
		var row saRow
		require.NoError(t, json.Unmarshal(env.Data, &row))
		require.NotNil(t, row.HasActiveOwner)
		assert.Equal(t, want, *row.HasActiveOwner, account)
	}
}

func TestUIServiceAccounts_MineListsOnlyAccountsWithARole(t *testing.T) {
	s := requireStore(t)
	f := newSAFixture(t, s)
	name := "mine-" + testutil.UniqueProviderID(t)
	createSAViaAPI(t, f, s, name)

	admin := testutil.CreateAdminUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	adminClient := sessionFor(t, f.srv, admin)
	all := getRBACPage(t, f.srv.URL, adminClient, "/ui/v1/service-accounts", url.Values{"q": {name}})
	assert.Equal(t, 1, all.Data.Total, "an admin sees every account in the full list")
	mine := getRBACPage(t, f.srv.URL, adminClient, "/ui/v1/service-accounts", url.Values{"q": {name}, "mine": {"true"}})
	assert.Zero(t, mine.Data.Total, "but not among their own")

	mine = getRBACPage(t, f.srv.URL, f.client, "/ui/v1/service-accounts", url.Values{"q": {name}, "mine": {"true"}})
	assert.Equal(t, 1, mine.Data.Total, "the owner does")

	team := testutil.CreateGroup(t, s, testutil.UniqueGroupName(t))
	member := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	testutil.AddUserToGroup(t, s, member.ID, team)
	acc, err := s.GetServiceAccountByUsername(t.Context(), name)
	require.NoError(t, err)
	require.NoError(t, s.GrantServiceAccountRoleToGroup(t.Context(), acc.ID, team, rbac.RoleServiceAccountViewer))
	mine = getRBACPage(t, f.srv.URL, sessionFor(t, f.srv, member), "/ui/v1/service-accounts", url.Values{"q": {name}, "mine": {"true"}})
	assert.Equal(t, 1, mine.Data.Total, "a role through a group counts")
}
