package integration

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/auth"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

func createPendingInviteUser(t *testing.T, s store.Store) (store.User, string) {
	t.Helper()
	ctx := context.Background()

	code, expiresAt, err := auth.NewInviteCode()
	require.NoError(t, err)
	hash := auth.HashInviteCode(code)

	u, err := s.CreateUser(ctx, store.CreateUserParams{
		Username:        testutil.UniqueUsername(t),
		FirstName:       "Invited User",
		Provider:        store.ProviderLocal,
		IsActive:        true,
		InviteCodeHash:  &hash,
		InviteExpiresAt: &expiresAt,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.DeleteUser(ctx, u.ID) })
	return u, code
}

func TestCreateUser_PendingInvite_HappyPath(t *testing.T) {
	s := requireStore(t)
	u, code := createPendingInviteUser(t, s)

	assert.Nil(t, u.PasswordHash, "a pending-invite user must not have a password yet")
	require.NotNil(t, u.InviteCodeHash)
	require.NotNil(t, u.InviteExpiresAt)
	assert.True(t, u.InviteExpiresAt.After(time.Now().UTC()))

	assert.True(t, auth.VerifyInviteCode(*u.InviteCodeHash, *u.InviteExpiresAt, code))
	assert.False(t, auth.VerifyInviteCode(*u.InviteCodeHash, *u.InviteExpiresAt, "wrong-code"))
}

func TestUsersProviderShape_RejectsHalfCreatedLocalUser(t *testing.T) {
	testutil.SkipIfNoStore(t)
	_ = requireStore(t)

	db, err := sql.Open("pgx", testDSN(t))
	require.NoError(t, err)
	defer db.Close()

	_, err = db.Exec(`
		INSERT INTO users (username, provider, is_active)
		VALUES ($1, 'local', true)`,
		testutil.UniqueUsername(t))
	require.Error(t, err, "a local user with neither password_hash nor a pending invite must violate users_provider_shape")
	assert.Contains(t, err.Error(), "users_provider_shape")
}

func TestRedeemUserInvite_HappyPath(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()
	u, code := createPendingInviteUser(t, s)

	reloaded, err := s.GetUserByUsername(ctx, u.Username)
	require.NoError(t, err)
	require.True(t, auth.VerifyInviteCode(*reloaded.InviteCodeHash, *reloaded.InviteExpiresAt, code))

	newHash, err := auth.Hash("brandnewpassword1")
	require.NoError(t, err)
	require.NoError(t, s.RedeemUserInvite(ctx, u.ID, *reloaded.InviteCodeHash, newHash))

	reloaded, err = s.GetUserByUsername(ctx, u.Username)
	require.NoError(t, err)
	require.NotNil(t, reloaded.PasswordHash)
	assert.Nil(t, reloaded.InviteCodeHash, "invite_code_hash must be cleared on redemption")
	assert.Nil(t, reloaded.InviteExpiresAt, "invite_expires_at must be cleared on redemption")

	ok, err := auth.Verify(*reloaded.PasswordHash, "brandnewpassword1")
	require.NoError(t, err)
	assert.True(t, ok)
}

func TestRedeemUserInvite_UnknownID(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()

	hash, err := auth.Hash("whatever12")
	require.NoError(t, err)

	err = s.RedeemUserInvite(ctx, 9_999_999, auth.HashInviteCode("no-such-code"), hash)
	assert.ErrorIs(t, err, store.ErrNotFound)
}

func TestRedeemUserInvite_AlreadyRedeemed_Rejected(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()
	u, _ := createPendingInviteUser(t, s)

	firstHash, err := auth.Hash("firstpassword1")
	require.NoError(t, err)
	require.NoError(t, s.RedeemUserInvite(ctx, u.ID, *u.InviteCodeHash, firstHash))

	secondHash, err := auth.Hash("secondpassword2")
	require.NoError(t, err)
	err = s.RedeemUserInvite(ctx, u.ID, *u.InviteCodeHash, secondHash)
	assert.ErrorIs(t, err, store.ErrNotFound, "redeeming an already-redeemed invite must not succeed")

	reloaded, err := s.GetUserByUsername(ctx, u.Username)
	require.NoError(t, err)
	ok, err := auth.Verify(*reloaded.PasswordHash, "firstpassword1")
	require.NoError(t, err)
	assert.True(t, ok, "the first redemption's password must survive a rejected second attempt")
}

