package integration

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	tokensdomain "github.com/iamtelescope/telescope/internal/domain/apitokens"
	"github.com/iamtelescope/telescope/internal/domain/filtering/filteringtest"
	rbacdomain "github.com/iamtelescope/telescope/internal/domain/rbac"
	sadomain "github.com/iamtelescope/telescope/internal/domain/serviceaccounts"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

type accountClients struct {
	rbacClients
	accounts telescopev1.ServiceAccountServiceClient
	tokens   telescopev1.TokenServiceClient
}

func newAccountClients(t *testing.T, c rbacClients) accountClients {
	g := testutil.NewGRPC(t, requireStore(t))
	return accountClients{
		rbacClients: c,
		accounts:    telescopev1.NewServiceAccountServiceClient(g.Conn),
		tokens:      telescopev1.NewTokenServiceClient(g.Conn),
	}
}

func bearer(secret string) context.Context {
	return testutil.WithBearer(context.Background(), secret)
}

func scopedToken(name string, scopes ...*telescopev1.TokenScope) *telescopev1.Token {
	return &telescopev1.Token{Name: name, Mode: telescopev1.TokenMode_TOKEN_MODE_SCOPED, Scopes: scopes}
}

func TestGRPCServiceAccounts_Lifecycle(t *testing.T) {
	s := requireStore(t)
	c := newAccountClients(t, newRBACClients(t, s))
	_, admin := grpcAdmin(t, s)

	connSlug := testutil.UniqueSlug(t, "conn")
	srcSlug := testutil.UniqueSlug(t, "src")
	otherSlug := testutil.UniqueSlug(t, "src")
	dropConnection(t, c.grpcClients, admin, connSlug)
	dropSource(t, c.grpcClients, admin, srcSlug)
	dropSource(t, c.grpcClients, admin, otherSlug)
	_, err := c.conns.CreateConnection(admin, &telescopev1.CreateConnectionRequest{Connection: clickhouseConnection(connSlug, "Prod")})
	require.NoError(t, err)
	for _, slug := range []string{srcSlug, otherSlug} {
		_, err = c.sources.CreateSource(admin, &telescopev1.CreateSourceRequest{Source: clickhouseSource(slug, "Events", connSlug)})
		require.NoError(t, err)
	}

	slug := testutil.UniqueSlug(t, "bot")
	created, err := c.accounts.CreateServiceAccount(admin, &telescopev1.CreateServiceAccountRequest{
		ServiceAccount: &telescopev1.ServiceAccount{Slug: slug, Description: "deploys"},
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = c.accounts.DeleteServiceAccount(admin, &telescopev1.DeleteServiceAccountRequest{Slug: slug})
	})
	assert.NotEmpty(t, created.GetUid())
	assert.True(t, created.GetActive())
	assert.NotEmpty(t, created.GetCreator())

	_, err = c.accounts.CreateServiceAccount(admin, &telescopev1.CreateServiceAccountRequest{ServiceAccount: &telescopev1.ServiceAccount{Slug: slug}})
	assert.Equal(t, codes.AlreadyExists, status.Code(err))

	list, err := c.accounts.ListServiceAccounts(admin, &telescopev1.ListServiceAccountsRequest{Filter: bySlug(slug)})
	require.NoError(t, err)
	require.Len(t, list.GetServiceAccounts(), 1)
	assert.Equal(t, created.GetUid(), list.GetServiceAccounts()[0].GetUid())

	off := false
	updated, err := c.accounts.UpdateServiceAccount(admin, &telescopev1.UpdateServiceAccountRequest{
		ServiceAccount: &telescopev1.ServiceAccount{Slug: slug, Description: "ships builds", Active: &off},
		UpdateMask:     &fieldmaskpb.FieldMask{Paths: []string{"active"}},
	})
	require.NoError(t, err)
	assert.False(t, updated.GetActive())
	assert.Equal(t, "deploys", updated.GetDescription(), "a field outside the mask stays")

	reset, err := c.accounts.UpdateServiceAccount(admin, &telescopev1.UpdateServiceAccountRequest{
		ServiceAccount: &telescopev1.ServiceAccount{Slug: slug},
		UpdateMask:     &fieldmaskpb.FieldMask{Paths: []string{"active"}},
	})
	require.NoError(t, err)
	assert.True(t, reset.GetActive(), "active named in the mask without a value goes back to what create gives")

	_, err = c.accounts.UpdateServiceAccount(admin, &telescopev1.UpdateServiceAccountRequest{
		ServiceAccount: &telescopev1.ServiceAccount{Slug: slug, Active: &off},
		UpdateMask:     &fieldmaskpb.FieldMask{Paths: []string{"active"}},
	})
	require.NoError(t, err)

	tokenReq := &telescopev1.CreateServiceAccountTokenRequest{
		ServiceAccount: slug,
		Token: scopedToken("CI", &telescopev1.TokenScope{
			Kind: telescopev1.ResourceKind_RESOURCE_KIND_SOURCE, Name: srcSlug, Permissions: []string{rbac.PermSourceRead},
		}),
	}
	_, err = c.accounts.CreateServiceAccountToken(admin, tokenReq)
	require.Equal(t, codes.FailedPrecondition, status.Code(err))
	require.NotNil(t, errorInfo(err))
	assert.Equal(t, telescopev1.ErrorReason_ACCOUNT_DISABLED.String(), errorInfo(err).GetReason())

	on := true
	_, err = c.accounts.UpdateServiceAccount(admin, &telescopev1.UpdateServiceAccountRequest{
		ServiceAccount: &telescopev1.ServiceAccount{Slug: slug, Active: &on},
	})
	require.NoError(t, err)

	_, err = c.accounts.CreateServiceAccountToken(admin, tokenReq)
	assert.Contains(t, violations(t, err), "token.scopes", "the account must hold what the scope names")

	for _, src := range []string{srcSlug, otherSlug} {
		_, err = c.access.GrantRole(admin, &telescopev1.GrantRoleRequest{Resource: sourceResource(src), Subject: account(slug), Role: rbac.RoleSourceViewer})
		require.NoError(t, err)
	}
	tok, err := c.accounts.CreateServiceAccountToken(admin, tokenReq)
	require.NoError(t, err)
	require.NotEmpty(t, tok.GetSecret(), "the secret is in the create response")
	assert.Equal(t, telescopev1.TokenMode_TOKEN_MODE_SCOPED, tok.GetMode())
	require.Len(t, tok.GetScopes(), 1)
	assert.Equal(t, srcSlug, tok.GetScopes()[0].GetName())

	robot := bearer(tok.GetSecret())
	me, err := c.ident.WhoAmi(robot, &telescopev1.WhoAmiRequest{})
	require.NoError(t, err)
	assert.Equal(t, telescopev1.SubjectKind_SUBJECT_KIND_SERVICE_ACCOUNT, me.GetKind())
	assert.Equal(t, slug, me.GetName())
	seen, err := c.sources.ListSources(robot, &telescopev1.ListSourcesRequest{})
	require.NoError(t, err)
	require.Len(t, seen.GetSources(), 1, "the token reaches only the source its scope names")
	assert.Equal(t, srcSlug, seen.GetSources()[0].GetSlug())

	tokens, err := c.accounts.ListServiceAccountTokens(admin, &telescopev1.ListServiceAccountTokensRequest{ServiceAccount: slug})
	require.NoError(t, err)
	require.Len(t, tokens.GetTokens(), 1)
	assert.Empty(t, tokens.GetTokens()[0].GetSecret(), "a list never shows the secret")

	del := &telescopev1.DeleteServiceAccountTokenRequest{ServiceAccount: slug, Slug: tok.GetSlug()}
	_, err = c.accounts.DeleteServiceAccountToken(admin, del)
	require.NoError(t, err)
	_, err = c.accounts.DeleteServiceAccountToken(admin, del)
	assert.Equal(t, codes.NotFound, status.Code(err))
	_, err = c.ident.WhoAmi(robot, &telescopev1.WhoAmiRequest{})
	assert.Equal(t, codes.Unauthenticated, status.Code(err), "a revoked token stops working")

	_, err = c.accounts.DeleteServiceAccount(admin, &telescopev1.DeleteServiceAccountRequest{Slug: slug})
	require.NoError(t, err)
	_, err = c.accounts.GetServiceAccount(admin, &telescopev1.GetServiceAccountRequest{Slug: slug})
	assert.Equal(t, codes.NotFound, status.Code(err))
}

