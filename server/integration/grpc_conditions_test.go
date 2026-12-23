package integration

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	oauthdomain "github.com/iamtelescope/telescope/internal/domain/oauth"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

func TestGRPCUsers_AStaleEtagChangesNothing(t *testing.T) {
	s := requireStore(t)
	c := newRBACClients(t, s)
	_, admin := grpcAdmin(t, s)
	name := testutil.UniqueUsername(t)
	created, err := c.users.CreateUser(admin, &telescopev1.CreateUserRequest{User: &telescopev1.User{Username: name}})
	require.NoError(t, err)
	t.Cleanup(func() {
		if u, err := s.GetUserByUsername(context.Background(), name); err == nil {
			_ = s.DeleteUser(context.Background(), u.ID)
		}
	})
	require.NotEmpty(t, created.GetEtag())

	u, err := s.GetUserByUsername(context.Background(), name)
	require.NoError(t, err)
	require.NoError(t, s.UpdateUserLastLogin(context.Background(), u.ID, time.Now()))
	got, err := c.users.GetUser(admin, &telescopev1.GetUserRequest{Username: name})
	require.NoError(t, err)
	assert.Equal(t, created.GetEtag(), got.GetEtag(), "a sign-in is not a change of the user")

	off, err := c.users.SetUserActive(admin, &telescopev1.SetUserActiveRequest{Username: name, Active: false, Etag: got.GetEtag()})
	require.NoError(t, err)
	assert.NotEqual(t, got.GetEtag(), off.GetEtag())

	_, err = c.users.SetUserActive(admin, &telescopev1.SetUserActiveRequest{Username: name, Active: true, Etag: got.GetEtag()})
	assert.Equal(t, codes.Aborted, status.Code(err))
	_, err = c.users.RegenerateInvite(admin, &telescopev1.RegenerateInviteRequest{Username: name, Etag: got.GetEtag()})
	assert.Equal(t, codes.Aborted, status.Code(err))
	still, err := c.users.GetUser(admin, &telescopev1.GetUserRequest{Username: name})
	require.NoError(t, err)
	assert.False(t, still.GetActive())
	assert.Equal(t, off.GetEtag(), still.GetEtag())
	assert.Equal(t, created.GetInvite().GetExpireTime().AsTime(), still.GetInvite().GetExpireTime().AsTime(), "the invite is not issued again")

	again, err := c.users.RegenerateInvite(admin, &telescopev1.RegenerateInviteRequest{Username: name, Etag: still.GetEtag()})
	require.NoError(t, err)
	assert.NotEmpty(t, again.GetInvite().GetCode())
}

