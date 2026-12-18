package query

import (
	"context"

	"google.golang.org/grpc"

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
