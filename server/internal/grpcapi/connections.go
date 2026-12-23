package grpcapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strconv"
	"strings"

	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/types/known/emptypb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/domain/conditional"
	connsdomain "github.com/iamtelescope/telescope/internal/domain/connections"
	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/domain/listing"
	"github.com/iamtelescope/telescope/internal/domain/managed"
	"github.com/iamtelescope/telescope/internal/domain/model"
	servicesdomain "github.com/iamtelescope/telescope/internal/domain/services"
)

type connectionService struct {
	telescopev1.UnimplementedConnectionServiceServer
	conns  connsdomain.Service
	tester servicesdomain.Service
	logger *slog.Logger
}

type connectionInUse struct{ count int }

func (e *connectionInUse) Error() string {
	return fmt.Sprintf("the connection is used by %d source(s)", e.count)
}

func (e *connectionInUse) Unwrap() error { return connsdomain.ErrInUse }

func (e *connectionInUse) errorMetadata() map[string]string {
	return map[string]string{"source_count": strconv.Itoa(e.count)}
}

type connectionTestFailed struct{ message string }

func (e *connectionTestFailed) Error() string { return e.message }

type connectionBrowseFailed struct{ message string }

func (e *connectionBrowseFailed) Error() string { return e.message }

var connectionErrors = errorTable{
	{match: is(connsdomain.ErrNotFound), code: codes.NotFound, message: connsdomain.NotFoundMessage},
	{match: is(servicesdomain.ErrConnectionNotFound), code: codes.NotFound, message: connsdomain.NotFoundMessage},
	{match: is(connsdomain.ErrInsufficientPermissions), code: codes.PermissionDenied, message: "permission denied"},
	{match: is(servicesdomain.ErrInsufficientPermissions), code: codes.PermissionDenied, message: "permission denied"},
	{match: is(connsdomain.ErrSlugTaken), code: codes.AlreadyExists, reason: telescopev1.ErrorReason_ALREADY_EXISTS, message: "a connection with this slug already exists"},
	{match: is(connsdomain.ErrInUse), code: codes.FailedPrecondition, errText: true,
		reason: telescopev1.ErrorReason_CONNECTION_IN_USE},
	{match: is(connsdomain.ErrSecretsUnavailable), code: codes.FailedPrecondition,
		message: "the stored secrets of the connection cannot be decrypted",
		reason:  telescopev1.ErrorReason_SECRETS_UNAVAILABLE},
	{match: as[*connectionTestFailed](), code: codes.FailedPrecondition, errText: true,
		reason: telescopev1.ErrorReason_CONNECTION_TEST_FAILED},
	{match: as[*servicesdomain.DataSourceError](), code: codes.FailedPrecondition, errText: true,
		reason: telescopev1.ErrorReason_CONNECTION_TEST_FAILED},
	{match: as[*connectionBrowseFailed](), code: codes.Unavailable, errText: true,
		reason: telescopev1.ErrorReason_DATA_SOURCE_ERROR},
}

func (s *connectionService) fail(ctx context.Context, err error) error {
	return connectionErrors.status(ctx, s.logger, err)
}

func (s *connectionService) ListConnections(ctx context.Context, req *telescopev1.ListConnectionsRequest) (*telescopev1.ListConnectionsResponse, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	plan, err := planList(listRequest{
		method:  "ListConnections",
		size:    req.GetPageSize(),
		token:   req.GetPageToken(),
		orderBy: req.GetOrderBy(),
		params:  []string{req.GetFilter()},
	})
	if err != nil {
		return nil, err
	}
	res, err := s.conns.ListPage(ctx, caller, connsdomain.ListQuery{Filter: req.GetFilter(), OrderBy: req.GetOrderBy(), Page: plan.Page})
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	out := &telescopev1.ListConnectionsResponse{Connections: make([]*telescopev1.Connection, 0, len(res.Items))}
	for _, c := range res.Items {
		out.Connections = append(out.Connections, toProtoConnection(c))
	}
	out.NextPageToken, out.TotalSize = plan.next(len(res.Items), res.Total)
	return out, nil
}

func (s *connectionService) GetConnection(ctx context.Context, req *telescopev1.GetConnectionRequest) (*telescopev1.Connection, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	c, err := s.conns.Get(ctx, caller, req.GetSlug())
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	return toProtoConnection(c), nil
}

func (s *connectionService) CreateConnection(ctx context.Context, req *telescopev1.CreateConnectionRequest) (*telescopev1.Connection, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	in := fromProtoConnection(req.GetConnection(), nil)
	in.Unchecked = req.GetUncheckedSecrets()
	ctx = conditional.WithValidateOnly(ctx, req.GetValidateOnly())
	c, fieldErrs, err := s.conns.Create(ctx, caller, in)
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	if len(fieldErrs) > 0 {
		return nil, fieldViolations(fieldErrs, connectionFieldPath("connection", in.Kind))
	}
	return toProtoConnection(c), nil
}

