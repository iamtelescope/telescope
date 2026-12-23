package grpcapi

import (
	"context"
	"errors"
	"log/slog"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/domain/conditional"
	guardrailsdomain "github.com/iamtelescope/telescope/internal/domain/guardrails"
	"github.com/iamtelescope/telescope/internal/domain/managed"
	"github.com/iamtelescope/telescope/internal/domain/model"
)

type systemLimiter interface {
	AcquireSystem(ctx context.Context, u model.Principal, op guardrailsdomain.SystemOperation) error
}

func admitCall(ctx context.Context, fullMethod string, limiter systemLimiter, logger *slog.Logger) error {
	if limiter == nil || isPublic(fullMethod) {
		return nil
	}
	caller, err := callerFrom(ctx)
	if err != nil {
		return err
	}
	err = limiter.AcquireSystem(ctx, caller, guardrailsdomain.SystemOperationAPI)
	if err == nil {
		return nil
	}
	var quota *guardrailsdomain.QuotaError
	if errors.As(err, &quota) {
		return quotaExceeded(quota)
	}
	logger.LogAttrs(ctx, slog.LevelError, "system guardrail check failed",
		slog.String("method", fullMethod), slog.String("error", err.Error()))
	return errInternal
}

func systemRateUnary(limiter guardrailsdomain.Service, logger *slog.Logger) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		if limiter != nil {
			if err := admitCall(ctx, info.FullMethod, limiter, logger); err != nil {
				return nil, err
			}
		}
		return handler(ctx, req)
	}
}

func systemRateStream(limiter guardrailsdomain.Service, logger *slog.Logger) grpc.StreamServerInterceptor {
	return func(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		if limiter != nil {
			if err := admitCall(ss.Context(), info.FullMethod, limiter, logger); err != nil {
				return err
			}
		}
		return handler(srv, ss)
	}
}

var systemGuardrailErrors = errorTable{
	{match: is(guardrailsdomain.ErrNotFound), code: codes.NotFound, message: "user, service account or override not found"},
	{match: is(guardrailsdomain.ErrInsufficientPermissions), code: codes.PermissionDenied, message: "permission denied"},
}

func (s *guardrailService) failSystem(ctx context.Context, err error) error {
	return systemGuardrailErrors.status(ctx, s.logger, err)
}

func systemGuardrailsToProto(l guardrailsdomain.SystemLimits) *telescopev1.SystemGuardrails {
	out := &telescopev1.SystemGuardrails{
		ApiRatePerUser: rateToProto(l.APIRatePerUser),
		McpRatePerUser: rateToProto(l.MCPRatePerUser),
		Etag:           l.Etag,
		Manager:        managerOutOf(l.ManagedBy),
	}
	if !l.UpdateTime.IsZero() {
		out.UpdateTime = timestamppb.New(l.UpdateTime)
	}
	return out
}

func systemOverrideToProto(o guardrailsdomain.SystemOverride) *telescopev1.SystemGuardrailOverride {
	return &telescopev1.SystemGuardrailOverride{
		Subject:        &telescopev1.Subject{Kind: subjectKindToProto(o.SubjectKind), Name: o.Subject},
		ApiRatePerUser: overrideRateToProto(o.Limits.APIRatePerUser),
		McpRatePerUser: overrideRateToProto(o.Limits.MCPRatePerUser),
		CreateTime:     timestamppb.New(o.CreateTime),
		UpdateTime:     timestamppb.New(o.UpdateTime),
		Etag:           o.Limits.Etag,
		Manager:        managerOutOf(o.Limits.ManagedBy),
	}
}

func systemOverrideLimitsFromProto(p *telescopev1.SystemGuardrailOverride) guardrailsdomain.SystemOverrideLimits {
	return guardrailsdomain.SystemOverrideLimits{
		APIRatePerUser: rateFromProto(p.GetApiRatePerUser()),
		MCPRatePerUser: rateFromProto(p.GetMcpRatePerUser()),
		Etag:           p.GetEtag(),
	}
}

