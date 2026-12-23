package guardrails

import (
	"context"
	"errors"
	"time"

	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/managed"
	"github.com/iamtelescope/telescope/internal/store"
)

type rateAudit struct {
	Requests int   `json:"requests"`
	PeriodMS int64 `json:"period_ms"`
}

type limitsAudit struct {
	MaxConcurrent        *int       `json:"max_concurrent"`
	MaxConcurrentPerUser *int       `json:"max_concurrent_per_user"`
	Rate                 *rateAudit `json:"rate"`
	RatePerUser          *rateAudit `json:"rate_per_user"`
	TimeoutMS            int64      `json:"timeout_ms"`
	MaxTimeRangeMS       *int64     `json:"max_time_range_ms"`
	MCPLogsMaxRows       *int       `json:"mcp_logs_max_rows"`
	MCPLogsMaxBytes      *int       `json:"mcp_logs_max_bytes"`
	MaxStreams           *int       `json:"max_streams"`
	MaxStreamsPerUser    *int       `json:"max_streams_per_user"`
	MaxStreamBytesPerMin *int       `json:"max_stream_bytes_per_minute"`
	MaxStreamTargets     *int       `json:"max_stream_targets"`
	Manager              *string    `json:"manager,omitempty"`
}

type overrideAudit struct {
	MaxConcurrentPerUser *int       `json:"max_concurrent_per_user"`
	RatePerUser          *rateAudit `json:"rate_per_user"`
	TimeoutMS            *int64     `json:"timeout_ms"`
	MaxTimeRangeMS       *int64     `json:"max_time_range_ms"`
	MCPLogsMaxRows       *int       `json:"mcp_logs_max_rows"`
	MCPLogsMaxBytes      *int       `json:"mcp_logs_max_bytes"`
	MaxStreamsPerUser    *int       `json:"max_streams_per_user"`
	MaxStreamBytesPerMin *int       `json:"max_stream_bytes_per_minute"`
	MaxStreamTargets     *int       `json:"max_stream_targets"`
	BypassShared         bool       `json:"bypass_shared"`
	Manager              *string    `json:"manager,omitempty"`
}

func rateOf(r *Rate) *rateAudit {
	if r == nil {
		return nil
	}
	return &rateAudit{Requests: r.Requests, PeriodMS: toMS(r.Period)}
}

func msOf(d *time.Duration) *int64 {
	if d == nil {
		return nil
	}
	v := toMS(*d)
	return &v
}

func projectLimits(l Limits) limitsAudit {
	return limitsAudit{
		MaxConcurrent:        l.MaxConcurrent,
		MaxConcurrentPerUser: l.MaxConcurrentPerUser,
		Rate:                 rateOf(l.Rate),
		RatePerUser:          rateOf(l.RatePerUser),
		TimeoutMS:            toMS(l.Timeout),
		MaxTimeRangeMS:       msOf(l.MaxTimeRange),
		MCPLogsMaxRows:       l.MCPLogsMaxRows,
		MCPLogsMaxBytes:      l.MCPLogsMaxBytes,
		MaxStreams:           l.MaxStreams,
		MaxStreamsPerUser:    l.MaxStreamsPerUser,
		MaxStreamBytesPerMin: l.MaxStreamBytesPerMin,
		MaxStreamTargets:     l.MaxStreamTargets,
		Manager:              managed.Audit(managed.Initial(l.ManagedBy)),
	}
}

func projectOverride(o OverrideLimits) overrideAudit {
	return overrideAudit{
		MaxConcurrentPerUser: o.MaxConcurrentPerUser,
		RatePerUser:          rateOf(o.RatePerUser),
		TimeoutMS:            msOf(o.Timeout),
		MaxTimeRangeMS:       msOf(o.MaxTimeRange),
		MCPLogsMaxRows:       o.MCPLogsMaxRows,
		MCPLogsMaxBytes:      o.MCPLogsMaxBytes,
		MaxStreamsPerUser:    o.MaxStreamsPerUser,
		MaxStreamBytesPerMin: o.MaxStreamBytesPerMin,
		MaxStreamTargets:     o.MaxStreamTargets,
		BypassShared:         o.BypassShared,
		Manager:              managed.Audit(managed.Initial(o.ManagedBy)),
	}
}

func guardrailTarget(r Resource, owner store.GuardrailsOwner) audit.Target {
	if owner.ConnectionID != 0 {
		return audit.TargetOf(audit.TargetConnection, owner.ConnectionID, r.Name)
	}
	return audit.TargetOf(audit.TargetSource, owner.SourceID, r.Name)
}

func overrideAction(owner store.GuardrailsOwner, onConnection, onSource audit.Action) audit.Action {
	if owner.ConnectionID != 0 {
		return onConnection
	}
	return onSource
}

type overrideLister interface {
	audit.Writer
	ListGuardrailOverridesBySubject(ctx context.Context, subjectID int64) ([]store.GuardrailOverrideRow, error)
	GetSystemGuardrailOverride(ctx context.Context, subjectID int64) (store.SystemGuardrailOverrideRow, error)
}

func OverridesGone(ctx context.Context, rec *audit.Recorder, tx overrideLister, actor audit.Actor, subject *audit.Subject, reason string) error {
	rows, err := tx.ListGuardrailOverridesBySubject(ctx, subject.ID)
	if err != nil {
		return err
	}
	for _, r := range rows {
		var owner store.GuardrailsOwner
		if r.ConnectionID != nil {
			owner.ConnectionID = *r.ConnectionID
		}
		if r.SourceID != nil {
			owner.SourceID = *r.SourceID
		}
		if err := rec.Change(ctx, tx, audit.Event{
			Action:  overrideAction(owner, audit.ConnectionOverrideDelete, audit.SourceOverrideDelete),
			Reason:  reason,
			Actor:   actor,
			Target:  guardrailTarget(Resource{Name: r.Slug}, owner),
			Subject: subject,
		}, projectOverride(overrideFromStore(r).Limits), nil); err != nil {
			return err
		}
	}
	system, err := tx.GetSystemGuardrailOverride(ctx, subject.ID)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return rec.Change(ctx, tx, audit.Event{
		Action:  audit.GlobalOverrideDelete,
		Reason:  reason,
		Actor:   actor,
		Target:  audit.Target{Kind: audit.TargetGlobal},
		Subject: subject,
	}, projectSystemOverride(systemOverrideFromStore(system).Limits), nil)
}
