package integration

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/auth"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

func TestStore_CreateUser_HappyPath(t *testing.T) {
	s := requireStore(t)
	username := testutil.UniqueUsername(t)

	hash, err := auth.Hash("p@ssword12")
	require.NoError(t, err)

	got, err := s.CreateUser(context.Background(), store.CreateUserParams{
		Username:     username,
		FirstName:    "Alice",
		LastName:     "Anderson",
		Provider:     store.ProviderLocal,
		PasswordHash: &hash,
		IsActive:     true,
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = s.DeleteUser(context.Background(), got.ID)
	})

	assert.NotZero(t, got.ID)
	assert.Equal(t, username, got.Username)
	assert.Equal(t, "Alice", got.FirstName)
	assert.Equal(t, "Anderson", got.LastName)
	assert.Equal(t, store.ProviderLocal, got.ProviderName())
	assert.Nil(t, got.ProviderUserID)
	assert.NotNil(t, got.PasswordHash)
	assert.True(t, got.IsActive)
	assert.WithinDuration(t, time.Now().UTC(), got.CreatedAt, 5*time.Second)
}

func TestStore_CreateUser_LocalWithoutHash_RejectedByCheck(t *testing.T) {
	s := requireStore(t)
	_, err := s.CreateUser(context.Background(), store.CreateUserParams{
		Username:     testutil.UniqueUsername(t),
		Provider:     store.ProviderLocal,
		PasswordHash: nil,
		IsActive:     true,
	})
	require.Error(t, err, "CHECK constraint must reject local user without password hash")
}

func TestStore_CreateUser_ExternalWithoutProviderID_RejectedByCheck(t *testing.T) {
	s := requireStore(t)
	_, err := s.CreateUser(context.Background(), store.CreateUserParams{
		Username:       testutil.UniqueUsername(t),
		Provider:       "github",
		ProviderUserID: nil,
		IsActive:       true,
	})
	require.Error(t, err, "CHECK constraint must reject external user without provider_user_id")
}

func TestStore_GetUserByUsername_ExactMatch(t *testing.T) {
	s := requireStore(t)
	username := strings.ToLower(testutil.UniqueUsername(t))
	user := testutil.CreateLocalUser(t, s, username, "p@ssword12")

	got, err := s.GetUserByUsername(context.Background(), username)
	require.NoError(t, err)
	assert.Equal(t, user.ID, got.ID)

	_, err = s.GetUserByUsername(context.Background(), strings.ToUpper(username))
	assert.True(t, errors.Is(err, store.ErrNotFound),
		"case-sensitive UNIQUE: ToUpper(username) must NOT match")
}

func TestStore_DuplicateUsername_RejectedByUnique(t *testing.T) {
	s := requireStore(t)
	hash, err := auth.Hash("p@ssword12")
	require.NoError(t, err)

	username := testutil.UniqueUsername(t)
	first, err := s.CreateUser(context.Background(), store.CreateUserParams{
		Username:     username,
		Provider:     store.ProviderLocal,
		PasswordHash: &hash,
		IsActive:     true,
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = s.DeleteUser(context.Background(), first.ID)
	})

	_, err = s.CreateUser(context.Background(), store.CreateUserParams{
		Username:     username,
		Provider:     store.ProviderLocal,
		PasswordHash: &hash,
		IsActive:     true,
	})
	require.Error(t, err)
	assert.True(t, errors.Is(err, store.ErrUsernameTaken),
		"duplicate username should surface as store.ErrUsernameTaken (got %v)", err)
}

func TestStore_GetUserByID_NotFound(t *testing.T) {
	s := requireStore(t)
	_, err := s.GetUserByID(context.Background(), -1)
	require.Error(t, err)
	assert.True(t, errors.Is(err, store.ErrNotFound))
}

func TestStore_CountUsers(t *testing.T) {
	s := requireStore(t)
	before, err := s.CountUsers(context.Background())
	require.NoError(t, err)

	testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")

	after, err := s.CountUsers(context.Background())
	require.NoError(t, err)
	assert.Equal(t, before+1, after)
}

func TestStore_UpdateUserLastLogin(t *testing.T) {
	s := requireStore(t)
	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	assert.Nil(t, user.LastLoginAt, "fresh user has no last_login_at")

	when := time.Now().UTC().Truncate(time.Microsecond)
	require.NoError(t, s.UpdateUserLastLogin(context.Background(), user.ID, when))

	got, err := s.GetUserByID(context.Background(), user.ID)
	require.NoError(t, err)
	require.NotNil(t, got.LastLoginAt)
	assert.WithinDuration(t, when, *got.LastLoginAt, time.Second)
}