func TestGRPCTokens_Own(t *testing.T) {
	s := requireStore(t)
	c := newAccountClients(t, newRBACClients(t, s))
	_, admin := grpcAdmin(t, s)

	slug := testutil.UniqueSlug(t, "tok")
	expires := time.Now().Add(24 * time.Hour).Truncate(time.Second)
	created, err := c.tokens.CreateToken(admin, &telescopev1.CreateTokenRequest{Token: &telescopev1.Token{
		Slug: slug, Name: "laptop", Mode: telescopev1.TokenMode_TOKEN_MODE_FULL, ExpireTime: timestamppb.New(expires),
	}})
	require.NoError(t, err)
	require.NotEmpty(t, created.GetSecret())
	assert.True(t, expires.Equal(created.GetExpireTime().AsTime()))
	assert.NotEmpty(t, created.GetPrefix())

	_, err = c.tokens.CreateToken(admin, &telescopev1.CreateTokenRequest{Token: &telescopev1.Token{Slug: slug, Name: "again", Mode: telescopev1.TokenMode_TOKEN_MODE_FULL}})
	assert.Equal(t, codes.AlreadyExists, status.Code(err))

	_, err = c.tokens.CreateToken(admin, &telescopev1.CreateTokenRequest{Token: &telescopev1.Token{Name: "no mode"}})
	assert.Contains(t, violations(t, err), "token.mode", "the mode is never assumed")

	me, err := c.ident.WhoAmi(bearer(created.GetSecret()), &telescopev1.WhoAmiRequest{})
	require.NoError(t, err)
	assert.Equal(t, telescopev1.SubjectKind_SUBJECT_KIND_USER, me.GetKind())

	list, err := c.tokens.ListTokens(admin, &telescopev1.ListTokensRequest{Filter: bySlug(slug)})
	require.NoError(t, err)
	require.Len(t, list.GetTokens(), 1)
	assert.Empty(t, list.GetTokens()[0].GetSecret())

	perms, err := c.tokens.ListTokenPermissions(admin, &telescopev1.ListTokenPermissionsRequest{Filter: `kind = "RESOURCE_KIND_SOURCE"`, PageSize: 200})
	require.NoError(t, err)
	require.NotEmpty(t, perms.GetTokenPermissions())
	for _, p := range perms.GetTokenPermissions() {
		assert.Equal(t, telescopev1.ResourceKind_RESOURCE_KIND_SOURCE, p.GetKind())
		assert.NotEmpty(t, p.GetDescription())
	}
	listPerms := func(filter string) ([]*telescopev1.TokenPermission, error) {
		res, err := c.tokens.ListTokenPermissions(admin, &telescopev1.ListTokenPermissionsRequest{Filter: filter, PageSize: 200})
		return res.GetTokenPermissions(), err
	}
	samePerm := func(a, b *telescopev1.TokenPermission) bool {
		return a.GetKind() == b.GetKind() && a.GetName() == b.GetName()
	}
	require.NotEmpty(t, perms.GetTokenPermissions())
	filteringtest.FindsByEveryField(t, rbacdomain.TokenPermissionFilter, perms.GetTokenPermissions()[0], listPerms, samePerm)

	_, err = c.tokens.DeleteToken(admin, &telescopev1.DeleteTokenRequest{Slug: slug})
	require.NoError(t, err)
	_, err = c.tokens.DeleteToken(admin, &telescopev1.DeleteTokenRequest{Slug: slug})
	assert.Equal(t, codes.NotFound, status.Code(err))
}

