package integration

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/iamtelescope/telescope/api/client"
	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

func parityClient(t *testing.T, s store.Store) *client.Client {
	t.Helper()
	return client.NewFromConn(testutil.NewGRPC(t, s).Conn)
}

func parityConnection(t *testing.T, c *client.Client, ctx context.Context) string {
	t.Helper()
	slug := testutil.UniqueSlug(t, "pc")
	_, err := c.Connections.Create(ctx, &telescopev1.CreateConnectionRequest{Connection: clickhouseConnection(slug, "Parity")})
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Connections.Delete(ctx, &telescopev1.DeleteConnectionRequest{Slug: slug}) })
	return slug
}

func paritySource(t *testing.T, c *client.Client, ctx context.Context, connection string) string {
	t.Helper()
	slug := testutil.UniqueSlug(t, "ps")
	_, err := c.Sources.Create(ctx, &telescopev1.CreateSourceRequest{Source: clickhouseSource(slug, "Parity", connection)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Sources.Delete(ctx, &telescopev1.DeleteSourceRequest{Slug: slug}) })
	return slug
}

func unreachableClickhouse(password string) *telescopev1.Connection {
	return &telescopev1.Connection{
		Name: "Draft",
		Config: &telescopev1.Connection_Clickhouse{Clickhouse: &telescopev1.ClickHouseConnection{
			Host: "127.0.0.1", Port: 1, User: "reader", Password: password, Ssl: boolp(false), Verify: boolp(false),
		}},
	}
}

func TestGRPCParity_DraftConnectionTest(t *testing.T) {
	s := requireStore(t)
	c := parityClient(t, s)
	_, manager := grpcManager(t, s)
	_, nobody := grpcNobody(t, s)
	const secret = "draft-secret-7f3a"

	_, err := c.Connections.Test(manager, &telescopev1.TestConnectionRequest{Connection: unreachableClickhouse(secret)})
	require.Error(t, err)
	assert.True(t, errors.Is(err, client.ErrFailedPrecondition), "a draft that cannot connect fails the test: %v", err)
	assert.NotContains(t, err.Error(), secret, "the password never comes back")

	_, err = c.Connections.Test(nobody, &telescopev1.TestConnectionRequest{Connection: unreachableClickhouse(secret)})
	assert.True(t, errors.Is(err, client.ErrPermissionDenied), "a draft needs the right to create a connection: %v", err)

	_, err = c.Connections.Test(manager, &telescopev1.TestConnectionRequest{})
	assert.True(t, errors.Is(err, client.ErrInvalidArgument), "a slug or a connection: %v", err)

	_, err = c.Connections.Test(manager, &telescopev1.TestConnectionRequest{Connection: &telescopev1.Connection{Name: "x"}})
	assert.True(t, errors.Is(err, client.ErrInvalidArgument), "a draft without a config: %v", err)

	slug := parityConnection(t, c, manager)
	_, err = c.Connections.Test(manager, &telescopev1.TestConnectionRequest{
		Slug: slug,
		Connection: &telescopev1.Connection{Config: &telescopev1.Connection_Docker{Docker: &telescopev1.DockerConnection{
			Address: "unix:///var/run/docker.sock",
		}}},
	})
	assert.True(t, errors.Is(err, client.ErrInvalidArgument), "the kind of a stored connection does not change in a test: %v", err)

	_, err = c.Connections.Test(manager, &telescopev1.TestConnectionRequest{Slug: slug, Connection: unreachableClickhouse(secret)})
	require.Error(t, err)
	assert.True(t, errors.Is(err, client.ErrFailedPrecondition), "the stored connection with new values: %v", err)
	assert.NotContains(t, err.Error(), secret)
}

