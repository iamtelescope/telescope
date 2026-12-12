package services_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	connsdomain "github.com/iamtelescope/telescope/internal/domain/connections"
	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/store"
)

type fakeInspector struct {
	fakeDS
	asked  int
	target datasources.InspectTarget
}

func (f *fakeInspector) Inspect(_ context.Context, _ json.RawMessage, target datasources.InspectTarget) ([]datasources.StatusBlock, error) {
	f.asked++
	f.target = target
	return []datasources.StatusBlock{
		{Key: "server", Title: "Server", Items: []datasources.StatusItem{{Label: "Version", Value: "25.12"}}},
		{Key: "running", Title: "Queries", Items: []datasources.StatusItem{}, Error: "no access"},
	}, nil
}

func (f *fakeInspector) PoolStatus(json.RawMessage) (datasources.PoolStatus, error) {
	used := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	return datasources.PoolStatus{Open: true, InUse: 2, Idle: 1, MaxOpen: 100, Queries: 2, LastUsedAt: &used}, nil
}

type statusEnvelope struct {
	Result bool               `json:"result"`
	Data   datasources.Status `json:"data"`
	Errors []string           `json:"errors"`
}

func getStatus(t *testing.T, s *fakeStore, admin bool) statusEnvelope {
	t.Helper()
	w := httptest.NewRecorder()
	newEngine(s, 7, admin).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/ui/v1/connections/ch/status", nil))
	require.Equal(t, http.StatusOK, w.Code)
	var env statusEnvelope
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &env), w.Body.String())
	return env
}

func TestStatus_ThePoolAndWhatTheDataSourceSays(t *testing.T) {
	ds := &fakeInspector{}
	kind := registerFakeDS(t, ds)
	env := getStatus(t, browseStore(kind), true)
	require.True(t, env.Result, "%v", env.Errors)

	assert.Equal(t, kind, env.Data.Kind)
	require.NotNil(t, env.Data.Pool)
	assert.True(t, env.Data.Pool.Open)
	assert.Equal(t, 2, env.Data.Pool.InUse)
	assert.Equal(t, 100, env.Data.Pool.MaxOpen)
	require.Len(t, env.Data.Blocks, 2)
	assert.Equal(t, "25.12", env.Data.Blocks[0].Items[0].Value)
	assert.Equal(t, "no access", env.Data.Blocks[1].Error, "a block that failed does not fail the page")
	assert.Nil(t, ds.target.Source, "a connection has no table to look at")
}

func TestStatus_AKindWithNothingToSay(t *testing.T) {
	env := getStatus(t, browseStore(registerFakeDS(t, &fakeDS{})), true)
	require.True(t, env.Result, "%v", env.Errors)
	assert.Nil(t, env.Data.Pool, "no pool is not a closed pool")
	assert.Empty(t, env.Data.Blocks)
}

func TestStatus_NeedsEditOnTheConnection(t *testing.T) {
	ds := &fakeInspector{}
	s := browseStore(registerFakeDS(t, ds))

	env := getStatus(t, s, false)
	assert.False(t, env.Result)
	assert.Equal(t, []string{connsdomain.NotFoundMessage}, env.Errors, "a connection the caller cannot see is not there")

	for _, role := range []string{"tlsc-user", "tlsc-viewer"} {
		s.rbacBinds = []store.ConnectionRoleBinding{{ID: 1, ConnectionID: 1, UserID: ptr(int64(7)), Role: role}}
		env = getStatus(t, s, false)
		assert.False(t, env.Result, "%s is not enough", role)
	}
	assert.Zero(t, ds.asked, "the data source is not asked for a caller who may not edit")

	s.rbacBinds = []store.ConnectionRoleBinding{{ID: 1, ConnectionID: 1, UserID: ptr(int64(7)), Role: "tlsc-editor"}}
	env = getStatus(t, s, false)
	assert.True(t, env.Result, "edit is enough: %v", env.Errors)
	assert.Equal(t, 1, ds.asked)
}