func TestGRPCTokens_OwnTokensNeedManageOwnTokens(t *testing.T) {
	s := requireStore(t)
	c := newAccountClients(t, newRBACClients(t, s))
	adminUser, admin := grpcAdmin(t, s)
	robot := grpcServiceAccount(t, s, adminUser.ID)
	full := &telescopev1.Token{Mode: telescopev1.TokenMode_TOKEN_MODE_FULL}

	sibling, err := c.tokens.CreateToken(admin, &telescopev1.CreateTokenRequest{Token: &telescopev1.Token{Name: "sibling", Mode: telescopev1.TokenMode_TOKEN_MODE_FULL}})
	require.NoError(t, err)
	scoped, err := c.tokens.CreateToken(admin, &telescopev1.CreateTokenRequest{Token: scopedToken("narrow",
		&telescopev1.TokenScope{
			Kind:        telescopev1.ResourceKind_RESOURCE_KIND_SERVICE_ACCOUNT,
			Permissions: []string{rbac.PermServiceAccountRead, rbac.PermServiceAccountManageTokens},
		},
	)})
	require.NoError(t, err)
	narrow := bearer(scoped.GetSecret())

	full.Name = "wider"
	_, err = c.tokens.CreateToken(narrow, &telescopev1.CreateTokenRequest{Token: full})
	assert.Equal(t, codes.PermissionDenied, status.Code(err), "a scoped token without manage_own_tokens issues none of its own")
	_, err = c.tokens.ListTokens(narrow, &telescopev1.ListTokensRequest{})
	assert.Equal(t, codes.PermissionDenied, status.Code(err), "nor lists its siblings")
	_, err = c.tokens.DeleteToken(narrow, &telescopev1.DeleteTokenRequest{Slug: sibling.GetSlug()})
	assert.Equal(t, codes.PermissionDenied, status.Code(err), "nor revokes one")
	_, err = c.tokens.ListTokenPermissions(narrow, &telescopev1.ListTokenPermissionsRequest{})
	assert.NoError(t, err, "the permission catalogue needs no manage_own_tokens")
	_, err = c.ident.WhoAmi(bearer(sibling.GetSecret()), &telescopev1.WhoAmiRequest{})
	assert.NoError(t, err, "the sibling still works")

	viaScope, err := c.accounts.CreateServiceAccountToken(narrow, &telescopev1.CreateServiceAccountTokenRequest{
		ServiceAccount: robot.Username,
		Token:          &telescopev1.Token{Name: "via scope", Mode: telescopev1.TokenMode_TOKEN_MODE_SCOPED, Scopes: []*telescopev1.TokenScope{{Kind: telescopev1.ResourceKind_RESOURCE_KIND_GLOBAL, Permissions: []string{rbac.PermViewOwnHistory}}}},
	})
	require.NoError(t, err, "manage_tokens on a service account is a scope like any other")
	_, err = c.accounts.ListServiceAccountTokens(narrow, &telescopev1.ListServiceAccountTokensRequest{ServiceAccount: robot.Username})
	assert.NoError(t, err)

	reader, err := c.tokens.CreateToken(admin, &telescopev1.CreateTokenRequest{Token: scopedToken("reader",
		&telescopev1.TokenScope{Kind: telescopev1.ResourceKind_RESOURCE_KIND_SERVICE_ACCOUNT, Name: robot.Username, Permissions: []string{rbac.PermServiceAccountRead}})})
	require.NoError(t, err)
	_, err = c.accounts.ListServiceAccountTokens(bearer(reader.GetSecret()), &telescopev1.ListServiceAccountTokensRequest{ServiceAccount: robot.Username})
	assert.NoError(t, err, "read on the account lists its tokens")
	_, err = c.accounts.CreateServiceAccountToken(bearer(reader.GetSecret()), &telescopev1.CreateServiceAccountTokenRequest{
		ServiceAccount: robot.Username, Token: &telescopev1.Token{Name: "no", Mode: telescopev1.TokenMode_TOKEN_MODE_FULL},
	})
	assert.Equal(t, codes.PermissionDenied, status.Code(err), "issuing needs manage_tokens")

	robotFull, err := c.accounts.CreateServiceAccountToken(admin, &telescopev1.CreateServiceAccountTokenRequest{
		ServiceAccount: robot.Username, Token: &telescopev1.Token{Name: "robot", Mode: telescopev1.TokenMode_TOKEN_MODE_FULL},
	})
	require.NoError(t, err)
	asRobot := bearer(robotFull.GetSecret())
	full.Name = "forever"
	_, err = c.tokens.CreateToken(asRobot, &telescopev1.CreateTokenRequest{Token: full})
	assert.Equal(t, codes.PermissionDenied, status.Code(err), "a service account does not mint its own tokens past manage_tokens")
	_, err = c.tokens.ListTokens(asRobot, &telescopev1.ListTokensRequest{})
	assert.Equal(t, codes.PermissionDenied, status.Code(err))
	_, err = c.tokens.DeleteToken(asRobot, &telescopev1.DeleteTokenRequest{Slug: viaScope.GetSlug()})
	assert.Equal(t, codes.PermissionDenied, status.Code(err))
	list, err := c.accounts.ListServiceAccountTokens(admin, &telescopev1.ListServiceAccountTokensRequest{ServiceAccount: robot.Username})
	require.NoError(t, err)
	assert.Len(t, list.GetTokens(), 2, "nothing was minted or revoked")

	given, err := c.tokens.CreateToken(admin, &telescopev1.CreateTokenRequest{Token: scopedToken("manager",
		&telescopev1.TokenScope{Kind: telescopev1.ResourceKind_RESOURCE_KIND_GLOBAL, Permissions: []string{rbac.PermManageOwnTokens}},
	)})
	require.NoError(t, err)
	manager := bearer(given.GetSecret())
	_, err = c.tokens.ListTokens(manager, &telescopev1.ListTokensRequest{})
	assert.NoError(t, err, "a scoped token given manage_own_tokens may")
	_, err = c.tokens.DeleteToken(manager, &telescopev1.DeleteTokenRequest{Slug: sibling.GetSlug()})
	assert.NoError(t, err)

	refused, err := s.ListAuditEventsPage(context.Background(), store.AuditListParams{
		Where: `action = 'user.token.create' and outcome = 'denied' and actor_id = ` + strconv.FormatInt(adminUser.ID, 10),
		From:  time.Now().Add(-time.Hour), To: time.Now().Add(time.Minute), Limit: 10,
	})
	require.NoError(t, err)
	assert.NotEmpty(t, refused, "the refusal is in the audit log")
}

