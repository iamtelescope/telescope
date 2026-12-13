package app

import (
	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/connections"
	_ "github.com/iamtelescope/telescope/internal/domain/datasources/clickhouse"
	_ "github.com/iamtelescope/telescope/internal/domain/datasources/docker"
	_ "github.com/iamtelescope/telescope/internal/domain/datasources/kubernetes"
	_ "github.com/iamtelescope/telescope/internal/domain/datasources/starrocks"
	servicesdomain "github.com/iamtelescope/telescope/internal/domain/services"
	"github.com/iamtelescope/telescope/internal/store"
	srvhandler "github.com/iamtelescope/telescope/internal/web/handlers/services"
)

func buildServicesService(s store.Store, secrets *connections.Secrets, rec *audit.Recorder) servicesdomain.Service {
	return servicesdomain.NewService(s, secrets, rec)
}

func buildServicesHandler(svc servicesdomain.Service) *srvhandler.Handler {
	return srvhandler.NewHandler(svc)
}
