package integration

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/filtering/filteringtest"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

type auditReader struct {
	auditE2E
	client telescopev1.AuditServiceClient
}

func newAuditReader(t *testing.T) auditReader {
	a := newAuditE2E(t)
	return auditReader{auditE2E: a, client: telescopev1.NewAuditServiceClient(a.conn)}
}

func (r auditReader) window(req *telescopev1.ListAuditEventsRequest) *telescopev1.ListAuditEventsRequest {
	req.StartTime = timestamppb.New(r.from)
	req.EndTime = timestamppb.New(time.Now().Add(time.Minute))
	return req
}

func (r auditReader) as(t *testing.T, u store.User, scopes ...store.APITokenScope) context.Context {
	t.Helper()
	mode := store.APITokenModeFull
	if len(scopes) > 0 {
		mode = store.APITokenModeScoped
	}
	return testutil.WithBearer(context.Background(), issueToken(t, r.s, u.ID, mode, nil, scopes...))
}

func (r auditReader) user(t *testing.T) store.User {
	t.Helper()
	return testutil.CreateLocalUser(t, r.s, testutil.UniqueUsername(t), "p@ssword12")
}

func onConnection(slug string) *telescopev1.ListAuditEventsRequest {
	return &telescopev1.ListAuditEventsRequest{History: &telescopev1.ListAuditEventsRequest_Resource{
		Resource: &telescopev1.Resource{Kind: telescopev1.ResourceKind_RESOURCE_KIND_CONNECTION, Name: slug},
	}}
}

func TestAuditRead_WhoSeesWhat(t *testing.T) {
	r := newAuditReader(t)
	ctx := context.Background()
	connID, conn := r.connection(t)

	auditor := r.user(t)
	require.NoError(t, r.s.GrantGlobalRoleToUser(ctx, auditor.ID, rbac.RoleGlobalAuditor))
	owner := r.user(t)
	require.NoError(t, r.s.GrantConnectionRoleToUser(ctx, connID, owner.ID, rbac.RoleConnectionOwner))
	objectAuditor := r.user(t)
	require.NoError(t, r.s.GrantConnectionRoleToUser(ctx, connID, objectAuditor.ID, rbac.RoleConnectionAuditor))
	viewer := r.user(t)
	require.NoError(t, r.s.GrantConnectionRoleToUser(ctx, connID, viewer.ID, rbac.RoleConnectionViewer))
	stranger := r.user(t)

	whole := func(c context.Context) (*telescopev1.ListAuditEventsResponse, error) {
		return r.client.ListAuditEvents(c, r.window(&telescopev1.ListAuditEventsRequest{
			Filter: `target_slug = "` + conn + `"`,
		}))
	}
	res, err := whole(r.ctx)
	require.NoError(t, err)
	require.Len(t, res.GetAuditEvents(), 2, "the admin reads the whole log")
	assert.Equal(t, "connection.role.grant", res.GetAuditEvents()[0].GetAction(), "newest first")
	assert.NotEmpty(t, res.GetAuditEvents()[0].GetIp(), "view_audit_log sees where a change came from")

	_, err = whole(r.as(t, auditor))
	require.NoError(t, err, "the global auditor reads the whole log")
	for name, u := range map[string]store.User{"owner": owner, "stranger": stranger} {
		_, err = whole(r.as(t, u))
		assert.Equal(t, codes.PermissionDenied, status.Code(err), name)
	}

	history := func(u store.User) (*telescopev1.ListAuditEventsResponse, error) {
		return r.client.ListAuditEvents(r.as(t, u), r.window(onConnection(conn)))
	}
	for name, u := range map[string]store.User{"owner": owner, "object auditor": objectAuditor, "global auditor": auditor} {
		res, err := history(u)
		require.NoError(t, err, name)
		assert.Len(t, res.GetAuditEvents(), 2, name)
	}
	res, err = history(owner)
	require.NoError(t, err)
	assert.Empty(t, res.GetAuditEvents()[0].GetIp(), "the history alone does not show client addresses")
	for _, expr := range []string{`ip = "127.0.0.1"`, `user_agent ~ "Go"`} {
		byClient := onConnection(conn)
		byClient.Filter = expr
		_, err = r.client.ListAuditEvents(r.as(t, owner), r.window(byClient))
		assert.Equal(t, codes.InvalidArgument, status.Code(err), "the history cannot be searched by what it hides: %s", expr)
		_, err = r.client.ListAuditEvents(r.as(t, auditor), r.window(byClient))
		assert.NoError(t, err, "view_audit_log may: %s", expr)
	}
	_, err = history(viewer)
	assert.Equal(t, codes.PermissionDenied, status.Code(err), "read is not view_history")
	_, err = history(stranger)
	assert.Equal(t, codes.NotFound, status.Code(err), "a connection one cannot see is not found")

	scoped := r.as(t, owner, store.APITokenScope{Kind: "connection", ConnectionID: &connID, Permissions: []string{"read"}})
	_, err = r.client.ListAuditEvents(scoped, r.window(onConnection(conn)))
	assert.Equal(t, codes.PermissionDenied, status.Code(err), "a token cut to read cannot read the history")
	scoped = r.as(t, owner, store.APITokenScope{Kind: "connection", ConnectionID: &connID, Permissions: []string{"read", "view_history"}})
	_, err = r.client.ListAuditEvents(scoped, r.window(onConnection(conn)))
	assert.NoError(t, err)

	ofUser := r.window(&telescopev1.ListAuditEventsRequest{History: &telescopev1.ListAuditEventsRequest_Subject{
		Subject: &telescopev1.Subject{Kind: telescopev1.SubjectKind_SUBJECT_KIND_USER, Name: owner.Username},
	}})
	_, err = r.client.ListAuditEvents(r.as(t, owner), ofUser)
	assert.Equal(t, codes.PermissionDenied, status.Code(err), "a person's history needs global_read_user")
	_, err = r.client.ListAuditEvents(r.ctx, ofUser)
	assert.NoError(t, err)
}

