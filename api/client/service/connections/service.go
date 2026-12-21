package connections

import (
	"context"
	"iter"

	"google.golang.org/grpc"

	"github.com/iamtelescope/telescope/api/client/internal/pager"
	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
)

type Service struct {
	Srv telescopev1.ConnectionServiceClient
}

func New(srv telescopev1.ConnectionServiceClient) *Service {
	return &Service{Srv: srv}
}

func (s *Service) List(ctx context.Context, req *telescopev1.ListConnectionsRequest, opts ...grpc.CallOption) (*telescopev1.ListConnectionsResponse, error) {
	return s.Srv.ListConnections(ctx, req, opts...)
}

func (s *Service) ListAll(ctx context.Context, req *telescopev1.ListConnectionsRequest, opts ...grpc.CallOption) iter.Seq2[*telescopev1.Connection, error] {
	return pager.All(ctx, req,
		func(r *telescopev1.ListConnectionsRequest, t string) { r.PageToken = t },
		(*telescopev1.ListConnectionsRequest).GetPageToken,
		func(ctx context.Context, r *telescopev1.ListConnectionsRequest) (*telescopev1.ListConnectionsResponse, error) {
			return s.List(ctx, r, opts...)
		},
		(*telescopev1.ListConnectionsResponse).GetConnections,
	)
}

func (s *Service) Get(ctx context.Context, req *telescopev1.GetConnectionRequest, opts ...grpc.CallOption) (*telescopev1.Connection, error) {
	return s.Srv.GetConnection(ctx, req, opts...)
}

func (s *Service) Create(ctx context.Context, req *telescopev1.CreateConnectionRequest, opts ...grpc.CallOption) (*telescopev1.Connection, error) {
	return s.Srv.CreateConnection(ctx, req, opts...)
}

func (s *Service) Update(ctx context.Context, req *telescopev1.UpdateConnectionRequest, opts ...grpc.CallOption) (*telescopev1.Connection, error) {
	return s.Srv.UpdateConnection(ctx, req, opts...)
}

func (s *Service) Delete(ctx context.Context, req *telescopev1.DeleteConnectionRequest, opts ...grpc.CallOption) error {
	_, err := s.Srv.DeleteConnection(ctx, req, opts...)
	return err
}

func (s *Service) Test(ctx context.Context, req *telescopev1.TestConnectionRequest, opts ...grpc.CallOption) (*telescopev1.TestConnectionResponse, error) {
	return s.Srv.TestConnection(ctx, req, opts...)
}

func (s *Service) ListDatabases(ctx context.Context, req *telescopev1.ListConnectionDatabasesRequest, opts ...grpc.CallOption) (*telescopev1.ListConnectionDatabasesResponse, error) {
	return s.Srv.ListConnectionDatabases(ctx, req, opts...)
}

func (s *Service) ListDatabasesAll(ctx context.Context, req *telescopev1.ListConnectionDatabasesRequest, opts ...grpc.CallOption) iter.Seq2[*telescopev1.ConnectionDatabase, error] {
	return pager.All(ctx, req,
		func(r *telescopev1.ListConnectionDatabasesRequest, t string) { r.PageToken = t },
		(*telescopev1.ListConnectionDatabasesRequest).GetPageToken,
		func(ctx context.Context, r *telescopev1.ListConnectionDatabasesRequest) (*telescopev1.ListConnectionDatabasesResponse, error) {
			return s.ListDatabases(ctx, r, opts...)
		},
		(*telescopev1.ListConnectionDatabasesResponse).GetConnectionDatabases,
	)
}

func (s *Service) ListTables(ctx context.Context, req *telescopev1.ListConnectionTablesRequest, opts ...grpc.CallOption) (*telescopev1.ListConnectionTablesResponse, error) {
	return s.Srv.ListConnectionTables(ctx, req, opts...)
}

func (s *Service) ListTablesAll(ctx context.Context, req *telescopev1.ListConnectionTablesRequest, opts ...grpc.CallOption) iter.Seq2[*telescopev1.ConnectionTable, error] {
	return pager.All(ctx, req,
		func(r *telescopev1.ListConnectionTablesRequest, t string) { r.PageToken = t },
		(*telescopev1.ListConnectionTablesRequest).GetPageToken,
		func(ctx context.Context, r *telescopev1.ListConnectionTablesRequest) (*telescopev1.ListConnectionTablesResponse, error) {
			return s.ListTables(ctx, r, opts...)
		},
		(*telescopev1.ListConnectionTablesResponse).GetConnectionTables,
	)
}

func (s *Service) GetTable(ctx context.Context, req *telescopev1.GetConnectionTableRequest, opts ...grpc.CallOption) (*telescopev1.ConnectionTable, error) {
	return s.Srv.GetConnectionTable(ctx, req, opts...)
}

func (s *Service) Status(ctx context.Context, req *telescopev1.GetConnectionStatusRequest, opts ...grpc.CallOption) (*telescopev1.DataSourceStatus, error) {
	return s.Srv.GetConnectionStatus(ctx, req, opts...)
}
