package grpcapi

import (
	"context"
	"log/slog"

	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/types/known/emptypb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/domain/conditional"
	"github.com/iamtelescope/telescope/internal/domain/managed"
	sourcesdomain "github.com/iamtelescope/telescope/internal/domain/sources"
)

type sourceService struct {
	telescopev1.UnimplementedSourceServiceServer
	sources sourcesdomain.Service
	logger  *slog.Logger
}

var sourceErrors = errorTable{
	{match: is(sourcesdomain.ErrNotFound), code: codes.NotFound, message: sourcesdomain.NotFoundMessage},
	{match: is(sourcesdomain.ErrInsufficientPermissions), code: codes.PermissionDenied, message: "permission denied"},
	{match: is(sourcesdomain.ErrSlugTaken), code: codes.AlreadyExists, reason: telescopev1.ErrorReason_ALREADY_EXISTS, message: "a source with this slug already exists"},
	{match: is(sourcesdomain.ErrUsedByScope), code: codes.FailedPrecondition, message: sourcesdomain.UsedByScopeMessage},
	{match: as[*sourcesdomain.UnsupportedKindError](), code: codes.FailedPrecondition, errText: true},
	{match: as[*sourcesdomain.DataSourceError](), code: codes.Unavailable, errText: true, reason: telescopev1.ErrorReason_DATA_SOURCE_ERROR},
}

var sourceAccess = map[telescopev1.SourceAccess]sourcesdomain.ListAccess{
	telescopev1.SourceAccess_SOURCE_ACCESS_UNSPECIFIED: sourcesdomain.ListAccessRead,
	telescopev1.SourceAccess_SOURCE_ACCESS_READ:        sourcesdomain.ListAccessRead,
	telescopev1.SourceAccess_SOURCE_ACCESS_USE:         sourcesdomain.ListAccessUse,
}

func (s *sourceService) fail(ctx context.Context, err error) error {
	return sourceErrors.status(ctx, s.logger, err)
}

func (s *sourceService) ListSources(ctx context.Context, req *telescopev1.ListSourcesRequest) (*telescopev1.ListSourcesResponse, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	access, ok := sourceAccess[req.GetAccess()]
	if !ok {
		return nil, invalidArgument(map[string]string{"access": "unknown value"})
	}
	plan, err := planList(listRequest{
		method:  "ListSources",
		size:    req.GetPageSize(),
		token:   req.GetPageToken(),
		orderBy: req.GetOrderBy(),
		params:  []string{req.GetFilter(), string(access)},
	})
	if err != nil {
		return nil, err
	}
	res, err := s.sources.ListPage(ctx, caller, sourcesdomain.ListQuery{
		Filter:  req.GetFilter(),
		OrderBy: req.GetOrderBy(),
		Access:  access,
		Page:    plan.Page,
	})
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	out := &telescopev1.ListSourcesResponse{Sources: make([]*telescopev1.Source, 0, len(res.Items))}
	for _, src := range res.Items {
		out.Sources = append(out.Sources, toProtoSource(src))
	}
	out.NextPageToken, out.TotalSize = plan.next(len(res.Items), res.Total)
	return out, nil
}

func (s *sourceService) GetSource(ctx context.Context, req *telescopev1.GetSourceRequest) (*telescopev1.Source, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	src, err := s.sources.Get(ctx, caller, req.GetSlug())
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	return toProtoSource(src), nil
}

func (s *sourceService) CreateSource(ctx context.Context, req *telescopev1.CreateSourceRequest) (*telescopev1.Source, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := checkGraphWindow(req.GetSource()); err != nil {
		return nil, err
	}
	in := fromProtoSource(req.GetSource(), nil)
	in.ManagedBy = managerSent(req.GetSource(), nil)
	ctx = conditional.WithValidateOnly(ctx, req.GetValidateOnly())
	src, fieldErrs, err := s.sources.Create(ctx, caller, in)
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	if len(fieldErrs) > 0 {
		return nil, fieldViolations(fieldErrs, sourceFieldPath("source", in.Kind))
	}
	return toProtoSource(src), nil
}

func (s *sourceService) UpdateSource(ctx context.Context, req *telescopev1.UpdateSourceRequest) (*telescopev1.Source, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	sent := req.GetSource()
	m, err := requestMask(sent, req.GetUpdateMask(), "source")
	if err != nil {
		return nil, err
	}
	if err := checkGraphWindow(sent); err != nil {
		return nil, err
	}
	in := fromProtoSource(withMaskedBranches(sent, m), nil)
	in.Etag = sent.GetEtag()
	in.ManagedBy = managerSent(sent, m.covers)
	ctx = conditional.WithValidateOnly(ctx, req.GetValidateOnly())
	ctx = managed.WithIgnore(ctx, req.GetIgnoreManager())
	src, fieldErrs, err := s.sources.Update(ctx, caller, sent.GetSlug(), in, sourcePatchMask(m))
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	if len(fieldErrs) > 0 {
		return nil, fieldViolations(fieldErrs, sourceFieldPath("source", in.Kind))
	}
	return toProtoSource(src), nil
}

func (s *sourceService) DeleteSource(ctx context.Context, req *telescopev1.DeleteSourceRequest) (*emptypb.Empty, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	ctx = conditional.WithValidateOnly(ctx, req.GetValidateOnly())
	ctx = managed.WithIgnore(ctx, req.GetIgnoreManager())
	if err := s.sources.Delete(ctx, caller, req.GetSlug(), req.GetEtag()); err != nil {
		return nil, s.fail(ctx, err)
	}
	return &emptypb.Empty{}, nil
}
