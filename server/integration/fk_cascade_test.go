package integration

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

func TestFKCascade_DeleteUser_CleansDependents(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()

	pw := "x"
	user, err := s.CreateUser(ctx, store.CreateUserParams{
		Username: testutil.UniqueUsername(t), FirstName: "U", Provider: store.ProviderLocal,
		PasswordHash: &pw, IsActive: true,
	})
	require.NoError(t, err)

	connID := testutil.CreateConnection(t, s, "clickhouse", testutil.UniqueUsername(t), "{}")
	srcID := testutil.CreateSource(t, s, "clickhouse", "src-"+testutil.UniqueUsername(t), &connID)

	testutil.GrantSourceRoleToUserFixture(t, s, srcID, user.ID, "tlsc-viewer")
	testutil.GrantConnectionRoleToUserFixture(t, s, connID, user.ID, "tlsc-viewer")
	_, err = s.CreateAPIToken(ctx, store.CreateAPITokenParams{UserID: user.ID, Slug: "tok", Name: "tok", TokenHash: "hash-" + testutil.UniqueProviderID(t), Mode: store.APITokenModeFull})
	require.NoError(t, err)

	uid := user.ID
	sv, err := s.CreateSavedView(ctx, store.CreateSavedViewParams{
		Slug: "v", Name: "V", Description: "", SourceID: srcID, UserID: &uid,
		UpdatedByID: &uid, Scope: "personal", Data: json.RawMessage(`{}`),
	})
	require.NoError(t, err)

	require.NoError(t, s.DeleteUser(ctx, user.ID))

	toks, _, err := s.ListAPITokensPage(ctx, store.APITokenListParams{UserID: user.ID, Window: store.Window{Limit: 200}})
	require.NoError(t, err)
	assert.Empty(t, toks, "api_tokens must cascade-delete with the user")

	for _, b := range mustSourceBindings(t, s, srcID) {
		require.NotNil(t, b.UserID)
		assert.NotEqual(t, user.ID, *b.UserID, "source_role_bindings must cascade")
	}
	for _, b := range mustConnBindings(t, s, connID) {
		require.NotNil(t, b.UserID)
		assert.NotEqual(t, user.ID, *b.UserID, "connection_role_bindings must cascade")
	}

	got, err := s.GetSavedView(ctx, sv.ID)
	require.NoError(t, err, "saved_views row must survive (SET NULL, not delete)")
	assert.Nil(t, got.UserID, "saved_views.user_id must be nulled")
	assert.Nil(t, got.UpdatedByID, "saved_views.updated_by_id must be nulled")
}

func TestFKCascade_DeleteGroup_CleansDependents(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()

	pw := "x"
	user, err := s.CreateUser(ctx, store.CreateUserParams{
		Username: testutil.UniqueUsername(t), FirstName: "U", Provider: store.ProviderLocal,
		PasswordHash: &pw, IsActive: true,
	})
	require.NoError(t, err)

	grpName := testutil.UniqueGroupName(t)
	grp, err := s.CreateGroup(ctx, grpName, grpName)
	require.NoError(t, err)
	require.NoError(t, s.AddUsersToGroup(ctx, grp.ID, []int64{user.ID}))

	connID := testutil.CreateConnection(t, s, "clickhouse", testutil.UniqueUsername(t), "{}")
	srcID := testutil.CreateSource(t, s, "clickhouse", "src-"+testutil.UniqueUsername(t), &connID)

	require.NoError(t, s.GrantSourceRoleToGroup(ctx, srcID, grp.ID, "tlsc-viewer"))
	require.NoError(t, s.GrantConnectionRoleToGroup(ctx, connID, grp.ID, "tlsc-viewer"))
	require.NoError(t, s.GrantGlobalRoleToGroup(ctx, grp.ID, "tlsc-source-manager"))

	require.NoError(t, s.DeleteGroup(ctx, grp.ID))

	_, err = s.GetGroupWithDetailsByID(ctx, grp.ID)
	assert.ErrorIs(t, err, store.ErrNotFound)

	for _, b := range mustSourceBindings(t, s, srcID) {
		if b.GroupID != nil {
			assert.NotEqual(t, grp.ID, *b.GroupID, "source_role_bindings must cascade with the group")
		}
	}
	for _, b := range mustConnBindings(t, s, connID) {
		if b.GroupID != nil {
			assert.NotEqual(t, grp.ID, *b.GroupID, "connection_role_bindings must cascade with the group")
		}
	}
	globals, err := s.ListGlobalRoleBindings(ctx)
	require.NoError(t, err)
	for _, b := range globals {
		if b.GroupID != nil {
			assert.NotEqual(t, grp.ID, *b.GroupID, "global_role_bindings must cascade with the group")
		}
	}
}

