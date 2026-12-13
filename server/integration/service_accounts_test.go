package integration

import (
	"context"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/auth"
	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/domain/model"
	rbacdomain "github.com/iamtelescope/telescope/internal/domain/rbac"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
	pgstore "github.com/iamtelescope/telescope/internal/store/postgres"
	"github.com/iamtelescope/telescope/internal/testutil"
)

func createServiceAccount(t *testing.T, s store.Store, owner store.User) store.ServiceAccount {
	t.Helper()
	sa, err := s.CreateServiceAccount(t.Context(), store.CreateServiceAccountParams{
		Username:    "bot-" + testutil.UniqueUsername(t),
		Description: "deploys things",
		CreatedBy:   owner.ID,
		OwnerRole:   rbac.RoleServiceAccountOwner,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.DeleteUser(context.Background(), sa.ID) })
	return sa
}

func principalOf(u store.User) model.Principal {
	return model.Principal{ID: u.ID, Username: u.Username, Kind: u.Kind}
}

func pool(t *testing.T, s store.Store) *pgstore.Store {
	t.Helper()
	ss, ok := s.(*pgstore.Store)
	require.True(t, ok, "unsupported store type %T", s)
	return ss
}

func createTokenWith(t *testing.T, s store.Store, in store.CreateAPITokenParams) string {
	t.Helper()
	raw := uniqueToken(t, in.Name)
	in.TokenHash = common.HashSecret(raw)
	if in.Mode == "" {
		in.Mode = store.APITokenModeFull
	}
	if in.Slug == "" {
		in.Slug = in.Name
	}
	_, err := s.CreateAPIToken(t.Context(), in)
	require.NoError(t, err)
	return raw
}

func TestServiceAccounts_CreateMakesTheCreatorOwner(t *testing.T) {
	s := requireStore(t)
	owner := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	sa := createServiceAccount(t, s, owner)

	got, err := s.GetServiceAccountByUsername(t.Context(), sa.Username)
	require.NoError(t, err)
	assert.Equal(t, "deploys things", got.Description)
	require.NotNil(t, got.CreatedBy)
	assert.Equal(t, owner.ID, *got.CreatedBy)

	bindings, err := s.ListServiceAccountRoleBindingsByAccount(t.Context(), sa.ID)
	require.NoError(t, err)
	require.Len(t, bindings, 1)
	require.NotNil(t, bindings[0].UserID)
	assert.Equal(t, owner.ID, *bindings[0].UserID)
	assert.Equal(t, rbac.RoleServiceAccountOwner, bindings[0].Role)

	perms, err := rbac.ServiceAccountPermissionsFor(t.Context(), s, principalOf(owner), sa.ID)
	require.NoError(t, err)
	assert.Contains(t, perms, rbac.PermServiceAccountManageTokens)

	user, err := s.GetUserByID(t.Context(), sa.ID)
	require.NoError(t, err)
	assert.Equal(t, store.UserKindServiceAccount, user.Kind)
	assert.Nil(t, user.Provider, "an account has no way to sign in, so no provider")
}

func TestServiceAccounts_CannotSignIn(t *testing.T) {
	s := requireStore(t)
	owner := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	sa := createServiceAccount(t, s, owner)

	_, err := auth.CreateSession(t.Context(), s, sa.ID)
	assert.ErrorIs(t, err, store.ErrNotFound, "no path may create a session for an account")

	sessionID := "sess-" + testutil.UniqueProviderID(t)
	now := time.Now().UTC()
	_, err = pool(t, s).Pool().Exec(t.Context(),
		`INSERT INTO sessions (id, user_id, created_at, expires_at, last_seen_at) VALUES ($1, $2, $3, $4, $3)`,
		common.HashSecret(sessionID), sa.ID, now, now.Add(time.Hour))
	require.NoError(t, err)
	sess, user, err := auth.LoadSession(t.Context(), s, sessionID)
	require.NoError(t, err)
	assert.Nil(t, sess, "a session row for an account, however it got there, must not authenticate")
	assert.Nil(t, user)

	engine := buildHardenedLoginRouter(t, s, nil)
	srv, _ := testutil.NewServer(t, engine)
	resp := postLoginForm(t, srv, sa.Username, "anything-at-all")
	defer resp.Body.Close()
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
	assert.Nil(t, testutil.FindCookie(resp, auth.SessionCookieName))
}

