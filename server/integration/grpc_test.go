package integration

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	reflectionpb "google.golang.org/grpc/reflection/grpc_reflection_v1"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/dynamicpb"
	"google.golang.org/protobuf/types/known/emptypb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/auth"
	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
	pgstore "github.com/iamtelescope/telescope/internal/store/postgres"
	"github.com/iamtelescope/telescope/internal/testutil"
	"github.com/iamtelescope/telescope/internal/version"
)

func issueToken(t *testing.T, s store.Store, userID int64, mode string, expires *time.Time, scopes ...store.APITokenScope) string {
	t.Helper()
	token := uniqueToken(t, "grpc")
	_, err := s.CreateAPIToken(context.Background(), store.CreateAPITokenParams{
		UserID:    userID,
		Slug:      testutil.UniqueSlug(t, "tok"),
		Name:      "grpc",
		TokenHash: common.HashSecret(token),
		Prefix:    common.APITokenDisplayPrefix(token),
		Mode:      mode,
		ExpiresAt: expires,
		Scopes:    scopes,
	})
	require.NoError(t, err)
	return token
}

func TestGRPC_RefusesEverythingButAValidToken(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()
	g := testutil.NewGRPC(t, s)
	client := telescopev1.NewIdentityServiceClient(g.Conn)

	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	past := time.Now().Add(-time.Hour)
	expired := issueToken(t, s, user.ID, store.APITokenModeFull, &past)

	blocked := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	blockedToken := issueToken(t, s, blocked.ID, store.APITokenModeFull, nil)
	require.NoError(t, s.SetUserActive(ctx, blocked.ID, false))

	valid := issueToken(t, s, user.ID, store.APITokenModeFull, nil)
	cases := map[string]context.Context{
		"no token":      ctx,
		"token scheme":  testutil.WithHeader(ctx, "Token "+valid),
		"garbage":       testutil.WithBearer(ctx, "not-a-token"),
		"unknown token": testutil.WithBearer(ctx, uniqueToken(t, "x")),
		"expired token": testutil.WithBearer(ctx, expired),
		"blocked owner": testutil.WithBearer(ctx, blockedToken),
	}
	for name, callCtx := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := client.WhoAmi(callCtx, &telescopev1.WhoAmiRequest{})
			st := status.Convert(err)
			assert.Equal(t, codes.Unauthenticated, st.Code())
			assert.Equal(t, "authentication required", st.Message(), "every refusal reads the same")
		})
	}
}

func TestGRPC_WhoAmi(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()
	g := testutil.NewGRPC(t, s)
	client := telescopev1.NewIdentityServiceClient(g.Conn)

	admin := testutil.CreateAdminUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	full := issueToken(t, s, admin.ID, store.APITokenModeFull, nil)
	resp, err := client.WhoAmi(testutil.WithBearer(ctx, full), &telescopev1.WhoAmiRequest{})
	require.NoError(t, err)
	assert.Equal(t, telescopev1.SubjectKind_SUBJECT_KIND_USER, resp.GetKind())
	assert.Equal(t, admin.Username, resp.GetName())
	assert.Contains(t, resp.GetPermissions(), rbac.PermGrantGlobalRole)

	scoped := issueToken(t, s, admin.ID, store.APITokenModeScoped, nil,
		store.APITokenScope{Kind: store.ScopeKindGlobal, Permissions: []string{rbac.PermGlobalCreateSource}})
	resp, err = client.WhoAmi(testutil.WithBearer(ctx, scoped), &telescopev1.WhoAmiRequest{})
	require.NoError(t, err)
	assert.Equal(t, []string{rbac.PermGlobalCreateSource}, resp.GetPermissions(),
		"a scoped token carries only what its scope grants")

	sa, err := s.CreateServiceAccount(ctx, store.CreateServiceAccountParams{
		Username: "grpc-" + testutil.UniqueProviderID(t), CreatedBy: admin.ID, OwnerRole: rbac.RoleServiceAccountOwner,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.DeleteUser(ctx, sa.ID) })
	saToken := issueToken(t, s, sa.ID, store.APITokenModeFull, nil)
	resp, err = client.WhoAmi(testutil.WithBearer(ctx, saToken), &telescopev1.WhoAmiRequest{})
	require.NoError(t, err)
	assert.Equal(t, telescopev1.SubjectKind_SUBJECT_KIND_SERVICE_ACCOUNT, resp.GetKind())
	assert.Equal(t, sa.Username, resp.GetName())
}

