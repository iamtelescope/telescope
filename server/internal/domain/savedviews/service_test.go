package savedviews

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
)

type fakeStore struct {
	Store
	taken int
	slugs []string
}

func (f *fakeStore) ListUserGroupIDs(context.Context, int64) ([]int64, error) { return nil, nil }

func (f *fakeStore) ListGlobalRoleBindingsForSubject(_ context.Context, userID int64, _ []int64) ([]store.GlobalRoleBinding, error) {
	return []store.GlobalRoleBinding{{ID: 1, UserID: &userID, Role: rbac.RoleGlobalAdmin}}, nil
}

func (f *fakeStore) ListRolesOfKind(context.Context, string) ([]store.Role, error) {
	return nil, nil
}

func (f *fakeStore) ListSourceRoleBindingsBySource(context.Context, int64) ([]store.SourceRoleBinding, error) {
	return nil, nil
}

func (f *fakeStore) GetSourceBySlug(context.Context, string) (store.Source, error) {
	return store.Source{ID: 1, Kind: "clickhouse", Slug: "logs"}, nil
}

func (f *fakeStore) GetUserByID(_ context.Context, id int64) (store.User, error) {
	return store.User{ID: id, Username: "alice"}, nil
}

func (f *fakeStore) CreateSavedViewWithinLimit(_ context.Context, in store.CreateSavedViewParams, _ int) (store.SavedView, error) {
	f.slugs = append(f.slugs, in.Slug)
	if len(f.slugs) <= f.taken {
		return store.SavedView{}, store.ErrSavedViewSlugTaken
	}
	return store.SavedView{ID: 9, Slug: in.Slug, Name: in.Name, SourceID: in.SourceID, UserID: in.UserID, Scope: in.Scope}, nil
}

type fakeTx struct {
	store.Store
	f *fakeStore
}

func (f *fakeStore) WithTx(_ context.Context, fn func(tx store.Store) error) error {
	return fn(fakeTx{f: f})
}

func (t fakeTx) CreateSavedViewWithinLimit(ctx context.Context, in store.CreateSavedViewParams, max int) (store.SavedView, error) {
	return t.f.CreateSavedViewWithinLimit(ctx, in, max)
}

func (t fakeTx) GetUserByID(_ context.Context, id int64) (store.User, error) {
	return store.User{ID: id, Username: "alice"}, nil
}

func (t fakeTx) InsertAuditEvent(_ context.Context, e store.AuditEvent) (store.AuditEvent, error) {
	return e, nil
}

func (t fakeTx) AfterCommit(fn func()) { fn() }

func createInput() CreateInput {
	return CreateInput{Scope: ScopePersonal, Name: "Errors", Data: Data{Query: "level=ERROR"}}
}

func TestCreate_RetriesATakenSlug(t *testing.T) {
	st := &fakeStore{taken: 1}
	svc := NewService(st, Options{Audit: audit.NewRecorder(audit.Privacy{}, false, nil)})

	view, fieldErrs, err := svc.Create(context.Background(), model.Principal{ID: 7}, "logs", createInput())
	require.NoError(t, err)
	require.Empty(t, fieldErrs)
	require.Len(t, st.slugs, 2, "one collision, one retry")
	assert.NotEqual(t, st.slugs[0], st.slugs[1], "the retry draws a new tail")
	assert.Equal(t, st.slugs[1], view.Slug)
}

func TestCreate_GivesUpAfterTheAttempts(t *testing.T) {
	st := &fakeStore{taken: slugAttempts}
	svc := NewService(st, Options{Audit: audit.NewRecorder(audit.Privacy{}, false, nil)})

	_, _, err := svc.Create(context.Background(), model.Principal{ID: 7}, "logs", createInput())
	assert.ErrorIs(t, err, store.ErrSavedViewSlugTaken)
	assert.Len(t, st.slugs, slugAttempts)
}
