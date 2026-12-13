package integration

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

type accessE2E struct {
	auditE2E
	access telescopev1.AccessServiceClient
	groups telescopev1.GroupServiceClient
	sas    telescopev1.ServiceAccountServiceClient
	tokens telescopev1.TokenServiceClient
	users  telescopev1.UserServiceClient
}

func newAccessE2E(t *testing.T) accessE2E {
	a := newAuditE2E(t)
	return accessE2E{
		auditE2E: a,
		access:   telescopev1.NewAccessServiceClient(a.conn),
		groups:   telescopev1.NewGroupServiceClient(a.conn),
		sas:      telescopev1.NewServiceAccountServiceClient(a.conn),
		tokens:   telescopev1.NewTokenServiceClient(a.conn),
		users:    telescopev1.NewUserServiceClient(a.conn),
	}
}

func userSubject(name string) *telescopev1.Subject {
	return &telescopev1.Subject{Kind: telescopev1.SubjectKind_SUBJECT_KIND_USER, Name: name}
}

func groupSubject(slug string) *telescopev1.Subject {
	return &telescopev1.Subject{Kind: telescopev1.SubjectKind_SUBJECT_KIND_GROUP, Name: slug}
}

func accountSubject(slug string) *telescopev1.Subject {
	return &telescopev1.Subject{Kind: telescopev1.SubjectKind_SUBJECT_KIND_SERVICE_ACCOUNT, Name: slug}
}

func (a accessE2E) grant(t *testing.T, kind telescopev1.ResourceKind, name string, sub *telescopev1.Subject, role string) {
	t.Helper()
	_, err := a.access.GrantRole(a.ctx, &telescopev1.GrantRoleRequest{
		Resource: &telescopev1.Resource{Kind: kind, Name: name}, Subject: sub, Role: role,
	})
	require.NoError(t, err)
}

func (a accessE2E) revoke(t *testing.T, kind telescopev1.ResourceKind, name string, sub *telescopev1.Subject, role string) {
	t.Helper()
	_, err := a.access.RevokeRole(a.ctx, &telescopev1.RevokeRoleRequest{
		Resource: &telescopev1.Resource{Kind: kind, Name: name}, Subject: sub, Role: role,
	})
	require.NoError(t, err)
}

func (a accessE2E) group(t *testing.T) (int64, string) {
	t.Helper()
	slug := testutil.UniqueSlug(t, "grp")
	_, err := a.groups.CreateGroup(a.ctx, &telescopev1.CreateGroupRequest{Group: &telescopev1.Group{Slug: slug, Name: "On call"}})
	require.NoError(t, err)
	g, err := a.s.GetGroupBySlug(context.Background(), slug)
	require.NoError(t, err)
	return g.ID, slug
}

func (a accessE2E) account(t *testing.T) (int64, string) {
	t.Helper()
	slug := testutil.UniqueSlug(t, "sa")
	_, err := a.sas.CreateServiceAccount(a.ctx, &telescopev1.CreateServiceAccountRequest{
		ServiceAccount: &telescopev1.ServiceAccount{Slug: slug, Description: "ships logs"},
	})
	require.NoError(t, err)
	sa, err := a.s.GetServiceAccountByUsername(context.Background(), slug)
	require.NoError(t, err)
	return sa.ID, slug
}

func detail(t *testing.T, row store.AuditEvent, key string) any {
	t.Helper()
	var v map[string]any
	require.NoError(t, json.Unmarshal(row.Details, &v))
	return v[key]
}

