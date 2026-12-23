package users_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/auth"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/domain/users"
	"github.com/iamtelescope/telescope/internal/store"
)

type fakeStore struct {
	audited []string
	byID    map[int64]store.User
	err     error

	created        store.CreateUserParams
	createErr      error
	usernamesTaken map[string]bool

	setActiveCalled bool
	setActiveID     int64
	setActiveValue  bool
	setActiveErr    error

	setInviteCalled    bool
	setInviteID        int64
	setInviteHash      string
	setInviteExpiresAt time.Time
	setInviteErr       error
}

func (f *fakeStore) GetAPITokenAuthByID(context.Context, int64) (store.APITokenAuth, error) {
	return store.APITokenAuth{}, store.ErrNotFound
}

func (f *fakeStore) GetUserByID(_ context.Context, id int64) (store.User, error) {
	if f.err != nil {
		return store.User{}, f.err
	}
	u, ok := f.byID[id]
	if !ok {
		return store.User{}, store.ErrNotFound
	}
	return u, nil
}

func (f *fakeStore) GetUserWithGroupsByID(_ context.Context, id int64) (store.UserWithGroups, error) {
	if u, ok := f.byID[id]; ok {
		return store.UserWithGroups{User: u}, nil
	}
	return store.UserWithGroups{User: store.User{ID: id}}, nil
}

const managerID int64 = 1

var defaultUsers = map[string]int64{"manager": managerID, "target": 2}

func (f *fakeStore) GetUserByUsername(_ context.Context, username string) (store.User, error) {
	if f.err != nil {
		return store.User{}, f.err
	}
	for _, u := range f.byID {
		if u.Username == username {
			return u, nil
		}
	}
	if id, ok := defaultUsers[username]; ok {
		return store.User{ID: id, Username: username}, nil
	}
	return store.User{}, store.ErrNotFound
}

func (f *fakeStore) ListGlobalRoleBindingsForSubject(_ context.Context, userID int64, _ []int64) ([]store.GlobalRoleBinding, error) {
	if userID != managerID {
		return nil, nil
	}
	uid := managerID
	return []store.GlobalRoleBinding{{ID: 1, UserID: &uid, Role: "tlsc-admin"}}, nil
}

func (f *fakeStore) ListRolesOfKind(context.Context, string) ([]store.Role, error) {
	return nil, nil
}

func (f *fakeStore) ListUserGroupIDs(context.Context, int64) ([]int64, error) {
	return nil, nil
}

func (f *fakeStore) ListBindingsHeldBy(context.Context, *int64, *int64) ([]store.HeldBinding, error) {
	return nil, nil
}

func (f *fakeStore) CreateUser(_ context.Context, in store.CreateUserParams) (store.User, error) {
	if f.usernamesTaken[in.Username] {
		return store.User{}, store.ErrUsernameTaken
	}
	if f.createErr != nil {
		return store.User{}, f.createErr
	}
	f.created = in
	return store.User{
		ID:              1,
		Username:        in.Username,
		FirstName:       in.FirstName,
		LastName:        in.LastName,
		Provider:        &in.Provider,
		IsActive:        in.IsActive,
		PasswordHash:    in.PasswordHash,
		InviteCodeHash:  in.InviteCodeHash,
		InviteExpiresAt: in.InviteExpiresAt,
	}, nil
}

func (f *fakeStore) SetUserActive(_ context.Context, id int64, isActive bool) error {
	f.setActiveCalled = true
	f.setActiveID = id
	f.setActiveValue = isActive
	return f.setActiveErr
}

func (f *fakeStore) SetUserInvite(_ context.Context, id int64, hash string, expiresAt time.Time) error {
	f.setInviteCalled = true
	f.setInviteID = id
	f.setInviteHash = hash
	f.setInviteExpiresAt = expiresAt
	return f.setInviteErr
}