func TestAuditRead_MyOwnHistory(t *testing.T) {
	r := newAuditReader(t)
	u := r.user(t)
	tokens := telescopev1.NewTokenServiceClient(r.conn)
	mine := r.as(t, u)
	tok, err := tokens.CreateToken(mine, &telescopev1.CreateTokenRequest{Token: &telescopev1.Token{Name: "ci", Mode: telescopev1.TokenMode_TOKEN_MODE_FULL}})
	require.NoError(t, err)

	res, err := r.client.ListAuditEvents(mine, r.window(&telescopev1.ListAuditEventsRequest{
		History: &telescopev1.ListAuditEventsRequest_Mine{Mine: true},
	}))
	require.NoError(t, err)
	require.Len(t, res.GetAuditEvents(), 1)
	got := res.GetAuditEvents()[0]
	assert.Equal(t, "user.token.create", got.GetAction())
	assert.Equal(t, tok.GetSlug(), got.GetDetails().GetFields()["token_slug"].GetStringValue())
	assert.Equal(t, "ci", got.GetChanges().GetFields()["name"].GetStructValue().GetFields()["new"].GetStringValue())

	scoped := r.as(t, u, store.APITokenScope{Kind: "global", Permissions: []string{rbac.PermGlobalReadSource}})
	_, err = r.client.ListAuditEvents(scoped, r.window(&telescopev1.ListAuditEventsRequest{
		History: &telescopev1.ListAuditEventsRequest_Mine{Mine: true},
	}))
	assert.Equal(t, codes.PermissionDenied, status.Code(err), "a scoped token without view_own_history cannot read the account's own log")

	given := r.as(t, u, store.APITokenScope{Kind: "global", Permissions: []string{rbac.PermViewOwnHistory}})
	_, err = r.client.ListAuditEvents(given, r.window(&telescopev1.ListAuditEventsRequest{
		History: &telescopev1.ListAuditEventsRequest_Mine{Mine: true},
	}))
	assert.NoError(t, err, "a scoped token given view_own_history may")
}

