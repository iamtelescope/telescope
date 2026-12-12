package app

import (
	"github.com/iamtelescope/telescope/internal/domain/connections"
	servicesdomain "github.com/iamtelescope/telescope/internal/domain/services"
	connshandler "github.com/iamtelescope/telescope/internal/web/handlers/connections"
)

func buildConnectionsHandler(svc connections.Service, servicesSvc servicesdomain.Service) *connshandler.Handler {
	return connshandler.NewHandler(svc, servicesSvc)
}