func TestAuditAccess_RoleBindingsRecordOnlyRealChanges(t *testing.T) {
	a := newAccessE2E(t)
	connID, conn := a.connection(t)
	bob := testutil.CreateLocalUser(t, a.s, testutil.UniqueUsername(t), "p@ssword12")
	res := telescopev1.ResourceKind_RESOURCE_KIND_CONNECTION

	a.grant(t, res, conn, userSubject(bob.Username), "tlsc-viewer")
	a.grant(t, res, conn, userSubject(bob.Username), "tlsc-viewer")
	a.revoke(t, res, conn, userSubject(bob.Username), "tlsc-viewer")
	a.revoke(t, res, conn, userSubject(bob.Username), "tlsc-viewer")

	rows := a.history(t, audit.TargetConnection, connID)
	require.Equal(t, []string{"connection.create", "connection.role.grant", "connection.role.grant", "connection.role.revoke"}, actions(rows),
		"a grant that is already there and a revoke of nothing record nothing")
	assert.Equal(t, bob.Username, *rows[2].SubjectName)
	assert.Equal(t, "tlsc-viewer", detail(t, rows[2], "role"))
	assert.Equal(t, audit.TargetUser, *rows[3].SubjectKind)

	_, grp := a.group(t)
	a.grant(t, telescopev1.ResourceKind_RESOURCE_KIND_GLOBAL, "", groupSubject(grp), "tlsc-source-manager")
	global := a.list(t, store.AuditListParams{Where: "action = 'global.role.grant' AND subject_name = '" + grp + "'"})
	require.Len(t, global, 1)
	assert.Equal(t, audit.TargetGlobal, global[0].TargetKind)
	assert.Nil(t, global[0].TargetID)
	assert.Equal(t, audit.TargetGroup, *global[0].SubjectKind)
}

func TestAuditAccess_GroupLifeAndItsEnd(t *testing.T) {
	a := newAccessE2E(t)
	connID, conn := a.connection(t)
	id, slug := a.group(t)
	bob := testutil.CreateLocalUser(t, a.s, testutil.UniqueUsername(t), "p@ssword12")
	carol := testutil.CreateLocalUser(t, a.s, testutil.UniqueUsername(t), "p@ssword12")

	_, err := a.groups.UpdateGroup(a.ctx, &telescopev1.UpdateGroupRequest{
		Group: &telescopev1.Group{Slug: slug, Name: "Night shift"}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"name"}},
	})
	require.NoError(t, err)
	members := []*telescopev1.Subject{userSubject(bob.Username), userSubject(carol.Username)}
	_, err = a.groups.AddGroupMembers(a.ctx, &telescopev1.AddGroupMembersRequest{Group: slug, Members: members})
	require.NoError(t, err)
	_, err = a.groups.AddGroupMembers(a.ctx, &telescopev1.AddGroupMembersRequest{Group: slug, Members: members})
	require.NoError(t, err)
	_, err = a.groups.RemoveGroupMembers(a.ctx, &telescopev1.RemoveGroupMembersRequest{Group: slug, Members: members[:1]})
	require.NoError(t, err)
	a.grant(t, telescopev1.ResourceKind_RESOURCE_KIND_CONNECTION, conn, groupSubject(slug), "tlsc-editor")
	a.grant(t, telescopev1.ResourceKind_RESOURCE_KIND_GLOBAL, "", groupSubject(slug), "tlsc-connection-manager")

	_, err = a.groups.DeleteGroup(a.ctx, &telescopev1.DeleteGroupRequest{Slug: slug})
	require.NoError(t, err)

	rows := a.history(t, audit.TargetGroup, id)
	require.Equal(t, []string{
		"group.create", "group.update", "group.member.add", "group.member.add", "group.member.remove",
		"group.member.remove", "group.delete",
	}, actions(rows), "adding members a second time records nothing")
	assert.JSONEq(t, `{"name": {"old": "On call", "new": "Night shift"}}`, string(rows[1].Changes))
	assert.Equal(t, bob.Username, *rows[4].SubjectName)
	assert.Nil(t, rows[4].Reason)
	assert.Equal(t, carol.Username, *rows[5].SubjectName)
	assert.Equal(t, "group "+slug+" deleted", *rows[5].Reason, "the members the delete took are each written down")
	assert.Equal(t, "Night shift", changesAt(t, rows[6], "name", "old"))

	onConn := a.history(t, audit.TargetConnection, connID)
	last := onConn[len(onConn)-1]
	assert.Equal(t, "connection.role.revoke", last.Action, "the role the group held is gone from the connection's history too")
	assert.Equal(t, "group "+slug+" deleted", *last.Reason)
	assert.Equal(t, slug, *last.SubjectName)

	global := a.list(t, store.AuditListParams{Where: "action = 'global.role.revoke' AND subject_name = '" + slug + "'"})
	require.Len(t, global, 1)
	assert.Equal(t, "tlsc-connection-manager", detail(t, global[0], "role"))

	carolSees := a.list(t, store.AuditListParams{TargetOrSubject: &store.AuditTarget{Kind: audit.TargetUser, ID: carol.ID}})
	assert.Equal(t, []string{"group.member.add", "group.member.remove"}, actions(carolSees))

	assert.Equal(t, 1, deletionMarks(t, a.s, audit.TargetGroup, id))
}

