package app

import (
	rbacdomain "github.com/iamtelescope/telescope/internal/domain/rbac"
	rolesdomain "github.com/iamtelescope/telescope/internal/domain/roles"
	rbachandler "github.com/iamtelescope/telescope/internal/web/handlers/rbac"
)

func buildRBACHandler(svc rbacdomain.Service, roles rolesdomain.Service) *rbachandler.Handler {
	return rbachandler.NewHandler(svc, roles)
}