func TestServiceAccounts_StayOutOfPeopleLists(t *testing.T) {
	s := requireStore(t)
	owner := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	sa := createServiceAccount(t, s, owner)

	people, _, err := s.ListUsersPage(t.Context(), store.UserListParams{Search: sa.Username, Window: store.Window{Limit: 50}})
	require.NoError(t, err)
	assert.Empty(t, people)

	everyone, _, err := s.ListUsersPage(t.Context(), store.UserListParams{
		Search: sa.Username, Kind: store.UserKindServiceAccount, Window: store.Window{Limit: 50},
	})
	require.NoError(t, err)
	require.Len(t, everyone, 1)
	assert.Equal(t, store.UserKindServiceAccount, everyone[0].Kind)

	var humans, all int64
	require.NoError(t, pool(t, s).Pool().QueryRow(t.Context(),
		`SELECT count(*) FILTER (WHERE kind = 'user'), count(*) FROM users`).Scan(&humans, &all))
	counted, err := s.CountUsers(t.Context())
	require.NoError(t, err)
	assert.Equal(t, humans, counted, "the first-user check counts people only")
	assert.Less(t, counted, all)
}

func TestServiceAccounts_ShareTheUsernameNamespace(t *testing.T) {
	s := requireStore(t)
	person := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	sa := createServiceAccount(t, s, person)

	_, err := s.CreateServiceAccount(t.Context(), store.CreateServiceAccountParams{
		Username: person.Username, CreatedBy: person.ID, OwnerRole: rbac.RoleServiceAccountOwner,
	})
	assert.ErrorIs(t, err, store.ErrUsernameTaken, "an account cannot take a person's name")

	_, err = s.CreateUser(t.Context(), store.CreateUserParams{
		Username: sa.Username, Provider: store.ProviderLocal, PasswordHash: &person.Username, IsActive: true,
	})
	assert.ErrorIs(t, err, store.ErrUsernameTaken, "nor a person an account's")

	_, err = s.GetUserByUsername(t.Context(), sa.Username)
	assert.ErrorIs(t, err, store.ErrNotFound, "a lookup by name only ever finds people")
}

func TestServiceAccounts_FieldsFollowTheKind(t *testing.T) {
	s := requireStore(t)
	person := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	sa := createServiceAccount(t, s, person)

	_, err := pool(t, s).Pool().Exec(t.Context(),
		`UPDATE users SET description = 'a person' WHERE id = $1`, person.ID)
	assert.Error(t, err, "a person has no description")

	_, err = pool(t, s).Pool().Exec(t.Context(),
		`UPDATE users SET description = NULL WHERE id = $1`, sa.ID)
	assert.Error(t, err, "an account always has one, even if empty")

	_, err = pool(t, s).Pool().Exec(t.Context(), `
		INSERT INTO service_account_role_bindings (user_id, user_kind, service_account_id, role)
		VALUES ($1, 'user', $2, $3)`, person.ID, person.ID, rbac.RoleServiceAccountOwner)
	assert.Error(t, err, "a role on an account cannot point at a person")

	require.NoError(t, s.DeleteUser(t.Context(), person.ID))
	got, err := s.GetServiceAccountByUsername(t.Context(), sa.Username)
	require.NoError(t, err, "the account outlives its creator")
	assert.Nil(t, got.CreatedBy)
}