func TestGRPCParity_Permissions(t *testing.T) {
	s := requireStore(t)
	c := parityClient(t, s)
	u, manager := grpcManager(t, s)
	conn := parityConnection(t, c, manager)
	src := paritySource(t, c, manager, conn)

	gotConn, err := c.Connections.Get(manager, &telescopev1.GetConnectionRequest{Slug: conn})
	require.NoError(t, err)
	assert.Contains(t, gotConn.GetPermissions(), rbac.PermConnectionRead)
	assert.Contains(t, gotConn.GetPermissions(), rbac.PermConnectionEdit)

	gotSrc, err := c.Sources.Get(manager, &telescopev1.GetSourceRequest{Slug: src})
	require.NoError(t, err)
	assert.Contains(t, gotSrc.GetPermissions(), rbac.PermSourceRead)

	sa := grpcServiceAccount(t, s, u.ID)
	gotSA, err := c.ServiceAccounts.Get(manager, &telescopev1.GetServiceAccountRequest{Slug: sa.Username})
	require.NoError(t, err)
	assert.Contains(t, gotSA.GetPermissions(), rbac.PermServiceAccountRead)
	assert.IsIncreasing(t, gotSA.GetPermissions(), "sorted, without repeats")
}

func TestGRPCParity_GrantableRoles(t *testing.T) {
	s := requireStore(t)
	c := parityClient(t, s)
	_, manager := grpcManager(t, s)
	src := paritySource(t, c, manager, parityConnection(t, c, manager))
	resource := sourceResource(src)

	var all []*telescopev1.GrantableRole
	for r, err := range c.Access.ListGrantableAll(manager, &telescopev1.ListGrantableRolesRequest{Resource: resource, PageSize: 1}) {
		require.NoError(t, err)
		all = append(all, r)
	}
	require.NotEmpty(t, all)
	roles := make([]string, len(all))
	for i, r := range all {
		roles[i] = r.GetRole()
		assert.Equal(t, len(r.GetMissingPermissions()) == 0, r.GetGrantable(), r.GetRole())
	}
	assert.Contains(t, roles, rbac.RoleSourceOwner)
	assert.IsIncreasing(t, roles, "by role, by default")

	res, err := c.Access.ListGrantable(manager, &telescopev1.ListGrantableRolesRequest{
		Resource: resource, Filter: `role = "` + rbac.RoleSourceOwner + `"`,
	})
	require.NoError(t, err)
	require.Len(t, res.GetGrantableRoles(), 1)
	assert.Equal(t, rbac.RoleSourceOwner, res.GetGrantableRoles()[0].GetRole())

	res, err = c.Access.ListGrantable(manager, &telescopev1.ListGrantableRolesRequest{Resource: resource, OrderBy: "role desc"})
	require.NoError(t, err)
	assert.Equal(t, all[len(all)-1].GetRole(), res.GetGrantableRoles()[0].GetRole())

	_, err = c.Access.ListGrantable(manager, &telescopev1.ListGrantableRolesRequest{Resource: resource, Filter: `nope = 1`})
	assert.True(t, errors.Is(err, client.ErrInvalidArgument), "%v", err)

	_, nobody := grpcNobody(t, s)
	_, err = c.Access.ListGrantable(nobody, &telescopev1.ListGrantableRolesRequest{Resource: resource})
	assert.True(t, errors.Is(err, client.ErrNotFound), "%v", err)
}

func TestGRPCParity_OrphanedServiceAccounts(t *testing.T) {
	s := requireStore(t)
	c := parityClient(t, s)
	_, admin := grpcAdmin(t, s)
	creator := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	sa := grpcServiceAccount(t, s, creator.ID)

	got, err := c.ServiceAccounts.Orphaned(admin, &telescopev1.GetOrphanedServiceAccountsRequest{
		Change: &telescopev1.GetOrphanedServiceAccountsRequest_DisabledUser{DisabledUser: creator.Username},
	})
	require.NoError(t, err)
	assert.Contains(t, got.GetServiceAccounts(), sa.Username, "its only owner would be disabled")

	got, err = c.ServiceAccounts.Orphaned(admin, &telescopev1.GetOrphanedServiceAccountsRequest{
		Change: &telescopev1.GetOrphanedServiceAccountsRequest_RevokedOwners{RevokedOwners: &telescopev1.OwnerRevocation{
			ServiceAccount: sa.Username, Owners: []*telescopev1.Subject{user(creator.Username)},
		}},
	})
	require.NoError(t, err)
	assert.Contains(t, got.GetServiceAccounts(), sa.Username)

	_, err = c.ServiceAccounts.Orphaned(admin, &telescopev1.GetOrphanedServiceAccountsRequest{
		Change: &telescopev1.GetOrphanedServiceAccountsRequest_DeletedGroup{DeletedGroup: testutil.UniqueSlug(t, "nogroup")},
	})
	assert.True(t, errors.Is(err, client.ErrNotFound), "%v", err)

	_, nobody := grpcNobody(t, s)
	_, err = c.ServiceAccounts.Orphaned(nobody, &telescopev1.GetOrphanedServiceAccountsRequest{
		Change: &telescopev1.GetOrphanedServiceAccountsRequest_DisabledUser{DisabledUser: creator.Username},
	})
	assert.True(t, errors.Is(err, client.ErrPermissionDenied), "%v", err)
}