func TestGRPCAccess_SubjectAcrossResources(t *testing.T) {
	s := requireStore(t)
	c := newRBACClients(t, s)
	adminUser, admin := grpcAdmin(t, s)
	robot := grpcServiceAccount(t, s, adminUser.ID)
	person, personCtx := grpcNobody(t, s)

	connSlug := testutil.UniqueSlug(t, "conn")
	srcSlug := testutil.UniqueSlug(t, "src")
	hiddenSlug := testutil.UniqueSlug(t, "src")
	dropConnection(t, c.grpcClients, admin, connSlug)
	dropSource(t, c.grpcClients, admin, srcSlug)
	dropSource(t, c.grpcClients, admin, hiddenSlug)
	_, err := c.conns.CreateConnection(admin, &telescopev1.CreateConnectionRequest{Connection: clickhouseConnection(connSlug, "Prod")})
	require.NoError(t, err)
	for _, slug := range []string{srcSlug, hiddenSlug} {
		_, err = c.sources.CreateSource(admin, &telescopev1.CreateSourceRequest{Source: clickhouseSource(slug, "Events", connSlug)})
		require.NoError(t, err)
	}
	grants := []*telescopev1.GrantRoleRequest{
		{Resource: globalResource(), Subject: account(robot.Username), Role: rbac.RoleGlobalSourceManager},
		{Resource: sourceResource(srcSlug), Subject: account(robot.Username), Role: rbac.RoleSourceViewer},
		{Resource: sourceResource(hiddenSlug), Subject: account(robot.Username), Role: rbac.RoleSourceViewer},
		{Resource: connectionResource(connSlug), Subject: account(robot.Username), Role: rbac.RoleConnectionViewer},
		{Resource: sourceResource(srcSlug), Subject: user(person.Username), Role: rbac.RoleSourceOwner},
	}
	for _, g := range grants {
		_, err := c.access.GrantRole(admin, g)
		require.NoError(t, err)
	}

	all, err := c.access.ListRoleBindings(admin, &telescopev1.ListRoleBindingsRequest{Subject: account(robot.Username)})
	require.NoError(t, err)
	var got []string
	for _, b := range all.GetRoleBindings() {
		assert.Equal(t, robot.Username, b.GetSubject().GetName())
		got = append(got, b.GetResource().GetKind().String()+"/"+b.GetResource().GetName()+":"+b.GetRole())
	}
	assert.Contains(t, got, "RESOURCE_KIND_GLOBAL/:"+rbac.RoleGlobalSourceManager)
	assert.Contains(t, got, "RESOURCE_KIND_SOURCE/"+srcSlug+":"+rbac.RoleSourceViewer)
	assert.Contains(t, got, "RESOURCE_KIND_SOURCE/"+hiddenSlug+":"+rbac.RoleSourceViewer)
	assert.Contains(t, got, "RESOURCE_KIND_CONNECTION/"+connSlug+":"+rbac.RoleConnectionViewer)
	assert.Equal(t, "RESOURCE_KIND_GLOBAL", got[0][:len("RESOURCE_KIND_GLOBAL")], "global first, then by kind and name")

	var paged []string
	token := ""
	for {
		res, err := c.access.ListRoleBindings(admin, &telescopev1.ListRoleBindingsRequest{Subject: account(robot.Username), PageSize: 1, PageToken: token})
		require.NoError(t, err)
		for _, b := range res.GetRoleBindings() {
			paged = append(paged, b.GetResource().GetKind().String()+"/"+b.GetResource().GetName()+":"+b.GetRole())
		}
		if token = res.GetNextPageToken(); token == "" {
			break
		}
	}
	assert.Equal(t, got, paged)

	mine, err := c.access.ListRoleBindings(personCtx, &telescopev1.ListRoleBindingsRequest{Subject: account(robot.Username)})
	require.NoError(t, err)
	require.Len(t, mine.GetRoleBindings(), 1, "only where the caller may grant: the source they own, no global without grant_global_role")
	assert.Equal(t, srcSlug, mine.GetRoleBindings()[0].GetResource().GetName())

	none, err := c.access.ListRoleBindings(admin, &telescopev1.ListRoleBindingsRequest{Subject: account("no-such-account")})
	require.NoError(t, err)
	assert.Empty(t, none.GetRoleBindings())

	assert.Contains(t, violations(t, func() error {
		_, err := c.access.ListRoleBindings(admin, &telescopev1.ListRoleBindingsRequest{})
		return err
	}()), "resource.kind", "neither resource nor subject")
}

