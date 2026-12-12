package integration

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/domain/filtering/filteringtest"
	svdomain "github.com/iamtelescope/telescope/internal/domain/savedviews"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

func savedViewReader(t *testing.T, s store.Store, sourceID int64, role string) (store.User, context.Context) {
	t.Helper()
	u, ctx := grpcNobody(t, s)
	testutil.GrantSourceRoleToUserFixture(t, s, sourceID, u.ID, role)
	return u, ctx
}

const savedViewDockerColumns = `{"time": {"type": "datetime"}, "body": {"type": "string"}, "level": {"type": "string", "group_by": true}, "stream": {"type": "string", "group_by": true}}`

func TestGRPCSavedViews_Lifecycle(t *testing.T) {
	s := requireStore(t)
	views := telescopev1.NewSavedViewServiceClient(testutil.NewGRPC(t, s).Conn)
	src := testutil.UniqueSlug(t, "src")
	srcID := testutil.CreateSource(t, s, "docker", src, nil)
	testutil.SetSourceConfig(t, s, src, "time", savedViewDockerColumns, `{}`)
	owner, ctx := savedViewReader(t, s, srcID, rbac.RoleSourceViewer)

	created, err := views.CreateSavedView(ctx, &telescopev1.CreateSavedViewRequest{Source: src, SavedView: &telescopev1.SavedView{
		Name:             "Errors",
		Scope:            telescopev1.SavedViewScope_SAVED_VIEW_SCOPE_PERSONAL,
		Columns:          proto.String("time, body"),
		Query:            "level = 'error'",
		Start:            "now-15m",
		End:              "2026-11-19T10:00:00Z",
		TimeZone:         "Europe/Berlin",
		Limit:            100,
		GraphGroupColumn: proto.String("stream"),
		ShowGraph:        boolp(false),
		ContextColumns:   map[string]string{"container_name": "api"},
	}})
	require.NoError(t, err)
	assert.Regexp(t, `^errors-[0-9a-f]{6}$`, created.GetSlug())
	assert.NotEmpty(t, created.GetUid())
	assert.Equal(t, owner.Username, created.GetOwner())
	assert.Equal(t, owner.Username, created.GetUpdater())
	assert.Equal(t, "time, body", created.GetColumns())
	assert.Equal(t, "now-15m", created.GetStart())
	assert.Equal(t, "2026-11-19T10:00:00Z", created.GetEnd())
	assert.Equal(t, int32(100), created.GetLimit())
	require.NotNil(t, created.ShowGraph)
	assert.False(t, created.GetShowGraph())
	assert.Equal(t, map[string]string{"container_name": "api"}, created.GetContextColumns())

	got, err := views.GetSavedView(ctx, &telescopev1.GetSavedViewRequest{Source: src, Slug: created.GetSlug()})
	require.NoError(t, err)
	assert.Equal(t, created.GetUid(), got.GetUid())

	list, err := views.ListSavedViews(ctx, &telescopev1.ListSavedViewsRequest{Source: src})
	require.NoError(t, err)
	require.Len(t, list.GetSavedViews(), 1)
	assert.Equal(t, int32(1), list.GetTotalSize())

	listViews := func(filter string) ([]*telescopev1.SavedView, error) {
		res, err := views.ListSavedViews(ctx, &telescopev1.ListSavedViewsRequest{Source: src, Filter: filter})
		return res.GetSavedViews(), err
	}
	filteringtest.FindsByEveryField(t, svdomain.Filter, got, listViews, func(a, b *telescopev1.SavedView) bool { return a.GetUid() == b.GetUid() })
	none, err := listViews(`scope = "SAVED_VIEW_SCOPE_SOURCE" or raw_query != ""`)
	require.NoError(t, err)
	assert.Empty(t, none)
	_, err = views.ListSavedViews(ctx, &telescopev1.ListSavedViewsRequest{Source: src, Filter: `time_zone = "UTC"`})
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
	_, err = views.ListSavedViews(ctx, &telescopev1.ListSavedViewsRequest{Source: src, OrderBy: "update_time desc"})
	require.NoError(t, err)

	updated, err := views.UpdateSavedView(ctx, &telescopev1.UpdateSavedViewRequest{
		Source:     src,
		SavedView:  &telescopev1.SavedView{Slug: created.GetSlug(), Name: "Errors, api"},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"name"}},
	})
	require.NoError(t, err)
	assert.Equal(t, "Errors, api", updated.GetName())
	assert.Equal(t, created.GetSlug(), updated.GetSlug(), "the slug never changes")
	assert.Equal(t, "level = 'error'", updated.GetQuery(), "fields outside the mask stay")
	assert.Equal(t, "time, body", updated.GetColumns())

	_, err = views.DeleteSavedView(ctx, &telescopev1.DeleteSavedViewRequest{Source: src, Slug: created.GetSlug()})
	require.NoError(t, err)
	_, err = views.GetSavedView(ctx, &telescopev1.GetSavedViewRequest{Source: src, Slug: created.GetSlug()})
	assert.Equal(t, codes.NotFound, status.Code(err))
}