func TestSetUserInvite_ClearsExistingPasswordAndIssuesFreshCode(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()

	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "originalpassword1")

	code, expiresAt, err := auth.NewInviteCode()
	require.NoError(t, err)
	hash := auth.HashInviteCode(code)
	require.NoError(t, s.SetUserInvite(ctx, user.ID, hash, expiresAt))

	reloaded, err := s.GetUserByUsername(ctx, user.Username)
	require.NoError(t, err)
	assert.Nil(t, reloaded.PasswordHash, "the old password must be cleared")
	require.NotNil(t, reloaded.InviteCodeHash)
	require.NotNil(t, reloaded.InviteExpiresAt)
	assert.True(t, auth.VerifyInviteCode(*reloaded.InviteCodeHash, *reloaded.InviteExpiresAt, code))

	newHash, err := auth.Hash("brandnewpassword2")
	require.NoError(t, err)
	require.NoError(t, s.RedeemUserInvite(ctx, user.ID, hash, newHash))
}

func TestRedeemUserInvite_RegeneratedCode_OldCodeRejected(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()
	u, _ := createPendingInviteUser(t, s)
	oldHash := *u.InviteCodeHash

	code, expiresAt, err := auth.NewInviteCode()
	require.NoError(t, err)
	freshHash := auth.HashInviteCode(code)
	require.NoError(t, s.SetUserInvite(ctx, u.ID, freshHash, expiresAt))

	pw, err := auth.Hash("stalecodepassword1")
	require.NoError(t, err)
	err = s.RedeemUserInvite(ctx, u.ID, oldHash, pw)
	assert.ErrorIs(t, err, store.ErrNotFound, "a code regenerated away must not redeem")

	reloaded, err := s.GetUserByUsername(ctx, u.Username)
	require.NoError(t, err)
	assert.Nil(t, reloaded.PasswordHash)
	require.NotNil(t, reloaded.InviteCodeHash)
	assert.Equal(t, freshHash, *reloaded.InviteCodeHash, "the fresh invite must survive the rejected attempt")

	require.NoError(t, s.RedeemUserInvite(ctx, u.ID, freshHash, pw))
}

func TestRedeemUserInvite_Expired_Rejected(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()
	u, _ := createPendingInviteUser(t, s)

	code, _, err := auth.NewInviteCode()
	require.NoError(t, err)
	hash := auth.HashInviteCode(code)
	require.NoError(t, s.SetUserInvite(ctx, u.ID, hash, time.Now().UTC().Add(-time.Minute)))

	pw, err := auth.Hash("expiredpassword1")
	require.NoError(t, err)
	err = s.RedeemUserInvite(ctx, u.ID, hash, pw)
	assert.ErrorIs(t, err, store.ErrNotFound, "an expired invite must not redeem")
}

func TestSetUserInvite_RevokesSessionsAndAPITokens(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()

	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "originalpassword1")

	now := time.Now().UTC()
	sessionID := "sess-" + testutil.UniqueProviderID(t)
	require.NoError(t, s.CreateSession(ctx, store.CreateSessionParams{
		ID: sessionID, UserID: user.ID, CreatedAt: now, ExpiresAt: now.Add(time.Hour), LastSeenAt: now,
	}))
	tokenHash := "hash-" + testutil.UniqueProviderID(t)
	_, err := s.CreateAPIToken(ctx, store.CreateAPITokenParams{UserID: user.ID, Slug: "tok", Name: "tok", TokenHash: tokenHash, Mode: store.APITokenModeFull})
	require.NoError(t, err)

	code, expiresAt, err := auth.NewInviteCode()
	require.NoError(t, err)
	require.NoError(t, s.SetUserInvite(ctx, user.ID, auth.HashInviteCode(code), expiresAt))

	_, _, err = s.GetSessionWithUser(ctx, sessionID)
	assert.ErrorIs(t, err, store.ErrNotFound, "a credential reset must end the user's existing sessions")

	_, err = s.GetAPITokenAuth(ctx, tokenHash)
	assert.ErrorIs(t, err, store.ErrNotFound, "a credential reset must revoke the user's API tokens")
}