func TestRBAC_GrantIdempotent_NoDuplicates(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()

	pw := "x"
	user, err := s.CreateUser(ctx, store.CreateUserParams{
		Username: testutil.UniqueUsername(t), FirstName: "U", Provider: store.ProviderLocal,
		PasswordHash: &pw, IsActive: true,
	})
	require.NoError(t, err)
	grpName := testutil.UniqueGroupName(t)
	grp, err := s.CreateGroup(ctx, grpName, grpName)
	require.NoError(t, err)

	connID := testutil.CreateConnection(t, s, "clickhouse", testutil.UniqueUsername(t), "{}")
	srcID := testutil.CreateSource(t, s, "clickhouse", "src-"+testutil.UniqueUsername(t), &connID)

	for i := 0; i < 3; i++ {
		require.NoError(t, s.GrantSourceRoleToUser(ctx, srcID, user.ID, "tlsc-viewer"))
		require.NoError(t, s.GrantSourceRoleToGroup(ctx, srcID, grp.ID, "tlsc-viewer"))
		require.NoError(t, s.GrantConnectionRoleToUser(ctx, connID, user.ID, "tlsc-viewer"))
		require.NoError(t, s.GrantConnectionRoleToGroup(ctx, connID, grp.ID, "tlsc-viewer"))
		require.NoError(t, s.GrantGlobalRoleToGroup(ctx, grp.ID, "tlsc-source-manager"))
	}

	assert.Len(t, mustSourceBindings(t, s, srcID), 2, "one user + one group binding, no dups")
	assert.Len(t, mustConnBindings(t, s, connID), 2, "one user + one group binding, no dups")

	globals, err := s.ListGlobalRoleBindings(ctx)
	require.NoError(t, err)
	n := 0
	for _, b := range globals {
		if b.GroupID != nil && *b.GroupID == grp.ID {
			n++
		}
	}
	assert.Equal(t, 1, n, "repeated global grant must not duplicate")
}

func TestSourceSlugTaken_MappedToSentinel(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()

	slug := "dup-" + testutil.UniqueUsername(t)
	testutil.CreateSource(t, s, "clickhouse", slug, nil)

	_, err := s.CreateSource(ctx, store.CreateSourceParams{
		Kind: "clickhouse", Type: "logs", Slug: slug, Name: "dup", TimeColumn: "t",
		Columns: json.RawMessage(`{}`), Transformers: json.RawMessage(`[]`),
		Renderers: json.RawMessage(`[]`), DefaultChosenColumns: json.RawMessage(`[]`),
		ContextColumns: json.RawMessage(`{}`), Data: json.RawMessage(`{}`),
		ExecuteQueryOnOpen: true, QueryMode: "separate",
	})
	assert.ErrorIs(t, err, store.ErrSourceSlugTaken,
		"the sources.slug UNIQUE violation must map to ErrSourceSlugTaken, not a generic error")
}

func mustSourceBindings(t *testing.T, s store.Store, srcID int64) []store.SourceRoleBinding {
	t.Helper()
	b, err := s.ListSourceRoleBindingsBySource(context.Background(), srcID)
	require.NoError(t, err)
	return b
}

func mustConnBindings(t *testing.T, s store.Store, connID int64) []store.ConnectionRoleBinding {
	t.Helper()
	b, err := s.ListConnectionRoleBindingsByConnection(context.Background(), connID)
	require.NoError(t, err)
	return b
}
