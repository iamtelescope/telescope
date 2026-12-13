package savedviews

import (
	"context"
	"iter"

	"google.golang.org/grpc"

	"github.com/iamtelescope/telescope/api/client/internal/pager"
	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
)

type Service struct {
	Srv telescopev1.SavedViewServiceClient
}

func New(srv telescopev1.SavedViewServiceClient) *Service {
	return &Service{Srv: srv}
}

func (s *Service) List(ctx context.Context, req *telescopev1.ListSavedViewsRequest, opts ...grpc.CallOption) (*telescopev1.ListSavedViewsResponse, error) {
	return s.Srv.ListSavedViews(ctx, req, opts...)
}

func (s *Service) ListAll(ctx context.Context, req *telescopev1.ListSavedViewsRequest, opts ...grpc.CallOption) iter.Seq2[*telescopev1.SavedView, error] {
	return pager.All(ctx, req,
		func(r *telescopev1.ListSavedViewsRequest, t string) { r.PageToken = t },
		(*telescopev1.ListSavedViewsRequest).GetPageToken,
		func(ctx context.Context, r *telescopev1.ListSavedViewsRequest) (*telescopev1.ListSavedViewsResponse, error) {
			return s.List(ctx, r, opts...)
		},
		(*telescopev1.ListSavedViewsResponse).GetSavedViews,
	)
}

func (s *Service) Get(ctx context.Context, req *telescopev1.GetSavedViewRequest, opts ...grpc.CallOption) (*telescopev1.SavedView, error) {
	return s.Srv.GetSavedView(ctx, req, opts...)
}

func (s *Service) Create(ctx context.Context, req *telescopev1.CreateSavedViewRequest, opts ...grpc.CallOption) (*telescopev1.SavedView, error) {
	return s.Srv.CreateSavedView(ctx, req, opts...)
}

func (s *Service) Update(ctx context.Context, req *telescopev1.UpdateSavedViewRequest, opts ...grpc.CallOption) (*telescopev1.SavedView, error) {
	return s.Srv.UpdateSavedView(ctx, req, opts...)
}

func (s *Service) Delete(ctx context.Context, req *telescopev1.DeleteSavedViewRequest, opts ...grpc.CallOption) error {
	_, err := s.Srv.DeleteSavedView(ctx, req, opts...)
	return err
}