func TestGRPCPeopleAccountsTokens_FilterByEveryField(t *testing.T) {
	s := requireStore(t)
	c := newAccountClients(t, newRBACClients(t, s))
	_, admin := grpcAdmin(t, s)

	name := testutil.UniqueUsername(t)
	_, err := c.users.CreateUser(admin, &telescopev1.CreateUserRequest{User: &telescopev1.User{Username: name, FirstName: "Filter", LastName: "Me"}})
	require.NoError(t, err)
	person, err := c.users.GetUser(admin, &telescopev1.GetUserRequest{Username: name})
	require.NoError(t, err)
	listUsers := func(filter string) ([]*telescopev1.User, error) {
		res, err := c.users.ListUsers(admin, &telescopev1.ListUsersRequest{Filter: filter, PageSize: 200})
		return res.GetUsers(), err
	}
	filteringtest.FindsByEveryField(t, rbacdomain.UserFilter, person, listUsers, func(a, b *telescopev1.User) bool { return a.GetUsername() == b.GetUsername() })

	slug := testutil.UniqueSlug(t, "fbot")
	_, err = c.accounts.CreateServiceAccount(admin, &telescopev1.CreateServiceAccountRequest{ServiceAccount: &telescopev1.ServiceAccount{Slug: slug, Description: "filtered"}})
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = c.accounts.DeleteServiceAccount(admin, &telescopev1.DeleteServiceAccountRequest{Slug: slug})
	})
	saToken, err := c.accounts.CreateServiceAccountToken(admin, &telescopev1.CreateServiceAccountTokenRequest{
		ServiceAccount: slug,
		Token:          &telescopev1.Token{Name: "Filtered", Mode: telescopev1.TokenMode_TOKEN_MODE_FULL, ExpireTime: timestamppb.New(time.Now().Add(48 * time.Hour))},
	})
	require.NoError(t, err)
	account, err := c.accounts.GetServiceAccount(admin, &telescopev1.GetServiceAccountRequest{Slug: slug})
	require.NoError(t, err)
	require.Equal(t, int32(1), account.GetTokenCount())
	listAccounts := func(filter string) ([]*telescopev1.ServiceAccount, error) {
		res, err := c.accounts.ListServiceAccounts(admin, &telescopev1.ListServiceAccountsRequest{Filter: filter, PageSize: 200})
		return res.GetServiceAccounts(), err
	}
	filteringtest.FindsByEveryField(t, sadomain.Filter, account, listAccounts, func(a, b *telescopev1.ServiceAccount) bool { return a.GetSlug() == b.GetSlug() })

	listSATokens := func(filter string) ([]*telescopev1.Token, error) {
		res, err := c.accounts.ListServiceAccountTokens(admin, &telescopev1.ListServiceAccountTokensRequest{ServiceAccount: slug, Filter: filter})
		return res.GetTokens(), err
	}
	sameToken := func(a, b *telescopev1.Token) bool { return a.GetUid() == b.GetUid() }
	saToken.Secret = ""
	filteringtest.FindsByEveryField(t, tokensdomain.Filter, saToken, listSATokens, sameToken)

	mine, err := c.tokens.CreateToken(admin, &telescopev1.CreateTokenRequest{Token: scopedToken("Mine filtered", &telescopev1.TokenScope{
		Kind: telescopev1.ResourceKind_RESOURCE_KIND_SERVICE_ACCOUNT, Permissions: []string{rbac.PermServiceAccountRead},
	})})
	require.NoError(t, err)
	listMine := func(filter string) ([]*telescopev1.Token, error) {
		res, err := c.tokens.ListTokens(admin, &telescopev1.ListTokensRequest{Filter: filter, PageSize: 200})
		return res.GetTokens(), err
	}
	filteringtest.FindsByEveryField(t, tokensdomain.Filter, mine, listMine, sameToken)

	got, err := listAccounts(`token_count > 0 and slug = "` + slug + `"`)
	require.NoError(t, err)
	assert.Len(t, got, 1)
	none, err := listAccounts(`token_count = 0 and slug = "` + slug + `"`)
	require.NoError(t, err)
	assert.Empty(t, none)
	scoped, err := listMine(`mode = "TOKEN_MODE_SCOPED" and name = "Mine filtered"`)
	require.NoError(t, err)
	assert.Len(t, scoped, 1)

	pending, err := listUsers(`invite.expired = false and invite.expire_time > "2000-01-01T00:00:00Z" and username = "` + name + `"`)
	require.NoError(t, err)
	assert.Len(t, pending, 1, "a fresh invite is pending and not expired")
	_, err = c.users.ListUsers(admin, &telescopev1.ListUsersRequest{Filter: `invite.code = "x"`})
	assert.Contains(t, violations(t, err)["filter"], `unknown field "invite.code"`)
	_, err = c.tokens.ListTokens(admin, &telescopev1.ListTokensRequest{Filter: `secret = "x"`})
	assert.Contains(t, violations(t, err)["filter"], `unknown field "secret"`)
	_, err = c.accounts.ListServiceAccounts(admin, &telescopev1.ListServiceAccountsRequest{OrderBy: "token_count desc"})
	assert.NoError(t, err)
}

