package rbac

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/store"
)

type countingRoles struct {
	calls map[string]int
	rows  []store.Role
}

func (c *countingRoles) ListRolesOfKind(_ context.Context, kind string) ([]store.Role, error) {
	c.calls[kind]++
	out := []store.Role{}
	for _, r := range c.rows {
		if r.Kind == kind {
			out = append(out, r)
		}
	}
	return out, nil
}

func TestResolveRole(t *testing.T) {
	s := &countingRoles{calls: map[string]int{}, rows: []store.Role{
		{Kind: RoleKindSource, Slug: "reader", Name: "Reader", Permissions: []string{PermSourceRead, "teleport"}},
	}}

	r, ok, err := ResolveRole(context.Background(), s, RoleKindSource, RoleSourceOwner)
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, RoleSourceOwner, r.Slug)
	assert.Zero(t, s.calls[RoleKindSource], "a built-in role never reads the database")

	r, ok, err = ResolveRole(context.Background(), s, RoleKindSource, "reader")
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, []string{PermSourceRead}, r.Permissions)
	assert.Equal(t, []string{"teleport"}, r.Unknown, "a permission outside the catalogue is kept apart")

	_, ok, err = ResolveRole(context.Background(), s, RoleKindConnection, "reader")
	require.NoError(t, err)
	assert.False(t, ok, "a custom role belongs to its kind")

	_, ok, err = ResolveRole(context.Background(), s, RoleKindSource, "tlsc-reader")
	require.NoError(t, err)
	assert.False(t, ok, "the built-in prefix never reaches the database")
}

func TestRoleBook_ReadsEachKindOncePerRequest(t *testing.T) {
	s := &countingRoles{calls: map[string]int{}}
	ctx := WithRoleBook(context.Background())
	for range 3 {
		_, _, err := ResolveRole(ctx, s, RoleKindSource, "reader")
		require.NoError(t, err)
		_, _, err = ResolveRole(ctx, s, RoleKindGlobal, "auditor")
		require.NoError(t, err)
	}
	assert.Equal(t, 1, s.calls[RoleKindSource])
	assert.Equal(t, 1, s.calls[RoleKindGlobal])

	for range 2 {
		_, _, err := ResolveRole(context.Background(), s, RoleKindSource, "reader")
		require.NoError(t, err)
	}
	assert.Equal(t, 3, s.calls[RoleKindSource], "without a book every call reads")
}
