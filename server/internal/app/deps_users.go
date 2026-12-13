package app

import (
	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/users"
	"github.com/iamtelescope/telescope/internal/store"
	usershandler "github.com/iamtelescope/telescope/internal/web/handlers/users"
)

func buildUsersService(s store.Store, rec *audit.Recorder) users.Service {
	return users.NewService(s, rec)
}

func buildUsersHandler(svc users.Service, s store.Store) *usershandler.Handler {
	return usershandler.NewHandler(svc, s)
}