func TestGRPCSavedViews_Rights(t *testing.T) {
	s := requireStore(t)
	views := telescopev1.NewSavedViewServiceClient(testutil.NewGRPC(t, s).Conn)
	src := testutil.UniqueSlug(t, "src")
	srcID := testutil.CreateSource(t, s, "docker", src, nil)
	testutil.SetSourceConfig(t, s, src, "time", savedViewDockerColumns, `{}`)
	_, editor := savedViewReader(t, s, srcID, rbac.RoleSourceEditor)
	_, reader := savedViewReader(t, s, srcID, rbac.RoleSourceViewer)
	_, outsider := grpcNobody(t, s)

	create := func(ctx context.Context, name string, scope telescopev1.SavedViewScope, shared bool) (*telescopev1.SavedView, error) {
		return views.CreateSavedView(ctx, &telescopev1.CreateSavedViewRequest{Source: src, SavedView: &telescopev1.SavedView{
			Name: name, Scope: scope, Shared: shared,
		}})
	}
	private, err := create(editor, "Private", telescopev1.SavedViewScope_SAVED_VIEW_SCOPE_PERSONAL, false)
	require.NoError(t, err)
	shared, err := create(editor, "Shared", telescopev1.SavedViewScope_SAVED_VIEW_SCOPE_PERSONAL, true)
	require.NoError(t, err)
	ofSource, err := create(editor, "Of source", telescopev1.SavedViewScope_SAVED_VIEW_SCOPE_SOURCE, false)
	require.NoError(t, err)

	list, err := views.ListSavedViews(reader, &telescopev1.ListSavedViewsRequest{Source: src})
	require.NoError(t, err)
	var names []string
	for _, v := range list.GetSavedViews() {
		names = append(names, v.GetName())
	}
	assert.ElementsMatch(t, []string{"Shared", "Of source"}, names, "a private view of another user is not listed")

	_, err = views.GetSavedView(reader, &telescopev1.GetSavedViewRequest{Source: src, Slug: private.GetSlug()})
	assert.Equal(t, codes.NotFound, status.Code(err), "a private view of another user looks missing")

	_, err = views.UpdateSavedView(reader, &telescopev1.UpdateSavedViewRequest{
		Source:     src,
		SavedView:  &telescopev1.SavedView{Slug: shared.GetSlug(), Name: "Mine now"},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"name"}},
	})
	assert.Equal(t, codes.PermissionDenied, status.Code(err), "only the owner changes a personal view")

	_, err = views.DeleteSavedView(reader, &telescopev1.DeleteSavedViewRequest{Source: src, Slug: ofSource.GetSlug()})
	assert.Equal(t, codes.PermissionDenied, status.Code(err), "a view of the source needs edit on the source")

	_, err = create(reader, "Try", telescopev1.SavedViewScope_SAVED_VIEW_SCOPE_SOURCE, false)
	assert.Equal(t, codes.PermissionDenied, status.Code(err))

	_, err = views.CreateSavedView(reader, &telescopev1.CreateSavedViewRequest{Source: src, SavedView: &telescopev1.SavedView{
		Name: "Raw", Scope: telescopev1.SavedViewScope_SAVED_VIEW_SCOPE_PERSONAL, RawQuery: "1 = 1",
	}})
	assert.Equal(t, codes.PermissionDenied, status.Code(err), "raw SQL needs raw_query on the source")

	_, rawOwner := savedViewReader(t, s, srcID, rbac.RoleSourceOwner)
	raw, err := views.CreateSavedView(rawOwner, &telescopev1.CreateSavedViewRequest{Source: src, SavedView: &telescopev1.SavedView{
		Name: "Raw", Scope: telescopev1.SavedViewScope_SAVED_VIEW_SCOPE_SOURCE, RawQuery: "1 = 1",
	}})
	require.NoError(t, err)
	_, err = views.UpdateSavedView(editor, &telescopev1.UpdateSavedViewRequest{
		Source:     src,
		SavedView:  &telescopev1.SavedView{Slug: raw.GetSlug(), Name: "Raw, renamed"},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"name"}},
	})
	require.NoError(t, err, "a view with raw SQL can be changed while its raw SQL stays")
	_, err = views.UpdateSavedView(editor, &telescopev1.UpdateSavedViewRequest{
		Source:     src,
		SavedView:  &telescopev1.SavedView{Slug: raw.GetSlug(), RawQuery: "2 = 2"},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"raw_query"}},
	})
	assert.Equal(t, codes.PermissionDenied, status.Code(err))

	_, err = views.ListSavedViews(outsider, &telescopev1.ListSavedViewsRequest{Source: src})
	assert.Equal(t, codes.NotFound, status.Code(err), "without read on the source there is no source")
}

