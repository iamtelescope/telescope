package grpcapi

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/domain/model"
	servicesdomain "github.com/iamtelescope/telescope/internal/domain/services"
)

type fakeBrowse struct {
	servicesdomain.Service
	names  []string
	cols   []datasources.SchemaColumn
	fe     datasources.FieldErrors
	err    error
	asked  servicesdomain.BrowseInput
	called int
}

func (f *fakeBrowse) ListDatabases(_ context.Context, _ model.Principal, in servicesdomain.BrowseInput) ([]string, datasources.FieldErrors, error) {
	f.asked, f.called = in, f.called+1
	return f.names, f.fe, f.err
}

func (f *fakeBrowse) ListTables(_ context.Context, _ model.Principal, in servicesdomain.BrowseInput) ([]string, datasources.FieldErrors, error) {
	f.asked, f.called = in, f.called+1
	return f.names, f.fe, f.err
}

func (f *fakeBrowse) GetTable(_ context.Context, _ model.Principal, in servicesdomain.BrowseInput) ([]datasources.SchemaColumn, datasources.FieldErrors, error) {
	f.asked, f.called = in, f.called+1
	return f.cols, f.fe, f.err
}

func browseCtx() context.Context {
	return common.WithUserInfo(context.Background(), &common.UserInfo{ID: 7, Username: "alice"})
}

func TestListConnectionTables_FiltersAndPages(t *testing.T) {
	fake := &fakeBrowse{names: []string{"events", "events_local", "requests", "requests_local"}}
	s := &connectionService{tester: fake}
	req := &telescopev1.ListConnectionTablesRequest{
		Connection: "ch", Database: "logs", Filter: `name ~ "_local$"`, OrderBy: "name desc", PageSize: 1,
	}
	first, err := s.ListConnectionTables(browseCtx(), req)
	require.NoError(t, err)
	assert.Equal(t, "requests_local", first.GetConnectionTables()[0].GetName())
	assert.Equal(t, int32(2), first.GetTotalSize())
	assert.Equal(t, servicesdomain.BrowseInput{Connection: "ch", Database: "logs"}, fake.asked)

	req.PageToken = first.GetNextPageToken()
	second, err := s.ListConnectionTables(browseCtx(), req)
	require.NoError(t, err)
	assert.Equal(t, "events_local", second.GetConnectionTables()[0].GetName())
	assert.Empty(t, second.GetNextPageToken())

	req.Database = "other"
	_, err = s.ListConnectionTables(browseCtx(), req)
	assert.Equal(t, codes.InvalidArgument, status.Code(err), "a token belongs to its database")
}

func TestListConnectionDatabases_NeedsAConnection(t *testing.T) {
	fake := &fakeBrowse{}
	s := &connectionService{tester: fake}
	_, err := s.ListConnectionDatabases(browseCtx(), &telescopev1.ListConnectionDatabasesRequest{})
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
	assert.Zero(t, fake.called)
}

func TestGetConnectionTable_ColumnsAsASourceTakesThem(t *testing.T) {
	fake := &fakeBrowse{cols: []datasources.SchemaColumn{{Name: "body", Type: "String", Suggest: true, Autocomplete: true, Description: "The message"}}}
	s := &connectionService{tester: fake}
	out, err := s.GetConnectionTable(browseCtx(), &telescopev1.GetConnectionTableRequest{
		Connection: "sr", Catalog: "hive", Database: "logs", Table: "events",
	})
	require.NoError(t, err)
	assert.Equal(t, "events", out.GetName())
	require.Len(t, out.GetColumns(), 1)
	assert.Equal(t, "body", out.GetColumns()[0].GetName())
	assert.True(t, out.GetColumns()[0].GetAutocomplete())
	assert.Equal(t, "The message", out.GetColumns()[0].GetDescription())
	assert.Equal(t, servicesdomain.BrowseInput{Connection: "sr", Catalog: "hive", Database: "logs", Table: "events"}, fake.asked)
}

func TestBrowse_Errors(t *testing.T) {
	cases := map[string]struct {
		fake   *fakeBrowse
		code   codes.Code
		reason telescopev1.ErrorReason
	}{
		"not found":   {fake: &fakeBrowse{err: servicesdomain.ErrConnectionNotFound}, code: codes.NotFound},
		"forbidden":   {fake: &fakeBrowse{err: servicesdomain.ErrInsufficientPermissions}, code: codes.PermissionDenied},
		"wrong kind":  {fake: &fakeBrowse{fe: datasources.FieldErrors{"connection": "a docker connection has no databases and tables"}}, code: codes.InvalidArgument},
		"data source": {fake: &fakeBrowse{err: &servicesdomain.DataSourceError{Err: errors.New("Database nope does not exist")}}, code: codes.Unavailable, reason: telescopev1.ErrorReason_DATA_SOURCE_ERROR},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			s := &connectionService{tester: tc.fake}
			_, err := s.ListConnectionDatabases(browseCtx(), &telescopev1.ListConnectionDatabasesRequest{Connection: "c"})
			st := status.Convert(err)
			assert.Equal(t, tc.code, st.Code(), st.Message())
			if tc.reason != telescopev1.ErrorReason_ERROR_REASON_UNSPECIFIED {
				var info *errdetails.ErrorInfo
				for _, d := range st.Details() {
					if i, ok := d.(*errdetails.ErrorInfo); ok {
						info = i
					}
				}
				require.NotNil(t, info)
				assert.Equal(t, tc.reason.String(), info.GetReason())
				assert.Contains(t, st.Message(), "Database nope does not exist")
			}
		})
	}
}