func TestGRPC_CallTouchesTheToken(t *testing.T) {
	s := requireStore(t)
	g := testutil.NewGRPC(t, s)
	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	token := issueToken(t, s, user.ID, store.APITokenModeFull, nil)

	_, err := telescopev1.NewIdentityServiceClient(g.Conn).GetVersion(
		testutil.WithBearer(context.Background(), token), &telescopev1.GetVersionRequest{})
	require.NoError(t, err)

	var lastUsed *time.Time
	require.NoError(t, s.(*pgstore.Store).Pool().QueryRow(context.Background(),
		`SELECT last_used_at FROM api_tokens WHERE token = $1`, common.HashSecret(token)).Scan(&lastUsed))
	assert.NotNil(t, lastUsed, "a gRPC call counts as a use of the token")
}

func TestGRPC_GetVersion(t *testing.T) {
	s := requireStore(t)
	g := testutil.NewGRPC(t, s)
	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	token := issueToken(t, s, user.ID, store.APITokenModeFull, nil)

	resp, err := telescopev1.NewIdentityServiceClient(g.Conn).GetVersion(
		testutil.WithBearer(context.Background(), token), &telescopev1.GetVersionRequest{})
	require.NoError(t, err)
	assert.Equal(t, version.Version, resp.GetVersion())
	assert.Equal(t, version.Commit, resp.GetCommit())
}

func TestGRPC_HealthAndReflectionNeedNoToken(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()
	g := testutil.NewGRPC(t, s)

	health, err := healthpb.NewHealthClient(g.Conn).Check(ctx, &healthpb.HealthCheckRequest{})
	require.NoError(t, err)
	assert.Equal(t, healthpb.HealthCheckResponse_SERVING, health.GetStatus())

	stream, err := reflectionpb.NewServerReflectionClient(g.Conn).ServerReflectionInfo(ctx)
	require.NoError(t, err)
	require.NoError(t, stream.Send(&reflectionpb.ServerReflectionRequest{
		MessageRequest: &reflectionpb.ServerReflectionRequest_ListServices{},
	}))
	reply, err := stream.Recv()
	require.NoError(t, err)
	names := []string{}
	for _, svc := range reply.GetListServicesResponse().GetService() {
		names = append(names, svc.GetName())
	}
	assert.Contains(t, names, "telescope.v1.IdentityService")
	require.NoError(t, stream.CloseSend())
}

func TestGRPC_EveryTelescopeMethodNeedsAToken(t *testing.T) {
	s := requireStore(t)
	g := testutil.NewGRPC(t, s)

	checked := 0
	for service, info := range g.Server.ServiceInfo() {
		if !strings.HasPrefix(service, "telescope.v1.") {
			continue
		}
		for _, m := range info.Methods {
			method := "/" + service + "/" + m.Name
			err := g.Conn.Invoke(context.Background(), method, &emptypb.Empty{}, &emptypb.Empty{})
			assert.Equal(t, codes.Unauthenticated, status.Code(err), "%s must refuse a call without a token", method)
			checked++
		}
	}
	assert.Positive(t, checked, "the public services must be registered")
}

