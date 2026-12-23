package grpcapi

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	tokensdomain "github.com/iamtelescope/telescope/internal/domain/apitokens"
	"github.com/iamtelescope/telescope/internal/domain/listing"
	rbacdomain "github.com/iamtelescope/telescope/internal/domain/rbac"
	"github.com/iamtelescope/telescope/internal/domain/rolebinding"
	sadomain "github.com/iamtelescope/telescope/internal/domain/serviceaccounts"
	usersdomain "github.com/iamtelescope/telescope/internal/domain/users"
	"github.com/iamtelescope/telescope/internal/rbac"
)

func TestRBACErrorTables(t *testing.T) {
	cases := []struct {
		name   string
		table  errorTable
		err    error
		code   codes.Code
		reason string
	}{
		{"rbac forbidden", rbacErrors, rbacdomain.ErrForbidden, codes.PermissionDenied, ""},
		{"role not found", rbacErrors, rbacdomain.ErrRoleNotFound, codes.NotFound, ""},
		{"group not found", rbacErrors, rbacdomain.ErrGroupNotFound, codes.NotFound, ""},
		{"user not found", rbacErrors, rbacdomain.ErrUserNotFound, codes.NotFound, ""},
		{"group slug taken", rbacErrors, rbacdomain.ErrGroupSlugTaken, codes.AlreadyExists, "ALREADY_EXISTS"},
		{"group cycle", rbacErrors, &rbacdomain.CycleError{Message: "a acts as b"}, codes.FailedPrecondition, "ROLE_CYCLE"},
		{"users forbidden", userErrors, usersdomain.ErrForbidden, codes.PermissionDenied, ""},
		{"users not found", userErrors, usersdomain.ErrNotFound, codes.NotFound, ""},
		{"username taken", userErrors, usersdomain.ErrUsernameTaken, codes.AlreadyExists, "ALREADY_EXISTS"},
		{"self", userErrors, usersdomain.ErrCannotActOnSelf, codes.FailedPrecondition, "CANNOT_ACT_ON_SELF"},
		{"not local", userErrors, usersdomain.ErrNotLocalUser, codes.FailedPrecondition, "NOT_LOCAL_USER"},
		{"users: rbac read", userErrors, rbacdomain.ErrUserNotFound, codes.NotFound, ""},
		{"account hidden", serviceAccountErrors, sadomain.ErrNotFound, codes.NotFound, ""},
		{"account forbidden", serviceAccountErrors, sadomain.ErrForbidden, codes.PermissionDenied, ""},
		{"account cycle", serviceAccountErrors, &sadomain.CycleError{Message: "a acts as b"}, codes.FailedPrecondition, "ROLE_CYCLE"},
		{"listing", rbacErrors, listing.Invalid("q", "too long"), codes.InvalidArgument, ""},
		{"own tokens forbidden", tokenErrors, tokensdomain.ErrForbidden, codes.PermissionDenied, ""},
		{"token slug taken", tokenErrors, tokensdomain.ErrSlugTaken, codes.AlreadyExists, "ALREADY_EXISTS"},
		{"token not found", tokenErrors, tokensdomain.ErrNotFound, codes.NotFound, ""},
		{"account slug taken", serviceAccountServiceErrors, sadomain.ErrSlugTaken, codes.AlreadyExists, "ALREADY_EXISTS"},
		{"account disabled", serviceAccountServiceErrors, sadomain.ErrDisabled, codes.FailedPrecondition, "ACCOUNT_DISABLED"},
		{"account: hidden", serviceAccountServiceErrors, sadomain.ErrNotFound, codes.NotFound, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := c.table.status(context.Background(), discard, c.err)
			assert.Equal(t, c.code, status.Code(err))
			info := reasonOf(t, err)
			if c.reason == "" {
				assert.Nil(t, info)
				return
			}
			require.NotNil(t, info)
			assert.Equal(t, c.reason, info.GetReason())
		})
	}
}

func TestSubjectAndRoleKinds_RoundTrip(t *testing.T) {
	for k, name := range subjectKindNames {
		assert.Equal(t, k, subjectKindToProto(name))
	}
	assert.Len(t, subjectKindNames, len(telescopev1.SubjectKind_name)-1, "every subject kind but UNSPECIFIED has a name")
	for k, name := range roleKindNames {
		assert.Equal(t, k, roleKindToProto(name))
	}
	assert.ElementsMatch(t, rbac.RoleKinds(), func() []string {
		out := []string{}
		for _, n := range roleKindNames {
			out = append(out, n)
		}
		return out
	}())
}

func TestBindingToProto(t *testing.T) {
	at := time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC)
	pb := bindingToProto(rolebinding.Binding{Subject: rolebinding.Subject{Kind: "group", Name: "sre"}, Role: "viewer", CreatedAt: at})
	assert.Equal(t, telescopev1.SubjectKind_SUBJECT_KIND_GROUP, pb.GetSubject().GetKind())
	assert.Equal(t, "sre", pb.GetSubject().GetName())
	assert.Equal(t, "viewer", pb.GetRole())
	assert.Equal(t, at, pb.GetCreateTime().AsTime())
}

