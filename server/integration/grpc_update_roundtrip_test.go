package integration

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/api/annotations"
	"google.golang.org/protobuf/encoding/prototext"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/known/durationpb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/testutil"
)

func writableOnly[T proto.Message](m T) T {
	out := proto.Clone(m).(T)
	clearUnwritable(out.ProtoReflect())
	return out
}

func clearUnwritable(m protoreflect.Message) {
	m.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		if fd.Name() == "etag" {
			m.Clear(fd)
			return true
		}
		opts, _ := fd.Options().(*descriptorpb.FieldOptions)
		behaviors, _ := proto.GetExtension(opts, annotations.E_FieldBehavior).([]annotations.FieldBehavior)
		for _, b := range behaviors {
			switch b {
			case annotations.FieldBehavior_OUTPUT_ONLY, annotations.FieldBehavior_IMMUTABLE, annotations.FieldBehavior_INPUT_ONLY:
				m.Clear(fd)
				return true
			}
		}
		switch {
		case fd.IsList() && fd.Kind() == protoreflect.MessageKind:
			for i := range v.List().Len() {
				clearUnwritable(v.List().Get(i).Message())
			}
		case fd.Kind() == protoreflect.MessageKind && !fd.IsMap():
			clearUnwritable(v.Message())
		}
		return true
	})
}

func assertSameWritable(t *testing.T, sent, got proto.Message, what string) {
	t.Helper()
	assert.Empty(t, cmpDiff(writableOnly(sent), writableOnly(got)), "%s: every populated field of the request is what is stored", what)
}