func systemSubject(sub *telescopev1.Subject, path string) (guardrailsdomain.Subject, error) {
	errs := map[string]string{}
	subject := overrideSubject(sub, path, errs)
	if len(errs) > 0 {
		return guardrailsdomain.Subject{}, invalidArgument(errs)
	}
	return subject, nil
}

func systemGuardrailsFieldPath(key string) string {
	if key == "update_mask" {
		return key
	}
	return "system_guardrails." + key
}

func systemOverrideFieldPath(key string) string {
	if key == "update_mask" {
		return key
	}
	return "system_guardrail_override." + key
}

func (s *guardrailService) GetSystemGuardrails(ctx context.Context, _ *telescopev1.GetSystemGuardrailsRequest) (*telescopev1.SystemGuardrails, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	l, err := s.limits.GetSystem(ctx, caller)
	if err != nil {
		return nil, s.failSystem(ctx, err)
	}
	return systemGuardrailsToProto(l), nil
}

func (s *guardrailService) UpdateSystemGuardrails(ctx context.Context, req *telescopev1.UpdateSystemGuardrailsRequest) (*telescopev1.SystemGuardrails, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	p := req.GetSystemGuardrails()
	in := guardrailsdomain.SystemLimits{
		APIRatePerUser: rateFromProto(p.GetApiRatePerUser()),
		MCPRatePerUser: rateFromProto(p.GetMcpRatePerUser()),
		Etag:           p.GetEtag(),
		ManagedBy:      managerInMask(p, req.GetUpdateMask().GetPaths()),
	}
	ctx = conditional.WithValidateOnly(ctx, req.GetValidateOnly())
	ctx = managed.WithIgnore(ctx, req.GetIgnoreManager())
	l, fieldErrs, err := s.limits.UpdateSystem(ctx, caller, in, req.GetUpdateMask().GetPaths())
	if err != nil {
		return nil, s.failSystem(ctx, err)
	}
	if len(fieldErrs) > 0 {
		return nil, fieldViolations(fieldErrs, systemGuardrailsFieldPath)
	}
	return systemGuardrailsToProto(l), nil
}

func (s *guardrailService) ListSystemGuardrailOverrides(ctx context.Context, req *telescopev1.ListSystemGuardrailOverridesRequest) (*telescopev1.ListSystemGuardrailOverridesResponse, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	plan, err := planList(listRequest{
		method:  "ListSystemGuardrailOverrides",
		size:    req.GetPageSize(),
		token:   req.GetPageToken(),
		orderBy: req.GetOrderBy(),
		params:  []string{req.GetFilter()},
	})
	if err != nil {
		return nil, err
	}
	res, err := s.limits.ListSystemOverrides(ctx, caller, guardrailsdomain.SystemOverridesQuery{
		Filter: req.GetFilter(), OrderBy: req.GetOrderBy(), Page: plan.Page,
	})
	if err != nil {
		return nil, s.failSystem(ctx, err)
	}
	out := &telescopev1.ListSystemGuardrailOverridesResponse{
		SystemGuardrailOverrides: make([]*telescopev1.SystemGuardrailOverride, 0, len(res.Items)),
	}
	for _, o := range res.Items {
		out.SystemGuardrailOverrides = append(out.SystemGuardrailOverrides, systemOverrideToProto(o))
	}
	out.NextPageToken, out.TotalSize = plan.next(len(res.Items), res.Total)
	return out, nil
}

func (s *guardrailService) GetSystemGuardrailOverride(ctx context.Context, req *telescopev1.GetSystemGuardrailOverrideRequest) (*telescopev1.SystemGuardrailOverride, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	subject, err := systemSubject(req.GetSubject(), "subject")
	if err != nil {
		return nil, err
	}
	o, err := s.limits.GetSystemOverride(ctx, caller, subject)
	if err != nil {
		return nil, s.failSystem(ctx, err)
	}
	return systemOverrideToProto(o), nil
}