func TestGRPCServiceAccounts_AnUpdateTouchesOnlyItsMask(t *testing.T) {
	s := requireStore(t)
	c := newAccountClients(t, newRBACClients(t, s))
	adminUser, admin := grpcAdmin(t, s)
	robot := grpcServiceAccount(t, s, adminUser.ID)

	stale, err := c.accounts.GetServiceAccount(admin, &telescopev1.GetServiceAccountRequest{Slug: robot.Username})
	require.NoError(t, err)
	require.True(t, stale.GetActive())
	_, err = c.accounts.UpdateServiceAccount(admin, &telescopev1.UpdateServiceAccountRequest{
		ServiceAccount: &telescopev1.ServiceAccount{Slug: robot.Username, Active: proto.Bool(false)},
		UpdateMask:     &fieldmaskpb.FieldMask{Paths: []string{"active"}},
	})
	require.NoError(t, err)

	stale.Description, stale.Etag = "renamed", ""
	got, err := c.accounts.UpdateServiceAccount(admin, &telescopev1.UpdateServiceAccountRequest{
		ServiceAccount: stale,
		UpdateMask:     &fieldmaskpb.FieldMask{Paths: []string{"description"}},
	})
	require.NoError(t, err)
	assert.Equal(t, "renamed", got.GetDescription())
	assert.False(t, got.GetActive(), "a description change never brings a disabled account back")
}

