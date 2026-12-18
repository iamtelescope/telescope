package integration

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/domain/serviceaccounts"
	"github.com/iamtelescope/telescope/internal/domain/users"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

const cliReason = "telescope service-account token"

func TestServiceAccountTokenBySystem_MakesTheAccountOnceAndATokenEachRun(t *testing.T) {
	l := newAuditLog(t)
	ctx := context.Background()
	rec := testutil.AuditRecorder()
	slug := testutil.UniqueSlug(t, "cli")

	first, err := serviceaccounts.TokenBySystem(ctx, l.s, rec, slug, rbac.RoleGlobalAdmin, cliReason)
	require.NoError(t, err)
	sa, err := l.s.GetServiceAccountByUsername(ctx, slug)
	require.NoError(t, err)
	t.Cleanup(func() { _ = l.s.DeleteUser(ctx, sa.ID) })
	assert.Nil(t, sa.CreatedBy)

	second, err := serviceaccounts.TokenBySystem(ctx, l.s, rec, slug, rbac.RoleGlobalAdmin, cliReason)
	require.NoError(t, err)
	require.NotEqual(t, first.Secret, second.Secret)

	for _, secret := range []string{first.Secret, second.Secret} {
		require.True(t, common.IsAPITokenFormat(secret))
		row, err := l.s.GetAPITokenAuth(ctx, common.HashSecret(secret))
		require.NoError(t, err)
		assert.Equal(t, sa.ID, row.User.ID)
		assert.Equal(t, store.APITokenModeFull, row.Token.Mode)
	}

	perms, err := rbac.GlobalPermissionsFor(ctx, l.s, model.Principal{ID: sa.ID, Username: sa.Username, Kind: store.UserKindServiceAccount})
	require.NoError(t, err)
	assert.Contains(t, perms, rbac.PermGrantGlobalRole)

	var mine []store.AuditEvent
	for _, r := range l.list(t, store.AuditListParams{}) {
		about := r.TargetSlug == slug || (r.SubjectName != nil && *r.SubjectName == slug)
		if r.Reason != nil && *r.Reason == cliReason && about {
			mine = append(mine, r)
		}
	}
	require.Equal(t, []string{"service_account.create", "global.role.grant", "service_account.token.create", "service_account.token.create"}, actions(mine))
	for _, r := range mine {
		assert.Equal(t, audit.ActorSystem, r.ActorKind)
	}
}

func TestServiceAccountTokenBySystem_Refuses(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()
	rec := testutil.AuditRecorder()

	_, err := serviceaccounts.TokenBySystem(ctx, s, rec, testutil.UniqueSlug(t, "cli"), "no-such-role", cliReason)
	require.ErrorContains(t, err, "unknown global role")

	_, err = serviceaccounts.TokenBySystem(ctx, s, rec, "Not A Slug", rbac.RoleGlobalAdmin, cliReason)
	require.Error(t, err)

	name := testutil.UniqueSlug(t, "person")
	hash := testutil.PasswordHash(t, "p@ssword12")
	u, err := users.CreateBySystem(ctx, s, rec, store.CreateUserParams{
		Username: name, Provider: store.ProviderLocal, IsActive: true, PasswordHash: &hash,
	}, false, "telescope user create")
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.DeleteUser(ctx, u.ID) })
	_, err = serviceaccounts.TokenBySystem(ctx, s, rec, name, rbac.RoleGlobalAdmin, cliReason)
	require.ErrorIs(t, err, serviceaccounts.ErrSlugTaken)
}
