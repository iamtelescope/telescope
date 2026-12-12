package integration

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/auth"
	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

var badSlugs = []string{"Nginx", "my_source", "1abc", "abc-", "-", strings.Repeat("a", 64)}

func newSlugFixture(t *testing.T) (store.Store, *http.Client, func(method, path string, body any) rbacResponseEnvelope, string) {
	t.Helper()
	s := requireStore(t)
	admin := testutil.CreateAdminUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	srv, _ := testutil.NewServer(t, testutil.NewRouter(t, s))
	client := newCookieClient(t)
	loginAsUser(t, srv, client, admin.Username, "p@ssword12")
	connID := testutil.UniqueSlug(t, "conn")
	testutil.CreateConnection(t, s, "clickhouse", connID, validClickhouseData)
	call := func(method, path string, body any) rbacResponseEnvelope {
		t.Helper()
		code, env := uiCall(t, srv, client, method, path, body)
		require.Equal(t, http.StatusOK, code, "%s %s", method, path)
		return env
	}
	return s, client, call, connID
}

func sourceBody(slug, name, connID string) map[string]any {
	return map[string]any{
		"kind":                   "clickhouse",
		"slug":                   slug,
		"name":                   name,
		"time_column":            "ts",
		"severity_column":        "severity",
		"default_chosen_columns": []string{"ts"},
		"columns":                json.RawMessage(validClickhouseColumns),
		"connection":             connID,
		"data":                   json.RawMessage(validClickhouseSourceData),
	}
}

func connectionBody(slug, name string) map[string]any {
	return map[string]any{
		"kind":        "clickhouse",
		"slug":        slug,
		"name":        name,
		"description": "",
		"data":        json.RawMessage(validClickhouseData),
	}
}

func createdSlug(t *testing.T, env rbacResponseEnvelope) string {
	t.Helper()
	require.True(t, env.Result, "%v %v", env.Errors, env.Validation.Columns)
	var out struct {
		Slug string `json:"slug"`
	}
	require.NoError(t, json.Unmarshal(env.Data, &out))
	require.NotEmpty(t, out.Slug)
	return out.Slug
}

func TestSlugs_FormatIsCheckedOnEveryCreate(t *testing.T) {
	_, _, call, connID := newSlugFixture(t)
	for _, bad := range badSlugs {
		for path, body := range map[string]any{
			"/ui/v1/sources":          sourceBody(bad, "Bad "+bad, connID),
			"/ui/v1/connections":      connectionBody(bad, "Bad "+bad),
			"/ui/v1/rbac/groups":      map[string]string{"slug": bad, "name": "Bad " + bad},
			"/ui/v1/auth/api-tokens":  map[string]string{"slug": bad, "name": "Bad " + bad},
			"/ui/v1/service-accounts": map[string]string{"slug": bad},
		} {
			env := call(http.MethodPost, path, body)
			assert.False(t, env.Validation.Result, "%s %q", path, bad)
			assert.Contains(t, env.Validation.Columns["slug"], "must be 1 to 63", "%s %q", path, bad)
		}
	}
}

func TestSlugs_UpdateNeverChangesTheSlug(t *testing.T) {
	s, _, call, connID := newSlugFixture(t)

	src := testutil.UniqueSlug(t, "src")
	createdSlug(t, call(http.MethodPost, "/ui/v1/sources", sourceBody(src, "Logs", connID)))
	t.Cleanup(func() { _ = s.DeleteSourceBySlug(context.Background(), src) })
	env := call(http.MethodPatch, "/ui/v1/sources/"+src, sourceBody(src+"-moved", "Logs", connID))
	assert.Equal(t, common.SlugImmutableMessage, env.Validation.Columns["slug"])
	_, err := s.GetSourceBySlug(context.Background(), src+"-moved")
	assert.ErrorIs(t, err, store.ErrNotFound)

	conn := testutil.UniqueSlug(t, "conn")
	createdSlug(t, call(http.MethodPost, "/ui/v1/connections", connectionBody(conn, "Conn")))
	t.Cleanup(func() {
		if row, err := s.GetConnectionBySlug(context.Background(), conn); err == nil {
			_ = s.DeleteConnection(context.Background(), row.ID)
		}
	})
	env = call(http.MethodPatch, "/ui/v1/connections/"+conn, connectionBody(conn+"-moved", "Conn renamed"))
	assert.Equal(t, common.SlugImmutableMessage, env.Validation.Columns["slug"])
	row, err := s.GetConnectionBySlug(context.Background(), conn)
	require.NoError(t, err)
	assert.Equal(t, "Conn", row.Name, "a refused update changes nothing")

	env = call(http.MethodPatch, "/ui/v1/connections/"+conn, connectionBody(conn, "Conn renamed"))
	require.True(t, env.Result, "%v", env.Validation.Columns)
	row, err = s.GetConnectionBySlug(context.Background(), conn)
	require.NoError(t, err)
	assert.Equal(t, "Conn renamed", row.Name)
}