func TestAuditAccess_ServiceAccountAndWhatItsDeleteTakes(t *testing.T) {
	a := newAccessE2E(t)
	_, conn := a.connection(t)
	srcID, src := a.source(t, conn)
	grpID, grp := a.group(t)
	id, slug := a.account(t)

	_, err := a.sas.UpdateServiceAccount(a.ctx, &telescopev1.UpdateServiceAccountRequest{
		ServiceAccount: &telescopev1.ServiceAccount{Slug: slug, Description: "ships audit logs"},
		UpdateMask:     &fieldmaskpb.FieldMask{Paths: []string{"description"}},
	})
	require.NoError(t, err)
	off := false
	_, err = a.sas.UpdateServiceAccount(a.ctx, &telescopev1.UpdateServiceAccountRequest{
		ServiceAccount: &telescopev1.ServiceAccount{Slug: slug, Active: &off},
		UpdateMask:     &fieldmaskpb.FieldMask{Paths: []string{"active"}},
	})
	require.NoError(t, err)
	on := true
	_, err = a.sas.UpdateServiceAccount(a.ctx, &telescopev1.UpdateServiceAccountRequest{
		ServiceAccount: &telescopev1.ServiceAccount{Slug: slug, Active: &on},
		UpdateMask:     &fieldmaskpb.FieldMask{Paths: []string{"active"}},
	})
	require.NoError(t, err)
	tok, err := a.sas.CreateServiceAccountToken(a.ctx, &telescopev1.CreateServiceAccountTokenRequest{
		ServiceAccount: slug,
		Token: &telescopev1.Token{Name: "shipper", Mode: telescopev1.TokenMode_TOKEN_MODE_SCOPED, Scopes: []*telescopev1.TokenScope{
			{Kind: telescopev1.ResourceKind_RESOURCE_KIND_SOURCE, Name: src, Permissions: []string{"read"}},
		}},
	})
	require.Error(t, err, "the account holds nothing on the source yet")
	assert.Nil(t, tok)

	a.grant(t, telescopev1.ResourceKind_RESOURCE_KIND_SOURCE, src, accountSubject(slug), "tlsc-viewer")
	tok, err = a.sas.CreateServiceAccountToken(a.ctx, &telescopev1.CreateServiceAccountTokenRequest{
		ServiceAccount: slug,
		Token: &telescopev1.Token{Name: "shipper", Mode: telescopev1.TokenMode_TOKEN_MODE_SCOPED, Scopes: []*telescopev1.TokenScope{
			{Kind: telescopev1.ResourceKind_RESOURCE_KIND_SOURCE, Name: src, Permissions: []string{"read"}},
		}},
	})
	require.NoError(t, err)
	_, err = a.groups.AddGroupMembers(a.ctx, &telescopev1.AddGroupMembersRequest{Group: grp, Members: []*telescopev1.Subject{accountSubject(slug)}})
	require.NoError(t, err)
	_, err = a.guards.CreateGuardrailOverride(a.ctx, &telescopev1.CreateGuardrailOverrideRequest{
		GuardrailOverride: &telescopev1.GuardrailOverride{
			Resource: &telescopev1.Resource{Kind: telescopev1.ResourceKind_RESOURCE_KIND_SOURCE, Name: src},
			Subject:  accountSubject(slug), BypassShared: true,
		},
	})
	require.NoError(t, err, "a service account can have an override too")
	issueToken(t, a.s, a.admin.ID, store.APITokenModeScoped, nil,
		store.APITokenScope{Kind: "service_account", ServiceAccountID: &id, Permissions: []string{"read"}})

	_, err = a.sas.DeleteServiceAccount(a.ctx, &telescopev1.DeleteServiceAccountRequest{Slug: slug})
	require.NoError(t, err)

	reason := "service_account " + slug + " deleted"
	rows := a.history(t, audit.TargetServiceAccount, id)
	require.Equal(t, []string{
		"service_account.create", "service_account.role.grant", "service_account.update",
		"service_account.deactivate", "service_account.activate", "service_account.token.create", "service_account.delete",
	}, actions(rows))
	assert.Equal(t, a.admin.Username, *rows[1].SubjectName, "the creator becomes owner")
	assert.JSONEq(t, `{"description": {"old": "ships logs", "new": "ships audit logs"}}`, string(rows[2].Changes))
	assert.Equal(t, []any{"read"}, changesAt(t, rows[5], "scopes", "new", "source:"+src))
	assert.Equal(t, tok.GetSlug(), detail(t, rows[5], "token_slug"))
	assert.Equal(t, "ships audit logs", changesAt(t, rows[6], "description", "old"))
	assert.Equal(t, 1, deletionMarks(t, a.s, audit.TargetServiceAccount, id))

	onSource := a.history(t, audit.TargetSource, srcID)
	tail := onSource[len(onSource)-2:]
	assert.Equal(t, []string{"source.role.revoke", "source.override.delete"}, actions(tail))
	for _, r := range tail {
		assert.Equal(t, reason, *r.Reason)
		assert.Equal(t, slug, *r.SubjectName)
	}
	assert.Equal(t, true, changesAt(t, tail[1], "bypass_shared", "old"))

	inGroup := a.history(t, audit.TargetGroup, grpID)
	assert.Equal(t, "group.member.remove", inGroup[len(inGroup)-1].Action)
	assert.Equal(t, reason, *inGroup[len(inGroup)-1].Reason)

	mine := a.list(t, store.AuditListParams{Where: "action = 'user.token.update' AND reason = '" + reason + "'"})
	require.Len(t, mine, 1, "the token scoped to the account is in its owner's history")
	assert.Equal(t, a.admin.ID, *mine[0].TargetID)
}