func TestGRPCSavedViews_InvalidFields(t *testing.T) {
	s := requireStore(t)
	views := telescopev1.NewSavedViewServiceClient(testutil.NewGRPC(t, s).Conn)
	src := testutil.UniqueSlug(t, "src")
	srcID := testutil.CreateSource(t, s, "docker", src, nil)
	testutil.SetSourceConfig(t, s, src, "time", savedViewDockerColumns, `{}`)
	_, ctx := savedViewReader(t, s, srcID, rbac.RoleSourceViewer)

	_, err := views.CreateSavedView(ctx, &telescopev1.CreateSavedViewRequest{Source: src, SavedView: &telescopev1.SavedView{
		Name:     "Bad",
		Columns:  proto.String("body|split("),
		Query:    "(level=error",
		Start:    "yesterday",
		TimeZone: "Mars/Olympus",
		Limit:    -1,
	}})
	got := violations(t, err)
	assert.Contains(t, got, "saved_view.scope")
	assert.Contains(t, got, "saved_view.columns")
	assert.Contains(t, got, "saved_view.query")
	assert.Contains(t, got, "saved_view.start")
	assert.Contains(t, got, "saved_view.time_zone")
	assert.Contains(t, got, "saved_view.limit")
}

func TestGRPCSavedViews_MissingSavedView(t *testing.T) {
	s := requireStore(t)
	views := telescopev1.NewSavedViewServiceClient(testutil.NewGRPC(t, s).Conn)
	src := testutil.UniqueSlug(t, "src")
	srcID := testutil.CreateSource(t, s, "docker", src, nil)
	testutil.SetSourceConfig(t, s, src, "time", savedViewDockerColumns, `{}`)
	_, ctx := savedViewReader(t, s, srcID, rbac.RoleSourceViewer)

	_, err := views.CreateSavedView(ctx, &telescopev1.CreateSavedViewRequest{Source: src})
	got := violations(t, err)
	assert.Contains(t, got, "saved_view.name")
	assert.Contains(t, got, "saved_view.scope")
}

func TestGRPCSavedViews_UIReadsWhatTheAPIWrote(t *testing.T) {
	s := requireStore(t)
	views := telescopev1.NewSavedViewServiceClient(testutil.NewGRPC(t, s).Conn)
	src := testutil.UniqueSlug(t, "src")
	srcID := testutil.CreateSource(t, s, "docker", src, nil)
	testutil.SetSourceConfig(t, s, src, "time", savedViewDockerColumns, `{}`)
	owner, ctx := savedViewReader(t, s, srcID, rbac.RoleSourceViewer)

	created, err := views.CreateSavedView(ctx, &telescopev1.CreateSavedViewRequest{Source: src, SavedView: &telescopev1.SavedView{
		Name:             "Errors",
		Scope:            telescopev1.SavedViewScope_SAVED_VIEW_SCOPE_PERSONAL,
		Columns:          proto.String(`time, body|split(",")`),
		Start:            "now-1h",
		End:              "2026-11-19T10:00:00Z",
		GraphGroupColumn: proto.String(""),
	}})
	require.NoError(t, err)

	srv, _ := testutil.NewServer(t, testutil.NewRouter(t, s))
	body, env := getEnvelope(t, srv, sessionFor(t, srv, owner), "/ui/v1/sources/"+src+"/saved-views/"+created.GetSlug())
	require.True(t, env.Result, string(body))
	var view struct {
		Data map[string]any `json:"data"`
	}
	require.NoError(t, json.Unmarshal(env.Data, &view))
	assert.Equal(t, map[string]any{
		"columns":        `time, body|split(",")`,
		"from":           "now-1h",
		"to":             float64(1795082400000),
		"graph_group_by": "",
	}, view.Data, "the UI keeps its own shape: a comma list, milliseconds, and an empty grouping for none")
}