func TestAddUserToGroupWithGlobalRole_CreatesAndIsIdempotent(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()

	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	groupName := testutil.UniqueGroupName(t)
	t.Cleanup(func() {
		if g, err := s.GetGroupBySlug(ctx, groupName); err == nil {
			_ = s.DeleteGroup(ctx, g.ID)
		}
	})

	require.NoError(t, s.AddUserToGroupWithGlobalRole(ctx, user.ID, groupName, rbac.RoleGlobalAdmin))
	require.NoError(t, s.AddUserToGroupWithGlobalRole(ctx, user.ID, groupName, rbac.RoleGlobalAdmin),
		"a second grant must be a no-op, not an error")

	ref, err := s.GetGroupBySlug(ctx, groupName)
	require.NoError(t, err)
	g, err := s.GetGroupWithDetailsByID(ctx, ref.ID)
	require.NoError(t, err)
	assert.Equal(t, []string{rbac.RoleGlobalAdmin}, g.Roles)
	assert.Equal(t, 1, g.UserCount)
	members, _, err := s.ListGroupMembersPage(ctx, store.GroupMemberListParams{GroupID: ref.ID, Window: store.Window{Limit: 10}})
	require.NoError(t, err)
	require.Len(t, members, 1)
	assert.Equal(t, user.ID, members[0].ID)

	perms, err := rbac.GlobalPermissionsFor(ctx, s, model.Principal{ID: user.ID, Username: user.Username})
	require.NoError(t, err)
	assert.Contains(t, perms, rbac.PermGlobalCreateUser)
}

func TestAddUserToGroupWithGlobalRole_UnknownUser(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()
	groupName := testutil.UniqueGroupName(t)
	t.Cleanup(func() {
		if g, err := s.GetGroupBySlug(ctx, groupName); err == nil {
			_ = s.DeleteGroup(ctx, g.ID)
		}
	})

	err := s.AddUserToGroupWithGlobalRole(ctx, 9_999_999, groupName, rbac.RoleGlobalAdmin)
	assert.ErrorIs(t, err, store.ErrNotFound)
}

func TestSetUserActive_UnknownID(t *testing.T) {
	s := requireStore(t)
	err := s.SetUserActive(context.Background(), 9_999_999, false)
	assert.ErrorIs(t, err, store.ErrNotFound)
}

func TestSetUserInvite_UnknownID(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()

	code, expiresAt, err := auth.NewInviteCode()
	require.NoError(t, err)
	hash := auth.HashInviteCode(code)

	err = s.SetUserInvite(ctx, 9_999_999, hash, expiresAt)
	assert.ErrorIs(t, err, store.ErrNotFound)
}

func TestSetUserInvite_NonLocalUserRejected(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()

	providerID := testutil.UniqueProviderID(t)
	gh, err := s.CreateUser(ctx, store.CreateUserParams{
		Username:       testutil.UniqueUsername(t),
		Provider:       "github",
		ProviderUserID: &providerID,
		IsActive:       true,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.DeleteUser(ctx, gh.ID) })

	code, expiresAt, err := auth.NewInviteCode()
	require.NoError(t, err)
	hash := auth.HashInviteCode(code)

	err = s.SetUserInvite(ctx, gh.ID, hash, expiresAt)
	assert.ErrorIs(t, err, store.ErrNotFound, "SetUserInvite is scoped to provider = 'local'")
}
