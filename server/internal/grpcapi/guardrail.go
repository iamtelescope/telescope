package grpcapi

import (
	"context"
	"log/slog"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/domain/conditional"
	guardrailsdomain "github.com/iamtelescope/telescope/internal/domain/guardrails"
	"github.com/iamtelescope/telescope/internal/domain/managed"
)

type guardrailService struct {
	telescopev1.UnimplementedGuardrailServiceServer
	limits guardrailsdomain.Service
	logger *slog.Logger
}

var guardrailErrors = errorTable{
	{match: is(guardrailsdomain.ErrNotFound), code: codes.NotFound, message: "connection or source not found, or you have no permission to read it"},
	{match: is(guardrailsdomain.ErrInsufficientPermissions), code: codes.PermissionDenied, message: "permission denied"},
}

var guardrailCounters = map[guardrailsdomain.Counter]telescopev1.GuardrailCounter{
	guardrailsdomain.CounterConcurrent:        telescopev1.GuardrailCounter_GUARDRAIL_COUNTER_CONCURRENT,
	guardrailsdomain.CounterConcurrentPerUser: telescopev1.GuardrailCounter_GUARDRAIL_COUNTER_CONCURRENT_PER_USER,
	guardrailsdomain.CounterRate:              telescopev1.GuardrailCounter_GUARDRAIL_COUNTER_RATE,
	guardrailsdomain.CounterRatePerUser:       telescopev1.GuardrailCounter_GUARDRAIL_COUNTER_RATE_PER_USER,
	guardrailsdomain.CounterStreams:           telescopev1.GuardrailCounter_GUARDRAIL_COUNTER_STREAMS,
	guardrailsdomain.CounterStreamsPerUser:    telescopev1.GuardrailCounter_GUARDRAIL_COUNTER_STREAMS_PER_USER,
}

func (s *guardrailService) fail(ctx context.Context, err error) error {
	return guardrailErrors.status(ctx, s.logger, err)
}

func guardrailResourceKind(k telescopev1.ResourceKind) (guardrailsdomain.ResourceKind, string) {
	switch k {
	case telescopev1.ResourceKind_RESOURCE_KIND_CONNECTION:
		return guardrailsdomain.ResourceConnection, ""
	case telescopev1.ResourceKind_RESOURCE_KIND_SOURCE:
		return guardrailsdomain.ResourceSource, ""
	case telescopev1.ResourceKind_RESOURCE_KIND_UNSPECIFIED:
		return "", "required"
	default:
		return "", "must be RESOURCE_KIND_CONNECTION or RESOURCE_KIND_SOURCE"
	}
}

func guardrailResource(r *telescopev1.Resource, path string) (guardrailsdomain.Resource, error) {
	errs := map[string]string{}
	kind, msg := guardrailResourceKind(r.GetKind())
	if msg != "" {
		errs[path+".kind"] = msg
	}
	if r.GetName() == "" {
		errs[path+".name"] = "required"
	}
	if len(errs) > 0 {
		return guardrailsdomain.Resource{}, invalidArgument(errs)
	}
	return guardrailsdomain.Resource{Kind: kind, Name: r.GetName()}, nil
}

func guardrailResourceToProto(r guardrailsdomain.Resource) *telescopev1.Resource {
	kind := telescopev1.ResourceKind_RESOURCE_KIND_SOURCE
	if r.Kind == guardrailsdomain.ResourceConnection {
		kind = telescopev1.ResourceKind_RESOURCE_KIND_CONNECTION
	}
	return &telescopev1.Resource{Kind: kind, Name: r.Name}
}

func optionalInt32(v *int) *int32 {
	if v == nil {
		return nil
	}
	n := int32(*v)
	return &n
}

func optionalInt(v *int32) *int {
	if v == nil {
		return nil
	}
	n := int(*v)
	return &n
}

func durationOrNil(d *time.Duration) *durationpb.Duration {
	if d == nil {
		return nil
	}
	return durationpb.New(*d)
}

func rateToProto(r *guardrailsdomain.Rate) *telescopev1.RateLimit {
	if r == nil {
		return nil
	}
	return &telescopev1.RateLimit{Requests: int32(r.Requests), Period: durationpb.New(r.Period)}
}

func rateFromProto(r *telescopev1.RateLimit) *guardrailsdomain.Rate {
	if r == nil {
		return nil
	}
	return &guardrailsdomain.Rate{Requests: int(r.GetRequests()), Period: r.GetPeriod().AsDuration()}
}

