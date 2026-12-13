package app

import (
	"context"
	"log/slog"
	"time"

	"github.com/iamtelescope/telescope/internal/background"
	"github.com/iamtelescope/telescope/internal/config"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/store"
)

const auditCleanInterval = time.Hour

type auditCleanerWorker struct {
	store     store.Store
	recorder  *audit.Recorder
	retention audit.Retention
	leases    *background.Leases
	logger    *slog.Logger
	interval  time.Duration
}

func auditRetention(c config.AuditConfig) audit.Retention {
	return audit.Retention{
		DeletedDays:     *c.DeletedRetentionDays,
		ActivityDays:    *c.ActivityRetentionDays,
		MaintenanceDays: *c.MaintenanceRetentionDays,
	}
}

func newAuditCleanerWorker(rt *Runtime) *auditCleanerWorker {
	return &auditCleanerWorker{
		store:     rt.Store,
		recorder:  audit.NewRecorder(audit.PrivacyFrom(rt.Config.Privacy), rt.Config.Audit.Log, rt.Logger),
		retention: auditRetention(rt.Config.Audit),
		leases:    background.NewLeases(rt.Store, rt.Logger),
		logger:    rt.Logger,
		interval:  auditCleanInterval,
	}
}

func (w *auditCleanerWorker) Name() string { return WorkerAuditCleaner }

func (w *auditCleanerWorker) Run(ctx context.Context) error {
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()
	for {
		w.runOnce(ctx)
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

func (w *auditCleanerWorker) runOnce(ctx context.Context) {
	held, ok, err := w.leases.Acquire(ctx, WorkerAuditCleaner, "global")
	if err != nil {
		background.CountRun(WorkerAuditCleaner, background.RunError)
		w.logger.LogAttrs(ctx, slog.LevelError, "audit cleaner: lease", slog.String("error", err.Error()))
		return
	}
	if !ok {
		background.CountRun(WorkerAuditCleaner, background.RunSkipped)
		return
	}
	defer held.Release(context.WithoutCancel(ctx))
	cleaned, err := w.recorder.Clean(ctx, w.store, w.retention, time.Now())
	if err != nil {
		background.CountRun(WorkerAuditCleaner, background.RunError)
		w.logger.LogAttrs(ctx, slog.LevelError, "audit cleaner: run failed", slog.String("error", err.Error()))
		return
	}
	background.CountRun(WorkerAuditCleaner, background.RunOK)
	if cleaned.Total() > 0 {
		w.logger.LogAttrs(ctx, slog.LevelInfo, "audit cleaner: removed old records",
			slog.Int("of_deleted_objects", cleaned.OfDeleted),
			slog.Int("activity", cleaned.Activity),
			slog.Int("maintenance", cleaned.Maintenance))
	}
}
