package sources

import (
	"context"
	"iter"

	"google.golang.org/grpc"

	"github.com/iamtelescope/telescope/api/client/internal/pager"
	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
)

type Service struct {
	Srv telescopev1.SourceServiceClient
}

func New(srv telescopev1.SourceServiceClient) *Service {
	return &Service{Srv: srv}
}

func (s *Service) List(ctx context.Context, req *telescopev1.ListSourcesRequest, opts ...grpc.CallOption) (*telescopev1.ListSourcesResponse, error) {
	return s.Srv.ListSources(ctx, req, opts...)
}

func (s *Service) ListAll(ctx context.Context, req *telescopev1.ListSourcesRequest, opts ...grpc.CallOption) iter.Seq2[*telescopev1.Source, error] {
	return pager.All(ctx, req,
		func(r *telescopev1.ListSourcesRequest, t string) { r.PageToken = t },
		(*telescopev1.ListSourcesRequest).GetPageToken,
		func(ctx context.Context, r *telescopev1.ListSourcesRequest) (*telescopev1.ListSourcesResponse, error) {
			return s.List(ctx, r, opts...)
		},
		(*telescopev1.ListSourcesResponse).GetSources,
	)
}

func (s *Service) Get(ctx context.Context, req *telescopev1.GetSourceRequest, opts ...grpc.CallOption) (*telescopev1.Source, error) {
	return s.Srv.GetSource(ctx, req, opts...)
}

func (s *Service) Create(ctx context.Context, req *telescopev1.CreateSourceRequest, opts ...grpc.CallOption) (*telescopev1.Source, error) {
	return s.Srv.CreateSource(ctx, req, opts...)
}

func (s *Service) Update(ctx context.Context, req *telescopev1.UpdateSourceRequest, opts ...grpc.CallOption) (*telescopev1.Source, error) {
	return s.Srv.UpdateSource(ctx, req, opts...)
}

func (s *Service) Delete(ctx context.Context, req *telescopev1.DeleteSourceRequest, opts ...grpc.CallOption) error {
	_, err := s.Srv.DeleteSource(ctx, req, opts...)
	return err
}

func (s *Service) Status(ctx context.Context, req *telescopev1.GetSourceStatusRequest, opts ...grpc.CallOption) (*telescopev1.DataSourceStatus, error) {
	return s.Srv.GetSourceStatus(ctx, req, opts...)
}

func (s *Service) KubernetesMetadataStatus(ctx context.Context, req *telescopev1.GetKubernetesMetadataStatusRequest, opts ...grpc.CallOption) (*telescopev1.KubernetesMetadataStatus, error) {
	return s.Srv.GetKubernetesMetadataStatus(ctx, req, opts...)
}
