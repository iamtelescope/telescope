package integration

import (
	"context"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/domain/users"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

type coverageE2E struct {
	auditE2E
	access   telescopev1.AccessServiceClient
	accounts telescopev1.ServiceAccountServiceClient
}

func newCoverageE2E(t *testing.T) coverageE2E {
	a := newAuditE2E(t)
	return coverageE2E{
		auditE2E: a,
		access:   telescopev1.NewAccessServiceClient(a.conn),
		accounts: telescopev1.NewServiceAccountServiceClient(a.conn),
	}
}

func (c coverageE2E) as(t *testing.T, u store.User, scopes ...store.APITokenScope) context.Context {
	t.Helper()
	mode := store.APITokenModeFull
	if len(scopes) > 0 {
		mode = store.APITokenModeScoped
	}
	return testutil.WithBearer(context.Background(), issueToken(t, c.s, u.ID, mode, nil, scopes...))
}

func (c coverageE2E) grant(ctx context.Context, res *telescopev1.Resource, sub *telescopev1.Subject, role string) error {
	_, err := c.access.GrantRole(ctx, &telescopev1.GrantRoleRequest{Resource: res, Subject: sub, Role: role})
	return err
}

func (c coverageE2E) revoke(ctx context.Context, res *telescopev1.Resource, sub *telescopev1.Subject, role string) error {
	_, err := c.access.RevokeRole(ctx, &telescopev1.RevokeRoleRequest{Resource: res, Subject: sub, Role: role})
	return err
}

func sourceScope(id int64, perms ...string) store.APITokenScope {
	return store.APITokenScope{Kind: store.ScopeKindSource, SourceID: &id, Permissions: perms}
}

func globalScope(perms ...string) store.APITokenScope {
	return store.APITokenScope{Kind: store.ScopeKindGlobal, Permissions: perms}
}

func requireNotCovered(t *testing.T, err error, role string, missing ...string) {
	t.Helper()
	st := status.Convert(err)
	require.Equal(t, codes.PermissionDenied, st.Code(), st.Message())
	var info *errdetails.ErrorInfo
	for _, d := range st.Details() {
		if i, ok := d.(*errdetails.ErrorInfo); ok {
			info = i
		}
	}
	require.NotNil(t, info, "the refusal carries an ErrorInfo")
	assert.Equal(t, telescopev1.ErrorReason_EXCEEDS_CALLER_ACCESS.String(), info.GetReason())
	assert.Equal(t, role, info.GetMetadata()["role"])
	got := info.GetMetadata()["missing_permissions"]
	for _, p := range missing {
		assert.Contains(t, got, p)
		assert.Contains(t, st.Message(), p, "the message names what is missing")
	}
	assert.Contains(t, st.Message(), role)
}

func TestRoleCoverage_GrantAndRevokeNeedEveryPermissionOfTheRole(t *testing.T) {
	c := newCoverageE2E(t)
	connID, conn := c.connection(t)
	t.Cleanup(func() { _, _ = c.conns.DeleteConnection(c.ctx, &telescopev1.DeleteConnectionRequest{Slug: conn}) })
	srcA, slugA := c.source(t, conn)
	dropSource(t, grpcClients{sources: c.sources}, c.ctx, slugA)
	srcB, slugB := c.source(t, conn)
	dropSource(t, grpcClients{sources: c.sources}, c.ctx, slugB)

	olga := testutil.CreateLocalUser(t, c.s, testutil.UniqueUsername(t), "p@ssword12")
	bob := testutil.CreateLocalUser(t, c.s, testutil.UniqueUsername(t), "p@ssword12")
	team := testutil.UniqueSlug(t, "team")
	_, err := telescopev1.NewGroupServiceClient(c.conn).CreateGroup(c.ctx, &telescopev1.CreateGroupRequest{Group: &telescopev1.Group{Slug: team, Name: team}})
	require.NoError(t, err)
	for _, res := range []*telescopev1.Resource{sourceResource(slugA), sourceResource(slugB), connectionResource(conn)} {
		require.NoError(t, c.grant(c.ctx, res, user(olga.Username), rbac.RoleSourceOwner))
	}
	allSource := rbac.Roles[rbac.RoleKindSource][rbac.RoleSourceOwner].Permissions
	narrow := []string{rbac.PermSourceRead, rbac.PermSourceGrant, rbac.PermSourceUse}

	t.Run("an owner grants what they hold", func(t *testing.T) {
		require.NoError(t, c.grant(c.as(t, olga), sourceResource(slugA), user(bob.Username), rbac.RoleSourceRawQueryUser))
	})

	t.Run("grant without raw_query does not give raw_query_user", func(t *testing.T) {
		ctx := c.as(t, olga, sourceScope(srcA, narrow...))
		requireNotCovered(t, c.grant(ctx, sourceResource(slugA), user(bob.Username), rbac.RoleSourceRawQueryUser),
			rbac.RoleSourceRawQueryUser, rbac.PermSourceRawQuery)
		assert.NoError(t, c.grant(ctx, sourceResource(slugA), user(bob.Username), rbac.RoleSourceUser), "a role inside the scope still goes")
	})

	t.Run("revoking is checked the same way", func(t *testing.T) {
		ctx := c.as(t, olga, sourceScope(srcA, narrow...))
		requireNotCovered(t, c.revoke(ctx, sourceResource(slugA), user(bob.Username), rbac.RoleSourceRawQueryUser),
			rbac.RoleSourceRawQueryUser, rbac.PermSourceRawQuery)
		assert.True(t, hasSourceRoleBinding(t, c.s, slugA, bob.ID, rbac.RoleSourceRawQueryUser), "the refused revoke left the binding")
	})

	t.Run("a group as the recipient", func(t *testing.T) {
		ctx := c.as(t, olga, sourceScope(srcA, narrow...))
		requireNotCovered(t, c.grant(ctx, sourceResource(slugA), group(team), rbac.RoleSourceRawQueryUser),
			rbac.RoleSourceRawQueryUser, rbac.PermSourceRawQuery)
		assert.NoError(t, c.grant(c.as(t, olga), sourceResource(slugA), group(team), rbac.RoleSourceRawQueryUser))
	})

	t.Run("a permission on another object does not count", func(t *testing.T) {
		ctx := c.as(t, olga, sourceScope(srcA, allSource...), sourceScope(srcB, narrow...))
		requireNotCovered(t, c.grant(ctx, sourceResource(slugB), user(bob.Username), rbac.RoleSourceRawQueryUser),
			rbac.RoleSourceRawQueryUser, rbac.PermSourceRawQuery)
	})

	t.Run("a connection role", func(t *testing.T) {
		ctx := c.as(t, olga, store.APITokenScope{Kind: store.ScopeKindConnection, ConnectionID: &connID,
			Permissions: []string{rbac.PermConnectionRead, rbac.PermConnectionGrant, rbac.PermConnectionEdit, rbac.PermConnectionDelete}})
		requireNotCovered(t, c.grant(ctx, connectionResource(conn), user(bob.Username), rbac.RoleConnectionEditor),
			rbac.RoleConnectionEditor, rbac.PermConnectionManageGuardrails)
		assert.NoError(t, c.grant(ctx, connectionResource(conn), user(bob.Username), rbac.RoleConnectionViewer))
	})

	t.Run("an admin with a narrow token", func(t *testing.T) {
		onlyGrant := c.as(t, c.admin, globalScope(rbac.PermGrantGlobalRole))
		requireNotCovered(t, c.grant(onlyGrant, globalResource(), user(bob.Username), rbac.RoleGlobalAuditor),
			rbac.RoleGlobalAuditor, rbac.PermViewAuditLog)
		requireNotCovered(t, c.grant(onlyGrant, globalResource(), user(bob.Username), rbac.RoleGlobalAdmin),
			rbac.RoleGlobalAdmin, rbac.PermGlobalReadUser)
		withLog := c.as(t, c.admin, globalScope(rbac.PermGrantGlobalRole, rbac.PermViewAuditLog))
		require.NoError(t, c.grant(withLog, globalResource(), user(bob.Username), rbac.RoleGlobalAuditor))
		requireNotCovered(t, c.revoke(onlyGrant, globalResource(), user(bob.Username), rbac.RoleGlobalAuditor),
			rbac.RoleGlobalAuditor, rbac.PermViewAuditLog)
		require.NoError(t, c.revoke(withLog, globalResource(), user(bob.Username), rbac.RoleGlobalAuditor))
	})

	t.Run("a global projection counts on every object of the kind", func(t *testing.T) {
		sa := grpcServiceAccount(t, c.s, bob.ID)
		ctx := c.as(t, c.admin, store.APITokenScope{Kind: store.ScopeKindServiceAccount,
			Permissions: []string{rbac.PermServiceAccountRead, rbac.PermServiceAccountGrant}})
		require.NoError(t, c.grant(ctx, serviceAccountResource(sa.Username), user(bob.Username), rbac.RoleServiceAccountViewer))
		requireNotCovered(t, c.grant(ctx, serviceAccountResource(sa.Username), user(bob.Username), rbac.RoleServiceAccountEditor),
			rbac.RoleServiceAccountEditor, rbac.PermServiceAccountEdit, rbac.PermServiceAccountManageTokens)
	})

	t.Run("view_audit_log stands for view_history on every object", func(t *testing.T) {
		sa := grpcServiceAccount(t, c.s, bob.ID)
		everyAccountPerm := store.APITokenScope{Kind: store.ScopeKindServiceAccount,
			Permissions: rbac.Roles[rbac.RoleKindServiceAccount][rbac.RoleServiceAccountOwner].Permissions}
		without := c.as(t, c.admin, everyAccountPerm)
		requireNotCovered(t, c.grant(without, serviceAccountResource(sa.Username), user(olga.Username), rbac.RoleServiceAccountOwner),
			rbac.RoleServiceAccountOwner, rbac.PermViewHistory)
		with := c.as(t, c.admin, everyAccountPerm, globalScope(rbac.PermViewAuditLog))
		require.NoError(t, c.grant(with, serviceAccountResource(sa.Username), user(olga.Username), rbac.RoleServiceAccountOwner))
		require.NoError(t, c.grant(c.ctx, serviceAccountResource(sa.Username), user(bob.Username), rbac.RoleServiceAccountAuditor),
			"a full admin token covers an owner or auditor role on an account it does not own")
	})

	t.Run("the refusal is in the audit log with its full reason", func(t *testing.T) {
		rows := c.list(t, store.AuditListParams{Target: &store.AuditTarget{Kind: audit.TargetSource, ID: srcB}})
		i := slices.IndexFunc(rows, func(r store.AuditEvent) bool { return r.Outcome == audit.OutcomeDenied })
		require.NotEqual(t, -1, i, "a denied grant on %s", slugB)
		row := rows[i]
		assert.Equal(t, string(audit.SourceRoleGrant), row.Action)
		require.NotNil(t, row.Reason)
		assert.Equal(t, rbac.ReasonNotCovered, *row.Reason)
		require.NotNil(t, row.SubjectName)
		assert.Equal(t, bob.Username, *row.SubjectName)
		assert.Equal(t, rbac.RoleSourceRawQueryUser, detail(t, row, "role"))
		assert.Equal(t, []any{rbac.PermSourceRawQuery}, detail(t, row, "missing_permissions"))
	})
}

func TestRoleCoverage_ARefusedDryRunIsInTheAuditLog(t *testing.T) {
	c := newCoverageE2E(t)
	connID, conn := c.connection(t)
	t.Cleanup(func() { _, _ = c.conns.DeleteConnection(c.ctx, &telescopev1.DeleteConnectionRequest{Slug: conn}) })
	bob := testutil.CreateLocalUser(t, c.s, testutil.UniqueUsername(t), "p@ssword12")
	onlyGrant := c.as(t, c.admin, store.APITokenScope{Kind: store.ScopeKindConnection, ConnectionID: &connID,
		Permissions: []string{rbac.PermConnectionRead, rbac.PermConnectionGrant}})
	current, err := c.access.ListRoleBindings(c.ctx, &telescopev1.ListRoleBindingsRequest{Resource: connectionResource(conn)})
	require.NoError(t, err)
	want := []*telescopev1.RoleBindingEntry{{Subject: user(bob.Username), Role: rbac.RoleConnectionEditor}}
	for _, b := range current.GetRoleBindings() {
		want = append(want, &telescopev1.RoleBindingEntry{Subject: b.GetSubject(), Role: b.GetRole()})
	}
	_, err = c.access.SetRoleBindings(onlyGrant, &telescopev1.SetRoleBindingsRequest{Resource: connectionResource(conn), RoleBindings: want, ValidateOnly: true})
	requireNotCovered(t, err, rbac.RoleConnectionEditor, rbac.PermConnectionEdit)
	rows := c.list(t, store.AuditListParams{Target: &store.AuditTarget{Kind: audit.TargetConnection, ID: connID}})
	assert.True(t, slices.ContainsFunc(rows, func(r store.AuditEvent) bool {
		return r.Outcome == audit.OutcomeDenied && r.SubjectName != nil && *r.SubjectName == bob.Username
	}), "validate_only does not hide a refused permission")
}

func TestRoleCoverage_TheCreatorAndTheCLIAreOutsideTheRule(t *testing.T) {
	c := newCoverageE2E(t)
	ctx := context.Background()

	carol := testutil.CreateLocalUser(t, c.s, testutil.UniqueUsername(t), "p@ssword12")
	require.NoError(t, c.s.GrantGlobalRoleToUser(ctx, carol.ID, rbac.RoleGlobalConnectionManager))
	require.NoError(t, c.s.GrantGlobalRoleToUser(ctx, carol.ID, rbac.RoleGlobalServiceAccountManager))
	onlyCreate := c.as(t, carol, globalScope(rbac.PermGlobalCreateConnection, rbac.PermGlobalCreateServiceAccount))

	slug := testutil.UniqueSlug(t, "cov")
	_, err := c.conns.CreateConnection(onlyCreate, &telescopev1.CreateConnectionRequest{Connection: clickhouseConnection(slug, "Mine")})
	require.NoError(t, err, "creating needs only the create permission")
	t.Cleanup(func() { _, _ = c.conns.DeleteConnection(c.ctx, &telescopev1.DeleteConnectionRequest{Slug: slug}) })
	row, err := c.s.GetConnectionBySlug(ctx, slug)
	require.NoError(t, err)
	bindings, err := c.s.ListConnectionRoleBindingsByConnection(ctx, row.ID)
	require.NoError(t, err)
	require.Len(t, bindings, 1)
	assert.Equal(t, rbac.RoleConnectionOwner, bindings[0].Role, "the creator owns the connection without holding anything on it first")

	saSlug := testutil.UniqueSlug(t, "cov")
	_, err = c.accounts.CreateServiceAccount(onlyCreate, &telescopev1.CreateServiceAccountRequest{
		ServiceAccount: &telescopev1.ServiceAccount{Slug: saSlug},
	})
	require.NoError(t, err)
	sa, err := c.s.GetServiceAccountByUsername(ctx, saSlug)
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.s.DeleteUser(context.Background(), sa.ID) })
	saBindings, err := c.s.ListServiceAccountRoleBindingsByAccount(ctx, sa.ID)
	require.NoError(t, err)
	require.Len(t, saBindings, 1)
	assert.Equal(t, rbac.RoleServiceAccountOwner, saBindings[0].Role)

	dave := testutil.CreateLocalUser(t, c.s, testutil.UniqueUsername(t), "p@ssword12")
	dropAdminsGroupAfter(t, c.s)
	require.NoError(t, users.GrantAdminBySystem(ctx, c.s, testutil.AuditRecorder(), dave, "telescope user grant-admin"),
		"the CLI grants the admin role with no caller at all")
	perms, err := rbac.GlobalPermissionsFor(ctx, c.s, model.Principal{ID: dave.ID, Username: dave.Username, Kind: store.UserKindUser})
	require.NoError(t, err)
	assert.Subset(t, perms, rbac.Roles[rbac.RoleKindGlobal][rbac.RoleGlobalAdmin].Permissions)
}

func dropAdminsGroupAfter(t *testing.T, s store.Store) {
	t.Helper()
	if _, err := s.GetGroupBySlug(context.Background(), rbac.AdminGroupSlug); err == nil {
		return
	}
	t.Cleanup(func() {
		if g, err := s.GetGroupBySlug(context.Background(), rbac.AdminGroupSlug); err == nil {
			_ = s.DeleteGroup(context.Background(), g.ID)
		}
	})
}
