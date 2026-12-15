package connections

import (
	"context"
	"errors"
	"fmt"

	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
)

func serverTrustMode(mode string) bool {
	return mode == KubernetesAuthKubeconfig || mode == KubernetesAuthInCluster
}

func authModeSwitchNeedsCreate(before, after Data) bool {
	to := kubernetesAuthMode(after)
	return serverTrustMode(to) && kubernetesAuthMode(before) != to
}

func authModeSwitchMessage(mode string) string {
	gives := "a kubeconfig runs as the server process"
	if mode == KubernetesAuthInCluster {
		gives = "it has the rights of the server pod"
	}
	return fmt.Sprintf("a switch to auth_mode %s needs the right to create connections (%s): %s", mode, rbac.PermGlobalCreateConnection, gives)
}

func checkAuthModeSwitch(ctx context.Context, s rbac.GlobalRBACStore, u model.Principal, before, after Data) (FieldErrors, error) {
	if !authModeSwitchNeedsCreate(before, after) {
		return nil, nil
	}
	err := rbac.RequireGlobalPermission(ctx, s, u, rbac.PermGlobalCreateConnection)
	if err == nil {
		return nil, nil
	}
	if errors.Is(err, rbac.ErrForbidden) {
		return FieldErrors{"auth_mode": authModeSwitchMessage(kubernetesAuthMode(after))}, nil
	}
	return nil, err
}

func CheckAuthModeSwitch(ctx context.Context, s rbac.GlobalRBACStore, u model.Principal, conn store.Connection, data Data) (FieldErrors, error) {
	if dataIsNil(data) {
		return nil, nil
	}
	stored, _ := decodeStoredData(conn.Kind, conn.Data)
	return checkAuthModeSwitch(ctx, s, u, stored, data)
}
