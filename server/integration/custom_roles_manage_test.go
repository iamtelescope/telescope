package integration

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/domain/roles"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

func scoped(u store.User, global ...string) model.Principal {
	return model.Principal{ID: u.ID, Username: u.Username, Kind: store.UserKindUser, TokenScope: &common.TokenScope{Global: global}}
}

func strp(s string) *string { return &s }

func requireRoleChangeDenied(t *testing.T, err error, missing ...string) {
	t.Helper()
	var denied *rbac.RoleChangeNotCoveredError
	require.True(t, errors.As(err, &denied), "want a coverage refusal, got %v", err)
	assert.ElementsMatch(t, missing, denied.Missing)
}

func TestCustomRoles_ChangingARoleNeedsItsPermissionsOnEveryObject(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()
	svc := roles.NewService(s, testutil.AuditRecorder())
	admin := testutil.CreateAdminUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	full := principalOf(admin)
	create := func(t *testing.T, caller model.Principal, kind string, perms ...string) (roles.Role, roles.FieldErrors, error) {
		name := testutil.UniqueSlug(t, "role")
		r, errs, err := svc.Create(ctx, caller, roles.CreateInput{Kind: kind, Name: name, Permissions: perms})
		if err == nil && errs == nil {
			t.Cleanup(func() { _ = svc.Delete(ctx, full, kind, r.Slug, "") })
		}
		return r, errs, err
	}
	sourceGrant := []string{rbac.PermGlobalCreateRole, rbac.PermGlobalEditRole, rbac.PermGlobalDeleteRole,
		rbac.PermGlobalGrantSource, rbac.PermGlobalReadSource, rbac.PermGlobalUseSource}

	t.Run("an admin creates a role and the slug comes from the name", func(t *testing.T) {
		r, errs, err := svc.Create(ctx, full, roles.CreateInput{Kind: rbac.RoleKindSource, Name: "Log Readers " + testutil.UniqueProviderID(t),
			Permissions: []string{rbac.PermSourceUse, rbac.PermSourceRead, rbac.PermSourceRawQuery, rbac.PermViewHistory}})
		require.NoError(t, err)
		require.Nil(t, errs)
		t.Cleanup(func() { _ = svc.Delete(ctx, full, rbac.RoleKindSource, r.Slug, "") })
		assert.Regexp(t, `^log-readers-`, r.Slug)
		assert.Equal(t, []string{rbac.PermSourceRawQuery, rbac.PermSourceRead, rbac.PermSourceUse, rbac.PermViewHistory}, r.Permissions)
	})

	t.Run("without the right to grant on every object of the kind", func(t *testing.T) {
		_, _, err := create(t, scoped(admin, rbac.PermGlobalCreateRole, rbac.PermGlobalReadSource), rbac.RoleKindSource, rbac.PermSourceRead)
		requireRoleChangeDenied(t, err, rbac.PermGlobalGrantSource)
	})

	t.Run("a permission the caller lacks cannot be put in", func(t *testing.T) {
		_, _, err := create(t, scoped(admin, sourceGrant...), rbac.RoleKindSource, rbac.PermSourceRead, rbac.PermSourceUse, rbac.PermSourceRawQuery)
		requireRoleChangeDenied(t, err, rbac.PermGlobalRawQuerySource)
		r, errs, err := create(t, scoped(admin, sourceGrant...), rbac.RoleKindSource, rbac.PermSourceRead, rbac.PermSourceUse)
		require.NoError(t, err)
		require.Nil(t, errs)

		_, _, err = svc.Update(ctx, scoped(admin, sourceGrant...), rbac.RoleKindSource, r.Slug,
			roles.UpdateInput{Permissions: &[]string{rbac.PermSourceRead, rbac.PermSourceUse, rbac.PermSourceRawQuery}})
		requireRoleChangeDenied(t, err, rbac.PermGlobalRawQuerySource)
	})

	t.Run("nor taken out", func(t *testing.T) {
		r, _, err := create(t, full, rbac.RoleKindSource, rbac.PermSourceRead, rbac.PermSourceUse, rbac.PermSourceRawQuery)
		require.NoError(t, err)
		_, _, err = svc.Update(ctx, scoped(admin, sourceGrant...), rbac.RoleKindSource, r.Slug,
			roles.UpdateInput{Permissions: &[]string{rbac.PermSourceRead, rbac.PermSourceUse}})
		requireRoleChangeDenied(t, err, rbac.PermGlobalRawQuerySource)
		err = svc.Delete(ctx, scoped(admin, sourceGrant...), rbac.RoleKindSource, r.Slug, "")
		requireRoleChangeDenied(t, err, rbac.PermGlobalRawQuerySource)

		renamed, errs, err := svc.Update(ctx, scoped(admin, sourceGrant...), rbac.RoleKindSource, r.Slug, roles.UpdateInput{Name: strp("Renamed " + r.Slug)})
		require.NoError(t, err, "a rename touches no permission")
		require.Nil(t, errs)
		assert.Equal(t, "Renamed "+r.Slug, renamed.Name)
	})

	t.Run("view_audit_log stands for view_history", func(t *testing.T) {
		_, _, err := create(t, scoped(admin, sourceGrant...), rbac.RoleKindSource, rbac.PermSourceRead, rbac.PermViewHistory)
		requireRoleChangeDenied(t, err, rbac.PermViewAuditLog)
		_, errs, err := create(t, scoped(admin, append(sourceGrant, rbac.PermViewAuditLog)...), rbac.RoleKindSource, rbac.PermSourceRead, rbac.PermViewHistory)
		require.NoError(t, err)
		require.Nil(t, errs)
	})

	t.Run("a global role needs grant_global_role and its permissions", func(t *testing.T) {
		_, _, err := create(t, scoped(admin, rbac.PermGlobalCreateRole, rbac.PermViewAuditLog), rbac.RoleKindGlobal, rbac.PermViewAuditLog)
		requireRoleChangeDenied(t, err, rbac.PermGrantGlobalRole)
		_, _, err = create(t, scoped(admin, rbac.PermGlobalCreateRole, rbac.PermGrantGlobalRole), rbac.RoleKindGlobal, rbac.PermViewAuditLog)
		requireRoleChangeDenied(t, err, rbac.PermViewAuditLog)
	})

	t.Run("each operation needs its own permission", func(t *testing.T) {
		_, _, err := create(t, scoped(admin, rbac.PermGlobalGrantSource, rbac.PermGlobalReadSource), rbac.RoleKindSource, rbac.PermSourceRead)
		assert.ErrorIs(t, err, roles.ErrForbidden)
		r, _, err := create(t, full, rbac.RoleKindSource, rbac.PermSourceRead)
		require.NoError(t, err)
		_, _, err = svc.Update(ctx, scoped(admin, rbac.PermGlobalCreateRole, rbac.PermGlobalGrantSource), rbac.RoleKindSource, r.Slug, roles.UpdateInput{Name: strp("x")})
		assert.ErrorIs(t, err, roles.ErrForbidden)
		err = svc.Delete(ctx, scoped(admin, rbac.PermGlobalEditRole, rbac.PermGlobalGrantSource), rbac.RoleKindSource, r.Slug, "")
		assert.ErrorIs(t, err, roles.ErrForbidden)
	})

	t.Run("built-in roles cannot be changed", func(t *testing.T) {
		_, _, err := svc.Update(ctx, full, rbac.RoleKindSource, rbac.RoleSourceOwner, roles.UpdateInput{Name: strp("Boss")})
		assert.ErrorIs(t, err, roles.ErrBuiltin)
		assert.ErrorIs(t, svc.Delete(ctx, full, rbac.RoleKindGlobal, rbac.RoleGlobalAdmin, ""), roles.ErrBuiltin)
		assert.ErrorIs(t, svc.Delete(ctx, full, rbac.RoleKindGlobal, "tlsc-nothing", ""), roles.ErrNotFound)
	})

	t.Run("what a role may hold", func(t *testing.T) {
		cases := map[string]roles.CreateInput{
			"empty":                              {Kind: rbac.RoleKindSource, Name: "e"},
			"no read":                            {Kind: rbac.RoleKindSource, Name: "n", Permissions: []string{rbac.PermSourceUse}},
			"raw_query needs use":                {Kind: rbac.RoleKindSource, Name: "r", Permissions: []string{rbac.PermSourceRead, rbac.PermSourceRawQuery}},
			"view_request_diagnostics needs use": {Kind: rbac.RoleKindSource, Name: "v", Permissions: []string{rbac.PermSourceRead, rbac.PermSourceViewRequestDiagnostics}},
			"a personal one":                     {Kind: rbac.RoleKindGlobal, Name: "p", Permissions: []string{rbac.PermManageOwnTokens}},
			"another kind's":                     {Kind: rbac.RoleKindConnection, Name: "k", Permissions: []string{rbac.PermSourceRead, rbac.PermSourceRawQuery}},
			"unknown":                            {Kind: rbac.RoleKindSource, Name: "u", Permissions: []string{rbac.PermSourceRead, "teleport"}},
		}
		for name, in := range cases {
			_, errs, err := svc.Create(ctx, full, in)
			require.NoError(t, err, name)
			assert.Contains(t, errs, "permissions", name)
		}
		_, errs, err := svc.Create(ctx, full, roles.CreateInput{Kind: rbac.RoleKindSource, Slug: "tlsc-mine", Name: "m", Permissions: []string{rbac.PermSourceRead}})
		require.NoError(t, err)
		assert.Contains(t, errs["slug"], "built-in")
		_, errs, err = svc.Create(ctx, full, roles.CreateInput{Kind: "team", Name: "t", Permissions: []string{rbac.PermSourceRead}})
		require.NoError(t, err)
		assert.Contains(t, errs, "kind")
	})

	t.Run("the audit log records what changed", func(t *testing.T) {
		r, _, err := create(t, full, rbac.RoleKindSource, rbac.PermSourceRead)
		require.NoError(t, err)
		_, _, err = svc.Update(ctx, full, rbac.RoleKindSource, r.Slug, roles.UpdateInput{Permissions: &[]string{rbac.PermSourceRead, rbac.PermSourceUse}})
		require.NoError(t, err)
		stored, err := s.GetRole(ctx, rbac.RoleKindSource, r.Slug)
		require.NoError(t, err)
		rows, err := s.ListAuditEventsPage(ctx, store.AuditListParams{Target: &store.AuditTarget{Kind: audit.TargetRole, ID: stored.ID},
			From: time.Now().Add(-time.Minute), To: time.Now().Add(time.Minute), Limit: 10})
		require.NoError(t, err)
		require.Equal(t, []string{"role.create", "role.update"}, actions(rows))
		assert.Equal(t, true, changesAt(t, rows[1], "permissions", rbac.PermSourceUse, "new"), "the permission added")
		assert.Nil(t, changesAt(t, rows[1], "permissions", rbac.PermSourceUse, "old"))
	})
}

