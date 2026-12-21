package guardrails

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
)

type EffectiveCount struct {
	Value int
	From  Resource
}

type EffectiveRate struct {
	Value Rate
	From  Resource
}

type EffectiveDuration struct {
	Value time.Duration
	From  Resource
}

type Effective struct {
	MaxConcurrent        *EffectiveCount
	MaxConcurrentPerUser *EffectiveCount
	Rate                 *EffectiveRate
	RatePerUser          *EffectiveRate
	Timeout              EffectiveDuration
	MaxTimeRange         *EffectiveDuration
	MCPLogs              MCPLogLimits
	MaxStreams           *EffectiveCount
	MaxStreamsPerUser    *EffectiveCount
	MaxStreamBytesPerMin *EffectiveCount
	MaxStreamTargets     *EffectiveCount
}

func strictCount(conn, src *int, cr, sr Resource) *EffectiveCount {
	switch {
	case conn != nil && (src == nil || *conn <= *src):
		return &EffectiveCount{Value: *conn, From: cr}
	case src != nil:
		return &EffectiveCount{Value: *src, From: sr}
	default:
		return nil
	}
}

func strictRate(conn, src *Rate, cr, sr Resource) *EffectiveRate {
	switch {
	case conn != nil && (src == nil || float64(conn.Requests)*float64(src.Period) <= float64(src.Requests)*float64(conn.Period)):
		return &EffectiveRate{Value: *conn, From: cr}
	case src != nil:
		return &EffectiveRate{Value: *src, From: sr}
	default:
		return nil
	}
}

func strictDuration(conn, src *time.Duration, cr, sr Resource) *EffectiveDuration {
	switch {
	case conn != nil && (src == nil || *conn <= *src):
		return &EffectiveDuration{Value: *conn, From: cr}
	case src != nil:
		return &EffectiveDuration{Value: *src, From: sr}
	default:
		return nil
	}
}

func effective(conn, src Limits, cr, sr Resource, cfg MCPLogConfig) Effective {
	return Effective{
		MCPLogs:              mcpLogLimits(cfg, conn, src, cr, sr),
		MaxConcurrent:        strictCount(conn.MaxConcurrent, src.MaxConcurrent, cr, sr),
		MaxConcurrentPerUser: strictCount(conn.MaxConcurrentPerUser, src.MaxConcurrentPerUser, cr, sr),
		Rate:                 strictRate(conn.Rate, src.Rate, cr, sr),
		RatePerUser:          strictRate(conn.RatePerUser, src.RatePerUser, cr, sr),
		Timeout:              *strictDuration(&conn.Timeout, &src.Timeout, cr, sr),
		MaxTimeRange:         strictDuration(conn.MaxTimeRange, src.MaxTimeRange, cr, sr),
		MaxStreams:           strictCount(conn.MaxStreams, src.MaxStreams, cr, sr),
		MaxStreamsPerUser:    strictCount(conn.MaxStreamsPerUser, src.MaxStreamsPerUser, cr, sr),
		MaxStreamBytesPerMin: strictCount(conn.MaxStreamBytesPerMin, src.MaxStreamBytesPerMin, cr, sr),
		MaxStreamTargets:     strictCount(conn.MaxStreamTargets, src.MaxStreamTargets, cr, sr),
	}
}

func (svc *service) SourceLimits(ctx context.Context, u model.Principal, slug string) (Limits, Effective, error) {
	row, err := svc.store.GetSourceBySlug(ctx, slug)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return Limits{}, Effective{}, ErrNotFound
		}
		return Limits{}, Effective{}, err
	}
	perms, err := rbac.SourcePermissionsFor(ctx, svc.store, u, row.ID)
	if err != nil {
		return Limits{}, Effective{}, err
	}
	if !slices.Contains(perms, rbac.PermSourceRead) {
		return Limits{}, Effective{}, ErrNotFound
	}
	src, err := svc.load(ctx, store.GuardrailsOwner{SourceID: row.ID})
	if err != nil {
		return Limits{}, Effective{}, err
	}
	sr := Resource{Kind: ResourceSource, Name: row.Slug}
	if row.ConnectionID == nil {
		return src, effective(Limits{Timeout: src.Timeout}, src, Resource{Kind: ResourceConnection}, sr, svc.mcpLogs), nil
	}
	conn, err := svc.load(ctx, store.GuardrailsOwner{ConnectionID: *row.ConnectionID})
	if err != nil {
		return Limits{}, Effective{}, err
	}
	cr := Resource{Kind: ResourceConnection}
	connPerms, err := rbac.ConnectionPermissionsFor(ctx, svc.store, u, *row.ConnectionID)
	if err != nil {
		return Limits{}, Effective{}, err
	}
	if slices.Contains(connPerms, rbac.PermConnectionRead) {
		c, err := svc.store.GetConnection(ctx, *row.ConnectionID)
		if err != nil {
			return Limits{}, Effective{}, err
		}
		cr.Name = c.Slug
	}
	return src, effective(conn, src, cr, sr, svc.mcpLogs), nil
}