func TestSlugs_GeneratedFromTheName(t *testing.T) {
	s, _, call, connID := newSlugFixture(t)
	ctx := context.Background()

	srcName := "Nginx Access " + testutil.UniqueProviderID(t)
	first := createdSlug(t, call(http.MethodPost, "/ui/v1/sources", sourceBody("", srcName, connID)))
	t.Cleanup(func() { _ = s.DeleteSourceBySlug(ctx, first) })
	assert.Equal(t, common.SlugFromName(srcName), first)
	second := createdSlug(t, call(http.MethodPost, "/ui/v1/sources", sourceBody("", srcName, connID)))
	t.Cleanup(func() { _ = s.DeleteSourceBySlug(ctx, second) })
	assert.Equal(t, first+"-2", second, "a collision gets a numbered suffix")
	foreign := createdSlug(t, call(http.MethodPost, "/ui/v1/sources", sourceBody("", "Логи", connID)))
	t.Cleanup(func() { _ = s.DeleteSourceBySlug(ctx, foreign) })
	assert.Regexp(t, `^src-[a-z0-9]{5}$`, foreign, "nothing latin in the name falls back to a prefix and a random tail")

	connName := "ClickHouse " + testutil.UniqueProviderID(t)
	dropConn := func(slug string) {
		t.Cleanup(func() {
			if row, err := s.GetConnectionBySlug(ctx, slug); err == nil {
				_ = s.DeleteConnection(ctx, row.ID)
			}
		})
	}
	c1 := createdSlug(t, call(http.MethodPost, "/ui/v1/connections", connectionBody("", connName)))
	dropConn(c1)
	assert.Equal(t, common.SlugFromName(connName), c1)
	c2 := createdSlug(t, call(http.MethodPost, "/ui/v1/connections", connectionBody("", connName)))
	dropConn(c2)
	assert.Equal(t, c1+"-2", c2)
	c3 := createdSlug(t, call(http.MethodPost, "/ui/v1/connections", connectionBody("", "Логи")))
	dropConn(c3)
	assert.Regexp(t, `^conn-[a-z0-9]{5}$`, c3)

	env := call(http.MethodPost, "/ui/v1/auth/api-tokens", map[string]string{"name": "Deploy bot"})
	require.True(t, env.Result, "%v", env.Validation.Columns)
	var tok struct {
		Slug string `json:"slug"`
	}
	require.NoError(t, json.Unmarshal(env.Data, &tok))
	assert.Equal(t, "deploy-bot", tok.Slug)

	env = call(http.MethodPost, "/ui/v1/service-accounts", map[string]string{"description": "no slug"})
	assert.Equal(t, "slug is required", env.Validation.Columns["slug"], "an account has no name to build one from")
}

