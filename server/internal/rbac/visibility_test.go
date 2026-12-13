package rbac

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/store"
)

func TestVisibility_GlobalGrantSeesEverything(t *testing.T) {
	groupID := int64(9)
	s := &fakeGlobalStore{
		groups:   []int64{groupID},
		bindings: []store.GlobalRoleBinding{{GroupID: &groupID, Role: RoleGlobalAdmin}},
	}
	caller := model.Principal{ID: 1}

	v, err := SourceVisibility(context.Background(), s, caller, PermSourceRead)
	require.NoError(t, err)
	assert.Equal(t, store.Visibility{All: true}, v)

	v, err = ConnectionVisibility(context.Background(), s, caller, PermConnectionUse)
	require.NoError(t, err)
	assert.Equal(t, store.Visibility{All: true}, v)
}

func TestVisibility_WithoutGlobalGrantListsGrantingRoles(t *testing.T) {
	s := &fakeGlobalStore{groups: []int64{3, 4}}
	caller := model.Principal{ID: 7}

	v, err := SourceVisibility(context.Background(), s, caller, PermSourceUse)
	require.NoError(t, err)
	assert.Equal(t, store.Visibility{
		UserID:   7,
		GroupIDs: []int64{3, 4},
		Roles:    []string{"tlsc-owner", "tlsc-raw-query-user", "tlsc-user"},
	}, v)

	v, err = ConnectionVisibility(context.Background(), s, caller, PermConnectionRead)
	require.NoError(t, err)
	assert.Equal(t, []string{"tlsc-auditor", "tlsc-editor", "tlsc-owner", "tlsc-user", "tlsc-viewer"}, v.Roles)
}

func TestVisibility_UnrelatedGlobalRoleDoesNotWiden(t *testing.T) {
	userID := int64(7)
	s := &fakeGlobalStore{
		bindings: []store.GlobalRoleBinding{{UserID: &userID, Role: "tlsc-source-manager"}},
	}
	v, err := ConnectionVisibility(context.Background(), s, model.Principal{ID: userID}, PermConnectionRead)
	require.NoError(t, err)
	assert.False(t, v.All)
}