func (s *connectionService) UpdateConnection(ctx context.Context, req *telescopev1.UpdateConnectionRequest) (*telescopev1.Connection, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	sent := req.GetConnection()
	m, err := requestMask(sent, req.GetUpdateMask(), "connection")
	if err != nil {
		return nil, err
	}
	in := fromProtoConnection(withMaskedBranches(sent, m), m.covers)
	in.Etag, in.Unchecked = sent.GetEtag(), req.GetUncheckedSecrets()
	ctx = conditional.WithValidateOnly(ctx, req.GetValidateOnly())
	ctx = managed.WithIgnore(ctx, req.GetIgnoreManager())
	c, fieldErrs, err := s.conns.Update(ctx, caller, sent.GetSlug(), in, connectionPatchMask(m), connsdomain.RetargetIfPermitted)
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	if len(fieldErrs) > 0 {
		return nil, fieldViolations(fieldErrs, connectionFieldPath("connection", in.Kind))
	}
	return toProtoConnection(c), nil
}

func (s *connectionService) DeleteConnection(ctx context.Context, req *telescopev1.DeleteConnectionRequest) (*emptypb.Empty, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	ctx = conditional.WithValidateOnly(ctx, req.GetValidateOnly())
	ctx = managed.WithIgnore(ctx, req.GetIgnoreManager())
	n, err := s.conns.Delete(ctx, caller, req.GetSlug(), req.GetEtag())
	if n > 0 {
		err = &connectionInUse{count: n}
	}
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	return &emptypb.Empty{}, nil
}

func (s *connectionService) TestConnection(ctx context.Context, req *telescopev1.TestConnectionRequest) (*telescopev1.TestConnectionResponse, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	sent := req.GetConnection()
	if req.GetSlug() == "" && sent == nil {
		return nil, invalidArgument(map[string]string{"slug": "set slug, connection or both"})
	}
	var in connsdomain.Input
	if sent != nil {
		if sent.GetConfig() == nil {
			return nil, invalidArgument(map[string]string{"connection": "set one config branch"})
		}
		in = fromProtoConnection(sent, nil)
	}
	var res datasources.TestConnectionResult
	var fieldErrs map[string]string
	switch {
	case req.GetSlug() == "":
		res, fieldErrs, err = s.tester.TestDraftConnection(ctx, caller, in.Kind, servicesdomain.ConnectionOverrides{Data: in.Data, Secrets: in.Secrets})
	case sent == nil:
		res, fieldErrs, err = s.tester.TestExistingConnection(ctx, caller, req.GetSlug(), servicesdomain.ConnectionOverrides{}, connsdomain.RetargetIfPermitted)
	default:
		res, fieldErrs, err = s.testOverStored(ctx, caller, req.GetSlug(), in)
	}
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	if len(fieldErrs) > 0 {
		return nil, fieldViolations(fieldErrs, connectionFieldPath("connection", in.Kind))
	}
	if !res.Result {
		msg := res.Error
		if msg == "" {
			msg = "the data source did not answer"
		}
		return nil, s.fail(ctx, &connectionTestFailed{message: msg})
	}
	return &telescopev1.TestConnectionResponse{
		MatchedContexts: matchedContexts(res.MatchedContexts),
		TotalContexts:   int32(res.TotalContexts),
	}, nil
}

func (s *connectionService) testOverStored(ctx context.Context, caller model.Principal, slug string, in connsdomain.Input) (datasources.TestConnectionResult, map[string]string, error) {
	stored, err := s.conns.Get(ctx, caller, slug)
	if err != nil {
		return datasources.TestConnectionResult{}, nil, err
	}
	if stored.Kind != in.Kind {
		return datasources.TestConnectionResult{}, map[string]string{"data": fmt.Sprintf("the connection is %s, the settings are %s", stored.Kind, in.Kind)}, nil
	}
	return s.tester.TestExistingConnection(ctx, caller, slug, servicesdomain.ConnectionOverrides{Data: in.Data, Secrets: in.Secrets}, connsdomain.RetargetIfPermitted)
}

func matchedContexts(in []datasources.MatchedContext) []string {
	out := make([]string, len(in))
	for i, c := range in {
		out[i] = c.Name
	}
	return out
}

func joinFieldErrors(fieldErrs map[string]string) string {
	keys := make([]string, 0, len(fieldErrs))
	for k := range fieldErrs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+": "+fieldErrs[k])
	}
	return strings.Join(parts, "; ")
}

