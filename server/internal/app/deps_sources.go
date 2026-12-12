package app

import (
	"github.com/iamtelescope/telescope/internal/domain/sources"
	srchandler "github.com/iamtelescope/telescope/internal/web/handlers/sources"
)

func buildSourcesHandler(svc sources.Service) *srchandler.Handler {
	return srchandler.NewHandler(svc)
}
