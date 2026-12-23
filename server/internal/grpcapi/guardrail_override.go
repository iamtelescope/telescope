package grpcapi

import (
	"context"

	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/domain/conditional"
	guardrailsdomain "github.com/iamtelescope/telescope/internal/domain/guardrails"
	"github.com/iamtelescope/telescope/internal/domain/managed"
	"github.com/iamtelescope/telescope/internal/store"
)

var guardrailOverrideErrors = errorTable{
	{match: is(guardrailsdomain.ErrNotFound), code: codes.NotFound, message: "connection, source or override not found, or you have no permission to read it"},
	{match: is(guardrailsdomain.ErrInsufficientPermissions), code: codes.PermissionDenied, message: "permission denied"},
	{match: is(guardrailsdomain.ErrInvalidResource), code: codes.InvalidArgument, message: "set exactly one of resource and subject"},
}

func (s *guardrailService) failOverride(ctx context.Context, err error) error {
	return guardrailOverrideErrors.status(ctx, s.logger, err)
}

func overrideSubject(sub *telescopev1.Subject, path string, errs map[string]string) guardrailsdomain.Subject {
	kind := ""
	switch sub.GetKind() {
	case telescopev1.SubjectKind_SUBJECT_KIND_USER:
		kind = store.UserKindUser
	case telescopev1.SubjectKind_SUBJECT_KIND_SERVICE_ACCOUNT:
		kind = store.UserKindServiceAccount
	case telescopev1.SubjectKind_SUBJECT_KIND_UNSPECIFIED:
		errs[path+".kind"] = "required"
	default:
		errs[path+".kind"] = "must be SUBJECT_KIND_USER or SUBJECT_KIND_SERVICE_ACCOUNT"
	}
	if sub.GetName() == "" {
		errs[path+".name"] = "required"
	}
	return guardrailsdomain.Subject{Kind: kind, Name: sub.GetName()}
}

func overrideAddress(res *telescopev1.Resource, sub *telescopev1.Subject, prefix string) (guardrailsdomain.Resource, guardrailsdomain.Subject, error) {
	errs := map[string]string{}
	kind, msg := guardrailResourceKind(res.GetKind())
	if msg != "" {
		errs[prefix+"resource.kind"] = msg
	}
	if res.GetName() == "" {
		errs[prefix+"resource.name"] = "required"
	}
	name := overrideSubject(sub, prefix+"subject", errs)
	if len(errs) > 0 {
		return guardrailsdomain.Resource{}, guardrailsdomain.Subject{}, invalidArgument(errs)
	}
	return guardrailsdomain.Resource{Kind: kind, Name: res.GetName()}, name, nil
}

func overrideLimitsFromProto(p *telescopev1.GuardrailOverride) guardrailsdomain.OverrideLimits {
	out := guardrailsdomain.OverrideLimits{
		Etag:                 p.GetEtag(),
		MaxConcurrentPerUser: optionalInt(p.MaxConcurrentPerUser),
		BypassShared:         p.GetBypassShared(),
		MCPLogsMaxRows:       optionalInt(p.McpLogsMaxRows),
		MCPLogsMaxBytes:      optionalInt(p.McpLogsMaxBytes),
		MaxStreamsPerUser:    optionalInt(p.MaxStreamsPerUser),
		MaxStreamBytesPerMin: optionalInt(p.MaxStreamBytesPerMinute),
		MaxStreamTargets:     optionalInt(p.MaxStreamTargets),
	}
	if r := p.GetRatePerUser(); r != nil {
		out.RatePerUser = &guardrailsdomain.Rate{Requests: int(r.GetRequests()), Period: r.GetPeriod().AsDuration()}
	}
	if p.GetTimeout() != nil {
		d := p.GetTimeout().AsDuration()
		out.Timeout = &d
	}
	if p.GetMaxTimeRange() != nil {
		d := p.GetMaxTimeRange().AsDuration()
		out.MaxTimeRange = &d
	}
	return out
}

func overrideToProto(o guardrailsdomain.Override) *telescopev1.GuardrailOverride {
	out := &telescopev1.GuardrailOverride{
		Resource:                guardrailResourceToProto(o.Resource),
		Subject:                 &telescopev1.Subject{Kind: subjectKindToProto(o.SubjectKind), Name: o.Subject},
		MaxConcurrentPerUser:    optionalInt32(o.Limits.MaxConcurrentPerUser),
		Timeout:                 durationOrNil(o.Limits.Timeout),
		MaxTimeRange:            durationOrNil(o.Limits.MaxTimeRange),
		BypassShared:            o.Limits.BypassShared,
		McpLogsMaxRows:          optionalInt32(o.Limits.MCPLogsMaxRows),
		McpLogsMaxBytes:         optionalInt32(o.Limits.MCPLogsMaxBytes),
		MaxStreamsPerUser:       optionalInt32(o.Limits.MaxStreamsPerUser),
		MaxStreamBytesPerMinute: optionalInt32(o.Limits.MaxStreamBytesPerMin),
		MaxStreamTargets:        optionalInt32(o.Limits.MaxStreamTargets),
		CreateTime:              timestamppb.New(o.CreateTime),
		UpdateTime:              timestamppb.New(o.UpdateTime),
		Etag:                    o.Limits.Etag,
		Manager:                 managerOutOf(o.Limits.ManagedBy),
	}
	out.RatePerUser = overrideRateToProto(o.Limits.RatePerUser)
	return out
}