func TestToProtoUser_InviteCodeOnlyWhenGiven(t *testing.T) {
	exp := time.Date(2026, 11, 25, 0, 0, 0, 0, time.UTC)
	pending := rbacdomain.UserAccess{Username: "carol", Provider: "local", Pending: true, InviteExpiresAt: &exp}

	shown := toProtoUser(pending, "the-code")
	require.NotNil(t, shown.GetInvite())
	assert.Equal(t, "the-code", shown.GetInvite().GetCode())
	assert.Equal(t, exp, shown.GetInvite().GetExpireTime().AsTime())

	read := toProtoUser(pending, "")
	require.NotNil(t, read.GetInvite())
	assert.Empty(t, read.GetInvite().GetCode())

	done := toProtoUser(rbacdomain.UserAccess{Username: "dave", Provider: "local"}, "")
	assert.Nil(t, done.GetInvite(), "no pending invite, no invite block")
}

func TestToProtoGroupAndRole(t *testing.T) {
	g := toProtoGroup(rbacdomain.Group{Slug: "sre", UID: "u", Name: "SRE", UserCount: 3})
	assert.Equal(t, "sre", g.GetSlug())
	assert.Equal(t, int32(3), g.GetMemberCount())

	r := toProtoRole(rbacdomain.Role{
		Kind: rbac.RoleKindSource, Slug: rbac.RoleSourceOwner, Name: "Owner", Description: "all of it", Builtin: true, Permissions: []string{"read"},
	})
	assert.Equal(t, telescopev1.ResourceKind_RESOURCE_KIND_SOURCE, r.GetKind())
	assert.Equal(t, "tlsc-owner", r.GetSlug())
	assert.Equal(t, "Owner", r.GetName())
	assert.Equal(t, "all of it", r.GetDescription())
	assert.True(t, r.GetBuiltin())
	assert.Equal(t, []string{"read"}, r.GetPermissions())
}

func TestCheckSubject(t *testing.T) {
	assert.Empty(t, checkSubject(&telescopev1.Subject{Kind: telescopev1.SubjectKind_SUBJECT_KIND_USER, Name: "bob"}, "subject"))
	errs := checkSubject(&telescopev1.Subject{}, "subject")
	assert.Contains(t, errs, "subject.kind")
	assert.Contains(t, errs, "subject.name")
	errs = checkSubject(&telescopev1.Subject{Kind: telescopev1.SubjectKind_SUBJECT_KIND_GROUP, Name: "sre"}, "member", memberKinds...)
	assert.Contains(t, errs, "member.kind")
}

func TestPageOf(t *testing.T) {
	items := []int{1, 2, 3, 4, 5}
	assert.Equal(t, []int{3, 4}, pageOf(items, listing.Page{Limit: 2, Offset: 2}))
	assert.Equal(t, []int{5}, pageOf(items, listing.Page{Limit: 2, Offset: 4}))
	assert.Empty(t, pageOf(items, listing.Page{Limit: 2, Offset: 5}))
}

func TestTokenConversion(t *testing.T) {
	exp := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	in := tokenInput(&telescopev1.Token{
		Slug: "ci", Name: "CI", Mode: telescopev1.TokenMode_TOKEN_MODE_SCOPED, ExpireTime: timestamppb.New(exp),
		Scopes: []*telescopev1.TokenScope{
			{Kind: telescopev1.ResourceKind_RESOURCE_KIND_SOURCE, Name: "nginx", Permissions: []string{"read"}},
			{Kind: telescopev1.ResourceKind_RESOURCE_KIND_CONNECTION, Permissions: []string{"read"}},
		},
	})
	assert.Equal(t, tokensdomain.ModeScoped, in.Mode)
	require.NotNil(t, in.ExpiresAt)
	assert.Equal(t, exp, *in.ExpiresAt)
	assert.Equal(t, []tokensdomain.ScopeInput{
		{Kind: rbac.RoleKindSource, Object: "nginx", Permissions: []string{"read"}},
		{Kind: rbac.RoleKindConnection, Permissions: []string{"read"}},
	}, in.Scopes)

	unset := tokenInput(&telescopev1.Token{Name: "x"})
	assert.NotEqual(t, tokensdomain.ModeFull, unset.Mode, "an unset mode is never read as full")

	pb := toProtoToken(tokensdomain.Token{
		Slug: "ci", Mode: tokensdomain.ModeScoped, Secret: "tlsc_x",
		Scopes: []tokensdomain.Scope{{Kind: rbac.RoleKindSource, Object: &tokensdomain.ObjectRef{Slug: "nginx"}, Permissions: []string{"read"}}},
	})
	assert.Equal(t, telescopev1.TokenMode_TOKEN_MODE_SCOPED, pb.GetMode())
	assert.Equal(t, "tlsc_x", pb.GetSecret())
	require.Len(t, pb.GetScopes(), 1)
	assert.Equal(t, "nginx", pb.GetScopes()[0].GetName())
	assert.Equal(t, telescopev1.ResourceKind_RESOURCE_KIND_SOURCE, pb.GetScopes()[0].GetKind())
}
