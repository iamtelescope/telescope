package integration

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/testutil"
)

func genericSource(slug, connection string) *telescopev1.Source {
	src := clickhouseSource(slug, "Regions", connection)
	src.Type = telescopev1.SourceType_SOURCE_TYPE_GENERIC
	ch := src.GetClickhouse()
	ch.TimeColumn = ""
	ch.Columns = []*telescopev1.Column{{Name: "key", Type: "String"}, {Name: "value", Type: "String"}}
	ch.DefaultChosenColumns = []string{"value"}
	return src
}

func scopedSource(slug, connection, values string) *telescopev1.Source {
	src := clickhouseSource(slug, "Scoped", connection)
	ch := src.GetClickhouse()
	ch.Columns = append(ch.Columns,
		&telescopev1.Column{Name: "cluster", Type: "String"},
		&telescopev1.Column{Name: "level", Type: "String"},
		&telescopev1.Column{Name: "region", Type: "String"},
	)
	ch.Scope = []*telescopev1.ScopeField{
		{Column: "level", Required: true, Values: &telescopev1.ScopeField_List{List: &telescopev1.ScopeValueList{Values: []string{"info", "error"}}}},
		{Column: "region", Values: &telescopev1.ScopeField_Source{Source: &telescopev1.ScopeValueSource{Source: values, Column: "value", Filter: "key = 'region'", LetterCase: telescopev1.ScopeValueCase_SCOPE_VALUE_CASE_LOWER}}},
		{Column: "cluster"},
	}
	ch.GraphWindow = durationpb.New(2 * time.Hour)
	ch.GraphParallelQueries = 4
	return src
}