func guardrailsToProto(r guardrailsdomain.Resource, l guardrailsdomain.Limits) *telescopev1.Guardrails {
	out := &telescopev1.Guardrails{
		Resource:                guardrailResourceToProto(r),
		MaxConcurrent:           optionalInt32(l.MaxConcurrent),
		MaxConcurrentPerUser:    optionalInt32(l.MaxConcurrentPerUser),
		Rate:                    rateToProto(l.Rate),
		RatePerUser:             rateToProto(l.RatePerUser),
		Timeout:                 durationpb.New(l.Timeout),
		MaxTimeRange:            durationOrNil(l.MaxTimeRange),
		McpLogsMaxRows:          optionalInt32(l.MCPLogsMaxRows),
		McpLogsMaxBytes:         optionalInt32(l.MCPLogsMaxBytes),
		MaxStreams:              optionalInt32(l.MaxStreams),
		MaxStreamsPerUser:       optionalInt32(l.MaxStreamsPerUser),
		MaxStreamBytesPerMinute: optionalInt32(l.MaxStreamBytesPerMin),
		MaxStreamTargets:        optionalInt32(l.MaxStreamTargets),
		Etag:                    l.Etag,
		Manager:                 managerOutOf(l.ManagedBy),
	}
	if !l.UpdateTime.IsZero() {
		out.UpdateTime = timestamppb.New(l.UpdateTime)
	}
	return out
}

func guardrailsFromProto(p *telescopev1.Guardrails) guardrailsdomain.Limits {
	out := guardrailsdomain.Limits{
		Etag:                 p.GetEtag(),
		MaxConcurrent:        optionalInt(p.MaxConcurrent),
		MaxConcurrentPerUser: optionalInt(p.MaxConcurrentPerUser),
		Rate:                 rateFromProto(p.GetRate()),
		RatePerUser:          rateFromProto(p.GetRatePerUser()),
		MCPLogsMaxRows:       optionalInt(p.McpLogsMaxRows),
		MCPLogsMaxBytes:      optionalInt(p.McpLogsMaxBytes),
		MaxStreams:           optionalInt(p.MaxStreams),
		MaxStreamsPerUser:    optionalInt(p.MaxStreamsPerUser),
		MaxStreamBytesPerMin: optionalInt(p.MaxStreamBytesPerMinute),
		MaxStreamTargets:     optionalInt(p.MaxStreamTargets),
	}
	if p.GetTimeout() != nil {
		out.Timeout = p.GetTimeout().AsDuration()
	}
	if p.GetMaxTimeRange() != nil {
		d := p.GetMaxTimeRange().AsDuration()
		out.MaxTimeRange = &d
	}
	return out
}

func guardrailFieldPath(key string) string {
	if key == "update_mask" {
		return key
	}
	return "guardrails." + key
}

func (s *guardrailService) GetGuardrails(ctx context.Context, req *telescopev1.GetGuardrailsRequest) (*telescopev1.Guardrails, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	res, err := guardrailResource(req.GetResource(), "resource")
	if err != nil {
		return nil, err
	}
	l, err := s.limits.Get(ctx, caller, res)
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	return guardrailsToProto(res, l), nil
}

func (s *guardrailService) GetDefaultGuardrails(ctx context.Context, req *telescopev1.GetDefaultGuardrailsRequest) (*telescopev1.Guardrails, error) {
	if _, err := callerFrom(ctx); err != nil {
		return nil, err
	}
	kind, msg := guardrailResourceKind(req.GetKind())
	if msg != "" {
		return nil, invalidArgument(map[string]string{"kind": msg})
	}
	return guardrailsToProto(guardrailsdomain.Resource{Kind: kind}, guardrailsdomain.DefaultLimits(kind)), nil
}

func (s *guardrailService) UpdateGuardrails(ctx context.Context, req *telescopev1.UpdateGuardrailsRequest) (*telescopev1.Guardrails, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	res, err := guardrailResource(req.GetGuardrails().GetResource(), "guardrails.resource")
	if err != nil {
		return nil, err
	}
	in := guardrailsFromProto(req.GetGuardrails())
	in.ManagedBy = managerInMask(req.GetGuardrails(), req.GetUpdateMask().GetPaths())
	ctx = conditional.WithValidateOnly(ctx, req.GetValidateOnly())
	ctx = managed.WithIgnore(ctx, req.GetIgnoreManager())
	l, fieldErrs, err := s.limits.Update(ctx, caller, res, in, req.GetUpdateMask().GetPaths())
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	if len(fieldErrs) > 0 {
		return nil, fieldViolations(fieldErrs, guardrailFieldPath)
	}
	return guardrailsToProto(res, l), nil
}

func (s *guardrailService) ListGuardrails(ctx context.Context, req *telescopev1.ListGuardrailsRequest) (*telescopev1.ListGuardrailsResponse, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	plan, err := planList(listRequest{
		method:  "ListGuardrails",
		size:    req.GetPageSize(),
		token:   req.GetPageToken(),
		orderBy: req.GetOrderBy(),
		params:  []string{req.GetFilter()},
	})
	if err != nil {
		return nil, err
	}
	res, err := s.limits.ListLimits(ctx, caller, guardrailsdomain.LimitsQuery{
		Filter: req.GetFilter(), OrderBy: req.GetOrderBy(), Page: plan.Page,
	})
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	out := &telescopev1.ListGuardrailsResponse{Guardrails: make([]*telescopev1.Guardrails, 0, len(res.Items))}
	for _, c := range res.Items {
		out.Guardrails = append(out.Guardrails, guardrailsToProto(c.Resource, c.Limits))
	}
	out.NextPageToken, out.TotalSize = plan.next(len(res.Items), res.Total)
	return out, nil
}