func TestService_GetByID_ReturnsModelWithoutCredentials(t *testing.T) {
	hash := "argon2id$secret-must-not-leak"
	provider := store.ProviderLocal
	fake := &fakeStore{
		byID: map[int64]store.User{
			42: {
				ID:           42,
				Username:     "alice",
				Provider:     &provider,
				PasswordHash: &hash,
				IsActive:     true,
			},
		},
	}
	svc := users.NewService(fake, audit.NewRecorder(audit.Privacy{}, false, nil))

	got, err := svc.GetByID(context.Background(), 42)
	require.NoError(t, err)
	assert.Equal(t, int64(42), got.ID)
	assert.Equal(t, "alice", got.Username)
	assert.Equal(t, store.ProviderLocal, got.Provider)
	assert.True(t, got.IsActive)
}

func TestService_GetByID_PropagatesNotFound(t *testing.T) {
	svc := users.NewService(&fakeStore{byID: map[int64]store.User{}}, audit.NewRecorder(audit.Privacy{}, false, nil))
	_, err := svc.GetByID(context.Background(), 999)
	assert.ErrorIs(t, err, store.ErrNotFound,
		"store-level sentinel passes through the domain unchanged")
}

func TestService_GetByID_PropagatesInfrastructureError(t *testing.T) {
	boom := errors.New("db is down")
	svc := users.NewService(&fakeStore{err: boom}, audit.NewRecorder(audit.Privacy{}, false, nil))
	_, err := svc.GetByID(context.Background(), 1)
	assert.ErrorIs(t, err, boom,
		"non-sentinel errors propagate so handlers can log and 500")
}

func TestCreateInvited_NonAdminCallerForbidden(t *testing.T) {
	fake := &fakeStore{}
	svc := users.NewService(fake, audit.NewRecorder(audit.Privacy{}, false, nil))

	caller := model.Principal{ID: 99}
	_, fieldErrs, err := svc.CreateInvited(context.Background(), caller, users.CreateInvitedInput{Username: "bob"})

	assert.ErrorIs(t, err, users.ErrForbidden)
	assert.Nil(t, fieldErrs)
	assert.Empty(t, fake.created.Username, "the store must not be touched when the caller is not an admin")
}

func TestCreateInvited_HappyPath(t *testing.T) {
	fake := &fakeStore{usernamesTaken: map[string]bool{}}
	svc := users.NewService(fake, audit.NewRecorder(audit.Privacy{}, false, nil))

	caller := model.Principal{ID: managerID}
	result, fieldErrs, err := svc.CreateInvited(context.Background(), caller, users.CreateInvitedInput{
		Username: "carol", FirstName: "Carol", LastName: "Danvers",
	})

	require.NoError(t, err)
	assert.Empty(t, fieldErrs)
	assert.NotEmpty(t, result.Code, "a raw invite code must be returned to show the admin once")

	assert.Equal(t, "carol", fake.created.Username)
	assert.Equal(t, "Carol", fake.created.FirstName)
	assert.Equal(t, "Danvers", fake.created.LastName)
	assert.Equal(t, store.ProviderLocal, fake.created.Provider)
	require.NotNil(t, fake.created.InviteCodeHash)
	require.NotNil(t, fake.created.InviteExpiresAt)
	assert.Nil(t, fake.created.PasswordHash)

	assert.True(t, auth.VerifyInviteCode(*fake.created.InviteCodeHash, *fake.created.InviteExpiresAt, result.Code))
}

func TestCreateInvited_EmptyUsername(t *testing.T) {
	fake := &fakeStore{}
	svc := users.NewService(fake, audit.NewRecorder(audit.Privacy{}, false, nil))

	caller := model.Principal{ID: managerID}
	_, fieldErrs, err := svc.CreateInvited(context.Background(), caller, users.CreateInvitedInput{Username: "   "})

	require.NoError(t, err)
	assert.Contains(t, fieldErrs, "username")
	assert.Empty(t, fake.created.Username, "the store must not be touched on a validation failure")
}

func TestCreateInvited_UsernameTooLong(t *testing.T) {
	fake := &fakeStore{}
	svc := users.NewService(fake, audit.NewRecorder(audit.Privacy{}, false, nil))

	caller := model.Principal{ID: managerID}
	_, fieldErrs, err := svc.CreateInvited(context.Background(), caller, users.CreateInvitedInput{
		Username: strings.Repeat("x", 65),
	})

	require.NoError(t, err)
	assert.Contains(t, fieldErrs, "username")
}