func TestGRPCSources_TypeScopeAndGraphSettings(t *testing.T) {
	s := requireStore(t)
	c := newAccountClients(t, newRBACClients(t, s))
	query := telescopev1.NewQueryServiceClient(testutil.NewGRPC(t, s).Conn)
	_, admin := grpcAdmin(t, s)

	conn, generic, logs := testutil.UniqueSlug(t, "scc"), testutil.UniqueSlug(t, "scg"), testutil.UniqueSlug(t, "scl")
	dropConnection(t, c.grpcClients, admin, conn)
	dropSource(t, c.grpcClients, admin, generic)
	dropSource(t, c.grpcClients, admin, logs)
	_, err := c.conns.CreateConnection(admin, &telescopev1.CreateConnectionRequest{Connection: clickhouseConnection(conn, "Scope")})
	require.NoError(t, err)

	made, err := c.sources.CreateSource(admin, &telescopev1.CreateSourceRequest{Source: genericSource(generic, conn)})
	require.NoError(t, err)
	assert.Equal(t, telescopev1.SourceType_SOURCE_TYPE_GENERIC, made.GetType())
	assert.False(t, made.GetSupportRawQuery())

	sent := scopedSource(logs, conn, generic)
	made, err = c.sources.CreateSource(admin, &telescopev1.CreateSourceRequest{Source: sent})
	require.NoError(t, err)
	assert.Equal(t, telescopev1.SourceType_SOURCE_TYPE_LOGS, made.GetType(), "logs when the type is not set")
	get := func() *telescopev1.ClickHouseSource {
		got, err := c.sources.GetSource(admin, &telescopev1.GetSourceRequest{Slug: logs})
		require.NoError(t, err)
		return got.GetClickhouse()
	}
	stored := get()
	assert.Empty(t, cmpDiff(
		&telescopev1.ClickHouseSource{Scope: sent.GetClickhouse().GetScope()},
		&telescopev1.ClickHouseSource{Scope: stored.GetScope()},
	))
	assert.Equal(t, 2*time.Hour, stored.GetGraphWindow().AsDuration())
	assert.EqualValues(t, 4, stored.GetGraphParallelQueries())

	update := func(ch *telescopev1.ClickHouseSource, paths ...string) error {
		_, err := c.sources.UpdateSource(admin, &telescopev1.UpdateSourceRequest{
			Source:     &telescopev1.Source{Slug: logs, Config: &telescopev1.Source_Clickhouse{Clickhouse: ch}},
			UpdateMask: &fieldmaskpb.FieldMask{Paths: paths},
		})
		return err
	}
	require.NoError(t, update(&telescopev1.ClickHouseSource{Table: "events2"}, "clickhouse.table"))
	assert.Len(t, get().GetScope(), 3, "a change of another field keeps the scope")
	assert.Equal(t, 2*time.Hour, get().GetGraphWindow().AsDuration())
	require.NoError(t, update(&telescopev1.ClickHouseSource{GraphWindow: durationpb.New(5 * time.Minute)}, "clickhouse.graph_window"))
	assert.Equal(t, 5*time.Minute, get().GetGraphWindow().AsDuration())
	assert.EqualValues(t, 4, get().GetGraphParallelQueries())
	require.NoError(t, update(&telescopev1.ClickHouseSource{}, "clickhouse.graph_window"))
	assert.Nil(t, get().GetGraphWindow(), "named in the mask and not set: the default again")
	err = update(&telescopev1.ClickHouseSource{GraphWindow: durationpb.New(1500 * time.Millisecond)}, "clickhouse.graph_window")
	assert.Contains(t, violations(t, err), "source.clickhouse.graph_window")
	assert.Equal(t, codes.InvalidArgument, status.Code(update(&telescopev1.ClickHouseSource{GraphParallelQueries: 17}, "clickhouse.graph_parallel_queries")))
	err = update(&telescopev1.ClickHouseSource{Scope: []*telescopev1.ScopeField{{Column: "gone"}}}, "clickhouse.scope")
	assert.Contains(t, violations(t, err), "source.clickhouse.scope")

	_, err = c.sources.UpdateSource(admin, &telescopev1.UpdateSourceRequest{
		Source: &telescopev1.Source{Slug: logs, Type: telescopev1.SourceType_SOURCE_TYPE_GENERIC, Name: "Other"}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"name"}},
	})
	assert.Contains(t, violations(t, err), "source.type")

	values, err := query.QueryScopeValues(admin, &telescopev1.QueryScopeValuesRequest{Source: logs, Column: "level"})
	require.NoError(t, err)
	assert.Equal(t, []string{"info", "error"}, values.GetValues())
	assert.EqualValues(t, 2, values.GetTotal())
	values, err = query.QueryScopeValues(admin, &telescopev1.QueryScopeValuesRequest{Source: logs, Column: "level", Search: "ERR"})
	require.NoError(t, err)
	assert.Equal(t, []string{"error"}, values.GetValues())
	values, err = query.QueryScopeValues(admin, &telescopev1.QueryScopeValuesRequest{Source: logs, Column: "cluster"})
	require.NoError(t, err)
	assert.Empty(t, values.GetValues())
	_, err = query.QueryScopeValues(admin, &telescopev1.QueryScopeValuesRequest{Source: logs, Column: "body"})
	assert.Contains(t, violations(t, err), "column")

	_, err = query.QueryKubernetesScope(admin, &telescopev1.QueryKubernetesScopeRequest{Source: logs})
	assert.Equal(t, codes.FailedPrecondition, status.Code(err), "only a Kubernetes source has this")

	read := func(source string, scope map[string]string) error {
		_, err := query.QueryLogs(admin, &telescopev1.QueryLogsRequest{
			Source: source, Spec: &telescopev1.QueryLogsRequest_Query{Query: &telescopev1.LogQuery{Columns: proto.String("body"), ContextColumns: scope}},
		})
		return err
	}
	assert.Contains(t, violations(t, read(logs, nil))["context_columns"], "requires a value for: level")
	assert.Contains(t, violations(t, read(logs, map[string]string{"level": "debug"}))["context_columns"], "not in the list")
	open := proto.Clone(get().GetScope()[0]).(*telescopev1.ScopeField)
	open.AllowOtherValues = true
	require.NoError(t, update(&telescopev1.ClickHouseSource{Scope: append([]*telescopev1.ScopeField{open}, get().GetScope()[1:]...)}, "clickhouse.scope"))
	assert.NotContains(t, read(logs, map[string]string{"level": "debug"}).Error(), "not in the list", "a list that allows other values takes them")
	require.NoError(t, update(&telescopev1.ClickHouseSource{OrderBy: "toStartOfHour(ts) DESC, ts DESC"}, "clickhouse.order_by"))
	assert.Equal(t, "toStartOfHour(ts) DESC, ts DESC", get().GetOrderBy())
	assert.Len(t, get().GetScope(), 3, "a change of the order keeps the scope")
	require.NoError(t, update(&telescopev1.ClickHouseSource{}, "clickhouse.order_by"))
	assert.Empty(t, get().GetOrderBy())
	_, err = query.QueryHistogram(admin, &telescopev1.QueryHistogramRequest{Source: logs, Spec: &telescopev1.QueryHistogramRequest_Query{Query: &telescopev1.HistogramQuery{}}})
	assert.Contains(t, violations(t, err), "context_columns")

	withTime := testutil.UniqueSlug(t, "sct")
	dropSource(t, c.grpcClients, admin, withTime)
	timed := clickhouseSource(withTime, "Generic with a time", conn)
	timed.Type = telescopev1.SourceType_SOURCE_TYPE_GENERIC
	_, err = c.sources.CreateSource(admin, &telescopev1.CreateSourceRequest{Source: timed})
	require.NoError(t, err)
	assert.Equal(t, codes.FailedPrecondition, status.Code(read(generic, nil)))
	assert.Equal(t, codes.FailedPrecondition, status.Code(read(withTime, nil)), "a time column does not make it logs")

	_, err = c.sources.DeleteSource(admin, &telescopev1.DeleteSourceRequest{Slug: generic})
	assert.Equal(t, codes.FailedPrecondition, status.Code(err), "the scope of another source uses it")

	list, err := c.sources.ListSources(admin, &telescopev1.ListSourcesRequest{Filter: `connection = "` + conn + `" and type = "SOURCE_TYPE_GENERIC"`})
	require.NoError(t, err)
	assert.EqualValues(t, 2, list.GetTotalSize())

	require.NoError(t, update(&telescopev1.ClickHouseSource{}, "clickhouse.scope"))
	assert.Empty(t, get().GetScope(), "named in the mask and empty: no scope")
	_, err = c.sources.DeleteSource(admin, &telescopev1.DeleteSourceRequest{Slug: generic})
	assert.NoError(t, err)
}