func TestAuditRead_PagesFiltersAndSettled(t *testing.T) {
	r := newAuditReader(t)
	_, conn := r.connection(t)
	for _, name := range []string{"One", "Two", "Three"} {
		_, err := r.conns.UpdateConnection(r.ctx, &telescopev1.UpdateConnectionRequest{
			Connection: clickhouseConnection(conn, name), UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"name"}},
		})
		require.NoError(t, err)
	}
	filter := `target_slug = "` + conn + `" and action = "connection.update"`

	var seen []string
	token := ""
	for {
		res, err := r.client.ListAuditEvents(r.ctx, r.window(&telescopev1.ListAuditEventsRequest{
			Filter: filter, PageSize: 2, PageToken: token, OrderBy: "create_time",
		}))
		require.NoError(t, err)
		for _, e := range res.GetAuditEvents() {
			seen = append(seen, e.GetChanges().GetFields()["name"].GetStructValue().GetFields()["new"].GetStringValue())
		}
		if token = res.GetNextPageToken(); token == "" {
			break
		}
	}
	assert.Equal(t, []string{"One", "Two", "Three"}, seen, "oldest first, every record once")

	res, err := r.client.ListAuditEvents(r.ctx, r.window(&telescopev1.ListAuditEventsRequest{Filter: `target_slug = "` + conn + `" and changes.name.new = "Two"`}))
	require.NoError(t, err)
	assert.Len(t, res.GetAuditEvents(), 1, "a filter reaches into changes by path")

	res, err = r.client.ListAuditEvents(r.ctx, r.window(&telescopev1.ListAuditEventsRequest{Filter: filter, Settled: true}))
	require.NoError(t, err)
	assert.Empty(t, res.GetAuditEvents(), "records younger than a minute are not settled yet")

	for name, req := range map[string]*telescopev1.ListAuditEventsRequest{
		"filter":     r.window(&telescopev1.ListAuditEventsRequest{Filter: `action = `}),
		"start_time": {EndTime: timestamppb.Now()},
		"order_by":   r.window(&telescopev1.ListAuditEventsRequest{OrderBy: "action"}),
		"page_token": r.window(&telescopev1.ListAuditEventsRequest{PageToken: "nonsense"}),
	} {
		_, err := r.client.ListAuditEvents(r.ctx, req)
		assert.Equal(t, codes.InvalidArgument, status.Code(err), name)
		assert.Contains(t, err.Error(), "invalid", name)
	}
}

func TestAuditRead_TheUIReadsAnObjectsHistory(t *testing.T) {
	r := newAuditReader(t)
	connID, conn := r.connection(t)
	owner := r.user(t)
	require.NoError(t, r.s.GrantConnectionRoleToUser(context.Background(), connID, owner.ID, rbac.RoleConnectionOwner))
	srv, _ := testutil.NewServer(t, testutil.NewRouter(t, r.s))
	client := sessionFor(t, srv, owner)

	window := "start_time=" + url.QueryEscape(r.from.Format(time.RFC3339)) +
		"&end_time=" + url.QueryEscape(time.Now().Add(time.Minute).Format(time.RFC3339))
	path := "/ui/v1/audit/history/connection/" + conn + "?" + window
	code, env := uiCall(t, srv, client, http.MethodGet, path, nil)
	require.Equal(t, http.StatusOK, code)
	require.True(t, env.Result, "%v", env.Errors)
	page := decodeData[struct {
		Items []struct {
			Action string `json:"action"`
		} `json:"items"`
	}](t, env)
	require.Len(t, page.Items, 2)
	assert.Equal(t, "connection.role.grant", page.Items[0].Action)

	code, env = uiCall(t, srv, client, http.MethodGet, "/ui/v1/audit?"+window, nil)
	require.Equal(t, http.StatusOK, code)
	assert.False(t, env.Result, "the whole log needs view_audit_log")
}

func TestAuditRead_TheUIGetsTheFilterSchema(t *testing.T) {
	s := requireStore(t)
	u := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	srv, _ := testutil.NewServer(t, testutil.NewRouter(t, s))
	code, env := uiCall(t, srv, sessionFor(t, srv, u), http.MethodGet, "/ui/v1/audit/schema", nil)
	require.Equal(t, http.StatusOK, code)
	require.True(t, env.Result)
	schema := decodeData[struct {
		Fields []struct {
			Name   string   `json:"name"`
			Type   string   `json:"type"`
			Values []string `json:"values"`
		} `json:"fields"`
	}](t, env)
	byName := map[string][]string{}
	for _, f := range schema.Fields {
		byName[f.Name] = append([]string{f.Type}, f.Values...)
	}
	assert.Contains(t, byName["action"], "source.update")
	assert.Equal(t, "json", byName["changes"][0])
}