func TestCreateInvited_UsernameTaken(t *testing.T) {
	fake := &fakeStore{usernamesTaken: map[string]bool{"dave": true}}
	svc := users.NewService(fake, audit.NewRecorder(audit.Privacy{}, false, nil))

	caller := model.Principal{ID: managerID}
	_, fieldErrs, err := svc.CreateInvited(context.Background(), caller, users.CreateInvitedInput{Username: "dave"})

	assert.ErrorIs(t, err, users.ErrUsernameTaken)
	assert.Empty(t, fieldErrs)
}

func TestSetActive_NonAdminCallerForbidden(t *testing.T) {
	fake := &fakeStore{}
	svc := users.NewService(fake, audit.NewRecorder(audit.Privacy{}, false, nil))

	caller := model.Principal{ID: 99}
	_, err := svc.SetActive(context.Background(), caller, "target", false, "")

	assert.ErrorIs(t, err, users.ErrForbidden)
	assert.False(t, fake.setActiveCalled, "the store must not be touched when the caller is not an admin")
}

func TestSetActive_CannotActOnSelf(t *testing.T) {
	fake := &fakeStore{}
	svc := users.NewService(fake, audit.NewRecorder(audit.Privacy{}, false, nil))

	caller := model.Principal{ID: managerID}
	_, err := svc.SetActive(context.Background(), caller, "manager", false, "")

	assert.ErrorIs(t, err, users.ErrCannotActOnSelf)
	assert.False(t, fake.setActiveCalled, "an admin must not be able to lock themselves out through this path")
}

func TestSetActive_HappyPath(t *testing.T) {
	fake := &fakeStore{}
	svc := users.NewService(fake, audit.NewRecorder(audit.Privacy{}, false, nil))

	caller := model.Principal{ID: managerID}
	_, err := svc.SetActive(context.Background(), caller, "target", false, "")

	require.NoError(t, err)
	assert.True(t, fake.setActiveCalled)
	assert.Equal(t, int64(2), fake.setActiveID)
	assert.False(t, fake.setActiveValue)
}

func TestSetActive_PropagatesStoreError(t *testing.T) {
	boom := errors.New("db is down")
	fake := &fakeStore{setActiveErr: boom}
	svc := users.NewService(fake, audit.NewRecorder(audit.Privacy{}, false, nil))

	caller := model.Principal{ID: managerID}
	_, err := svc.SetActive(context.Background(), caller, "target", false, "")

	assert.ErrorIs(t, err, boom)
}

func TestRegenerateInvite_NonAdminCallerForbidden(t *testing.T) {
	fake := &fakeStore{}
	svc := users.NewService(fake, audit.NewRecorder(audit.Privacy{}, false, nil))

	caller := model.Principal{ID: 99}
	_, err := svc.RegenerateInvite(context.Background(), caller, "target", "")

	assert.ErrorIs(t, err, users.ErrForbidden)
	assert.False(t, fake.setInviteCalled)
}

func TestRegenerateInvite_CannotActOnSelf(t *testing.T) {
	fake := &fakeStore{}
	svc := users.NewService(fake, audit.NewRecorder(audit.Privacy{}, false, nil))

	caller := model.Principal{ID: managerID}
	_, err := svc.RegenerateInvite(context.Background(), caller, "manager", "")

	assert.ErrorIs(t, err, users.ErrCannotActOnSelf)
	assert.False(t, fake.setInviteCalled, "an admin must not be able to clear their own password through this path")
}

func TestRegenerateInvite_NonLocalUserRejected(t *testing.T) {
	fake := &fakeStore{byID: map[int64]store.User{
		2: {ID: 2, Username: "bob", Provider: providerPtr("github")},
	}}
	svc := users.NewService(fake, audit.NewRecorder(audit.Privacy{}, false, nil))

	caller := model.Principal{ID: managerID}
	_, err := svc.RegenerateInvite(context.Background(), caller, "bob", "")

	assert.ErrorIs(t, err, users.ErrNotLocalUser)
	assert.False(t, fake.setInviteCalled)
}

func TestRegenerateInvite_TargetNotFound(t *testing.T) {
	fake := &fakeStore{byID: map[int64]store.User{}}
	svc := users.NewService(fake, audit.NewRecorder(audit.Privacy{}, false, nil))

	caller := model.Principal{ID: managerID}
	_, err := svc.RegenerateInvite(context.Background(), caller, "nobody", "")

	assert.ErrorIs(t, err, users.ErrNotFound)
}