func TestServiceAccounts_BindingSubjectsCarryTheirKind(t *testing.T) {
	s := requireStore(t)
	owner := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	sa := createServiceAccount(t, s, owner)
	other := createServiceAccount(t, s, owner)
	insert := func(subject int64, kind string, account int64) error {
		_, err := pool(t, s).Pool().Exec(t.Context(), `
			INSERT INTO service_account_role_bindings (user_id, user_kind, service_account_id, role)
			VALUES ($1, $2, $3, $4)`, subject, kind, account, rbac.RoleServiceAccountOwner)
		return err
	}

	assert.Error(t, insert(other.ID, store.UserKindUser, sa.ID), "an account is not a person")
	assert.Error(t, insert(owner.ID, store.UserKindUser, owner.ID), "a person is not an account to hold roles on")
	assert.Error(t, insert(sa.ID, store.UserKindServiceAccount, sa.ID), "an account never holds a role on itself")
	assert.NoError(t, insert(other.ID, store.UserKindServiceAccount, sa.ID), "an account may own another")
}

func TestServiceAccounts_RoleGraphStaysAcyclic(t *testing.T) {
	s := requireStore(t)
	ctx := t.Context()
	owner := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	a := createServiceAccount(t, s, owner)
	b := createServiceAccount(t, s, owner)
	c := createServiceAccount(t, s, owner)
	var cycle *store.ServiceAccountCycleError

	require.NoError(t, s.GrantServiceAccountRoleToUser(ctx, b.ID, a.ID, rbac.RoleServiceAccountOwner))
	require.NoError(t, s.GrantServiceAccountRoleToUser(ctx, c.ID, b.ID, rbac.RoleServiceAccountViewer))

	err := s.GrantServiceAccountRoleToUser(ctx, a.ID, b.ID, rbac.RoleServiceAccountOwner)
	require.ErrorAs(t, err, &cycle, "b on a closes a -> b -> a")
	assert.Equal(t, b.Username, cycle.Actor)
	assert.Equal(t, a.Username, cycle.Target)
	assert.ErrorAs(t, s.GrantServiceAccountRoleToUser(ctx, a.ID, c.ID, rbac.RoleServiceAccountViewer), &cycle,
		"any role counts, and the chain a -> b -> c is followed")

	team := testutil.CreateGroup(t, s, testutil.UniqueGroupName(t))
	require.NoError(t, s.GrantServiceAccountRoleToGroup(ctx, a.ID, team, rbac.RoleServiceAccountEditor))
	assert.ErrorAs(t, s.AddUsersToGroup(ctx, team, []int64{c.ID}), &cycle, "joining a group that holds a role on a")
	assert.ErrorAs(t, s.AddUsersToGroup(ctx, team, []int64{a.ID}), &cycle, "a group holding a role on a never takes a in")
	assert.Equal(t, a.Username, cycle.Actor)
	assert.Equal(t, a.Username, cycle.Target)
	require.NoError(t, s.AddUsersToGroup(ctx, team, []int64{owner.ID}), "people join freely")

	crew := testutil.CreateGroup(t, s, testutil.UniqueGroupName(t))
	require.NoError(t, s.AddUsersToGroup(ctx, crew, []int64{c.ID}))
	assert.ErrorAs(t, s.GrantServiceAccountRoleToGroup(ctx, a.ID, crew, rbac.RoleServiceAccountViewer), &cycle,
		"a role for a group that holds c")
	require.NoError(t, s.GrantServiceAccountRoleToGroup(ctx, c.ID, team, rbac.RoleServiceAccountViewer),
		"nothing in team reaches back to c")

	bindings, err := s.ListServiceAccountRoleBindingsByAccount(ctx, a.ID)
	require.NoError(t, err)
	assert.Len(t, bindings, 2, "a refused grant writes nothing: the creator and team")
}