var withoutRights = map[string]codes.Code{
	"telescope.v1.IdentityService/WhoAmi":                           codes.OK,
	"telescope.v1.IdentityService/GetVersion":                       codes.OK,
	"telescope.v1.ConnectionService/ListConnections":                codes.OK,
	"telescope.v1.ConnectionService/GetConnection":                  codes.NotFound,
	"telescope.v1.ConnectionService/CreateConnection":               codes.PermissionDenied,
	"telescope.v1.ConnectionService/UpdateConnection":               codes.NotFound,
	"telescope.v1.ConnectionService/DeleteConnection":               codes.NotFound,
	"telescope.v1.ConnectionService/TestConnection":                 codes.NotFound,
	"telescope.v1.ConnectionService/ListConnectionDatabases":        codes.NotFound,
	"telescope.v1.ConnectionService/ListConnectionTables":           codes.NotFound,
	"telescope.v1.ConnectionService/GetConnectionTable":             codes.NotFound,
	"telescope.v1.ConnectionService/GetConnectionStatus":            codes.NotFound,
	"telescope.v1.SourceService/ListSources":                        codes.OK,
	"telescope.v1.SourceService/GetSource":                          codes.NotFound,
	"telescope.v1.SourceService/CreateSource":                       codes.PermissionDenied,
	"telescope.v1.SourceService/UpdateSource":                       codes.NotFound,
	"telescope.v1.SourceService/DeleteSource":                       codes.NotFound,
	"telescope.v1.SourceService/GetSourceStatus":                    codes.NotFound,
	"telescope.v1.SourceService/GetKubernetesMetadataStatus":        codes.NotFound,
	"telescope.v1.SavedViewService/ListSavedViews":                  codes.NotFound,
	"telescope.v1.SavedViewService/GetSavedView":                    codes.NotFound,
	"telescope.v1.SavedViewService/CreateSavedView":                 codes.NotFound,
	"telescope.v1.SavedViewService/UpdateSavedView":                 codes.NotFound,
	"telescope.v1.SavedViewService/DeleteSavedView":                 codes.NotFound,
	"telescope.v1.QueryService/QueryLogs":                           codes.NotFound,
	"telescope.v1.QueryService/TailLogs":                            codes.NotFound,
	"telescope.v1.QueryService/QueryHistogram":                      codes.NotFound,
	"telescope.v1.QueryService/QueryFacets":                         codes.NotFound,
	"telescope.v1.QueryService/QueryColumnKeys":                     codes.NotFound,
	"telescope.v1.QueryService/QueryScopeValues":                    codes.NotFound,
	"telescope.v1.QueryService/QueryKubernetesScope":                codes.NotFound,
	"telescope.v1.QueryService/QueryKubernetesStreams":              codes.NotFound,
	"telescope.v1.QueryService/QueryDockerContainers":               codes.NotFound,
	"telescope.v1.QueryService/QueryColumnValues":                   codes.NotFound,
	"telescope.v1.QueryService/ValidateQuery":                       codes.NotFound,
	"telescope.v1.GuardrailService/GetGuardrails":                   codes.NotFound,
	"telescope.v1.GuardrailService/UpdateGuardrails":                codes.NotFound,
	"telescope.v1.GuardrailService/ListGuardrailUsage":              codes.PermissionDenied,
	"telescope.v1.GuardrailService/ListGuardrails":                  codes.PermissionDenied,
	"telescope.v1.GuardrailService/GetQuota":                        codes.NotFound,
	"telescope.v1.GuardrailService/ListGuardrailOverrides":          codes.NotFound,
	"telescope.v1.GuardrailService/GetGuardrailOverride":            codes.NotFound,
	"telescope.v1.GuardrailService/CreateGuardrailOverride":         codes.NotFound,
	"telescope.v1.GuardrailService/UpdateGuardrailOverride":         codes.NotFound,
	"telescope.v1.GuardrailService/DeleteGuardrailOverride":         codes.NotFound,
	"telescope.v1.GuardrailService/GetSystemGuardrails":             codes.PermissionDenied,
	"telescope.v1.GuardrailService/UpdateSystemGuardrails":          codes.PermissionDenied,
	"telescope.v1.GuardrailService/ListSystemGuardrailOverrides":    codes.PermissionDenied,
	"telescope.v1.GuardrailService/GetSystemGuardrailOverride":      codes.PermissionDenied,
	"telescope.v1.GuardrailService/CreateSystemGuardrailOverride":   codes.PermissionDenied,
	"telescope.v1.GuardrailService/UpdateSystemGuardrailOverride":   codes.PermissionDenied,
	"telescope.v1.GuardrailService/DeleteSystemGuardrailOverride":   codes.PermissionDenied,
	"telescope.v1.GuardrailService/GetSystemQuota":                  codes.OK,
	"telescope.v1.GuardrailService/GetDefaultGuardrails":            codes.InvalidArgument,
	"telescope.v1.SystemSettingsService/GetSystemSettings":          codes.PermissionDenied,
	"telescope.v1.SystemSettingsService/UpdateSystemSettings":       codes.PermissionDenied,
	"telescope.v1.AccessService/ListRoleBindings":                   codes.NotFound,
	"telescope.v1.AccessService/GrantRole":                          codes.NotFound,
	"telescope.v1.AccessService/RevokeRole":                         codes.NotFound,
	"telescope.v1.AccessService/SetRoleBindings":                    codes.NotFound,
	"telescope.v1.AccessService/SetRoleBindingManager":              codes.NotFound,
	"telescope.v1.AccessService/ListGrantableRoles":                 codes.NotFound,
	"telescope.v1.AccessService/ListSubjects":                       codes.PermissionDenied,
	"telescope.v1.RoleService/ListRoles":                            codes.PermissionDenied,
	"telescope.v1.RoleService/GetRole":                              codes.PermissionDenied,
	"telescope.v1.RoleService/CreateRole":                           codes.PermissionDenied,
	"telescope.v1.RoleService/UpdateRole":                           codes.PermissionDenied,
	"telescope.v1.RoleService/DeleteRole":                           codes.PermissionDenied,
	"telescope.v1.RoleService/ListPermissions":                      codes.OK,
	"telescope.v1.UserService/ListUsers":                            codes.PermissionDenied,
	"telescope.v1.UserService/GetUser":                              codes.PermissionDenied,
	"telescope.v1.UserService/CreateUser":                           codes.PermissionDenied,
	"telescope.v1.UserService/SetUserActive":                        codes.PermissionDenied,
	"telescope.v1.UserService/RegenerateInvite":                     codes.PermissionDenied,
	"telescope.v1.UserService/SetUserManager":                       codes.PermissionDenied,
	"telescope.v1.GroupService/ListGroups":                          codes.PermissionDenied,
	"telescope.v1.GroupService/GetGroup":                            codes.PermissionDenied,
	"telescope.v1.GroupService/CreateGroup":                         codes.PermissionDenied,
	"telescope.v1.GroupService/UpdateGroup":                         codes.PermissionDenied,
	"telescope.v1.GroupService/DeleteGroup":                         codes.PermissionDenied,
	"telescope.v1.GroupService/ListGroupMembers":                    codes.PermissionDenied,
	"telescope.v1.GroupService/AddGroupMembers":                     codes.PermissionDenied,
	"telescope.v1.GroupService/RemoveGroupMembers":                  codes.PermissionDenied,
	"telescope.v1.GroupService/SetGroupMembers":                     codes.PermissionDenied,
	"telescope.v1.ServiceAccountService/ListServiceAccounts":        codes.OK,
	"telescope.v1.ServiceAccountService/GetServiceAccount":          codes.NotFound,
	"telescope.v1.ServiceAccountService/CreateServiceAccount":       codes.PermissionDenied,
	"telescope.v1.ServiceAccountService/UpdateServiceAccount":       codes.NotFound,
	"telescope.v1.ServiceAccountService/DeleteServiceAccount":       codes.NotFound,
	"telescope.v1.ServiceAccountService/ListServiceAccountTokens":   codes.NotFound,
	"telescope.v1.ServiceAccountService/CreateServiceAccountToken":  codes.NotFound,
	"telescope.v1.ServiceAccountService/DeleteServiceAccountToken":  codes.NotFound,
	"telescope.v1.ServiceAccountService/GetOrphanedServiceAccounts": codes.InvalidArgument,
	"telescope.v1.TokenService/ListTokens":                          codes.OK,
	"telescope.v1.TokenService/CreateToken":                         codes.InvalidArgument,
	"telescope.v1.TokenService/DeleteToken":                         codes.NotFound,
	"telescope.v1.TokenService/ListTokenPermissions":                codes.OK,
	"telescope.v1.OAuthGrantService/ListOAuthGrants":                codes.OK,
	"telescope.v1.OAuthGrantService/GetOAuthGrant":                  codes.NotFound,
	"telescope.v1.OAuthGrantService/UpdateOAuthGrant":               codes.NotFound,
	"telescope.v1.OAuthGrantService/DeleteOAuthGrant":               codes.NotFound,
	"telescope.v1.AuditService/ListAuditEvents":                     codes.NotFound,
	"telescope.v1.AuditService/GetAuditFilterSchema":                codes.OK,
}