func TestAuditAccess_UsersAndTokens(t *testing.T) {
	a := newAccessE2E(t)
	name := testutil.UniqueUsername(t)
	_, err := a.users.CreateUser(a.ctx, &telescopev1.CreateUserRequest{User: &telescopev1.User{Username: name, FirstName: "Dana"}})
	require.NoError(t, err)
	u, err := a.s.GetUserByUsername(context.Background(), name)
	require.NoError(t, err)

	for _, active := range []bool{false, false, true} {
		_, err = a.users.SetUserActive(a.ctx, &telescopev1.SetUserActiveRequest{Username: name, Active: active})
		require.NoError(t, err)
	}
	issueToken(t, a.s, u.ID, store.APITokenModeFull, nil)
	_, err = a.users.RegenerateInvite(a.ctx, &telescopev1.RegenerateInviteRequest{Username: name})
	require.NoError(t, err)

	rows := a.history(t, audit.TargetUser, u.ID)
	require.Equal(t, []string{"user.create", "user.deactivate", "user.activate", "user.invite.regenerate", "user.token.revoke"}, actions(rows),
		"deactivating an inactive user records nothing")
	assert.Equal(t, "Dana", changesAt(t, rows[0], "first_name", "new"))
	assert.Equal(t, "invite regenerated", *rows[4].Reason)
	assert.Equal(t, rows[3].RequestID, rows[4].RequestID, "a side effect shares the request id of its cause")
	for _, r := range rows {
		assert.NotContains(t, strings.ToLower(string(r.Changes)+string(r.Details)), "hash")
	}

	tok, err := a.tokens.CreateToken(a.ctx, &telescopev1.CreateTokenRequest{Token: &telescopev1.Token{Name: "ci", Mode: telescopev1.TokenMode_TOKEN_MODE_FULL}})
	require.NoError(t, err)
	_, err = a.tokens.DeleteToken(a.ctx, &telescopev1.DeleteTokenRequest{Slug: tok.GetSlug()})
	require.NoError(t, err)
	mine := a.list(t, store.AuditListParams{
		Target: &store.AuditTarget{Kind: audit.TargetUser, ID: a.admin.ID},
		Where:  "action IN ('user.token.create', 'user.token.revoke')",
	})
	require.Equal(t, []string{"user.token.create", "user.token.revoke"}, actions(mine))
	assert.Equal(t, "full", changesAt(t, mine[0], "mode", "new"))
	assert.Equal(t, "ci", changesAt(t, mine[1], "name", "old"))
	assert.NotContains(t, string(mine[0].Changes), tok.GetSecret())
}