func TestServiceAccounts_ConcurrentGrantsCannotCloseACycle(t *testing.T) {
	s := requireStore(t)
	owner := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	for range 10 {
		a := createServiceAccount(t, s, owner)
		b := createServiceAccount(t, s, owner)
		errs := make(chan error, 2)
		start := make(chan struct{})
		for _, pair := range [][2]int64{{a.ID, b.ID}, {b.ID, a.ID}} {
			go func() {
				<-start
				errs <- s.GrantServiceAccountRoleToUser(context.Background(), pair[0], pair[1], rbac.RoleServiceAccountOwner)
			}()
		}
		close(start)
		var failed int
		for range 2 {
			if err := <-errs; err != nil {
				var cycle *store.ServiceAccountCycleError
				require.ErrorAs(t, err, &cycle)
				failed++
			}
		}
		assert.Equal(t, 1, failed, "exactly one of two opposite grants goes through")
	}
}

func TestServiceAccounts_ActiveOwnerFollowsChains(t *testing.T) {
	s := requireStore(t)
	ctx := t.Context()
	person := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	terraform := createServiceAccount(t, s, person)
	child, err := s.CreateServiceAccount(ctx, store.CreateServiceAccountParams{
		Username: "child-" + testutil.UniqueUsername(t), CreatedBy: terraform.ID, OwnerRole: rbac.RoleServiceAccountOwner,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.DeleteUser(context.Background(), child.ID) })

	bindings, err := s.ListServiceAccountRoleBindingsByAccount(ctx, child.ID)
	require.NoError(t, err)
	require.Len(t, bindings, 1)
	assert.Equal(t, terraform.ID, *bindings[0].UserID, "an account that creates an account owns it")

	backed := func(id int64) bool {
		ok, err := s.ServiceAccountHasActiveOwner(ctx, id)
		require.NoError(t, err)
		return ok
	}
	names := func(loss store.OwnerLoss) []string {
		refs, err := s.ListServiceAccountsOrphanedBy(ctx, loss)
		require.NoError(t, err)
		out := []string{}
		for _, r := range refs {
			out = append(out, r.Username)
		}
		return out
	}
	assert.True(t, backed(terraform.ID))
	assert.True(t, backed(child.ID), "an active account with an active owner counts as an owner")

	assert.ElementsMatch(t, []string{terraform.Username, child.Username}, names(store.OwnerLoss{MemberUserID: person.ID}),
		"deactivating the person strands the whole chain")
	assert.Equal(t, []string{child.Username}, names(store.OwnerLoss{MemberUserID: terraform.ID}),
		"disabling terraform strands what it owns")
	assert.ElementsMatch(t, []string{terraform.Username, child.Username},
		names(store.OwnerLoss{AccountID: terraform.ID, OwnerUserIDs: []int64{person.ID}}))
	assert.Empty(t, names(store.OwnerLoss{AccountID: child.ID, OwnerUserIDs: []int64{person.ID}}),
		"a binding that does not exist changes nothing")

	second := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	team := testutil.CreateGroup(t, s, testutil.UniqueGroupName(t))
	testutil.AddUserToGroup(t, s, second.ID, team)
	require.NoError(t, s.GrantServiceAccountRoleToUser(ctx, terraform.ID, second.ID, rbac.RoleServiceAccountOwner))
	require.NoError(t, s.GrantServiceAccountRoleToGroup(ctx, terraform.ID, team, rbac.RoleServiceAccountOwner))
	assert.Empty(t, names(store.OwnerLoss{AccountID: terraform.ID, OwnerUserIDs: []int64{person.ID}}), "one of three owners")
	assert.ElementsMatch(t, []string{terraform.Username, child.Username}, names(store.OwnerLoss{
		AccountID: terraform.ID, OwnerUserIDs: []int64{person.ID, second.ID}, GroupIDs: []int64{team},
	}), "all three at once")

	disabled := false
	require.NoError(t, s.UpdateServiceAccount(ctx, store.UpdateServiceAccountParams{ID: terraform.ID, IsActive: &disabled}))
	assert.True(t, backed(terraform.ID), "a disabled account keeps its own owner")
	assert.False(t, backed(child.ID), "but no longer backs what it owns")
}