func TestRegenerateInvite_HappyPath(t *testing.T) {
	fake := &fakeStore{byID: map[int64]store.User{
		2: {ID: 2, Username: "carol", Provider: providerPtr(store.ProviderLocal)},
	}}
	svc := users.NewService(fake, audit.NewRecorder(audit.Privacy{}, false, nil))

	caller := model.Principal{ID: managerID}
	result, err := svc.RegenerateInvite(context.Background(), caller, "carol", "")

	require.NoError(t, err)
	assert.NotEmpty(t, result.Code, "a raw invite code must be returned to show the admin once")
	assert.True(t, result.ExpiresAt.After(time.Now().UTC()))

	assert.True(t, fake.setInviteCalled)
	assert.Equal(t, int64(2), fake.setInviteID)
	assert.NotEmpty(t, fake.setInviteHash)

	assert.True(t, auth.VerifyInviteCode(fake.setInviteHash, fake.setInviteExpiresAt, result.Code))
}

func TestRegenerateInvite_PropagatesStoreError(t *testing.T) {
	boom := errors.New("db is down")
	fake := &fakeStore{
		byID:         map[int64]store.User{2: {ID: 2, Username: "carol", Provider: providerPtr(store.ProviderLocal)}},
		setInviteErr: boom,
	}
	svc := users.NewService(fake, audit.NewRecorder(audit.Privacy{}, false, nil))

	caller := model.Principal{ID: managerID}
	_, err := svc.RegenerateInvite(context.Background(), caller, "carol", "")

	assert.ErrorIs(t, err, boom)
}

func providerPtr(v string) *string { return &v }

type fakeTx struct {
	store.Store
	f *fakeStore
}

func (f *fakeStore) WithTx(_ context.Context, fn func(tx store.Store) error) error {
	return fn(fakeTx{f: f})
}

func (t fakeTx) ListBindingsHeldBy(context.Context, *int64, *int64) ([]store.HeldBinding, error) {
	return nil, nil
}

func (t fakeTx) ListUserGroupIDs(ctx context.Context, userID int64) ([]int64, error) {
	return t.f.ListUserGroupIDs(ctx, userID)
}

func (t fakeTx) ListGlobalRoleBindingsForSubject(ctx context.Context, userID int64, groupIDs []int64) ([]store.GlobalRoleBinding, error) {
	return t.f.ListGlobalRoleBindingsForSubject(ctx, userID, groupIDs)
}

func (t fakeTx) ListRolesOfKind(context.Context, string) ([]store.Role, error) {
	return nil, nil
}

func (t fakeTx) InsertAuditEvent(_ context.Context, e store.AuditEvent) (store.AuditEvent, error) {
	t.f.audited = append(t.f.audited, e.Action)
	return e, nil
}

func (t fakeTx) InsertAuditDeletion(context.Context, store.AuditTarget) error { return nil }

func (t fakeTx) AfterCommit(fn func()) { fn() }

func (t fakeTx) GetUserByID(_ context.Context, id int64) (store.User, error) {
	return store.User{ID: id, Username: "target", IsActive: true}, nil
}

func (t fakeTx) LockUser(context.Context, int64) error { return nil }

func (t fakeTx) CreateUser(ctx context.Context, in store.CreateUserParams) (store.User, error) {
	return t.f.CreateUser(ctx, in)
}

func (t fakeTx) SetUserActive(ctx context.Context, id int64, active bool) error {
	return t.f.SetUserActive(ctx, id, active)
}

func (t fakeTx) SetUserInvite(ctx context.Context, id int64, hash string, at time.Time) error {
	return t.f.SetUserInvite(ctx, id, hash, at)
}

func (t fakeTx) GetAPITokensForUpdate(context.Context, int64, []string) ([]store.APIToken, error) {
	return nil, nil
}

func (t fakeTx) CountUserSessions(context.Context, int64) (int, error) { return 0, nil }

func (f *fakeStore) SetUserManagedBy(context.Context, int64, string) error {
	return nil
}