func TestGRPCSavedViews_PersonalViewsNeedManageOwnSavedViews(t *testing.T) {
	s := requireStore(t)
	views := telescopev1.NewSavedViewServiceClient(testutil.NewGRPC(t, s).Conn)
	src := testutil.UniqueSlug(t, "src")
	srcID := testutil.CreateSource(t, s, "docker", src, nil)
	testutil.SetSourceConfig(t, s, src, "time", savedViewDockerColumns, `{}`)
	owner, ownerCtx := savedViewReader(t, s, srcID, rbac.RoleSourceViewer)
	kept, err := views.CreateSavedView(ownerCtx, &telescopev1.CreateSavedViewRequest{Source: src, SavedView: &telescopev1.SavedView{
		Name: "Kept", Scope: telescopev1.SavedViewScope_SAVED_VIEW_SCOPE_PERSONAL,
	}})
	require.NoError(t, err, "a full token holds manage_own_saved_views")

	readOnly := testutil.WithBearer(context.Background(), issueToken(t, s, owner.ID, store.APITokenModeScoped, nil,
		store.APITokenScope{Kind: "source", SourceID: &srcID, Permissions: []string{rbac.PermSourceRead}}))
	_, err = views.CreateSavedView(readOnly, &telescopev1.CreateSavedViewRequest{Source: src, SavedView: &telescopev1.SavedView{
		Name: "Sneaky", Scope: telescopev1.SavedViewScope_SAVED_VIEW_SCOPE_PERSONAL,
	}})
	assert.Equal(t, codes.PermissionDenied, status.Code(err), "read on the source is not a write of the owner's views")
	_, err = views.UpdateSavedView(readOnly, &telescopev1.UpdateSavedViewRequest{
		Source: src, SavedView: &telescopev1.SavedView{Slug: kept.GetSlug(), Name: "Renamed"},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"name"}},
	})
	assert.Equal(t, codes.PermissionDenied, status.Code(err))
	_, err = views.DeleteSavedView(readOnly, &telescopev1.DeleteSavedViewRequest{Source: src, Slug: kept.GetSlug()})
	assert.Equal(t, codes.PermissionDenied, status.Code(err))
	_, err = views.ListSavedViews(readOnly, &telescopev1.ListSavedViewsRequest{Source: src})
	assert.NoError(t, err, "reading stays allowed")

	given := testutil.WithBearer(context.Background(), issueToken(t, s, owner.ID, store.APITokenModeScoped, nil,
		store.APITokenScope{Kind: "source", SourceID: &srcID, Permissions: []string{rbac.PermSourceRead}},
		store.APITokenScope{Kind: "global", Permissions: []string{rbac.PermManageOwnSavedViews}}))
	_, err = views.DeleteSavedView(given, &telescopev1.DeleteSavedViewRequest{Source: src, Slug: kept.GetSlug()})
	assert.NoError(t, err, "with manage_own_saved_views in scope it may")
}

func TestGRPCUpdates_RunOnOnePoolConnection(t *testing.T) {
	s := requireStore(t)
	c := newGRPCClients(t, s)
	_, admin := grpcAdmin(t, s)
	connSlug := testutil.UniqueSlug(t, "pool1")
	srcSlug := testutil.UniqueSlug(t, "pool1s")
	dropConnection(t, c, admin, connSlug)
	dropSource(t, c, admin, srcSlug)
	_, err := c.conns.CreateConnection(admin, &telescopev1.CreateConnectionRequest{Connection: clickhouseConnection(connSlug, "Pool")})
	require.NoError(t, err)
	_, err = c.sources.CreateSource(admin, &telescopev1.CreateSourceRequest{Source: clickhouseSource(srcSlug, "Pool", connSlug)})
	require.NoError(t, err)
	view, err := telescopev1.NewSavedViewServiceClient(testutil.NewGRPC(t, s).Conn).CreateSavedView(admin, &telescopev1.CreateSavedViewRequest{
		Source: srcSlug, SavedView: &telescopev1.SavedView{Name: "Mine", Scope: telescopev1.SavedViewScope_SAVED_VIEW_SCOPE_PERSONAL},
	})
	require.NoError(t, err)

	narrow := testutil.NewGRPC(t, testutil.OpenTestStoreWithPool(t, 1))
	ctx, cancel := context.WithTimeout(admin, 5*time.Second)
	defer cancel()
	_, err = telescopev1.NewSourceServiceClient(narrow.Conn).UpdateSource(ctx, &telescopev1.UpdateSourceRequest{
		Source: &telescopev1.Source{Slug: srcSlug, Name: "Renamed", Connection: connSlug}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"name", "connection"}},
	})
	require.NoError(t, err, "a source update must not wait for a second connection while it holds the first")
	_, err = telescopev1.NewSavedViewServiceClient(narrow.Conn).UpdateSavedView(ctx, &telescopev1.UpdateSavedViewRequest{
		Source: srcSlug, SavedView: &telescopev1.SavedView{Slug: view.GetSlug(), Name: "Renamed"}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"name"}},
	})
	require.NoError(t, err, "nor a personal saved view update")
}