var deniedAs = map[string]string{
	"telescope.v1.ConnectionService/CreateConnection":              "connection.create",
	"telescope.v1.ConnectionService/UpdateConnection":              "connection.update",
	"telescope.v1.ConnectionService/DeleteConnection":              "connection.delete",
	"telescope.v1.SourceService/CreateSource":                      "source.create",
	"telescope.v1.SourceService/UpdateSource":                      "source.update",
	"telescope.v1.SourceService/DeleteSource":                      "source.delete",
	"telescope.v1.SavedViewService/CreateSavedView":                "source.saved_view.create",
	"telescope.v1.SavedViewService/UpdateSavedView":                "source.saved_view.update",
	"telescope.v1.SavedViewService/DeleteSavedView":                "source.saved_view.delete",
	"telescope.v1.GuardrailService/UpdateGuardrails":               "source.guardrails.update",
	"telescope.v1.GuardrailService/CreateGuardrailOverride":        "source.override.create",
	"telescope.v1.GuardrailService/UpdateGuardrailOverride":        "source.override.update",
	"telescope.v1.GuardrailService/DeleteGuardrailOverride":        "source.override.delete",
	"telescope.v1.GuardrailService/UpdateSystemGuardrails":         "global.guardrails.update",
	"telescope.v1.GuardrailService/CreateSystemGuardrailOverride":  "global.override.create",
	"telescope.v1.GuardrailService/UpdateSystemGuardrailOverride":  "global.override.update",
	"telescope.v1.GuardrailService/DeleteSystemGuardrailOverride":  "global.override.delete",
	"telescope.v1.SystemSettingsService/UpdateSystemSettings":      "global.settings.update",
	"telescope.v1.AccessService/GrantRole":                         "source.role.grant",
	"telescope.v1.AccessService/RevokeRole":                        "source.role.revoke",
	"telescope.v1.AccessService/SetRoleBindings":                   "source.role.grant",
	"telescope.v1.UserService/CreateUser":                          "user.create",
	"telescope.v1.UserService/SetUserActive":                       "user.deactivate",
	"telescope.v1.UserService/RegenerateInvite":                    "user.invite.regenerate",
	"telescope.v1.UserService/SetUserManager":                      "user.update",
	"telescope.v1.GroupService/CreateGroup":                        "group.create",
	"telescope.v1.RoleService/CreateRole":                          "role.create",
	"telescope.v1.RoleService/UpdateRole":                          "role.update",
	"telescope.v1.RoleService/DeleteRole":                          "role.delete",
	"telescope.v1.GroupService/UpdateGroup":                        "group.update",
	"telescope.v1.GroupService/DeleteGroup":                        "group.delete",
	"telescope.v1.GroupService/AddGroupMembers":                    "group.member.add",
	"telescope.v1.GroupService/RemoveGroupMembers":                 "group.member.remove",
	"telescope.v1.GroupService/SetGroupMembers":                    "group.member.add",
	"telescope.v1.ServiceAccountService/CreateServiceAccount":      "service_account.create",
	"telescope.v1.ServiceAccountService/UpdateServiceAccount":      "service_account.update",
	"telescope.v1.ServiceAccountService/DeleteServiceAccount":      "service_account.delete",
	"telescope.v1.ServiceAccountService/CreateServiceAccountToken": "service_account.token.create",
	"telescope.v1.ServiceAccountService/DeleteServiceAccountToken": "service_account.token.revoke",
}