func TestGRPCTokens_DeleteByUIDNeverTakesATokenMadeAgain(t *testing.T) {
	s := requireStore(t)
	c := newAccountClients(t, newRBACClients(t, s))
	_, admin := grpcAdmin(t, s)
	slug := testutil.UniqueSlug(t, "tok")
	full := func() *telescopev1.Token {
		return &telescopev1.Token{Slug: slug, Name: "deploy", Mode: telescopev1.TokenMode_TOKEN_MODE_FULL}
	}

	first, err := c.tokens.CreateToken(admin, &telescopev1.CreateTokenRequest{Token: full()})
	require.NoError(t, err)
	_, err = c.tokens.DeleteToken(admin, &telescopev1.DeleteTokenRequest{Slug: slug})
	require.NoError(t, err)
	second, err := c.tokens.CreateToken(admin, &telescopev1.CreateTokenRequest{Token: full()})
	require.NoError(t, err)
	require.NotEqual(t, first.GetUid(), second.GetUid())

	_, err = c.tokens.DeleteToken(admin, &telescopev1.DeleteTokenRequest{Slug: slug, Uid: first.GetUid()})
	assert.Equal(t, codes.NotFound, status.Code(err))
	_, err = c.ident.WhoAmi(bearer(second.GetSecret()), &telescopev1.WhoAmiRequest{})
	require.NoError(t, err, "the token made again still works")

	_, err = c.tokens.DeleteToken(admin, &telescopev1.DeleteTokenRequest{Slug: slug, Uid: second.GetUid()})
	require.NoError(t, err)
	_, err = c.ident.WhoAmi(bearer(second.GetSecret()), &telescopev1.WhoAmiRequest{})
	assert.Equal(t, codes.Unauthenticated, status.Code(err))

	account := testutil.UniqueSlug(t, "bot")
	_, err = c.accounts.CreateServiceAccount(admin, &telescopev1.CreateServiceAccountRequest{ServiceAccount: &telescopev1.ServiceAccount{Slug: account}})
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = c.accounts.DeleteServiceAccount(admin, &telescopev1.DeleteServiceAccountRequest{Slug: account})
	})
	old, err := c.accounts.CreateServiceAccountToken(admin, &telescopev1.CreateServiceAccountTokenRequest{ServiceAccount: account, Token: full()})
	require.NoError(t, err)
	_, err = c.accounts.DeleteServiceAccountToken(admin, &telescopev1.DeleteServiceAccountTokenRequest{ServiceAccount: account, Slug: slug})
	require.NoError(t, err)
	current, err := c.accounts.CreateServiceAccountToken(admin, &telescopev1.CreateServiceAccountTokenRequest{ServiceAccount: account, Token: full()})
	require.NoError(t, err)

	_, err = c.accounts.DeleteServiceAccountToken(admin, &telescopev1.DeleteServiceAccountTokenRequest{ServiceAccount: account, Slug: slug, Uid: old.GetUid()})
	assert.Equal(t, codes.NotFound, status.Code(err))
	_, err = c.ident.WhoAmi(bearer(current.GetSecret()), &telescopev1.WhoAmiRequest{})
	require.NoError(t, err, "the token of the service account made again still works")
	_, err = c.accounts.DeleteServiceAccountToken(admin, &telescopev1.DeleteServiceAccountTokenRequest{ServiceAccount: account, Slug: slug, Uid: current.GetUid()})
	require.NoError(t, err)
}

func TestGRPCOAuthGrants_AStaleEtagChangesNothing(t *testing.T) {
	f := newOAuthFixture(t)
	g := testutil.NewGRPC(t, f.s)
	grants := telescopev1.NewOAuthGrantServiceClient(g.Conn)
	ctx := testutil.WithBearer(context.Background(), issueToken(t, f.s, f.user.ID, store.APITokenModeFull, nil))

	f.signIn(t, oauthdomain.CLIClientID, oauthdomain.Grant{Set: oauthdomain.SetFull})
	list, err := grants.ListOAuthGrants(ctx, &telescopev1.ListOAuthGrantsRequest{})
	require.NoError(t, err)
	require.Len(t, list.GetOauthGrants(), 1)
	read := list.GetOauthGrants()[0]
	require.NotEmpty(t, read.GetUid())
	require.NotEmpty(t, read.GetEtag())

	renamed, err := grants.UpdateOAuthGrant(ctx, &telescopev1.UpdateOAuthGrantRequest{
		OauthGrant: &telescopev1.OAuthGrant{Slug: read.GetSlug(), Name: "laptop", Etag: read.GetEtag()},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"name"}},
	})
	require.NoError(t, err)
	assert.NotEqual(t, read.GetEtag(), renamed.GetEtag())
	assert.Equal(t, read.GetUid(), renamed.GetUid())

	_, err = grants.UpdateOAuthGrant(ctx, &telescopev1.UpdateOAuthGrantRequest{
		OauthGrant: &telescopev1.OAuthGrant{Slug: read.GetSlug(), Name: "desk", Etag: read.GetEtag()},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"name"}},
	})
	assert.Equal(t, codes.Aborted, status.Code(err))
	_, err = grants.DeleteOAuthGrant(ctx, &telescopev1.DeleteOAuthGrantRequest{Slug: read.GetSlug(), Etag: read.GetEtag()})
	assert.Equal(t, codes.Aborted, status.Code(err))

	still, err := grants.GetOAuthGrant(ctx, &telescopev1.GetOAuthGrantRequest{Slug: read.GetSlug()})
	require.NoError(t, err)
	assert.Equal(t, "laptop", still.GetName())
	assert.Equal(t, renamed.GetEtag(), still.GetEtag())

	_, err = grants.DeleteOAuthGrant(ctx, &telescopev1.DeleteOAuthGrantRequest{Slug: read.GetSlug(), Etag: still.GetEtag()})
	require.NoError(t, err)
	_, err = grants.GetOAuthGrant(ctx, &telescopev1.GetOAuthGrantRequest{Slug: read.GetSlug()})
	assert.Equal(t, codes.NotFound, status.Code(err))
}