func overrideRateToProto(r *guardrailsdomain.Rate) *telescopev1.RateLimit {
	if r == nil {
		return nil
	}
	if r.Requests == 0 {
		return &telescopev1.RateLimit{}
	}
	return rateToProto(r)
}

func overrideFieldPath(key string) string {
	if key == "update_mask" {
		return key
	}
	return "guardrail_override." + key
}

func (s *guardrailService) ListGuardrailOverrides(ctx context.Context, req *telescopev1.ListGuardrailOverridesRequest) (*telescopev1.ListGuardrailOverridesResponse, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	q := guardrailsdomain.OverridesQuery{}
	errs := map[string]string{}
	switch {
	case req.GetResource() != nil && req.GetSubject() != nil:
		errs["resource"] = "set exactly one of resource and subject"
	case req.GetResource() != nil:
		res, err := guardrailResource(req.GetResource(), "resource")
		if err != nil {
			return nil, err
		}
		q.Resource = &res
	case req.GetSubject() != nil:
		q.Subject = overrideSubject(req.GetSubject(), "subject", errs)
	default:
		errs["resource"] = "set exactly one of resource and subject"
	}
	if len(errs) > 0 {
		return nil, invalidArgument(errs)
	}
	plan, err := planList(listRequest{
		method:  "ListGuardrailOverrides",
		size:    req.GetPageSize(),
		token:   req.GetPageToken(),
		orderBy: req.GetOrderBy(),
		params:  []string{req.GetResource().GetKind().String(), req.GetResource().GetName(), req.GetSubject().GetKind().String(), req.GetSubject().GetName(), req.GetFilter()},
	})
	if err != nil {
		return nil, err
	}
	q.Page, q.Filter, q.OrderBy = plan.Page, req.GetFilter(), req.GetOrderBy()
	res, err := s.limits.ListOverrides(ctx, caller, q)
	if err != nil {
		return nil, s.failOverride(ctx, err)
	}
	out := &telescopev1.ListGuardrailOverridesResponse{GuardrailOverrides: make([]*telescopev1.GuardrailOverride, 0, len(res.Items))}
	for _, o := range res.Items {
		out.GuardrailOverrides = append(out.GuardrailOverrides, overrideToProto(o))
	}
	out.NextPageToken, out.TotalSize = plan.next(len(res.Items), res.Total)
	return out, nil
}

func (s *guardrailService) GetGuardrailOverride(ctx context.Context, req *telescopev1.GetGuardrailOverrideRequest) (*telescopev1.GuardrailOverride, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	res, subject, err := overrideAddress(req.GetResource(), req.GetSubject(), "")
	if err != nil {
		return nil, err
	}
	o, err := s.limits.GetOverride(ctx, caller, res, subject)
	if err != nil {
		return nil, s.failOverride(ctx, err)
	}
	return overrideToProto(o), nil
}

func (s *guardrailService) CreateGuardrailOverride(ctx context.Context, req *telescopev1.CreateGuardrailOverrideRequest) (*telescopev1.GuardrailOverride, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	p := req.GetGuardrailOverride()
	res, subject, err := overrideAddress(p.GetResource(), p.GetSubject(), "guardrail_override.")
	if err != nil {
		return nil, err
	}
	in := overrideLimitsFromProto(p)
	in.ManagedBy = managerSent(p, nil)
	ctx = conditional.WithValidateOnly(ctx, req.GetValidateOnly())
	o, fieldErrs, err := s.limits.CreateOverride(ctx, caller, res, subject, in)
	if err != nil {
		return nil, s.failOverride(ctx, err)
	}
	if len(fieldErrs) > 0 {
		return nil, takenViolations(fieldErrs, overrideFieldPath, guardrailsdomain.FieldSubject, guardrailsdomain.OverrideExists)
	}
	return overrideToProto(o), nil
}

func (s *guardrailService) UpdateGuardrailOverride(ctx context.Context, req *telescopev1.UpdateGuardrailOverrideRequest) (*telescopev1.GuardrailOverride, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	p := req.GetGuardrailOverride()
	res, subject, err := overrideAddress(p.GetResource(), p.GetSubject(), "guardrail_override.")
	if err != nil {
		return nil, err
	}
	in := overrideLimitsFromProto(p)
	in.ManagedBy = managerInMask(p, req.GetUpdateMask().GetPaths())
	ctx = conditional.WithValidateOnly(ctx, req.GetValidateOnly())
	ctx = managed.WithIgnore(ctx, req.GetIgnoreManager())
	o, fieldErrs, err := s.limits.UpdateOverride(ctx, caller, res, subject, in, req.GetUpdateMask().GetPaths())
	if err != nil {
		return nil, s.failOverride(ctx, err)
	}
	if len(fieldErrs) > 0 {
		return nil, fieldViolations(fieldErrs, overrideFieldPath)
	}
	return overrideToProto(o), nil
}

func (s *guardrailService) DeleteGuardrailOverride(ctx context.Context, req *telescopev1.DeleteGuardrailOverrideRequest) (*emptypb.Empty, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	res, subject, err := overrideAddress(req.GetResource(), req.GetSubject(), "")
	if err != nil {
		return nil, err
	}
	ctx = conditional.WithValidateOnly(ctx, req.GetValidateOnly())
	ctx = managed.WithIgnore(ctx, req.GetIgnoreManager())
	if err := s.limits.DeleteOverride(ctx, caller, res, subject, req.GetEtag()); err != nil {
		return nil, s.failOverride(ctx, err)
	}
	return &emptypb.Empty{}, nil
}