func TestSlugs_NewIsAnOrdinarySlug(t *testing.T) {
	s, _, call, connID := newSlugFixture(t)
	ctx := context.Background()

	conn := createdSlug(t, call(http.MethodPost, "/ui/v1/connections", connectionBody("new", "New connection")))
	require.Equal(t, "new", conn)
	t.Cleanup(func() {
		if row, err := s.GetConnectionBySlug(ctx, "new"); err == nil {
			_ = s.DeleteConnection(ctx, row.ID)
		}
	})
	env := call(http.MethodGet, "/ui/v1/connections/new", nil)
	require.True(t, env.Result, "%v", env.Errors)
	assert.Contains(t, string(env.Data), `"slug":"new"`)

	src := createdSlug(t, call(http.MethodPost, "/ui/v1/sources", sourceBody("new", "New source", connID)))
	require.Equal(t, "new", src)
	t.Cleanup(func() { _ = s.DeleteSourceBySlug(ctx, "new") })
	env = call(http.MethodGet, "/ui/v1/sources/new", nil)
	require.True(t, env.Result, "%v", env.Errors)
	assert.Contains(t, string(env.Data), `"slug":"new"`)

	env = call(http.MethodPost, "/ui/v1/service-accounts", map[string]string{"slug": "new", "description": "x"})
	require.True(t, env.Result, "%v", env.Validation.Columns)
	t.Cleanup(func() {
		if sa, err := s.GetServiceAccountByUsername(ctx, "new"); err == nil {
			_ = s.DeleteUser(ctx, sa.ID)
		}
	})
	env = call(http.MethodGet, "/ui/v1/service-accounts/new", nil)
	require.True(t, env.Result, "%v", env.Errors)
	assert.Contains(t, string(env.Data), `"slug":"new"`)
}

func TestSlugs_TokenSlugIsUniquePerOwner(t *testing.T) {
	s := requireStore(t)
	srv, _ := testutil.NewServer(t, testutil.NewRouter(t, s))
	alice := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	bob := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	aliceClient, bobClient := sessionFor(t, srv, alice), sessionFor(t, srv, bob)

	_, env := uiCall(t, srv, aliceClient, http.MethodPost, "/ui/v1/auth/api-tokens", map[string]string{"slug": "ci", "name": "CI"})
	require.True(t, env.Result, "%v", env.Validation.Columns)
	_, env = uiCall(t, srv, bobClient, http.MethodPost, "/ui/v1/auth/api-tokens", map[string]string{"slug": "ci", "name": "CI"})
	require.True(t, env.Result, "two owners may both have a token called ci: %v", env.Validation.Columns)

	_, env = uiCall(t, srv, aliceClient, http.MethodPost, "/ui/v1/auth/api-tokens", map[string]string{"slug": "ci", "name": "CI again"})
	assert.False(t, env.Validation.Result)
	assert.Contains(t, env.Validation.Columns["slug"], "already have a token")

	page := getRBACPage(t, srv.URL, aliceClient, "/ui/v1/auth/api-tokens", nil)
	require.True(t, page.Result, page.Errors)
	require.Len(t, page.Data.Items, 1)
	assert.Equal(t, "ci", page.Data.Items[0].Slug, "the list carries the slug")
}

func TestSlugs_GroupSubjectIsTheSlug(t *testing.T) {
	s, _, call, connID := newSlugFixture(t)
	ctx := context.Background()

	slug := testutil.UniqueSlug(t, "team")
	createdSlug(t, call(http.MethodPost, "/ui/v1/rbac/groups", map[string]string{"slug": slug, "name": "The Team " + slug}))
	t.Cleanup(func() {
		if g, err := s.GetGroupBySlug(ctx, slug); err == nil {
			_ = s.DeleteGroup(ctx, g.ID)
		}
	})

	src := testutil.UniqueSlug(t, "src")
	createdSlug(t, call(http.MethodPost, "/ui/v1/sources", sourceBody(src, "Logs", connID)))
	t.Cleanup(func() { _ = s.DeleteSourceBySlug(ctx, src) })

	env := call(http.MethodPost, "/ui/v1/sources/"+src+"/grant-role",
		map[string]any{"subject": map[string]string{"kind": "group", "name": "The Team " + slug}, "role": rbac.RoleSourceViewer})
	assert.Contains(t, env.Validation.Columns["subject"], "not found", "a group is named by its slug, not its name")

	env = call(http.MethodPost, "/ui/v1/sources/"+src+"/grant-role",
		map[string]any{"subject": map[string]string{"kind": "group", "name": slug}, "role": rbac.RoleSourceViewer})
	require.True(t, env.Result, "%v", env.Validation.Columns)

	env = call(http.MethodGet, "/ui/v1/sources/"+src+"/role-bindings?subject=group", nil)
	require.True(t, env.Result, "%v", env.Errors)
	assert.Contains(t, string(env.Data), `"slug":"`+slug+`"`)
}