func TestGRPCParity_ListGuardrails(t *testing.T) {
	g := newGRPCLimits(t)
	_, err := g.c.Guardrails.Update(g.adminCtx, &telescopev1.UpdateGuardrailsRequest{
		Guardrails: &telescopev1.Guardrails{Resource: g.source(), MaxConcurrent: proto.Int32(7)},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"max_concurrent"}},
	})
	require.NoError(t, err)

	res, err := g.c.Guardrails.List(g.adminCtx, &telescopev1.ListGuardrailsRequest{
		Filter: `resource.name = "` + g.sourceSlug + `" and max_concurrent = 7`,
	})
	require.NoError(t, err)
	require.Len(t, res.GetGuardrails(), 1)
	assert.Equal(t, g.sourceSlug, res.GetGuardrails()[0].GetResource().GetName())
	assert.Equal(t, int32(7), res.GetGuardrails()[0].GetMaxConcurrent())

	res, err = g.c.Guardrails.List(g.adminCtx, &telescopev1.ListGuardrailsRequest{
		Filter: `resource.name = "` + g.sourceSlug + `" and max_concurrent = 8`,
	})
	require.NoError(t, err)
	assert.Empty(t, res.GetGuardrails())

	_, err = g.c.Guardrails.List(g.adminCtx, &telescopev1.ListGuardrailsRequest{Filter: `timeout = 1`})
	assert.True(t, errors.Is(err, client.ErrInvalidArgument), "durations cannot be filtered on: %v", err)

	_, viewer := g.userCtx(t, rbac.RoleSourceViewer)
	_, err = g.c.Guardrails.List(viewer, &telescopev1.ListGuardrailsRequest{})
	assert.True(t, errors.Is(err, client.ErrPermissionDenied), "%v", err)
}

func TestGRPCParity_AuditFilterSchema(t *testing.T) {
	s := requireStore(t)
	c := parityClient(t, s)
	_, admin := grpcAdmin(t, s)
	_, nobody := grpcNobody(t, s)
	names := func(ctx context.Context) []string {
		got, err := c.Audit.FilterSchema(ctx, &telescopev1.GetAuditFilterSchemaRequest{})
		require.NoError(t, err)
		var out []string
		for _, f := range got.GetFields() {
			out = append(out, f.GetName())
			if f.GetName() == "category" {
				assert.NotEmpty(t, f.GetValues())
			}
		}
		return out
	}
	assert.Contains(t, names(admin), "ip")
	assert.Contains(t, names(admin), "user_agent")
	assert.NotContains(t, names(nobody), "ip", "the client fields need view_audit_log")
	assert.Contains(t, names(nobody), "action")
}