func TestAuditRead_TheUIPagesWithATotal(t *testing.T) {
	r := newAuditReader(t)
	_, conn := r.connection(t)
	for i := range 5 {
		_, err := r.conns.UpdateConnection(r.ctx, &telescopev1.UpdateConnectionRequest{
			Connection: clickhouseConnection(conn, "Name "+strconv.Itoa(i)), UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"name"}},
		})
		require.NoError(t, err)
	}
	srv, _ := testutil.NewServer(t, testutil.NewRouter(t, r.s))
	client := sessionFor(t, srv, r.admin)
	window := "start_time=" + url.QueryEscape(r.from.Format(time.RFC3339)) +
		"&end_time=" + url.QueryEscape(time.Now().Add(time.Minute).Format(time.RFC3339)) +
		"&filter=" + url.QueryEscape(`target_slug = "`+conn+`" and action = "connection.update"`)

	type page struct {
		Items []struct {
			ID int64 `json:"id"`
		} `json:"items"`
		Total int `json:"total"`
	}
	seen := map[int64]bool{}
	for offset := 0; offset < 6; offset += 2 {
		code, env := uiCall(t, srv, client, http.MethodGet, "/ui/v1/audit?page_size=2&offset="+strconv.Itoa(offset)+"&"+window, nil)
		require.Equal(t, http.StatusOK, code)
		require.True(t, env.Result, "%v", env.Errors)
		p := decodeData[page](t, env)
		assert.Equal(t, 5, p.Total, "the total counts every page")
		for _, it := range p.Items {
			assert.False(t, seen[it.ID], "no record twice")
			seen[it.ID] = true
		}
	}
	assert.Len(t, seen, 5, "every record once across the pages")
}

type uiAuditPage struct {
	Items []struct {
		ID          int64   `json:"id"`
		Action      string  `json:"action"`
		ActorName   string  `json:"actor_name"`
		SubjectName *string `json:"subject_name"`
		ActorLink   bool    `json:"actor_link"`
		TargetLink  bool    `json:"target_link"`
		SubjectLink bool    `json:"subject_link"`
	} `json:"items"`
}

func (r auditReader) uiWindow() string {
	return "start_time=" + url.QueryEscape(r.from.Format(time.RFC3339)) +
		"&end_time=" + url.QueryEscape(time.Now().Add(time.Minute).Format(time.RFC3339))
}

func TestAuditRead_TheUILinksOnlyWhatTheReaderMayOpen(t *testing.T) {
	r := newAuditReader(t)
	ctx := context.Background()
	connID, conn := r.connection(t)
	owner := r.user(t)
	_, err := telescopev1.NewAccessServiceClient(r.conn).GrantRole(r.ctx, &telescopev1.GrantRoleRequest{
		Resource: &telescopev1.Resource{Kind: telescopev1.ResourceKind_RESOURCE_KIND_CONNECTION, Name: conn},
		Subject:  &telescopev1.Subject{Kind: telescopev1.SubjectKind_SUBJECT_KIND_USER, Name: owner.Username},
		Role:     rbac.RoleConnectionOwner,
	})
	require.NoError(t, err)
	auditor := r.user(t)
	require.NoError(t, r.s.GrantGlobalRoleToUser(ctx, auditor.ID, rbac.RoleGlobalAuditor))
	srv, _ := testutil.NewServer(t, testutil.NewRouter(t, r.s))

	links := func(u store.User, path string) (actor, target, subject bool) {
		t.Helper()
		code, env := uiCall(t, srv, sessionFor(t, srv, u), http.MethodGet, path+"?"+r.uiWindow()+
			"&filter="+url.QueryEscape(`target_slug = "`+conn+`" and action = "connection.role.grant" and subject_name = "`+owner.Username+`"`), nil)
		require.Equal(t, http.StatusOK, code)
		require.True(t, env.Result, "%v", env.Errors)
		items := decodeData[uiAuditPage](t, env).Items
		require.Len(t, items, 1)
		return items[0].ActorLink, items[0].TargetLink, items[0].SubjectLink
	}
	check := func(who string, u store.User, path string, actor, target, subject bool) {
		t.Helper()
		a, g, s := links(u, path)
		assert.Equal(t, [3]bool{actor, target, subject}, [3]bool{a, g, s}, who)
	}
	check("admin", r.admin, "/ui/v1/audit", true, true, true)
	check("auditor", auditor, "/ui/v1/audit", false, false, false)
	check("owner", owner, "/ui/v1/audit/history/connection/"+conn, false, true, false)

	require.NoError(t, r.s.DeleteUser(ctx, owner.ID))
	again := testutil.CreateLocalUser(t, r.s, owner.Username, "p@ssword12")
	require.NotEqual(t, owner.ID, again.ID)
	check("a new user under an old name", r.admin, "/ui/v1/audit", true, true, false)

	_, err = r.conns.DeleteConnection(r.ctx, &telescopev1.DeleteConnectionRequest{Slug: conn})
	require.NoError(t, err)
	check("a deleted connection", r.admin, "/ui/v1/audit", true, false, false)
	_ = connID
}