func TestCustomRoles_DeletingARoleRevokesItsBindings(t *testing.T) {
	c := newCoverageE2E(t)
	ctx := context.Background()
	svc := roles.NewService(c.s, testutil.AuditRecorder())
	full := principalOf(c.admin)
	_, conn := c.connection(t)
	t.Cleanup(func() { _, _ = c.conns.DeleteConnection(c.ctx, &telescopev1.DeleteConnectionRequest{Slug: conn}) })
	srcID, src := c.source(t, conn)
	dropSource(t, grpcClients{sources: c.sources}, c.ctx, src)

	r, errs, err := svc.Create(ctx, full, roles.CreateInput{Kind: rbac.RoleKindSource, Name: testutil.UniqueSlug(t, "doomed"), Permissions: []string{rbac.PermSourceRead}})
	require.NoError(t, err)
	require.Nil(t, errs)
	bob := testutil.CreateLocalUser(t, c.s, testutil.UniqueUsername(t), "p@ssword12")
	team := testutil.UniqueSlug(t, "team")
	_, err = telescopev1.NewGroupServiceClient(c.conn).CreateGroup(c.ctx, &telescopev1.CreateGroupRequest{Group: &telescopev1.Group{Slug: team, Name: team}})
	require.NoError(t, err)
	require.NoError(t, c.grant(c.ctx, sourceResource(src), user(bob.Username), r.Slug))
	require.NoError(t, c.grant(c.ctx, sourceResource(src), group(team), r.Slug))
	n, err := c.s.CountRoleBindings(ctx, rbac.RoleKindSource, r.Slug)
	require.NoError(t, err)
	assert.Equal(t, 2, n)
	stored, err := c.s.GetRole(ctx, rbac.RoleKindSource, r.Slug)
	require.NoError(t, err)

	require.NoError(t, svc.Delete(ctx, full, rbac.RoleKindSource, r.Slug, ""))
	n, err = c.s.CountRoleBindings(ctx, rbac.RoleKindSource, r.Slug)
	require.NoError(t, err)
	assert.Zero(t, n, "the role's bindings went with it")
	_, err = c.s.GetRole(ctx, rbac.RoleKindSource, r.Slug)
	assert.ErrorIs(t, err, store.ErrNotFound)

	revokes := c.list(t, store.AuditListParams{Target: &store.AuditTarget{Kind: audit.TargetSource, ID: srcID}})
	var gone []string
	for _, row := range revokes {
		if row.Action == string(audit.SourceRoleRevoke) && row.Reason != nil && *row.Reason == "role "+r.Slug+" deleted" {
			gone = append(gone, *row.SubjectName)
		}
	}
	assert.ElementsMatch(t, []string{bob.Username, team}, gone, "each binding records its revocation")
	roleRows := c.list(t, store.AuditListParams{Target: &store.AuditTarget{Kind: audit.TargetRole, ID: stored.ID}})
	assert.Equal(t, []string{"role.create", "role.delete"}, actions(roleRows))
	assert.Equal(t, 1, deletionMarks(t, c.s, audit.TargetRole, stored.ID))
}