func TestGRPC_ACreateOfWhatIsThereSaysAlreadyExists(t *testing.T) {
	s := requireStore(t)
	c := newRBACClients(t, s)
	roles := telescopev1.NewRoleServiceClient(testutil.NewGRPC(t, s).Conn)
	guards := telescopev1.NewGuardrailServiceClient(testutil.NewGRPC(t, s).Conn)
	_, admin := grpcAdmin(t, s)
	exists := telescopev1.ErrorReason_ALREADY_EXISTS.String()

	connSlug := testutil.UniqueSlug(t, "conn")
	srcSlug := testutil.UniqueSlug(t, "src")
	dropConnection(t, c.grpcClients, admin, connSlug)
	dropSource(t, c.grpcClients, admin, srcSlug)
	_, err := c.conns.CreateConnection(admin, &telescopev1.CreateConnectionRequest{Connection: clickhouseConnection(connSlug, "Prod")})
	require.NoError(t, err)
	_, err = c.conns.CreateConnection(admin, &telescopev1.CreateConnectionRequest{Connection: clickhouseConnection(connSlug, "Prod")})
	assert.Equal(t, codes.AlreadyExists, status.Code(err))
	assert.Equal(t, exists, reasonOf(err))
	_, err = c.sources.CreateSource(admin, &telescopev1.CreateSourceRequest{Source: clickhouseSource(srcSlug, "Events", connSlug)})
	require.NoError(t, err)

	role := &telescopev1.Role{Kind: telescopev1.ResourceKind_RESOURCE_KIND_SOURCE, Slug: testutil.UniqueSlug(t, "role"), Name: testutil.UniqueSlug(t, "role"), Permissions: []string{rbac.PermSourceRead}}
	_, err = roles.CreateRole(admin, &telescopev1.CreateRoleRequest{Role: role})
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = roles.DeleteRole(admin, &telescopev1.DeleteRoleRequest{Kind: role.GetKind(), Slug: role.GetSlug()})
	})
	again := &telescopev1.Role{Kind: role.GetKind(), Slug: role.GetSlug(), Name: "other", Permissions: role.GetPermissions()}
	_, err = roles.CreateRole(admin, &telescopev1.CreateRoleRequest{Role: again})
	assert.Equal(t, codes.InvalidArgument, status.Code(err), "a create that has always answered INVALID_ARGUMENT keeps it")
	assert.Equal(t, exists, reasonOf(err))
	again.Slug = "Not A Slug"
	_, err = roles.CreateRole(admin, &telescopev1.CreateRoleRequest{Role: again})
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
	assert.Empty(t, reasonOf(err), "a bad slug is not a taken one")

	bob := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	override := &telescopev1.GuardrailOverride{
		Resource: &telescopev1.Resource{Kind: telescopev1.ResourceKind_RESOURCE_KIND_SOURCE, Name: srcSlug},
		Subject:  &telescopev1.Subject{Kind: telescopev1.SubjectKind_SUBJECT_KIND_USER, Name: bob.Username}, BypassShared: true,
	}
	_, err = guards.CreateGuardrailOverride(admin, &telescopev1.CreateGuardrailOverrideRequest{GuardrailOverride: override})
	require.NoError(t, err)
	_, err = guards.CreateGuardrailOverride(admin, &telescopev1.CreateGuardrailOverrideRequest{GuardrailOverride: override})
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
	assert.Equal(t, exists, reasonOf(err))
}