func (s *connectionService) ListConnectionDatabases(ctx context.Context, req *telescopev1.ListConnectionDatabasesRequest) (*telescopev1.ListConnectionDatabasesResponse, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	plan, page, err := s.planNames(ctx, "ListConnectionDatabases", req.GetPageSize(), req.GetPageToken(), req.GetOrderBy(),
		req.GetConnection(), req.GetCatalog(), req.GetFilter())
	if err != nil {
		return nil, err
	}
	names, fieldErrs, err := s.tester.ListDatabases(ctx, caller, servicesdomain.BrowseInput{Connection: req.GetConnection(), Catalog: req.GetCatalog()})
	if err := s.browseFailed(ctx, err, fieldErrs); err != nil {
		return nil, err
	}
	all := make([]*telescopev1.ConnectionDatabase, len(names))
	for i, n := range names {
		all[i] = &telescopev1.ConnectionDatabase{Name: n}
	}
	matched, err := keepInMemory(servicesdomain.DatabaseFilter, req.GetFilter(), req.GetOrderBy(), all)
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	window := pageOf(matched, page)
	out := &telescopev1.ListConnectionDatabasesResponse{ConnectionDatabases: window}
	out.NextPageToken, out.TotalSize = plan.next(len(window), len(matched))
	return out, nil
}

func (s *connectionService) ListConnectionTables(ctx context.Context, req *telescopev1.ListConnectionTablesRequest) (*telescopev1.ListConnectionTablesResponse, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	plan, page, err := s.planNames(ctx, "ListConnectionTables", req.GetPageSize(), req.GetPageToken(), req.GetOrderBy(),
		req.GetConnection(), req.GetCatalog(), req.GetDatabase(), req.GetFilter())
	if err != nil {
		return nil, err
	}
	names, fieldErrs, err := s.tester.ListTables(ctx, caller, servicesdomain.BrowseInput{
		Connection: req.GetConnection(), Catalog: req.GetCatalog(), Database: req.GetDatabase(),
	})
	if err := s.browseFailed(ctx, err, fieldErrs); err != nil {
		return nil, err
	}
	all := make([]*telescopev1.ConnectionTable, len(names))
	for i, n := range names {
		all[i] = &telescopev1.ConnectionTable{Name: n}
	}
	matched, err := keepInMemory(servicesdomain.TableFilter, req.GetFilter(), req.GetOrderBy(), all)
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	window := pageOf(matched, page)
	out := &telescopev1.ListConnectionTablesResponse{ConnectionTables: window}
	out.NextPageToken, out.TotalSize = plan.next(len(window), len(matched))
	return out, nil
}

func (s *connectionService) GetConnectionTable(ctx context.Context, req *telescopev1.GetConnectionTableRequest) (*telescopev1.ConnectionTable, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	if req.GetConnection() == "" {
		return nil, invalidArgument(map[string]string{"connection": "required"})
	}
	cols, fieldErrs, err := s.tester.GetTable(ctx, caller, servicesdomain.BrowseInput{
		Connection: req.GetConnection(), Catalog: req.GetCatalog(), Database: req.GetDatabase(), Table: req.GetTable(),
	})
	if err := s.browseFailed(ctx, err, fieldErrs); err != nil {
		return nil, err
	}
	out := &telescopev1.ConnectionTable{Name: req.GetTable(), Columns: make([]*telescopev1.Column, 0, len(cols))}
	for _, c := range cols {
		out.Columns = append(out.Columns, &telescopev1.Column{
			Name:         c.Name,
			DisplayName:  c.DisplayName,
			Type:         c.Type,
			Autocomplete: c.Autocomplete,
			Suggest:      c.Suggest,
			JsonString:   c.JSONString,
			GroupBy:      c.GroupBy,
			Facet:        c.Facet,
			Description:  c.Description,
		})
	}
	return out, nil
}

func (s *connectionService) planNames(ctx context.Context, method string, size int32, token, orderBy, connection string, params ...string) (listPlan, listing.Page, error) {
	if connection == "" {
		return listPlan{}, listing.Page{}, invalidArgument(map[string]string{"connection": "required"})
	}
	plan, err := planList(listRequest{
		method:  method,
		size:    size,
		token:   token,
		orderBy: orderBy,
		params:  append([]string{connection}, params...),
	})
	if err != nil {
		return listPlan{}, listing.Page{}, err
	}
	page, err := plan.Page.Normalize()
	if err != nil {
		return listPlan{}, listing.Page{}, s.fail(ctx, err)
	}
	return plan, page, nil
}

func (s *connectionService) browseFailed(ctx context.Context, err error, fieldErrs map[string]string) error {
	if err != nil {
		var dsErr *servicesdomain.DataSourceError
		if errors.As(err, &dsErr) {
			return s.fail(ctx, &connectionBrowseFailed{message: dsErr.Error()})
		}
		return s.fail(ctx, err)
	}
	if len(fieldErrs) > 0 {
		return invalidArgument(fieldErrs)
	}
	return nil
}