func TestSlugs_GroupNameIsNotUnique(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()
	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	slug := testutil.UniqueSlug(t, "grp")

	holder, err := s.CreateGroup(ctx, testutil.UniqueSlug(t, "holder"), slug)
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.DeleteGroup(ctx, holder.ID) })

	require.NoError(t, s.AddUserToGroupWithGlobalRole(ctx, user.ID, slug, rbac.RoleGlobalSourceManager),
		"a group named like the slug must not block grant-admin")
	g, err := s.GetGroupBySlug(ctx, slug)
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.DeleteGroup(ctx, g.ID) })
	assert.NotEqual(t, holder.ID, g.ID)
	ids, err := s.ListUserGroupIDs(ctx, user.ID)
	require.NoError(t, err)
	assert.Contains(t, ids, g.ID)
}

func TestSlugs_ConcurrentDefaultGroupLoginsAllJoin(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()
	slug := testutil.UniqueSlug(t, "dflt")

	const logins = 8
	users := make([]store.User, logins)
	for i := range users {
		users[i] = testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	}
	t.Cleanup(func() {
		if g, err := s.GetGroupBySlug(ctx, slug); err == nil {
			_ = s.DeleteGroup(ctx, g.ID)
		}
	})

	var wg sync.WaitGroup
	errs := make([]error, logins)
	start := make(chan struct{})
	for i, u := range users {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs[i] = joinDefault(ctx, s, slug, u)
		}()
	}
	close(start)
	wg.Wait()

	g, err := s.GetGroupBySlug(ctx, slug)
	require.NoError(t, err)
	for i, u := range users {
		require.NoError(t, errs[i], "login %d", i)
		ids, err := s.ListUserGroupIDs(ctx, u.ID)
		require.NoError(t, err)
		assert.Contains(t, ids, g.ID, "login %d must join the default group", i)
	}
}

func TestSlugs_DefaultGroupExistsFromStartup(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()
	slug := testutil.UniqueSlug(t, "dflt")
	logger := slog.New(slog.DiscardHandler)
	t.Cleanup(func() {
		if g, err := s.GetGroupBySlug(ctx, slug); err == nil {
			_ = s.DeleteGroup(ctx, g.ID)
		}
	})

	created, err := s.EnsureGroup(ctx, slug)
	require.NoError(t, err)
	assert.True(t, created)
	created, err = s.EnsureGroup(ctx, slug)
	require.NoError(t, err)
	assert.False(t, created, "a second start finds the group in place")
	require.NoError(t, auth.EnsureDefaultGroups(ctx, s, testutil.AuditRecorder(), logger, map[string]string{"github": slug, "oidc:kc": slug}))

	g, err := s.GetGroupBySlug(ctx, slug)
	require.NoError(t, err)
	assert.Equal(t, slug, g.Name)

	require.NoError(t, s.UpdateGroupName(ctx, g.ID, "Renamed"))
	_, err = s.EnsureGroup(ctx, slug)
	require.NoError(t, err)
	g, err = s.GetGroupBySlug(ctx, slug)
	require.NoError(t, err)
	assert.Equal(t, "Renamed", g.Name, "a restart must not undo a rename")
}

func TestSlugs_DeletedDefaultGroupComesBackOnLogin(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()
	slug := testutil.UniqueSlug(t, "dflt")
	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	t.Cleanup(func() {
		if g, err := s.GetGroupBySlug(ctx, slug); err == nil {
			_ = s.DeleteGroup(ctx, g.ID)
		}
	})

	_, err := s.EnsureGroup(ctx, slug)
	require.NoError(t, err)
	g, err := s.GetGroupBySlug(ctx, slug)
	require.NoError(t, err)
	require.NoError(t, s.DeleteGroup(ctx, g.ID))

	require.NoError(t, joinDefault(ctx, s, slug, user))
	g, err = s.GetGroupBySlug(ctx, slug)
	require.NoError(t, err)
	ids, err := s.ListUserGroupIDs(ctx, user.ID)
	require.NoError(t, err)
	assert.Contains(t, ids, g.ID)
}

func joinDefault(ctx context.Context, s store.Store, slug string, u store.User) error {
	return audit.InTx(ctx, s, func(tx store.Store) error {
		return auth.JoinDefaultGroup(ctx, testutil.AuditRecorder(), tx, slug, u, "github")
	})
}