func TestServiceAccounts_DeleteTakesTokensAndBindings(t *testing.T) {
	s := requireStore(t)
	owner := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	sa := createServiceAccount(t, s, owner)
	createTokenWith(t, s, store.CreateAPITokenParams{UserID: sa.ID, Name: "deploy"})

	require.NoError(t, s.DeleteUser(t.Context(), sa.ID))

	_, err := s.GetServiceAccountByUsername(t.Context(), sa.Username)
	assert.ErrorIs(t, err, store.ErrNotFound)
	bindings, err := s.ListServiceAccountRoleBindingsByAccount(t.Context(), sa.ID)
	require.NoError(t, err)
	assert.Empty(t, bindings)
	assert.Equal(t, 0, tokenCountForUser(t, s, sa.ID))
}

type tokenClients struct {
	identity telescopev1.IdentityServiceClient
	sources  telescopev1.SourceServiceClient
}

func newTokenClients(t *testing.T, s store.Store) tokenClients {
	t.Helper()
	g := testutil.NewGRPC(t, s)
	return tokenClients{
		identity: telescopev1.NewIdentityServiceClient(g.Conn),
		sources:  telescopev1.NewSourceServiceClient(g.Conn),
	}
}

func (c tokenClients) whoAmi(token string) (*telescopev1.WhoAmiResponse, error) {
	return c.identity.WhoAmi(testutil.WithBearer(context.Background(), token), &telescopev1.WhoAmiRequest{})
}

func TestAPITokens_LastUsedIsRecordedAndThrottled(t *testing.T) {
	s := requireStore(t)
	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	token := createTokenWith(t, s, store.CreateAPITokenParams{UserID: user.ID, Name: "t"})

	lastUsed := func() *time.Time {
		var at *time.Time
		require.NoError(t, pool(t, s).Pool().QueryRow(t.Context(),
			`SELECT last_used_at FROM api_tokens WHERE token = $1`, common.HashSecret(token)).Scan(&at))
		return at
	}
	require.Nil(t, lastUsed())

	c := newTokenClients(t, s)
	_, err := c.whoAmi(token)
	require.NoError(t, err)
	first := lastUsed()
	require.NotNil(t, first)

	_, err = c.whoAmi(token)
	require.NoError(t, err)
	assert.Equal(t, first.UnixMicro(), lastUsed().UnixMicro(), "a second use within the minute writes nothing")
}

type scopedFixture struct {
	user                 store.User
	nginx, billing, aud  int64
	nginxSlug, auditSlug string
	billingSlug          string
}

func newScopedFixture(t *testing.T, s store.Store) scopedFixture {
	t.Helper()
	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	f := scopedFixture{
		user:        user,
		nginxSlug:   "nginx-" + testutil.UniqueProviderID(t),
		billingSlug: "billing-" + testutil.UniqueProviderID(t),
		auditSlug:   "audit-" + testutil.UniqueProviderID(t),
	}
	f.nginx = testutil.CreateSource(t, s, "clickhouse", f.nginxSlug, nil)
	f.billing = testutil.CreateSource(t, s, "clickhouse", f.billingSlug, nil)
	f.aud = testutil.CreateSource(t, s, "clickhouse", f.auditSlug, nil)
	testutil.GrantSourceRoleToUserFixture(t, s, f.nginx, user.ID, rbac.RoleSourceUser)
	testutil.GrantSourceRoleToUserFixture(t, s, f.billing, user.ID, rbac.RoleSourceViewer)
	testutil.GrantSourceRoleToUserFixture(t, s, f.aud, user.ID, rbac.RoleSourceOwner)
	return f
}

func (c tokenClients) listedSourceSlugs(t *testing.T, token string, access telescopev1.SourceAccess) []string {
	t.Helper()
	resp, err := c.sources.ListSources(testutil.WithBearer(context.Background(), token),
		&telescopev1.ListSourcesRequest{PageSize: 200, Access: access})
	require.NoError(t, err)
	out := []string{}
	for _, src := range resp.GetSources() {
		out = append(out, src.GetSlug())
	}
	slices.Sort(out)
	return out
}

