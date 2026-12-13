package grpcapi

import (
	"context"
	"log/slog"

	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/types/known/emptypb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	svdomain "github.com/iamtelescope/telescope/internal/domain/savedviews"
)

type savedViewService struct {
	telescopev1.UnimplementedSavedViewServiceServer
	views  svdomain.Service
	logger *slog.Logger
}

var savedViewErrors = errorTable{
	{match: is(svdomain.ErrNotFound), code: codes.NotFound, message: "saved view not found"},
	{match: is(svdomain.ErrInsufficientPermissions), code: codes.PermissionDenied, message: "permission denied"},
	{match: is(svdomain.ErrLimitReached), code: codes.ResourceExhausted, message: "saved view limit reached"},
}

func (s *savedViewService) fail(ctx context.Context, err error) error {
	return savedViewErrors.status(ctx, s.logger, err)
}

func (s *savedViewService) ListSavedViews(ctx context.Context, req *telescopev1.ListSavedViewsRequest) (*telescopev1.ListSavedViewsResponse, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	plan, err := planList(listRequest{
		method:  "ListSavedViews",
		size:    req.GetPageSize(),
		token:   req.GetPageToken(),
		orderBy: req.GetOrderBy(),
		params:  []string{req.GetSource(), req.GetFilter()},
	})
	if err != nil {
		return nil, err
	}
	res, err := s.views.List(ctx, caller, req.GetSource(), svdomain.ListQuery{
		Filter:  req.GetFilter(),
		OrderBy: req.GetOrderBy(),
		Page:    plan.Page,
	})
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	out := &telescopev1.ListSavedViewsResponse{SavedViews: make([]*telescopev1.SavedView, 0, len(res.Items))}
	for _, v := range res.Items {
		out.SavedViews = append(out.SavedViews, toProtoSavedView(v))
	}
	out.NextPageToken, out.TotalSize = plan.next(len(res.Items), res.Total)
	return out, nil
}

func (s *savedViewService) GetSavedView(ctx context.Context, req *telescopev1.GetSavedViewRequest) (*telescopev1.SavedView, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	v, err := s.views.Get(ctx, caller, req.GetSource(), req.GetSlug())
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	return toProtoSavedView(v), nil
}

func (s *savedViewService) CreateSavedView(ctx context.Context, req *telescopev1.CreateSavedViewRequest) (*telescopev1.SavedView, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	v, fieldErrs, err := s.views.Create(ctx, caller, req.GetSource(), fromProtoSavedView(req.GetSavedView()))
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	if len(fieldErrs) > 0 {
		return nil, fieldViolations(fieldErrs, savedViewFieldPath)
	}
	return toProtoSavedView(v), nil
}

func (s *savedViewService) UpdateSavedView(ctx context.Context, req *telescopev1.UpdateSavedViewRequest) (*telescopev1.SavedView, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	sent := req.GetSavedView()
	m, err := requestMask(sent, req.GetUpdateMask(), "saved_view")
	if err != nil {
		return nil, err
	}
	v, fieldErrs, err := s.views.Update(ctx, caller, req.GetSource(), sent.GetSlug(), fromProtoSavedView(sent), savedViewPatchMask(m))
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	if len(fieldErrs) > 0 {
		return nil, fieldViolations(fieldErrs, savedViewFieldPath)
	}
	return toProtoSavedView(v), nil
}

func (s *savedViewService) DeleteSavedView(ctx context.Context, req *telescopev1.DeleteSavedViewRequest) (*emptypb.Empty, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.views.Delete(ctx, caller, req.GetSource(), req.GetSlug()); err != nil {
		return nil, s.fail(ctx, err)
	}
	return &emptypb.Empty{}, nil
}