var changesNothingWhenRefused = map[string]string{
	"telescope.v1.ConnectionService/TestConnection":    "a probe, not a change",
	"telescope.v1.TokenService/CreateToken":            "the empty request fails validation before any right is needed",
	"telescope.v1.TokenService/DeleteToken":            "one's own tokens need no right; the token does not exist",
	"telescope.v1.OAuthGrantService/UpdateOAuthGrant":  "one's own grants need no right; the grant does not exist",
	"telescope.v1.OAuthGrantService/DeleteOAuthGrant":  "one's own grants need no right; the grant does not exist",
	"telescope.v1.AccessService/SetRoleBindingManager": "a caller who cannot read the bindings gets NOT_FOUND before a change is tried",
}

var changeVerb = regexp.MustCompile(`/(Create|Update|Delete|Grant|Revoke|Set|Regenerate|Add|Remove|Test)`)

func addressed(msg protoreflect.Message, slug string) {
	fields := msg.Descriptor().Fields()
	if fd := fields.ByName("resource"); fd != nil && fd.Kind() == protoreflect.MessageKind {
		r := msg.Mutable(fd).Message()
		r.Set(r.Descriptor().Fields().ByName("kind"), protoreflect.ValueOfEnum(protoreflect.EnumNumber(telescopev1.ResourceKind_RESOURCE_KIND_SOURCE)))
		r.Set(r.Descriptor().Fields().ByName("name"), protoreflect.ValueOfString(slug))
		if sd := fields.ByName("subject"); sd != nil && fields.ByName("page_size") == nil {
			sub := msg.Mutable(sd).Message()
			sub.Set(sub.Descriptor().Fields().ByName("kind"), protoreflect.ValueOfEnum(protoreflect.EnumNumber(telescopev1.SubjectKind_SUBJECT_KIND_USER)))
			sub.Set(sub.Descriptor().Fields().ByName("name"), protoreflect.ValueOfString("nobody-such"))
		}
		return
	}
	if sd := fields.ByName("subject"); sd != nil && strings.Contains(string(msg.Descriptor().Name()), "SystemGuardrailOverride") && fields.ByName("page_size") == nil {
		sub := msg.Mutable(sd).Message()
		sub.Set(sub.Descriptor().Fields().ByName("kind"), protoreflect.ValueOfEnum(protoreflect.EnumNumber(telescopev1.SubjectKind_SUBJECT_KIND_USER)))
		sub.Set(sub.Descriptor().Fields().ByName("name"), protoreflect.ValueOfString("nobody-such"))
		return
	}
	if fd := fields.ByName("kind"); fd != nil && fd.Kind() == protoreflect.EnumKind && fd.Enum().FullName() == "telescope.v1.SubjectKind" {
		msg.Set(fd, protoreflect.ValueOfEnum(protoreflect.EnumNumber(telescopev1.SubjectKind_SUBJECT_KIND_USER)))
		return
	}
	if fd := fields.ByName("source"); fd != nil && fd.Kind() == protoreflect.StringKind {
		msg.Set(fd, protoreflect.ValueOfString(slug))
	}
	if fd := fields.ByName("service_account"); fd != nil && fd.Kind() == protoreflect.StringKind {
		msg.Set(fd, protoreflect.ValueOfString(slug))
		return
	}
	if fd := fields.ByName("slug"); fd != nil {
		msg.Set(fd, protoreflect.ValueOfString(slug))
		return
	}
	if fd := fields.ByName("connection"); fd != nil && fd.Kind() == protoreflect.StringKind {
		msg.Set(fd, protoreflect.ValueOfString(slug))
		return
	}
	for i := range fields.Len() {
		fd := fields.Get(i)
		if fd.Kind() == protoreflect.MessageKind && (fd.Message().Fields().ByName("slug") != nil || fd.Message().Fields().ByName("resource") != nil || fd.Message().Name() == "SystemGuardrailOverride") {
			addressed(msg.Mutable(fd).Message(), slug)
			return
		}
	}
}