func TestAuditRead_TheUISortsByAColumn(t *testing.T) {
	r := newAuditReader(t)
	connID, conn := r.connection(t)
	owner := r.user(t)
	require.NoError(t, r.s.GrantConnectionRoleToUser(context.Background(), connID, owner.ID, rbac.RoleConnectionOwner))
	for i := range 2 {
		_, err := r.conns.UpdateConnection(r.ctx, &telescopev1.UpdateConnectionRequest{
			Connection: clickhouseConnection(conn, "Name "+strconv.Itoa(i)), UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"name"}},
		})
		require.NoError(t, err)
	}
	srv, _ := testutil.NewServer(t, testutil.NewRouter(t, r.s))
	read := func(u store.User, sort string) (uiAuditPage, rbacResponseEnvelope) {
		t.Helper()
		code, env := uiCall(t, srv, sessionFor(t, srv, u), http.MethodGet, "/ui/v1/audit/history/connection/"+conn+"?"+r.uiWindow()+sort, nil)
		require.Equal(t, http.StatusOK, code)
		if !env.Result {
			return uiAuditPage{}, env
		}
		return decodeData[uiAuditPage](t, env), env
	}
	names := func(p uiAuditPage) []string {
		out := []string{}
		for _, it := range p.Items {
			out = append(out, it.Action)
		}
		return out
	}

	plain, _ := read(r.admin, "")
	assert.Equal(t, []string{"connection.update", "connection.update", "connection.role.grant", "connection.create"}, names(plain))
	sorted, _ := read(r.admin, "&sort=action")
	assert.Equal(t, []string{"connection.create", "connection.role.grant", "connection.update", "connection.update"}, names(sorted))
	assert.Greater(t, sorted.Items[2].ID, sorted.Items[3].ID, "equal values stay newest first")
	back, _ := read(r.admin, "&sort=action&order=desc")
	assert.Equal(t, []string{"connection.update", "connection.update", "connection.role.grant", "connection.create"}, names(back))
	oldest, _ := read(r.admin, "&sort=create_time&order=asc")
	assert.Equal(t, "connection.create", oldest.Items[0].Action)

	for _, bad := range []string{"&sort=changes", "&sort=nope", "&sort=" + url.QueryEscape("id; drop"), "&sort=action&order=up"} {
		_, env := read(r.admin, bad)
		assert.False(t, env.Result, bad)
	}
	for _, field := range []string{"ip", "user_agent"} {
		_, env := read(r.admin, "&sort="+field)
		assert.True(t, env.Result, field)
		_, env = read(owner, "&sort="+field)
		assert.False(t, env.Result, "the order would tell what is hidden: %s", field)
		assert.NotContains(t, env.Errors[0], "known: id, create_time, action, category, outcome, reason, actor_kind, actor_id, actor_name, token_slug, token_prefix, via, ip")
	}
}

func TestAuditRead_FindsARecordByEveryField(t *testing.T) {
	r := newAuditReader(t)
	_, conn := r.connection(t)
	res, err := r.client.ListAuditEvents(r.ctx, r.window(onConnection(conn)))
	require.NoError(t, err)
	require.NotEmpty(t, res.GetAuditEvents())
	item := res.GetAuditEvents()[0]
	require.NotEmpty(t, item.GetIp(), "the admin sees the address, so it is checked too")

	list := func(filter string) ([]*telescopev1.AuditEvent, error) {
		res, err := r.client.ListAuditEvents(r.ctx, r.window(&telescopev1.ListAuditEventsRequest{Filter: filter, PageSize: 200}))
		return res.GetAuditEvents(), err
	}
	same := func(a, b *telescopev1.AuditEvent) bool { return a.GetId() == b.GetId() }
	filteringtest.FindsByEveryField(t, audit.Filter, item, list, same)
}