func TestGRPCServiceAccounts_AnInactiveCreateIsRefused(t *testing.T) {
	s := requireStore(t)
	c := newAccountClients(t, newRBACClients(t, s))
	_, admin := grpcAdmin(t, s)
	slug := testutil.UniqueSlug(t, "bot")
	t.Cleanup(func() {
		_, _ = c.accounts.DeleteServiceAccount(admin, &telescopev1.DeleteServiceAccountRequest{Slug: slug})
	})

	_, err := c.accounts.CreateServiceAccount(admin, &telescopev1.CreateServiceAccountRequest{})
	assert.Equal(t, codes.InvalidArgument, status.Code(err), err)
	assert.Contains(t, violations(t, err), "service_account")

	_, err = c.accounts.CreateServiceAccount(admin, &telescopev1.CreateServiceAccountRequest{
		ServiceAccount: &telescopev1.ServiceAccount{Slug: slug, Active: proto.Bool(false)},
	})
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
	assert.Contains(t, violations(t, err), "service_account.active")
	_, err = c.accounts.GetServiceAccount(admin, &telescopev1.GetServiceAccountRequest{Slug: slug})
	assert.Equal(t, codes.NotFound, status.Code(err), "nothing is made")

	made, err := c.accounts.CreateServiceAccount(admin, &telescopev1.CreateServiceAccountRequest{
		ServiceAccount: &telescopev1.ServiceAccount{Slug: slug, Active: proto.Bool(true)},
	})
	require.NoError(t, err)
	assert.True(t, made.GetActive())
}