func TestCustomRoles_AGrantWaitsForADeleteAndFails(t *testing.T) {
	c := newCoverageE2E(t)
	ctx := context.Background()
	_, conn := c.connection(t)
	t.Cleanup(func() { _, _ = c.conns.DeleteConnection(c.ctx, &telescopev1.DeleteConnectionRequest{Slug: conn}) })
	_, src := c.source(t, conn)
	dropSource(t, grpcClients{sources: c.sources}, c.ctx, src)
	r := customRole(t, c.s, rbac.RoleKindSource, rbac.PermSourceRead)
	bob := testutil.CreateLocalUser(t, c.s, testutil.UniqueUsername(t), "p@ssword12")

	locked, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		done <- c.s.WithTx(ctx, func(tx store.Store) error {
			role, err := tx.LockRole(ctx, rbac.RoleKindSource, r.Slug)
			if err != nil {
				return err
			}
			close(locked)
			<-release
			if err := tx.DeleteRoleBindingsOf(ctx, rbac.RoleKindSource, r.Slug); err != nil {
				return err
			}
			return tx.DeleteRole(ctx, role.ID)
		})
	}()
	<-locked
	granted := make(chan error, 1)
	go func() { granted <- c.grant(c.ctx, sourceResource(src), user(bob.Username), r.Slug) }()
	select {
	case err := <-granted:
		t.Fatalf("the grant did not wait for the role lock: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	close(release)
	require.NoError(t, <-done)
	err := <-granted
	assert.Equal(t, codes.InvalidArgument, status.Code(err), "the role went away while the grant waited: %v", err)
	assert.False(t, hasSourceRoleBinding(t, c.s, src, bob.ID, r.Slug), "no binding to a deleted role")
}

func TestCustomRoles_AKindHoldsAtMostTwoHundred(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()
	svc := roles.NewService(s, testutil.AuditRecorder())
	full := principalOf(testutil.CreateAdminUser(t, s, testutil.UniqueUsername(t), "p@ssword12"))
	have, err := s.ListRolesOfKind(ctx, rbac.RoleKindServiceAccount)
	require.NoError(t, err)
	for i := len(have); i < roles.MaxPerKind; i++ {
		customRole(t, s, rbac.RoleKindServiceAccount, rbac.PermServiceAccountRead)
	}
	_, _, err = svc.Create(ctx, full, roles.CreateInput{Kind: rbac.RoleKindServiceAccount, Name: testutil.UniqueSlug(t, "one-more"),
		Permissions: []string{rbac.PermServiceAccountRead}})
	assert.ErrorIs(t, err, roles.ErrLimitReached)
	all, err := s.ListRolesOfKind(ctx, rbac.RoleKindServiceAccount)
	require.NoError(t, err)
	assert.Len(t, all, roles.MaxPerKind, "the refused role was not stored")
}