func (s *guardrailService) ListGuardrailUsage(ctx context.Context, req *telescopev1.ListGuardrailUsageRequest) (*telescopev1.ListGuardrailUsageResponse, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	plan, err := planList(listRequest{
		method:  "ListGuardrailUsage",
		size:    req.GetPageSize(),
		token:   req.GetPageToken(),
		orderBy: req.GetOrderBy(),
		params:  []string{req.GetFilter()},
	})
	if err != nil {
		return nil, err
	}
	q := guardrailsdomain.UsageQuery{Filter: req.GetFilter(), OrderBy: req.GetOrderBy()}
	q.Page = plan.Page
	res, err := s.limits.ListUsage(ctx, caller, q)
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	out := &telescopev1.ListGuardrailUsageResponse{Counters: make([]*telescopev1.GuardrailUsage, 0, len(res.Items))}
	for _, u := range res.Items {
		pu := &telescopev1.GuardrailUsage{
			Resource:   guardrailResourceToProto(u.Resource),
			Counter:    guardrailCounters[u.Counter],
			TokenSlugs: u.TokenSlugs,
			Used:       int32(u.Used),
			Limit:      int32(u.Limit),
		}
		if u.Subject != "" {
			pu.Subject = &telescopev1.Subject{Kind: subjectKindToProto(u.SubjectKind), Name: u.Subject}
		}
		if u.Period > 0 {
			pu.Period = durationpb.New(u.Period)
		}
		if u.OldestStart != nil {
			pu.OldestStartTime = timestamppb.New(*u.OldestStart)
		}
		if u.ResetTime != nil {
			pu.ResetTime = timestamppb.New(*u.ResetTime)
		}
		pu.HasOverride = u.HasOverride
		out.Counters = append(out.Counters, pu)
	}
	out.NextPageToken, out.TotalSize = plan.next(len(res.Items), res.Total)
	return out, nil
}

func (s *guardrailService) GetQuota(ctx context.Context, req *telescopev1.GetQuotaRequest) (*telescopev1.Quota, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	if req.GetSource() == "" {
		return nil, invalidArgument(map[string]string{"source": "required"})
	}
	q, err := s.limits.Quota(ctx, caller, req.GetSource())
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	out := &telescopev1.Quota{
		Timeout:         durationpb.New(q.Timeout),
		TimeoutResource: guardrailResourceToProto(q.TimeoutFrom),
		MaxTimeRange:    durationOrNil(q.MaxTimeRange),
		Counters:        make([]*telescopev1.QuotaCounter, 0, len(q.Counters)),
		McpLogsMaxRows:  int32(q.MCPLogs.MaxRows),
		McpLogsMaxBytes: int32(q.MCPLogs.MaxBytes),
	}
	if q.MCPLogs.MaxRowsFrom != nil {
		out.McpLogsMaxRowsResource = guardrailResourceToProto(*q.MCPLogs.MaxRowsFrom)
	}
	if q.MCPLogs.MaxBytesFrom != nil {
		out.McpLogsMaxBytesResource = guardrailResourceToProto(*q.MCPLogs.MaxBytesFrom)
	}
	if q.MaxTimeRangeFrom != nil {
		out.MaxTimeRangeResource = guardrailResourceToProto(*q.MaxTimeRangeFrom)
	}
	if e := q.StreamBytes; e != nil {
		v := int32(e.Value)
		out.MaxStreamBytesPerMinute, out.MaxStreamBytesPerMinuteResource = &v, guardrailResourceToProto(e.From)
	}
	if e := q.StreamTargets; e != nil {
		v := int32(e.Value)
		out.MaxStreamTargets, out.MaxStreamTargetsResource = &v, guardrailResourceToProto(e.From)
	}
	for _, r := range q.Personal {
		out.PersonalResources = append(out.PersonalResources, guardrailResourceToProto(r))
	}
	for _, c := range q.Counters {
		pc := &telescopev1.QuotaCounter{
			Resource: guardrailResourceToProto(c.Resource),
			Counter:  guardrailCounters[c.Counter],
			Used:     int32(c.Used),
			Limit:    int32(c.Limit),
		}
		if c.Period > 0 {
			pc.Period = durationpb.New(c.Period)
			pc.ResetDelay = durationpb.New(c.ResetIn)
		}
		out.Counters = append(out.Counters, pc)
	}
	return out, nil
}