func TestAPITokens_ScopedTokenSeesOnlyItsSources(t *testing.T) {
	s := requireStore(t)
	f := newScopedFixture(t, s)
	c := newTokenClients(t, s)

	full := createTokenWith(t, s, store.CreateAPITokenParams{UserID: f.user.ID, Name: "full"})
	scoped := createTokenWith(t, s, store.CreateAPITokenParams{
		UserID: f.user.ID, Name: "scoped", Mode: store.APITokenModeScoped,
		Scopes: []store.APITokenScope{
			{Kind: store.ScopeKindSource, SourceID: &f.nginx, Permissions: []string{rbac.PermSourceRead, rbac.PermSourceUse}},
			{Kind: store.ScopeKindSource, SourceID: &f.billing, Permissions: []string{rbac.PermSourceRead, rbac.PermSourceUse}},
		},
	})
	nothing := createTokenWith(t, s, store.CreateAPITokenParams{UserID: f.user.ID, Name: "empty", Mode: store.APITokenModeScoped})
	read := telescopev1.SourceAccess_SOURCE_ACCESS_READ

	all := []string{f.auditSlug, f.billingSlug, f.nginxSlug}
	slices.Sort(all)
	assert.Equal(t, all, c.listedSourceSlugs(t, full, read), "a full token is its owner")

	want := []string{f.billingSlug, f.nginxSlug}
	slices.Sort(want)
	assert.Equal(t, want, c.listedSourceSlugs(t, scoped, read))
	assert.Empty(t, c.listedSourceSlugs(t, nothing, read), "a scoped token with no scopes can do nothing")

	_, err := c.sources.GetSource(testutil.WithBearer(context.Background(), scoped), &telescopev1.GetSourceRequest{Slug: f.auditSlug})
	assert.Equal(t, codes.NotFound, status.Code(err), "a source outside the scope does not exist for the token")
	assert.Equal(t, "source not found or you have no permission to read it", status.Convert(err).Message())

	_, err = c.sources.GetSource(testutil.WithBearer(context.Background(), scoped), &telescopev1.GetSourceRequest{Slug: f.billingSlug})
	require.NoError(t, err)
	assert.Equal(t, []string{f.nginxSlug}, c.listedSourceSlugs(t, scoped, telescopev1.SourceAccess_SOURCE_ACCESS_USE),
		"use on billing is cut by the owner's viewer role")
}

func TestAPITokens_ScopeForEverySourceAndOwnerLosingAccess(t *testing.T) {
	s := requireStore(t)
	f := newScopedFixture(t, s)
	c := newTokenClients(t, s)
	read := telescopev1.SourceAccess_SOURCE_ACCESS_READ

	everyRead := createTokenWith(t, s, store.CreateAPITokenParams{
		UserID: f.user.ID, Name: "read-all", Mode: store.APITokenModeScoped,
		Scopes: []store.APITokenScope{{Kind: store.ScopeKindSource, Permissions: []string{rbac.PermSourceRead}}},
	})
	all := []string{f.auditSlug, f.billingSlug, f.nginxSlug}
	slices.Sort(all)
	assert.Equal(t, all, c.listedSourceSlugs(t, everyRead, read))

	_, err := s.RevokeSourceRoleFromUser(t.Context(), f.aud, f.user.ID, rbac.RoleSourceOwner)
	require.NoError(t, err)
	want := []string{f.billingSlug, f.nginxSlug}
	slices.Sort(want)
	assert.Equal(t, want, c.listedSourceSlugs(t, everyRead, read), "the token loses what its owner loses")
}