func TestGRPCParity_KindSpecificReads(t *testing.T) {
	s := requireStore(t)
	c := parityClient(t, s)
	_, manager := grpcManager(t, s)
	src := paritySource(t, c, manager, parityConnection(t, c, manager))

	_, err := c.Query.DockerContainers(manager, &telescopev1.QueryDockerContainersRequest{Source: src})
	assert.True(t, errors.Is(err, client.ErrFailedPrecondition), "a ClickHouse source has no containers: %v", err)

	_, err = c.Query.KubernetesStreams(manager, &telescopev1.QueryKubernetesStreamsRequest{Source: src})
	assert.True(t, errors.Is(err, client.ErrFailedPrecondition), "%v", err)

	_, err = c.Sources.KubernetesMetadataStatus(manager, &telescopev1.GetKubernetesMetadataStatusRequest{Slug: src})
	assert.True(t, errors.Is(err, client.ErrFailedPrecondition), "%v", err)

	_, err = c.Query.ColumnValues(manager, &telescopev1.QueryColumnValuesRequest{Source: src, Column: "body", Start: "yesterday"})
	require.Error(t, err)
	assert.Contains(t, fieldsOf(err), "start", "%v", err)

	_, err = c.Query.ColumnValues(manager, &telescopev1.QueryColumnValuesRequest{Source: src})
	assert.Contains(t, fieldsOf(err), "column", "%v", err)

	_, err = c.Query.DockerContainers(manager, &telescopev1.QueryDockerContainersRequest{Source: src, PageToken: "nope"})
	assert.True(t, errors.Is(err, client.ErrInvalidArgument), "%v", err)
}

func TestGRPCParity_ListSubjects(t *testing.T) {
	s := requireStore(t)
	c := parityClient(t, s)
	_, manager := grpcManager(t, s)
	src := paritySource(t, c, manager, parityConnection(t, c, manager))
	granter, granterCtx := grpcNobody(t, s)
	_, err := c.Access.Grant(manager, &telescopev1.GrantRoleRequest{
		Resource: sourceResource(src), Subject: user(granter.Username), Role: rbac.RoleSourceOwner,
	})
	require.NoError(t, err)
	groupName := testutil.UniqueSlug(t, "subjects")
	testutil.CreateGroup(t, s, groupName)

	res, err := c.Access.ListSubjects(granterCtx, &telescopev1.ListSubjectsRequest{
		Kind: telescopev1.SubjectKind_SUBJECT_KIND_USER, Filter: `subject.name = "` + granter.Username + `"`,
	})
	require.NoError(t, err)
	require.Len(t, res.GetSubjects(), 1)
	assert.Equal(t, telescopev1.SubjectKind_SUBJECT_KIND_USER, res.GetSubjects()[0].GetSubject().GetKind())
	assert.Equal(t, granter.Username, res.GetSubjects()[0].GetSubject().GetName())

	var groups []*telescopev1.SubjectSummary
	for g, err := range c.Access.ListSubjectsAll(granterCtx, &telescopev1.ListSubjectsRequest{
		Kind: telescopev1.SubjectKind_SUBJECT_KIND_GROUP, Filter: `display_name = "` + groupName + `"`, PageSize: 1,
	}) {
		require.NoError(t, err)
		groups = append(groups, g)
	}
	require.Len(t, groups, 1)
	assert.Equal(t, telescopev1.SubjectKind_SUBJECT_KIND_GROUP, groups[0].GetSubject().GetKind())
	assert.Equal(t, groupName, groups[0].GetDisplayName())

	_, err = c.Access.ListSubjects(granterCtx, &telescopev1.ListSubjectsRequest{Kind: telescopev1.SubjectKind_SUBJECT_KIND_SERVICE_ACCOUNT})
	require.NoError(t, err)

	_, err = c.Access.ListSubjects(granterCtx, &telescopev1.ListSubjectsRequest{})
	assert.True(t, errors.Is(err, client.ErrInvalidArgument), "kind is required: %v", err)
	_, err = c.Access.ListSubjects(granterCtx, &telescopev1.ListSubjectsRequest{Kind: telescopev1.SubjectKind_SUBJECT_KIND_USER, Filter: `first_name = "x"`})
	assert.True(t, errors.Is(err, client.ErrInvalidArgument), "only the fields of SubjectSummary: %v", err)

	_, nobody := grpcNobody(t, s)
	_, err = c.Access.ListSubjects(nobody, &telescopev1.ListSubjectsRequest{Kind: telescopev1.SubjectKind_SUBJECT_KIND_USER})
	assert.True(t, errors.Is(err, client.ErrPermissionDenied), "%v", err)
	_, err = c.Users.List(granterCtx, &telescopev1.ListUsersRequest{})
	assert.True(t, errors.Is(err, client.ErrPermissionDenied), "ListUsers keeps the global permission: %v", err)
}
