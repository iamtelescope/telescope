package app

import (
	"github.com/iamtelescope/telescope/internal/config"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/savedviews"
	"github.com/iamtelescope/telescope/internal/store"
)

func buildSavedViewsService(cfg config.Config, s store.Store, rec *audit.Recorder) savedviews.Service {
	return savedviews.NewService(s, savedviews.Options{
		MaxPerUser: cfg.Limits.MaxSavedViewsPerUser,
		Audit:      rec,
	})
}