func TestMCPTools_TypeScopeAndGraphSettings(t *testing.T) {
	f := newMCPToolsFixture(t)
	session := f.adminSession(t)
	conn := testutil.UniqueSlug(t, "mscc")
	testutil.CreateConnection(t, f.s, "clickhouse", conn, validClickhouseData)
	generic, logs := testutil.UniqueSlug(t, "mscg"), testutil.UniqueSlug(t, "mscl")
	defer func() {
		for _, slug := range []string{logs, generic} {
			text, isError := mcpCall(t, session, "delete_source", map[string]any{"slug": slug})
			assert.False(t, isError, text)
		}
	}()

	made := mcpJSON[map[string]any](t, session, "create_source", map[string]any{
		"kind": "clickhouse", "type": "generic", "connection": conn, "name": "Regions", "slug": generic,
		"config":          map[string]any{"database": "logs", "table": "regions"},
		"columns":         []map[string]any{{"name": "value", "type": "String"}},
		"default_columns": []string{"value"},
	})
	assert.Equal(t, "generic", made["type"])

	made = mcpJSON[map[string]any](t, session, "create_source", map[string]any{
		"kind": "clickhouse", "connection": conn, "name": "Logs", "slug": logs, "time_column": "ts",
		"config":          map[string]any{"database": "logs", "table": "events", "graph_window_seconds": 7200},
		"columns":         []map[string]any{{"name": "ts", "type": "DateTime"}, {"name": "level", "type": "String"}, {"name": "region", "type": "String"}},
		"default_columns": []string{"level"},
		"scope": []map[string]any{
			{"column": "level", "required": true, "values": "list", "list": []string{"info", "error"}},
			{"column": "region", "values": "source", "source": generic, "source_column": "value", "source_case": "upper"},
		},
	})
	assert.Equal(t, "logs", made["type"])
	assert.Len(t, made["scope"], 2)
	assert.Equal(t, "upper", made["scope"].([]any)[1].(map[string]any)["source_case"])
	assert.Contains(t, made["context_columns"].([]any)[1].(map[string]any)["description"], "list_scope_values")

	changed := mcpJSON[map[string]any](t, session, "update_source", map[string]any{"slug": logs, "config": map[string]any{"graph_parallel_queries": 3}})
	config := changed["config"].(map[string]any)
	assert.EqualValues(t, 7200, config["graph_window_seconds"], "what is not given stays")
	assert.EqualValues(t, 3, config["graph_parallel_queries"])
	assert.Len(t, changed["scope"], 2)

	values := mcpJSON[map[string]any](t, session, "list_scope_values", map[string]any{"source": logs, "column": "level", "search": "inf"})
	assert.Equal(t, []any{"info"}, values["values"])

	refused, isError := mcpCall(t, session, "list_kubernetes_scope", map[string]any{"source": logs})
	assert.True(t, isError, refused)
	refused, isError = mcpCall(t, session, "query_logs", map[string]any{"source": logs, "columns": "level"})
	assert.True(t, isError)
	assert.Contains(t, refused, "requires a value for: level")
	refused, isError = mcpCall(t, session, "query_logs", map[string]any{"source": generic, "columns": "value"})
	assert.True(t, isError)
	assert.Contains(t, refused, "type generic")

	changed = mcpJSON[map[string]any](t, session, "update_source", map[string]any{"slug": logs, "scope": []any{}})
	assert.NotContains(t, changed, "scope")
}