func TestGRPC_EveryTelescopeMethodHasARule(t *testing.T) {
	s := requireStore(t)
	g := testutil.NewGRPC(t, s)
	c := grpcClients{
		conns:   telescopev1.NewConnectionServiceClient(g.Conn),
		sources: telescopev1.NewSourceServiceClient(g.Conn),
	}
	ownerUser, owner := grpcManager(t, s)
	nobodyUser, nobody := grpcNobody(t, s)
	since := time.Now().Add(-time.Second)
	refusals := func() []store.AuditEvent {
		rows, err := s.ListAuditEventsPage(context.Background(), store.AuditListParams{
			Where: fmt.Sprintf("outcome = 'denied' AND actor_id = %d", nobodyUser.ID),
			From:  since, To: time.Now().Add(time.Minute), Limit: 200,
		})
		require.NoError(t, err)
		return rows
	}

	connSlug := testutil.UniqueSlug(t, "conn")
	srcSlug := testutil.UniqueSlug(t, "src")
	dropConnection(t, c, owner, connSlug)
	dropSource(t, c, owner, srcSlug)
	_, err := c.conns.CreateConnection(owner, &telescopev1.CreateConnectionRequest{Connection: clickhouseConnection(connSlug, "Prod")})
	require.NoError(t, err)
	_, err = c.sources.CreateSource(owner, &telescopev1.CreateSourceRequest{Source: clickhouseSource(srcSlug, "Events", connSlug)})
	require.NoError(t, err)
	slugs := map[string]string{
		"telescope.v1.ConnectionService":     connSlug,
		"telescope.v1.SourceService":         srcSlug,
		"telescope.v1.SavedViewService":      srcSlug,
		"telescope.v1.QueryService":          srcSlug,
		"telescope.v1.GuardrailService":      srcSlug,
		"telescope.v1.AccessService":         srcSlug,
		"telescope.v1.AuditService":          srcSlug,
		"telescope.v1.ServiceAccountService": grpcServiceAccount(t, s, ownerUser.ID).Username,
	}

	for service := range g.Server.ServiceInfo() {
		if !strings.HasPrefix(service, "telescope.v1.") {
			continue
		}
		desc, err := protoregistry.GlobalFiles.FindDescriptorByName(protoreflect.FullName(service))
		require.NoError(t, err)
		methods := desc.(protoreflect.ServiceDescriptor).Methods()
		for i := range methods.Len() {
			m := methods.Get(i)
			name := service + "/" + string(m.Name())
			want, ok := withoutRights[name]
			if !ok {
				t.Errorf("%s has no row in withoutRights: say what a caller without rights gets", name)
				continue
			}
			req := dynamicpb.NewMessage(m.Input())
			addressed(req, slugs[service])
			resp := dynamicpb.NewMessage(m.Output())
			before := len(refusals())
			err := g.Conn.Invoke(nobody, "/"+name, req, resp)
			assert.Equal(t, want, status.Code(err), "%s without rights: %v", name, err)
			after := refusals()
			action, isChange := deniedAs[name]
			if _, exempt := changesNothingWhenRefused[name]; !isChange && !exempt && changeVerb.MatchString("/"+string(m.Name())) {
				t.Errorf("%s changes something: add it to deniedAs or say in changesNothingWhenRefused why a refusal is not recorded", name)
			}
			if !isChange {
				assert.Len(t, after, before, "%s must not record a refusal", name)
				continue
			}
			if assert.Len(t, after, before+1, "%s must record exactly one refusal", name) {
				last := after[len(after)-1]
				assert.Equal(t, action, last.Action, name)
				assert.Equal(t, "activity", last.Category, name)
				assert.Equal(t, audit.ViaAPI, last.Via, name)
			}
		}
	}
}

func TestAuthenticateAPIToken_NamesTheReason(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	past := time.Now().Add(-time.Hour)
	expired := issueToken(t, s, user.ID, store.APITokenModeFull, &past)
	blocked := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	blockedToken := issueToken(t, s, blocked.ID, store.APITokenModeFull, nil)
	require.NoError(t, s.SetUserActive(ctx, blocked.ID, false))

	cases := map[string]struct {
		token string
		want  error
	}{
		"malformed":      {"not-a-token", auth.ErrTokenMalformed},
		"unknown":        {uniqueToken(t, "x"), auth.ErrTokenUnknown},
		"expired":        {expired, auth.ErrTokenExpired},
		"owner disabled": {blockedToken, auth.ErrTokenOwnerDisabled},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := auth.AuthenticateAPIToken(ctx, s, logger, tc.token)
			assert.ErrorIs(t, err, tc.want)
			assert.ErrorIs(t, err, auth.ErrInvalidToken, "every reason is still an invalid token to callers that do not care which")
		})
	}
}