func (s *guardrailService) CreateSystemGuardrailOverride(ctx context.Context, req *telescopev1.CreateSystemGuardrailOverrideRequest) (*telescopev1.SystemGuardrailOverride, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	p := req.GetSystemGuardrailOverride()
	subject, err := systemSubject(p.GetSubject(), "system_guardrail_override.subject")
	if err != nil {
		return nil, err
	}
	in := systemOverrideLimitsFromProto(p)
	in.ManagedBy = managerSent(p, nil)
	ctx = conditional.WithValidateOnly(ctx, req.GetValidateOnly())
	o, fieldErrs, err := s.limits.CreateSystemOverride(ctx, caller, subject, in)
	if err != nil {
		return nil, s.failSystem(ctx, err)
	}
	if len(fieldErrs) > 0 {
		return nil, takenViolations(fieldErrs, systemOverrideFieldPath, guardrailsdomain.FieldSubject, guardrailsdomain.SystemOverrideExists)
	}
	return systemOverrideToProto(o), nil
}

func (s *guardrailService) UpdateSystemGuardrailOverride(ctx context.Context, req *telescopev1.UpdateSystemGuardrailOverrideRequest) (*telescopev1.SystemGuardrailOverride, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	p := req.GetSystemGuardrailOverride()
	subject, err := systemSubject(p.GetSubject(), "system_guardrail_override.subject")
	if err != nil {
		return nil, err
	}
	in := systemOverrideLimitsFromProto(p)
	in.ManagedBy = managerInMask(p, req.GetUpdateMask().GetPaths())
	ctx = conditional.WithValidateOnly(ctx, req.GetValidateOnly())
	ctx = managed.WithIgnore(ctx, req.GetIgnoreManager())
	o, fieldErrs, err := s.limits.UpdateSystemOverride(ctx, caller, subject, in, req.GetUpdateMask().GetPaths())
	if err != nil {
		return nil, s.failSystem(ctx, err)
	}
	if len(fieldErrs) > 0 {
		return nil, fieldViolations(fieldErrs, systemOverrideFieldPath)
	}
	return systemOverrideToProto(o), nil
}

func (s *guardrailService) DeleteSystemGuardrailOverride(ctx context.Context, req *telescopev1.DeleteSystemGuardrailOverrideRequest) (*emptypb.Empty, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	subject, err := systemSubject(req.GetSubject(), "subject")
	if err != nil {
		return nil, err
	}
	ctx = conditional.WithValidateOnly(ctx, req.GetValidateOnly())
	ctx = managed.WithIgnore(ctx, req.GetIgnoreManager())
	if err := s.limits.DeleteSystemOverride(ctx, caller, subject, req.GetEtag()); err != nil {
		return nil, s.failSystem(ctx, err)
	}
	return &emptypb.Empty{}, nil
}

var systemOperations = map[guardrailsdomain.SystemOperation]telescopev1.SystemOperation{
	guardrailsdomain.SystemOperationAPI: telescopev1.SystemOperation_SYSTEM_OPERATION_API,
	guardrailsdomain.SystemOperationMCP: telescopev1.SystemOperation_SYSTEM_OPERATION_MCP,
}

func (s *guardrailService) GetSystemQuota(ctx context.Context, _ *telescopev1.GetSystemQuotaRequest) (*telescopev1.SystemQuota, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	q, err := s.limits.SystemQuota(ctx, caller)
	if err != nil {
		return nil, s.failSystem(ctx, err)
	}
	out := &telescopev1.SystemQuota{Counters: make([]*telescopev1.SystemQuotaCounter, 0, len(q.Counters))}
	for _, c := range q.Counters {
		out.Counters = append(out.Counters, &telescopev1.SystemQuotaCounter{
			Operation:  systemOperations[c.Operation],
			Used:       int32(c.Used),
			Limit:      int32(c.Limit),
			Period:     durationpb.New(c.Period),
			ResetDelay: durationpb.New(c.ResetIn),
			Personal:   c.Personal,
		})
	}
	return out, nil
}
