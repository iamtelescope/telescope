package services_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	connsdomain "github.com/iamtelescope/telescope/internal/domain/connections"
	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/store"
)

type fakeBrowser struct {
	fakeDS
	databases []string
	tables    []string
	listErr   error
	listFE    datasources.FieldErrors
	asked     []string
}

func (f *fakeBrowser) ListDatabases(_ context.Context, _ json.RawMessage, catalog string) ([]string, datasources.FieldErrors, error) {
	f.asked = []string{catalog}
	return f.databases, f.listFE, f.listErr
}

func (f *fakeBrowser) ListTables(_ context.Context, _ json.RawMessage, catalog, database string) ([]string, datasources.FieldErrors, error) {
	f.asked = []string{catalog, database}
	return f.tables, f.listFE, f.listErr
}

type namesEnvelope struct {
	Result bool `json:"result"`
	Data   struct {
		Items []string `json:"items"`
		Total int      `json:"total"`
	} `json:"data"`
	Errors     []string `json:"errors"`
	Validation struct {
		Result  bool              `json:"result"`
		Columns map[string]string `json:"columns"`
	} `json:"validation"`
}

func get(t *testing.T, s *fakeStore, admin bool, path string) namesEnvelope {
	t.Helper()
	w := httptest.NewRecorder()
	newEngine(s, 7, admin).ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	require.Equal(t, http.StatusOK, w.Code)
	var env namesEnvelope
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &env), w.Body.String())
	return env
}

func browseStore(kind string) *fakeStore {
	return &fakeStore{conn: store.Connection{ID: 1, Slug: "ch", Kind: kind, Data: json.RawMessage(`{}`)}}
}

func TestBrowse_DatabasesAreSearchedAndPaged(t *testing.T) {
	ds := &fakeBrowser{databases: []string{"default", "logs", "logs_archive", "system"}}
	s := browseStore(registerFakeDS(t, ds))

	env := get(t, s, true, "/ui/v1/connections/ch/databases")
	require.True(t, env.Result, env.Errors)
	assert.Equal(t, []string{"default", "logs", "logs_archive", "system"}, env.Data.Items)
	assert.Equal(t, 4, env.Data.Total)

	env = get(t, s, true, "/ui/v1/connections/ch/databases?q=LOGS&limit=1&offset=1&catalog=hive")
	assert.Equal(t, []string{"logs_archive"}, env.Data.Items)
	assert.Equal(t, 2, env.Data.Total, "the total counts every match, not the page")
	assert.Equal(t, []string{"hive"}, ds.asked)

	env = get(t, s, true, "/ui/v1/connections/ch/databases?offset=10")
	assert.Equal(t, []string{}, env.Data.Items)
}

func TestBrowse_TablesOfADatabase(t *testing.T) {
	ds := &fakeBrowser{tables: []string{"events", "requests"}}
	s := browseStore(registerFakeDS(t, ds))

	env := get(t, s, true, "/ui/v1/connections/ch/tables?database=logs")
	require.True(t, env.Result, env.Errors)
	assert.Equal(t, []string{"events", "requests"}, env.Data.Items)
	assert.Equal(t, []string{"", "logs"}, ds.asked)

	ds.listFE = datasources.FieldErrors{"database": "This field may not be blank."}
	env = get(t, s, true, "/ui/v1/connections/ch/tables")
	assert.False(t, env.Validation.Result)
	assert.Equal(t, "This field may not be blank.", env.Validation.Columns["database"])
}

func TestBrowse_ATableWithItsColumns(t *testing.T) {
	ds := &fakeBrowser{fakeDS: fakeDS{schemaOut: []datasources.SchemaColumn{{Name: "ts", Type: "DateTime"}}}}
	s := browseStore(registerFakeDS(t, ds))

	w := httptest.NewRecorder()
	newEngine(s, 7, true).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/ui/v1/connections/ch/table?database=logs&table=events", nil))
	var env struct {
		Result bool                       `json:"result"`
		Data   []datasources.SchemaColumn `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &env))
	require.True(t, env.Result, w.Body.String())
	assert.Equal(t, []datasources.SchemaColumn{{Name: "ts", Type: "DateTime"}}, env.Data)
	assert.JSONEq(t, `{"catalog":"","database":"logs","table":"events"}`, string(ds.schemaBody))
}

func TestBrowse_OnlyKindsWithDatabases(t *testing.T) {
	s := browseStore(registerFakeDS(t, &fakeDS{}))
	env := get(t, s, true, "/ui/v1/connections/ch/databases")
	assert.False(t, env.Validation.Result)
	assert.Contains(t, env.Validation.Columns["connection"], "has no databases and tables")
}

func TestBrowse_NeedsUseOnTheConnection(t *testing.T) {
	ds := &fakeBrowser{databases: []string{"secret_db"}}
	s := browseStore(registerFakeDS(t, ds))
	env := get(t, s, false, "/ui/v1/connections/ch/databases")
	assert.False(t, env.Result)
	assert.Equal(t, []string{connsdomain.NotFoundMessage}, env.Errors, "a connection the caller cannot use is not there")
	assert.Nil(t, ds.asked, "the data source is not asked")

	s.rbacBinds = []store.ConnectionRoleBinding{{ID: 1, ConnectionID: 1, UserID: ptr(int64(7)), Role: "tlsc-user"}}
	env = get(t, s, false, "/ui/v1/connections/ch/databases")
	assert.True(t, env.Result, "use is enough: %v", env.Errors)
}

func TestBrowse_TheDataSourceError(t *testing.T) {
	ds := &fakeBrowser{listErr: errors.New("code: 81, Database nope does not exist")}
	s := browseStore(registerFakeDS(t, ds))
	env := get(t, s, true, "/ui/v1/connections/ch/tables?database=nope")
	assert.False(t, env.Result)
	assert.Equal(t, []string{"code: 81, Database nope does not exist"}, env.Errors)
}

func ptr[T any](v T) *T { return &v }
