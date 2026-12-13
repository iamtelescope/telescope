package rbac

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRequireCoversRole(t *testing.T) {
	owner := Roles[RoleKindSource][RoleSourceOwner].Permissions
	assert.NoError(t, RequireCoversRole(context.Background(), &fakeGlobalStore{}, RoleKindSource, "nginx", owner, RoleSourceRawQueryUser))

	err := RequireCoversRole(context.Background(), &fakeGlobalStore{}, RoleKindSource, "nginx", []string{PermSourceRead, PermSourceUse, PermSourceGrant}, RoleSourceRawQueryUser)
	var nc *NotCoveredError
	require.True(t, errors.As(err, &nc))
	assert.Equal(t, []string{PermSourceRawQuery}, nc.Missing)
	assert.ErrorIs(t, err, ErrForbidden)
	assert.Equal(t, ReasonNotCovered, nc.DenialReason())
	assert.Contains(t, err.Error(), "on source nginx")
	assert.Contains(t, err.Error(), PermSourceRawQuery)

	err = RequireCoversRole(context.Background(), &fakeGlobalStore{}, RoleKindGlobal, "", Roles[RoleKindGlobal][RoleGlobalAdmin].Permissions, "tlsc-ghost")
	require.True(t, errors.As(err, &nc), "an unknown role is refused even to an admin")
	assert.True(t, nc.Unknown)
	assert.Contains(t, err.Error(), "globally")
}