func TestUIv1Sources_NewScopeWarnsAboutSavedViews(t *testing.T) {
	s := requireStore(t)
	name := testutil.UniqueUsername(t)
	editor := testutil.CreateLocalUser(t, s, name, "p@ssword12")
	other := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	conn := testutil.UniqueSlug(t, "svc")
	testutil.CreateConnection(t, s, "clickhouse", conn, validClickhouseData)
	_, admin := grpcAdmin(t, s)
	c := newRBACClients(t, s)
	slug := testutil.UniqueSlug(t, "svs")
	dropSource(t, c.grpcClients, admin, slug)
	src := clickhouseSource(slug, "Views", conn)
	src.GetClickhouse().Columns = append(src.GetClickhouse().Columns, &telescopev1.Column{Name: "region", Type: "String"})
	_, err := c.sources.CreateSource(admin, &telescopev1.CreateSourceRequest{Source: src})
	require.NoError(t, err)
	row, err := s.GetSourceBySlug(t.Context(), slug)
	require.NoError(t, err)
	testutil.GrantSourceRoleToUserFixture(t, s, row.ID, editor.ID, "tlsc-owner")
	for view, query := range map[string]string{"private": "region = 1", "broken": "region = ", "fine": "body = 2"} {
		p := savedViewParams(row.ID, other.ID, view, "personal")
		p.Data, err = json.Marshal(map[string]string{"query": query})
		require.NoError(t, err)
		_, err = s.CreateSavedView(t.Context(), p)
		require.NoError(t, err)
	}

	srv, _ := testutil.NewServer(t, testutil.NewRouter(t, s))
	client := newCookieClient(t)
	loginAsUser(t, srv, client, name, "p@ssword12")
	save := func() []string {
		resp, err := client.Get(srv.URL + "/ui/v1/sources/" + slug)
		require.NoError(t, err)
		var got struct {
			Data map[string]any `json:"data"`
		}
		require.NoError(t, json.Unmarshal(readAndClose(t, resp), &got))
		payload := got.Data
		payload["connection"] = conn
		payload["scope"] = []map[string]any{{"column": "region", "required": true, "values": "any"}}
		resp, err = patchJSON(t, srv, client, "/ui/v1/sources/"+slug, payload)
		require.NoError(t, err)
		body := readAndClose(t, resp)
		var saved struct {
			Result bool `json:"result"`
			Data   struct {
				Slug     string   `json:"slug"`
				Warnings []string `json:"warnings"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(body, &saved), string(body))
		require.True(t, saved.Result, string(body))
		require.Equal(t, slug, saved.Data.Slug, string(body))
		return saved.Data.Warnings
	}
	warnings := save()
	require.Len(t, warnings, 1)
	assert.Contains(t, warnings[0], "1 saved view of this source uses region")
	assert.NotContains(t, warnings[0], "private", "the view of another user is counted, not named")
	assert.Empty(t, save(), "said once, when the field is added")
}