func TestGRPCUpdates_AnEmptyMaskStoresEveryPopulatedField(t *testing.T) {
	s := requireStore(t)
	c := newAccountClients(t, newRBACClients(t, s))
	adminUser, admin := grpcAdmin(t, s)
	views := telescopev1.NewSavedViewServiceClient(testutil.NewGRPC(t, s).Conn)

	connSlug := testutil.UniqueSlug(t, "rt")
	dropConnection(t, c.grpcClients, admin, connSlug)
	_, err := c.conns.CreateConnection(admin, &telescopev1.CreateConnectionRequest{Connection: clickhouseConnection(connSlug, "Before")})
	require.NoError(t, err)
	conn := &telescopev1.Connection{Slug: connSlug, Name: "After", Description: "every field", Config: &telescopev1.Connection_Clickhouse{Clickhouse: &telescopev1.ClickHouseConnection{
		Host: "ch2.internal", Port: 9000, User: "writer", Ssl: boolp(false), Verify: boolp(false), ServerHostName: proto.String("ch.example"),
	}}}
	_, err = c.conns.UpdateConnection(admin, &telescopev1.UpdateConnectionRequest{Connection: conn})
	require.NoError(t, err)
	gotConn, err := c.conns.GetConnection(admin, &telescopev1.GetConnectionRequest{Slug: connSlug})
	require.NoError(t, err)
	assertSameWritable(t, conn, gotConn, "connection")

	srcSlug := testutil.UniqueSlug(t, "rts")
	dropSource(t, c.grpcClients, admin, srcSlug)
	_, err = c.sources.CreateSource(admin, &telescopev1.CreateSourceRequest{Source: clickhouseSource(srcSlug, "Before", connSlug)})
	require.NoError(t, err)
	src := &telescopev1.Source{Slug: srcSlug, Name: "After", Description: "every field", Connection: connSlug, ExecuteQueryOnOpen: boolp(false),
		Config: &telescopev1.Source_Clickhouse{Clickhouse: &telescopev1.ClickHouseSource{
			Database: "logs2", Table: "events2", Settings: "max_threads = 2",
			Columns: []*telescopev1.Column{
				{Name: "body", Type: "String", JsonString: true},
				{Name: "day", Type: "Date"},
				{Name: "level", Type: "String", Autocomplete: true, Suggest: true, GroupBy: true, Values: []string{"info", "error"}},
				{Name: "ts", Type: "DateTime64(3)", DisplayName: "Time"},
			},
			TimeColumn: "ts", DateColumn: "day", SeverityColumn: "level", DefaultChosenColumns: []string{"level", "body"},
			Scope:       []*telescopev1.ScopeField{{Column: "body", Required: true}},
			GraphWindow: durationpb.New(time.Minute), GraphParallelQueries: 16,
			OrderBy: "toStartOfHour(ts) DESC, ts DESC",
		}}}
	_, err = c.sources.UpdateSource(admin, &telescopev1.UpdateSourceRequest{Source: src})
	require.NoError(t, err)
	gotSrc, err := c.sources.GetSource(admin, &telescopev1.GetSourceRequest{Slug: srcSlug})
	require.NoError(t, err)
	assertSameWritable(t, src, gotSrc, "clickhouse source")

	srConn, srLogs := testutil.UniqueSlug(t, "rtsc"), testutil.UniqueSlug(t, "rtsl")
	dropConnection(t, c.grpcClients, admin, srConn)
	dropSource(t, c.grpcClients, admin, srLogs)
	_, err = c.conns.CreateConnection(admin, &telescopev1.CreateConnectionRequest{Connection: &telescopev1.Connection{
		Slug: srConn, Name: "StarRocks", Config: &telescopev1.Connection_Starrocks{Starrocks: &telescopev1.StarRocksConnection{
			Host: "sr.internal", Port: 9030, User: "reader", Password: "x", Ssl: boolp(false), Verify: boolp(false),
		}},
	}})
	require.NoError(t, err)
	starrocks := func(table string) *telescopev1.StarRocksSource {
		return &telescopev1.StarRocksSource{
			Catalog: "default_catalog", Database: "logs", Table: table,
			Columns:    []*telescopev1.Column{{Name: "level", Type: "varchar"}, {Name: "ts", Type: "datetime"}},
			TimeColumn: "ts", DefaultChosenColumns: []string{"level"},
		}
	}
	_, err = c.sources.CreateSource(admin, &telescopev1.CreateSourceRequest{Source: &telescopev1.Source{
		Slug: srLogs, Name: "Before", Connection: srConn, Config: &telescopev1.Source_Starrocks{Starrocks: starrocks("events")},
	}})
	require.NoError(t, err)
	changed := starrocks("events2")
	changed.Settings, changed.SeverityColumn = "pipeline_dop=4", "level"
	changed.Scope = []*telescopev1.ScopeField{{
		Column: "level", Required: true, AllowOtherValues: true,
		Values: &telescopev1.ScopeField_List{List: &telescopev1.ScopeValueList{Values: []string{"info", "error"}}},
	}}
	changed.GraphWindow, changed.GraphParallelQueries = durationpb.New(time.Minute), 16
	changed.OrderBy = "date_trunc('hour', ts) DESC, ts DESC"
	sr := &telescopev1.Source{Slug: srLogs, Name: "After", Connection: srConn, ExecuteQueryOnOpen: boolp(false),
		Config: &telescopev1.Source_Starrocks{Starrocks: changed}}
	_, err = c.sources.UpdateSource(admin, &telescopev1.UpdateSourceRequest{Source: sr})
	require.NoError(t, err)
	gotSR, err := c.sources.GetSource(admin, &telescopev1.GetSourceRequest{Slug: srLogs})
	require.NoError(t, err)
	assertSameWritable(t, changed, gotSR.GetStarrocks(), "starrocks source")

	dockSlug := testutil.UniqueSlug(t, "rtd")
	dockerConn := testutil.UniqueSlug(t, "rtdc")
	dropConnection(t, c.grpcClients, admin, dockerConn)
	dropSource(t, c.grpcClients, admin, dockSlug)
	_, err = c.conns.CreateConnection(admin, &telescopev1.CreateConnectionRequest{Connection: &telescopev1.Connection{
		Slug: dockerConn, Name: "Docker", Config: &telescopev1.Connection_Docker{Docker: &telescopev1.DockerConnection{Address: "unix:///var/run/docker.sock"}},
	}})
	require.NoError(t, err)
	_, err = c.sources.CreateSource(admin, &telescopev1.CreateSourceRequest{Source: &telescopev1.Source{
		Slug: dockSlug, Name: "Containers", Connection: dockerConn,
		Config: &telescopev1.Source_Docker{Docker: &telescopev1.DockerSource{SeverityRules: &telescopev1.SeverityRules{
			Remap: []*telescopev1.SeverityRemapRule{{Pattern: "^warn", Value: "WARNING"}},
		}}},
	}})
	require.NoError(t, err)
	dock := &telescopev1.Source{Slug: dockSlug, Name: "Containers", Connection: dockerConn, ExecuteQueryOnOpen: boolp(true),
		Config: &telescopev1.Source_Docker{Docker: &telescopev1.DockerSource{
			DefaultChosenColumns: []string{"container_name", "body"},
			RowFilter:            "container_name = 'api'",
			ColumnDescriptions: map[string]string{
				"time": "t", "severity": "s", "container_id": "id", "container_name": "name", "container_short_id": "short",
				"body": "b", "status": "st", "stream": "out", "labels": "l",
			},
			SeverityRules: &telescopev1.SeverityRules{
				Extract: []*telescopev1.SeverityExtractRule{{Type: telescopev1.SeverityExtractRuleType_SEVERITY_EXTRACT_RULE_TYPE_JSON, Path: []string{"level"}}},
				Remap:   []*telescopev1.SeverityRemapRule{{Pattern: "^err", Value: "ERROR", CaseInsensitive: true}},
			},
		}}}
	_, err = c.sources.UpdateSource(admin, &telescopev1.UpdateSourceRequest{Source: dock})
	require.NoError(t, err)
	gotDock, err := c.sources.GetSource(admin, &telescopev1.GetSourceRequest{Slug: dockSlug})
	require.NoError(t, err)
	assertSameWritable(t, dock, gotDock, "docker source with severity rules")

	view, err := views.CreateSavedView(admin, &telescopev1.CreateSavedViewRequest{Source: srcSlug, SavedView: &telescopev1.SavedView{
		Name: "Before", Scope: telescopev1.SavedViewScope_SAVED_VIEW_SCOPE_PERSONAL,
	}})
	require.NoError(t, err)
	sv := &telescopev1.SavedView{Slug: view.GetSlug(), Name: "After", Description: "every field", Scope: telescopev1.SavedViewScope_SAVED_VIEW_SCOPE_SOURCE,
		Shared: true, Columns: proto.String("ts, level"), Query: "level = 'error'", RawQuery: "1 = 1", Start: "now-2h", End: "now",
		TimeZone: "Europe/Berlin", Limit: 50, GraphGroupColumn: proto.String("level"), ShowGraph: boolp(true),
		ContextColumns: map[string]string{"level": "error"}}
	_, err = views.UpdateSavedView(admin, &telescopev1.UpdateSavedViewRequest{Source: srcSlug, SavedView: sv})
	require.NoError(t, err)
	gotView, err := views.GetSavedView(admin, &telescopev1.GetSavedViewRequest{Source: srcSlug, Slug: view.GetSlug()})
	require.NoError(t, err)
	assertSameWritable(t, sv, gotView, "saved view")

	robot := grpcServiceAccount(t, s, adminUser.ID)
	sa := &telescopev1.ServiceAccount{Slug: robot.Username, Description: "every field", Active: boolp(false)}
	_, err = c.accounts.UpdateServiceAccount(admin, &telescopev1.UpdateServiceAccountRequest{ServiceAccount: sa})
	require.NoError(t, err)
	gotSA, err := c.accounts.GetServiceAccount(admin, &telescopev1.GetServiceAccountRequest{Slug: robot.Username})
	require.NoError(t, err)
	assertSameWritable(t, sa, gotSA, "service account")

	grp := grpcGroup(t, c.rbacClients, admin, "Before")
	g := &telescopev1.Group{Slug: grp.GetSlug(), Name: "After"}
	_, err = c.groups.UpdateGroup(admin, &telescopev1.UpdateGroupRequest{Group: g})
	require.NoError(t, err)
	gotGroup, err := c.groups.GetGroup(admin, &telescopev1.GetGroupRequest{Slug: grp.GetSlug()})
	require.NoError(t, err)
	assertSameWritable(t, g, gotGroup, "group")
}

func cmpDiff(a, b proto.Message) string {
	if proto.Equal(a, b) {
		return ""
	}
	return "want " + prototext.Format(a) + "\ngot  " + prototext.Format(b)
}
