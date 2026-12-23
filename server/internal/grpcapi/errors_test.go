package grpcapi

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	connsdomain "github.com/iamtelescope/telescope/internal/domain/connections"
	"github.com/iamtelescope/telescope/internal/domain/listing"
	querydomain "github.com/iamtelescope/telescope/internal/domain/query"
	servicesdomain "github.com/iamtelescope/telescope/internal/domain/services"
	sourcesdomain "github.com/iamtelescope/telescope/internal/domain/sources"
)

func reasonOf(t *testing.T, err error) *errdetails.ErrorInfo {
	t.Helper()
	for _, d := range status.Convert(err).Details() {
		if info, ok := d.(*errdetails.ErrorInfo); ok {
			return info
		}
	}
	return nil
}

func TestErrorTables(t *testing.T) {
	wrapped := func(err error) error { return fmt.Errorf("context: %w", err) }
	cases := []struct {
		name   string
		table  errorTable
		err    error
		code   codes.Code
		reason string
	}{
		{"connection not found", connectionErrors, connsdomain.ErrNotFound, codes.NotFound, ""},
		{"test: connection not found", connectionErrors, servicesdomain.ErrConnectionNotFound, codes.NotFound, ""},
		{"connection permission", connectionErrors, connsdomain.ErrInsufficientPermissions, codes.PermissionDenied, ""},
		{"test: permission", connectionErrors, servicesdomain.ErrInsufficientPermissions, codes.PermissionDenied, ""},
		{"connection slug taken", connectionErrors, connsdomain.ErrSlugTaken, codes.AlreadyExists, "ALREADY_EXISTS"},
		{"in use", connectionErrors, &connectionInUse{count: 2}, codes.FailedPrecondition, "CONNECTION_IN_USE"},
		{"secrets", connectionErrors, wrapped(connsdomain.ErrSecretsUnavailable), codes.FailedPrecondition, "SECRETS_UNAVAILABLE"},
		{"test failed", connectionErrors, &connectionTestFailed{message: "refused"}, codes.FailedPrecondition, "CONNECTION_TEST_FAILED"},
		{"data source", connectionErrors, &servicesdomain.DataSourceError{Err: errors.New("dial tcp: refused")}, codes.FailedPrecondition, "CONNECTION_TEST_FAILED"},
		{"unsupported kind", connectionErrors, connsdomain.ErrUnsupportedKind, codes.Internal, ""},
		{"listing", connectionErrors, listing.Invalid("q", "too long"), codes.InvalidArgument, ""},
		{"other", connectionErrors, errors.New("pq: secret detail"), codes.Internal, ""},
		{"source not found", sourceErrors, sourcesdomain.ErrNotFound, codes.NotFound, ""},
		{"source permission", sourceErrors, sourcesdomain.ErrInsufficientPermissions, codes.PermissionDenied, ""},
		{"source slug taken", sourceErrors, sourcesdomain.ErrSlugTaken, codes.AlreadyExists, "ALREADY_EXISTS"},
		{"source other", sourceErrors, errors.New("boom"), codes.Internal, ""},
		{"query: data source failed", queryErrors, &sourcesdomain.DataSourceError{Err: errors.New("memory limit")}, codes.Unavailable, "DATA_SOURCE_ERROR"},
		{"query: view changed", queryErrors, querydomain.ErrViewChanged, codes.Aborted, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := c.table.status(context.Background(), discard, c.err)
			assert.Equal(t, c.code, status.Code(err))
			info := reasonOf(t, err)
			if c.reason == "" {
				assert.Nil(t, info)
				return
			}
			require.NotNil(t, info)
			assert.Equal(t, c.reason, info.Reason)
			assert.Equal(t, "telescope", info.Domain)
		})
	}
}

func TestErrorTables_Details(t *testing.T) {
	err := connectionErrors.status(context.Background(), discard, &connectionInUse{count: 3})
	assert.Equal(t, "3", reasonOf(t, err).Metadata["source_count"])

	err = connectionErrors.status(context.Background(), discard, &servicesdomain.DataSourceError{Err: errors.New("dial tcp: refused")})
	assert.Equal(t, "dial tcp: refused", status.Convert(err).Message(), "the data source's own error is the message")

	err = connectionErrors.status(context.Background(), discard, errors.New("pq: secret detail"))
	assert.NotContains(t, err.Error(), "secret detail")

	err = connectionErrors.status(context.Background(), discard, listing.Invalid("q", "too long"))
	assert.Equal(t, "query", violationField(t, err), "domain list keys are named as in the request")

	passed := status.Error(codes.Unauthenticated, "x")
	assert.Equal(t, passed, connectionErrors.status(context.Background(), discard, passed))
	assert.NoError(t, connectionErrors.status(context.Background(), discard, nil))
}

func TestFieldViolations_UsesRequestPaths(t *testing.T) {
	err := fieldViolations(map[string]string{"host": "host is required", "name": "name is required"},
		connectionFieldPath("connection", "clickhouse"))
	got := maskViolation(t, err)
	assert.Equal(t, map[string]string{
		"connection.clickhouse.host": "host is required",
		"connection.name":            "name is required",
	}, got)
}
