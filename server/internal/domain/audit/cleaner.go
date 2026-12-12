package audit

import (
	"context"
	"time"

	"github.com/iamtelescope/telescope/internal/store"
)

const cleanBatch = 1000

type Retention struct {
	DeletedDays     int
	ActivityDays    int
	MaintenanceDays int
}

type Cleaned struct {
	OfDeleted   int `json:"of_deleted_objects"`
	Activity    int `json:"activity"`
	Maintenance int `json:"maintenance"`
}

func (c Cleaned) Total() int { return c.OfDeleted + c.Activity + c.Maintenance }

type Purger interface {
	TxStore
	PurgeAuditEvents(ctx context.Context, p store.AuditPurge) (int, error)
}

func days(n int) time.Duration { return time.Duration(n) * 24 * time.Hour }

func purgeAll(ctx context.Context, s Purger, p store.AuditPurge) (int, error) {
	p.Limit = cleanBatch
	total := 0
	for {
		n, err := s.PurgeAuditEvents(ctx, p)
		total += n
		if err != nil || n < cleanBatch {
			return total, err
		}
	}
}

func (r *Recorder) Clean(ctx context.Context, s Purger, ret Retention, now time.Time) (Cleaned, error) {
	var out Cleaned
	var err error
	if ret.DeletedDays > 0 {
		if out.OfDeleted, err = purgeAll(ctx, s, store.AuditPurge{
			Category: CategoryChange, Before: now.Add(-days(ret.DeletedDays)), OfDeletedOnly: true,
		}); err != nil {
			return out, err
		}
	}
	if ret.ActivityDays > 0 {
		if out.Activity, err = purgeAll(ctx, s, store.AuditPurge{Category: CategoryActivity, Before: now.Add(-days(ret.ActivityDays))}); err != nil {
			return out, err
		}
	}
	if ret.MaintenanceDays > 0 {
		if out.Maintenance, err = purgeAll(ctx, s, store.AuditPurge{Category: CategoryMaintenance, Before: now.Add(-days(ret.MaintenanceDays))}); err != nil {
			return out, err
		}
	}
	if out.Total() == 0 {
		return out, nil
	}
	err = InTx(ctx, s, func(tx store.Store) error {
		_, err := r.Record(ctx, tx, Event{
			Action: AuditCleanup, Actor: SystemActor(), Target: Target{Kind: TargetGlobal},
			Details: map[string]any{
				"removed": out,
				"retention_days": map[string]int{
					"deleted": ret.DeletedDays, "activity": ret.ActivityDays, "maintenance": ret.MaintenanceDays,
				},
			},
		})
		return err
	})
	return out, err
}
