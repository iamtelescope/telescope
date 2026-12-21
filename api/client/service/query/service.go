package query

import (
	"context"
	"iter"

	"google.golang.org/grpc"

	"github.com/iamtelescope/telescope/api/client/internal/pager"
	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
)

type Service struct {
	Srv telescopev1.QueryServiceClient
}

func New(srv telescopev1.QueryServiceClient) *Service {
	return &Service{Srv: srv}
}

func (s *Service) Logs(ctx context.Context, req *telescopev1.QueryLogsRequest, opts ...grpc.CallOption) (*telescopev1.QueryLogsResponse, error) {
	return s.Srv.QueryLogs(ctx, req, opts...)
}

func (s *Service) Histogram(ctx context.Context, req *telescopev1.QueryHistogramRequest, opts ...grpc.CallOption) (*telescopev1.QueryHistogramResponse, error) {
	return s.Srv.QueryHistogram(ctx, req, opts...)
}

func (s *Service) Facets(ctx context.Context, req *telescopev1.QueryFacetsRequest, opts ...grpc.CallOption) (*telescopev1.QueryFacetsResponse, error) {
	return s.Srv.QueryFacets(ctx, req, opts...)
}

func (s *Service) ColumnKeys(ctx context.Context, req *telescopev1.QueryColumnKeysRequest, opts ...grpc.CallOption) (*telescopev1.QueryColumnKeysResponse, error) {
	return s.Srv.QueryColumnKeys(ctx, req, opts...)
}

func (s *Service) ScopeValues(ctx context.Context, req *telescopev1.QueryScopeValuesRequest, opts ...grpc.CallOption) (*telescopev1.QueryScopeValuesResponse, error) {
	return s.Srv.QueryScopeValues(ctx, req, opts...)
}

func (s *Service) KubernetesScope(ctx context.Context, req *telescopev1.QueryKubernetesScopeRequest, opts ...grpc.CallOption) (*telescopev1.QueryKubernetesScopeResponse, error) {
	return s.Srv.QueryKubernetesScope(ctx, req, opts...)
}

func (s *Service) Validate(ctx context.Context, req *telescopev1.ValidateQueryRequest, opts ...grpc.CallOption) (*telescopev1.ValidateQueryResponse, error) {
	return s.Srv.ValidateQuery(ctx, req, opts...)
}

func (s *Service) KubernetesStreams(ctx context.Context, req *telescopev1.QueryKubernetesStreamsRequest, opts ...grpc.CallOption) (*telescopev1.QueryKubernetesStreamsResponse, error) {
	return s.Srv.QueryKubernetesStreams(ctx, req, opts...)
}

func (s *Service) KubernetesStreamsAll(ctx context.Context, req *telescopev1.QueryKubernetesStreamsRequest, opts ...grpc.CallOption) iter.Seq2[*telescopev1.KubernetesStream, error] {
	return pager.All(ctx, req,
		func(r *telescopev1.QueryKubernetesStreamsRequest, t string) { r.PageToken = t },
		(*telescopev1.QueryKubernetesStreamsRequest).GetPageToken,
		func(ctx context.Context, r *telescopev1.QueryKubernetesStreamsRequest) (*telescopev1.QueryKubernetesStreamsResponse, error) {
			return s.KubernetesStreams(ctx, r, opts...)
		},
		(*telescopev1.QueryKubernetesStreamsResponse).GetStreams,
	)
}

func (s *Service) DockerContainers(ctx context.Context, req *telescopev1.QueryDockerContainersRequest, opts ...grpc.CallOption) (*telescopev1.QueryDockerContainersResponse, error) {
	return s.Srv.QueryDockerContainers(ctx, req, opts...)
}

func (s *Service) DockerContainersAll(ctx context.Context, req *telescopev1.QueryDockerContainersRequest, opts ...grpc.CallOption) iter.Seq2[*telescopev1.DockerContainer, error] {
	return pager.All(ctx, req,
		func(r *telescopev1.QueryDockerContainersRequest, t string) { r.PageToken = t },
		(*telescopev1.QueryDockerContainersRequest).GetPageToken,
		func(ctx context.Context, r *telescopev1.QueryDockerContainersRequest) (*telescopev1.QueryDockerContainersResponse, error) {
			return s.DockerContainers(ctx, r, opts...)
		},
		(*telescopev1.QueryDockerContainersResponse).GetContainers,
	)
}

func (s *Service) ColumnValues(ctx context.Context, req *telescopev1.QueryColumnValuesRequest, opts ...grpc.CallOption) (*telescopev1.QueryColumnValuesResponse, error) {
	return s.Srv.QueryColumnValues(ctx, req, opts...)
}