func TestAPITokens_ScopedGlobalPermissions(t *testing.T) {
	s := requireStore(t)
	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	require.NoError(t, s.GrantGlobalRoleToUser(t.Context(), user.ID, rbac.RoleGlobalSourceManager))

	withCreate := createTokenWith(t, s, store.CreateAPITokenParams{
		UserID: user.ID, Name: "creator", Mode: store.APITokenModeScoped,
		Scopes: []store.APITokenScope{{Kind: store.ScopeKindGlobal, Permissions: []string{rbac.PermGlobalCreateSource}}},
	})
	readOnly := createTokenWith(t, s, store.CreateAPITokenParams{
		UserID: user.ID, Name: "reader", Mode: store.APITokenModeScoped,
		Scopes: []store.APITokenScope{{Kind: store.ScopeKindSource, Permissions: []string{rbac.PermSourceRead}}},
	})

	c := newTokenClients(t, s)
	create := func(token string) error {
		slug := "scoped-" + testutil.UniqueProviderID(t)
		_, err := c.sources.CreateSource(testutil.WithBearer(context.Background(), token),
			&telescopev1.CreateSourceRequest{Source: clickhouseSource(slug, slug, "no-such-connection")})
		if err == nil {
			t.Cleanup(func() { _ = s.DeleteSourceBySlug(context.Background(), slug) })
		}
		return err
	}
	assert.NotEqual(t, codes.PermissionDenied, status.Code(create(withCreate)),
		"create_source is scoped in, so the call gets past the permission check")
	assert.Equal(t, codes.PermissionDenied, status.Code(create(readOnly)),
		"create_source was not scoped in")
}

func TestAPITokens_ScopeRowsGoWithTheirSource(t *testing.T) {
	s := requireStore(t)
	f := newScopedFixture(t, s)
	createTokenWith(t, s, store.CreateAPITokenParams{
		UserID: f.user.ID, Name: "scoped", Mode: store.APITokenModeScoped,
		Scopes: []store.APITokenScope{{Kind: store.ScopeKindSource, SourceID: &f.nginx, Permissions: []string{rbac.PermSourceRead}}},
	})

	count := func() int {
		var n int
		require.NoError(t, pool(t, s).Pool().QueryRow(t.Context(),
			`SELECT count(*)::int FROM api_token_scopes WHERE source_id = $1`, f.nginx).Scan(&n))
		return n
	}
	require.Equal(t, 1, count())
	require.NoError(t, s.DeleteSourceBySlug(t.Context(), f.nginxSlug))
	assert.Equal(t, 0, count())
}

func TestAPITokens_ScopeTargetsAreChecked(t *testing.T) {
	s := requireStore(t)
	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	conn := testutil.CreateConnection(t, s, "clickhouse", testutil.UniqueGroupName(t), "{}")

	_, err := s.CreateAPIToken(t.Context(), store.CreateAPITokenParams{
		UserID: user.ID, Name: "bad", TokenHash: common.HashSecret(uniqueToken(t, "bad")), Mode: store.APITokenModeScoped,
		Scopes: []store.APITokenScope{{Kind: store.ScopeKindSource, ConnectionID: &conn, Permissions: []string{"read"}}},
	})
	assert.Error(t, err, "a source scope cannot point at a connection")

	var n int
	require.NoError(t, pool(t, s).Pool().QueryRow(t.Context(),
		`SELECT count(*)::int FROM api_tokens WHERE user_id = $1`, user.ID).Scan(&n))
	assert.Equal(t, 0, n, "the token and its scopes are written together or not at all")
}

func TestServiceAccounts_RolesListIncludesTheNewKind(t *testing.T) {
	s := requireStore(t)
	admin := testutil.CreateAdminUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	roles, err := rbacdomain.NewService(s, testutil.AuditRecorder()).ListRoles(t.Context(), principalOf(admin))
	require.NoError(t, err)
	kinds := map[string]bool{}
	for _, r := range roles {
		kinds[r.Kind] = true
	}
	assert.True(t, kinds[rbac.RoleKindServiceAccount])
}
