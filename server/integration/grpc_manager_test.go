package integration

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/testutil"
)

func requireManagedElsewhere(t *testing.T, err error, manager, what string) {
	t.Helper()
	require.Equal(t, codes.FailedPrecondition, status.Code(err), "%s: %v", what, err)
	info := errorInfo(err)
	require.NotNil(t, info, what)
	assert.Equal(t, telescopev1.ErrorReason_MANAGED_ELSEWHERE.String(), info.GetReason(), what)
	assert.Equal(t, manager, info.GetMetadata()["manager"], what)
}

func TestGRPCManager_AConnectionWithAManagerNeedsAConfirmation(t *testing.T) {
	s := requireStore(t)
	g := testutil.NewGRPC(t, s)
	c := grpcClients{conns: telescopev1.NewConnectionServiceClient(g.Conn), sources: telescopev1.NewSourceServiceClient(g.Conn)}
	_, owner := grpcManager(t, s)
	slug := testutil.UniqueSlug(t, "conn")
	dropConnection(t, c, owner, slug)

	sent := clickhouseConnection(slug, "Prod")
	sent.Manager = strp("terraform")
	created, err := c.conns.CreateConnection(owner, &telescopev1.CreateConnectionRequest{Connection: sent})
	require.NoError(t, err)
	assert.Equal(t, "terraform", created.GetManager())

	rename := func(name string, manager *string, mask []string, ignore bool) (*telescopev1.Connection, error) {
		return c.conns.UpdateConnection(owner, &telescopev1.UpdateConnectionRequest{
			Connection:    &telescopev1.Connection{Slug: slug, Name: name, Manager: manager},
			UpdateMask:    &fieldmaskpb.FieldMask{Paths: mask},
			IgnoreManager: ignore,
		})
	}
	_, err = rename("By hand", nil, []string{"name"}, false)
	requireManagedElsewhere(t, err, "terraform", "a change from elsewhere")
	_, err = c.conns.DeleteConnection(owner, &telescopev1.DeleteConnectionRequest{Slug: slug})
	requireManagedElsewhere(t, err, "terraform", "a delete from elsewhere")
	_, err = rename("Other", strp("terraform:other"), []string{"name", "manager"}, false)
	requireManagedElsewhere(t, err, "terraform", "another manager")

	byManager, err := rename("By terraform", strp("terraform"), []string{"name", "manager"}, false)
	require.NoError(t, err, "the manager itself")
	assert.Equal(t, "terraform", byManager.GetManager())
	confirmed, err := rename("Confirmed", nil, []string{"name"}, true)
	require.NoError(t, err)
	assert.Equal(t, "terraform", confirmed.GetManager(), "a change that does not name the manager keeps it")
	got, err := c.conns.GetConnection(owner, &telescopev1.GetConnectionRequest{Slug: slug})
	require.NoError(t, err)
	assert.Equal(t, "Confirmed", got.GetName())

	_, err = rename("x", strp(" padded"), []string{"manager"}, false)
	assert.Equal(t, codes.InvalidArgument, status.Code(err))

	_, err = rename("Released", strp(""), []string{"name", "manager"}, false)
	requireManagedElsewhere(t, err, "terraform", "a label that is only cleared")
	released, err := rename("Released", strp(""), []string{"name", "manager"}, true)
	require.NoError(t, err, "a confirmed clear")
	assert.Nil(t, released.Manager)
	_, err = rename("Free", nil, []string{"name"}, false)
	require.NoError(t, err)

	_, err = rename("Again", strp("terraform"), nil, false)
	require.NoError(t, err)
	_, err = c.conns.DeleteConnection(owner, &telescopev1.DeleteConnectionRequest{Slug: slug, IgnoreManager: true})
	require.NoError(t, err)
}

type managedObject struct {
	field  string
	whole  bool
	change func(manager *string, paths []string, ignore bool) (*string, error)
	remove func(ignore bool) error
}

func requireManagerFlow(t *testing.T, what string, o managedObject) {
	t.Helper()
	_, err := o.change(nil, []string{o.field}, false)
	requireManagedElsewhere(t, err, "terraform", what+": a change from elsewhere")
	if o.remove != nil {
		requireManagedElsewhere(t, o.remove(false), "terraform", what+": a delete from elsewhere")
	}
	_, err = o.change(strp("other"), []string{o.field, "manager"}, false)
	requireManagedElsewhere(t, err, "terraform", what+": another manager")

	got, err := o.change(strp("terraform"), []string{o.field, "manager"}, false)
	require.NoError(t, err, what+": the manager itself")
	assert.Equal(t, "terraform", deref(got), what)
	got, err = o.change(nil, []string{o.field}, true)
	require.NoError(t, err, what+": a confirmed change")
	assert.Equal(t, "terraform", deref(got), what+": a change that does not name the manager keeps it")
	_, err = o.change(strp("terraform"), nil, false)
	requireManagedElsewhere(t, err, "terraform", what+": an object read and sent back without a mask")
	if !o.whole {
		got, err = o.change(strp("terraform"), nil, true)
		require.NoError(t, err, what+": an object sent back and confirmed")
		assert.Equal(t, "terraform", deref(got), what)
		got, err = o.change(nil, nil, true)
		require.NoError(t, err, what+": an old client")
		assert.Equal(t, "terraform", deref(got), what+": a request without the field keeps it")
	}

	_, err = o.change(strp(""), []string{"manager"}, false)
	requireManagedElsewhere(t, err, "terraform", what+": a label that is only cleared")
	got, err = o.change(strp(""), []string{"manager"}, true)
	require.NoError(t, err, what+": a confirmed clear")
	assert.Nil(t, got, what)
	_, err = o.change(nil, []string{o.field}, false)
	require.NoError(t, err, what+": a free object")
	got, err = o.change(strp("terraform"), []string{"manager"}, false)
	require.NoError(t, err, what+": a free object is taken")
	assert.Equal(t, "terraform", deref(got), what)
	if o.remove != nil {
		require.NoError(t, o.remove(true), what+": a confirmed delete")
	}
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func mask(paths []string) *fieldmaskpb.FieldMask {
	if paths == nil {
		return nil
	}
	return &fieldmaskpb.FieldMask{Paths: paths}
}

func TestGRPCManager_EveryObjectNeedsAConfirmation(t *testing.T) {
	s := requireStore(t)
	g := testutil.NewGRPC(t, s)
	c := newRBACClients(t, s)
	views := telescopev1.NewSavedViewServiceClient(g.Conn)
	guards := telescopev1.NewGuardrailServiceClient(g.Conn)
	accounts := telescopev1.NewServiceAccountServiceClient(g.Conn)
	_, admin := grpcAdmin(t, s)

	connSlug := testutil.UniqueSlug(t, "conn")
	srcSlug := testutil.UniqueSlug(t, "src")
	dropConnection(t, c.grpcClients, admin, connSlug)
	dropSource(t, c.grpcClients, admin, srcSlug)
	_, err := c.conns.CreateConnection(admin, &telescopev1.CreateConnectionRequest{Connection: clickhouseConnection(connSlug, "Prod")})
	require.NoError(t, err)
	src := clickhouseSource(srcSlug, "Events", connSlug)
	src.Manager = strp("terraform")
	_, err = c.sources.CreateSource(admin, &telescopev1.CreateSourceRequest{Source: src})
	require.NoError(t, err)
	source := &telescopev1.Resource{Kind: telescopev1.ResourceKind_RESOURCE_KIND_SOURCE, Name: srcSlug}

	t.Run("guardrails", func(t *testing.T) {
		_, err := guards.UpdateGuardrails(admin, &telescopev1.UpdateGuardrailsRequest{Guardrails: &telescopev1.Guardrails{Resource: source, Manager: strp("terraform")}, UpdateMask: mask([]string{"manager"})})
		require.NoError(t, err)
		requireManagerFlow(t, "guardrails", managedObject{field: "max_concurrent", whole: true, change: func(m *string, paths []string, ignore bool) (*string, error) {
			got, err := guards.UpdateGuardrails(admin, &telescopev1.UpdateGuardrailsRequest{
				Guardrails: &telescopev1.Guardrails{Resource: source, MaxConcurrent: int32p(7), Manager: m}, UpdateMask: mask(paths), IgnoreManager: ignore,
			})
			return optionalOf(got.GetManager()), err
		}})
	})

	t.Run("source", func(t *testing.T) {
		requireManagerFlow(t, "source", managedObject{field: "name", change: func(m *string, paths []string, ignore bool) (*string, error) {
			got, err := c.sources.UpdateSource(admin, &telescopev1.UpdateSourceRequest{Source: &telescopev1.Source{Slug: srcSlug, Name: "Events", Manager: m}, UpdateMask: mask(paths), IgnoreManager: ignore})
			return optionalOf(got.GetManager()), err
		}})
	})

	t.Run("saved view", func(t *testing.T) {
		view, err := views.CreateSavedView(admin, &telescopev1.CreateSavedViewRequest{Source: srcSlug, SavedView: &telescopev1.SavedView{
			Name: "Mine", Scope: telescopev1.SavedViewScope_SAVED_VIEW_SCOPE_PERSONAL, Manager: strp("terraform"),
		}})
		require.NoError(t, err)
		assert.Equal(t, "terraform", view.GetManager())
		requireManagerFlow(t, "saved view", managedObject{field: "name",
			change: func(m *string, paths []string, ignore bool) (*string, error) {
				got, err := views.UpdateSavedView(admin, &telescopev1.UpdateSavedViewRequest{Source: srcSlug,
					SavedView: &telescopev1.SavedView{Slug: view.GetSlug(), Name: "Mine", Scope: telescopev1.SavedViewScope_SAVED_VIEW_SCOPE_PERSONAL, Manager: m}, UpdateMask: mask(paths), IgnoreManager: ignore})
				return optionalOf(got.GetManager()), err
			},
			remove: func(ignore bool) error {
				_, err := views.DeleteSavedView(admin, &telescopev1.DeleteSavedViewRequest{Source: srcSlug, Slug: view.GetSlug(), IgnoreManager: ignore})
				return err
			},
		})
	})

	t.Run("guardrail override", func(t *testing.T) {
		bob := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
		subject := &telescopev1.Subject{Kind: telescopev1.SubjectKind_SUBJECT_KIND_USER, Name: bob.Username}
		created, err := guards.CreateGuardrailOverride(admin, &telescopev1.CreateGuardrailOverrideRequest{GuardrailOverride: &telescopev1.GuardrailOverride{
			Resource: source, Subject: subject, BypassShared: true, Manager: strp("terraform"),
		}})
		require.NoError(t, err)
		assert.Equal(t, "terraform", created.GetManager())
		requireManagerFlow(t, "guardrail override", managedObject{field: "bypass_shared",
			change: func(m *string, paths []string, ignore bool) (*string, error) {
				got, err := guards.UpdateGuardrailOverride(admin, &telescopev1.UpdateGuardrailOverrideRequest{
					GuardrailOverride: &telescopev1.GuardrailOverride{Resource: source, Subject: subject, BypassShared: true, Manager: m}, UpdateMask: mask(paths), IgnoreManager: ignore,
				})
				return optionalOf(got.GetManager()), err
			},
			remove: func(ignore bool) error {
				_, err := guards.DeleteGuardrailOverride(admin, &telescopev1.DeleteGuardrailOverrideRequest{Resource: source, Subject: subject, IgnoreManager: ignore})
				return err
			},
		})
	})

	t.Run("role", func(t *testing.T) {
		role := &telescopev1.Role{Kind: telescopev1.ResourceKind_RESOURCE_KIND_SOURCE, Slug: testutil.UniqueSlug(t, "role"), Name: "Reader", Permissions: []string{rbac.PermSourceRead}, Manager: strp("terraform")}
		roles := telescopev1.NewRoleServiceClient(g.Conn)
		_, err := roles.CreateRole(admin, &telescopev1.CreateRoleRequest{Role: role})
		require.NoError(t, err)
		requireManagerFlow(t, "role", managedObject{field: "name",
			change: func(m *string, paths []string, ignore bool) (*string, error) {
				got, err := roles.UpdateRole(admin, &telescopev1.UpdateRoleRequest{Role: &telescopev1.Role{Kind: role.GetKind(), Slug: role.GetSlug(), Name: "Reader", Permissions: role.GetPermissions(), Manager: m}, UpdateMask: mask(paths), IgnoreManager: ignore})
				return optionalOf(got.GetManager()), err
			},
			remove: func(ignore bool) error {
				_, err := roles.DeleteRole(admin, &telescopev1.DeleteRoleRequest{Kind: role.GetKind(), Slug: role.GetSlug(), IgnoreManager: ignore})
				return err
			},
		})
	})

	t.Run("group", func(t *testing.T) {
		slug := testutil.UniqueSlug(t, "grp")
		_, err := c.groups.CreateGroup(admin, &telescopev1.CreateGroupRequest{Group: &telescopev1.Group{Slug: slug, Name: "Team", Manager: strp("terraform")}})
		require.NoError(t, err)
		requireManagerFlow(t, "group", managedObject{field: "name",
			change: func(m *string, paths []string, ignore bool) (*string, error) {
				got, err := c.groups.UpdateGroup(admin, &telescopev1.UpdateGroupRequest{Group: &telescopev1.Group{Slug: slug, Name: "Team", Manager: m}, UpdateMask: mask(paths), IgnoreManager: ignore})
				return optionalOf(got.GetManager()), err
			},
			remove: func(ignore bool) error {
				_, err := c.groups.DeleteGroup(admin, &telescopev1.DeleteGroupRequest{Slug: slug, IgnoreManager: ignore})
				return err
			},
		})
	})

	t.Run("service account", func(t *testing.T) {
		slug := testutil.UniqueSlug(t, "sa")
		_, err := accounts.CreateServiceAccount(admin, &telescopev1.CreateServiceAccountRequest{ServiceAccount: &telescopev1.ServiceAccount{Slug: slug, Manager: strp("terraform")}})
		require.NoError(t, err)
		requireManagerFlow(t, "service account", managedObject{field: "description",
			change: func(m *string, paths []string, ignore bool) (*string, error) {
				got, err := accounts.UpdateServiceAccount(admin, &telescopev1.UpdateServiceAccountRequest{ServiceAccount: &telescopev1.ServiceAccount{Slug: slug, Description: "bot", Manager: m}, UpdateMask: mask(paths), IgnoreManager: ignore})
				return optionalOf(got.GetManager()), err
			},
			remove: func(ignore bool) error {
				_, err := accounts.DeleteServiceAccount(admin, &telescopev1.DeleteServiceAccountRequest{Slug: slug, IgnoreManager: ignore})
				return err
			},
		})
	})

	_, err = c.sources.DeleteSource(admin, &telescopev1.DeleteSourceRequest{Slug: srcSlug})
	requireManagedElsewhere(t, err, "terraform", "source delete")
}

func optionalOf(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func int32p(v int32) *int32 { return &v }

func TestGRPCManager_SystemObjectsNeedAConfirmation(t *testing.T) {
	s := requireStore(t)
	g := testutil.NewGRPC(t, s)
	guards := telescopev1.NewGuardrailServiceClient(g.Conn)
	settings := telescopev1.NewSystemSettingsServiceClient(g.Conn)
	_, admin := grpcAdmin(t, s)
	t.Cleanup(func() {
		_, _ = guards.UpdateSystemGuardrails(admin, &telescopev1.UpdateSystemGuardrailsRequest{SystemGuardrails: &telescopev1.SystemGuardrails{Manager: strp("")}, UpdateMask: mask([]string{"manager"}), IgnoreManager: true})
		_, _ = settings.UpdateSystemSettings(admin, &telescopev1.UpdateSystemSettingsRequest{SystemSettings: &telescopev1.SystemSettings{Manager: strp("")}, UpdateMask: mask([]string{"manager"}), IgnoreManager: true})
	})

	t.Run("system guardrails", func(t *testing.T) {
		current, err := guards.GetSystemGuardrails(admin, &telescopev1.GetSystemGuardrailsRequest{})
		require.NoError(t, err)
		_, err = guards.UpdateSystemGuardrails(admin, &telescopev1.UpdateSystemGuardrailsRequest{SystemGuardrails: &telescopev1.SystemGuardrails{Manager: strp("terraform")}, UpdateMask: mask([]string{"manager"})})
		require.NoError(t, err)
		requireManagerFlow(t, "system guardrails", managedObject{field: "mcp_rate_per_user", whole: true, change: func(m *string, paths []string, ignore bool) (*string, error) {
			got, err := guards.UpdateSystemGuardrails(admin, &telescopev1.UpdateSystemGuardrailsRequest{
				SystemGuardrails: &telescopev1.SystemGuardrails{ApiRatePerUser: current.GetApiRatePerUser(), McpRatePerUser: current.GetMcpRatePerUser(), Manager: m}, UpdateMask: mask(paths), IgnoreManager: ignore,
			})
			return optionalOf(got.GetManager()), err
		}})
	})

	t.Run("system settings", func(t *testing.T) {
		current, err := settings.GetSystemSettings(admin, &telescopev1.GetSystemSettingsRequest{})
		require.NoError(t, err)
		_, err = settings.UpdateSystemSettings(admin, &telescopev1.UpdateSystemSettingsRequest{SystemSettings: &telescopev1.SystemSettings{Manager: strp("terraform")}, UpdateMask: mask([]string{"manager"})})
		require.NoError(t, err)
		requireManagerFlow(t, "system settings", managedObject{field: "mcp_access", change: func(m *string, paths []string, ignore bool) (*string, error) {
			got, err := settings.UpdateSystemSettings(admin, &telescopev1.UpdateSystemSettingsRequest{
				SystemSettings: &telescopev1.SystemSettings{McpAccess: current.GetMcpAccess(), Manager: m}, UpdateMask: mask(paths), IgnoreManager: ignore,
			})
			return optionalOf(got.GetManager()), err
		}})
	})

	t.Run("system guardrail override", func(t *testing.T) {
		bob := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
		subject := &telescopev1.Subject{Kind: telescopev1.SubjectKind_SUBJECT_KIND_USER, Name: bob.Username}
		rate := &telescopev1.RateLimit{Requests: 50, Period: durationpb.New(time.Minute)}
		created, err := guards.CreateSystemGuardrailOverride(admin, &telescopev1.CreateSystemGuardrailOverrideRequest{SystemGuardrailOverride: &telescopev1.SystemGuardrailOverride{
			Subject: subject, ApiRatePerUser: rate, Manager: strp("terraform"),
		}})
		require.NoError(t, err)
		assert.Equal(t, "terraform", created.GetManager())
		requireManagerFlow(t, "system guardrail override", managedObject{field: "api_rate_per_user",
			change: func(m *string, paths []string, ignore bool) (*string, error) {
				got, err := guards.UpdateSystemGuardrailOverride(admin, &telescopev1.UpdateSystemGuardrailOverrideRequest{
					SystemGuardrailOverride: &telescopev1.SystemGuardrailOverride{Subject: subject, ApiRatePerUser: rate, Manager: m}, UpdateMask: mask(paths), IgnoreManager: ignore,
				})
				return optionalOf(got.GetManager()), err
			},
			remove: func(ignore bool) error {
				_, err := guards.DeleteSystemGuardrailOverride(admin, &telescopev1.DeleteSystemGuardrailOverrideRequest{Subject: subject, IgnoreManager: ignore})
				return err
			},
		})
	})
}

func TestGRPCManager_AUserWithAManagerNeedsAConfirmation(t *testing.T) {
	s := requireStore(t)
	c := newRBACClients(t, s)
	_, admin := grpcAdmin(t, s)
	name := testutil.UniqueUsername(t)
	created, err := c.users.CreateUser(admin, &telescopev1.CreateUserRequest{User: &telescopev1.User{Username: name, Manager: strp("terraform")}})
	require.NoError(t, err)
	t.Cleanup(func() {
		if u, err := s.GetUserByUsername(context.Background(), name); err == nil {
			_ = s.DeleteUser(context.Background(), u.ID)
		}
	})
	assert.Equal(t, "terraform", created.GetManager())

	_, err = c.users.SetUserActive(admin, &telescopev1.SetUserActiveRequest{Username: name, Active: false})
	requireManagedElsewhere(t, err, "terraform", "deactivate")
	_, err = c.users.RegenerateInvite(admin, &telescopev1.RegenerateInviteRequest{Username: name})
	requireManagedElsewhere(t, err, "terraform", "a new invite")
	_, err = c.users.SetUserManager(admin, &telescopev1.SetUserManagerRequest{Username: name, Manager: "other"})
	requireManagedElsewhere(t, err, "terraform", "another manager")

	off, err := c.users.SetUserActive(admin, &telescopev1.SetUserActiveRequest{Username: name, Active: false, IgnoreManager: true})
	require.NoError(t, err)
	assert.False(t, off.GetActive())
	assert.Equal(t, "terraform", off.GetManager())

	taken, err := c.users.SetUserManager(admin, &telescopev1.SetUserManagerRequest{Username: name, Manager: "other", IgnoreManager: true})
	require.NoError(t, err)
	assert.Equal(t, "other", taken.GetManager())
	_, err = c.users.SetUserManager(admin, &telescopev1.SetUserManagerRequest{Username: name, Manager: "x", Etag: created.GetEtag()})
	assert.Equal(t, codes.Aborted, status.Code(err))
	released, err := c.users.SetUserManager(admin, &telescopev1.SetUserManagerRequest{Username: name, Manager: "other", Etag: taken.GetEtag()})
	require.NoError(t, err)
	_, err = c.users.SetUserManager(admin, &telescopev1.SetUserManagerRequest{Username: name, Manager: "", Etag: released.GetEtag()})
	requireManagedElsewhere(t, err, "other", "a label that is only cleared")
	released, err = c.users.SetUserManager(admin, &telescopev1.SetUserManagerRequest{Username: name, Manager: "", Etag: released.GetEtag(), IgnoreManager: true})
	require.NoError(t, err, "a label comes off an inactive user")
	assert.Nil(t, released.Manager)
	_, err = c.users.SetUserActive(admin, &telescopev1.SetUserActiveRequest{Username: name, Active: true})
	require.NoError(t, err)
	_, err = c.users.SetUserManager(admin, &telescopev1.SetUserManagerRequest{Username: name, Manager: " bad"})
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
}

func TestGRPCManager_ARoleBindingWithAManagerNeedsAConfirmation(t *testing.T) {
	s := requireStore(t)
	c := newRBACClients(t, s)
	_, admin := grpcAdmin(t, s)
	connSlug := testutil.UniqueSlug(t, "conn")
	srcSlug := testutil.UniqueSlug(t, "src")
	dropConnection(t, c.grpcClients, admin, connSlug)
	dropSource(t, c.grpcClients, admin, srcSlug)
	_, err := c.conns.CreateConnection(admin, &telescopev1.CreateConnectionRequest{Connection: clickhouseConnection(connSlug, "Prod")})
	require.NoError(t, err)
	_, err = c.sources.CreateSource(admin, &telescopev1.CreateSourceRequest{Source: clickhouseSource(srcSlug, "Events", connSlug)})
	require.NoError(t, err)
	source := &telescopev1.Resource{Kind: telescopev1.ResourceKind_RESOURCE_KIND_SOURCE, Name: srcSlug}
	bob := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	subject := &telescopev1.Subject{Kind: telescopev1.SubjectKind_SUBJECT_KIND_USER, Name: bob.Username}

	granted, err := c.access.GrantRole(admin, &telescopev1.GrantRoleRequest{Resource: source, Subject: subject, Role: rbac.RoleSourceViewer, Manager: "terraform"})
	require.NoError(t, err)
	assert.Equal(t, "terraform", granted.GetManager())
	again, err := c.access.GrantRole(admin, &telescopev1.GrantRoleRequest{Resource: source, Subject: subject, Role: rbac.RoleSourceViewer, Manager: "other"})
	require.NoError(t, err)
	assert.Equal(t, "terraform", again.GetManager(), "a grant of what is there does not move the label")

	listed, err := c.access.ListRoleBindings(admin, &telescopev1.ListRoleBindingsRequest{Resource: source, Filter: `manager = "terraform"`})
	require.NoError(t, err)
	require.Len(t, listed.GetRoleBindings(), 1)
	assert.Equal(t, granted.GetUid(), listed.GetRoleBindings()[0].GetUid())

	_, err = c.access.RevokeRole(admin, &telescopev1.RevokeRoleRequest{Resource: source, Subject: subject, Role: rbac.RoleSourceViewer})
	requireManagedElsewhere(t, err, "terraform", "a revoke from elsewhere")
	_, err = c.access.SetRoleBindings(admin, &telescopev1.SetRoleBindingsRequest{Resource: source, Revision: listed.GetRevision()})
	requireManagedElsewhere(t, err, "terraform", "a list without the binding")
	_, err = c.access.SetRoleBindingManager(admin, &telescopev1.SetRoleBindingManagerRequest{Resource: source, Uid: granted.GetUid(), Manager: "other"})
	requireManagedElsewhere(t, err, "terraform", "another manager")
	_, err = c.access.SetRoleBindingManager(admin, &telescopev1.SetRoleBindingManagerRequest{Resource: source, Uid: "00000000-0000-4000-8000-000000000000", Manager: "other"})
	assert.Equal(t, codes.NotFound, status.Code(err))

	moved, err := c.access.SetRoleBindingManager(admin, &telescopev1.SetRoleBindingManagerRequest{Resource: source, Uid: granted.GetUid(), Manager: "other", IgnoreManager: true})
	require.NoError(t, err)
	assert.Equal(t, "other", moved.GetManager())
	assert.Equal(t, granted.GetUid(), moved.GetUid())
	_, err = c.access.SetRoleBindingManager(admin, &telescopev1.SetRoleBindingManagerRequest{Resource: source, Uid: granted.GetUid(), Manager: ""})
	requireManagedElsewhere(t, err, "other", "a label that is only cleared")
	released, err := c.access.SetRoleBindingManager(admin, &telescopev1.SetRoleBindingManagerRequest{Resource: source, Uid: granted.GetUid(), Manager: "", IgnoreManager: true})
	require.NoError(t, err)
	assert.Empty(t, released.GetManager())
	_, err = c.access.RevokeRole(admin, &telescopev1.RevokeRoleRequest{Resource: source, Subject: subject, Role: rbac.RoleSourceViewer})
	require.NoError(t, err)

	_, err = c.access.GrantRole(admin, &telescopev1.GrantRoleRequest{Resource: source, Subject: subject, Role: rbac.RoleSourceViewer, Manager: "terraform"})
	require.NoError(t, err)
	_, err = c.access.RevokeRole(admin, &telescopev1.RevokeRoleRequest{Resource: source, Subject: subject, Role: rbac.RoleSourceViewer, IgnoreManager: true})
	require.NoError(t, err)
}

func TestGRPCUsers_CreatedInactive(t *testing.T) {
	s := requireStore(t)
	c := newRBACClients(t, s)
	_, admin := grpcAdmin(t, s)
	create := func(active *bool) *telescopev1.User {
		name := testutil.UniqueUsername(t)
		t.Cleanup(func() {
			if u, err := s.GetUserByUsername(context.Background(), name); err == nil {
				_ = s.DeleteUser(context.Background(), u.ID)
			}
		})
		u, err := c.users.CreateUser(admin, &telescopev1.CreateUserRequest{User: &telescopev1.User{Username: name}, Active: active})
		require.NoError(t, err)
		assert.NotEmpty(t, u.GetInvite().GetCode())
		return u
	}
	on, off := true, false
	assert.True(t, create(nil).GetActive(), "active when not said")
	assert.True(t, create(&on).GetActive())
	u := create(&off)
	assert.False(t, u.GetActive())
	stored, err := c.users.GetUser(admin, &telescopev1.GetUserRequest{Username: u.GetUsername()})
	require.NoError(t, err)
	assert.False(t, stored.GetActive())
}

func TestGRPCAccess_AMalformedUIDIsRefused(t *testing.T) {
	s := requireStore(t)
	c := newRBACClients(t, s)
	_, admin := grpcAdmin(t, s)
	bob := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	subject := &telescopev1.Subject{Kind: telescopev1.SubjectKind_SUBJECT_KIND_USER, Name: bob.Username}

	_, err := c.access.RevokeRole(admin, &telescopev1.RevokeRoleRequest{Resource: globalResource(), Subject: subject, Role: rbac.RoleConnectionViewer, Uid: "nope"})
	assert.Equal(t, codes.InvalidArgument, status.Code(err), "%v", err)

	slug := testutil.UniqueSlug(t, "grp")
	_, err = c.groups.CreateGroup(admin, &telescopev1.CreateGroupRequest{Group: &telescopev1.Group{Slug: slug, Name: "Team"}})
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = c.groups.DeleteGroup(admin, &telescopev1.DeleteGroupRequest{Slug: slug}) })
	_, err = c.groups.RemoveGroupMembers(admin, &telescopev1.RemoveGroupMembersRequest{Group: slug, Members: []*telescopev1.Subject{subject}, Uids: []string{"nope"}})
	assert.Equal(t, codes.InvalidArgument, status.Code(err), "%v", err)
}
