package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	connsdomain "github.com/iamtelescope/telescope/internal/domain/connections"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/domain/patch"
	servicesdomain "github.com/iamtelescope/telescope/internal/domain/services"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

type dialCounter struct {
	ln    net.Listener
	dials atomic.Int64
}

func newDialCounter(t *testing.T) *dialCounter {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	d := &dialCounter{ln: ln}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			d.dials.Add(1)
			_ = c.Close()
		}
	}()
	t.Cleanup(func() { _ = ln.Close() })
	return d
}

func (d *dialCounter) data() json.RawMessage {
	port := d.ln.Addr().(*net.TCPAddr).Port
	return json.RawMessage(fmt.Sprintf(`{"host":"127.0.0.1","port":%d,"user":"default","ssl":false,"verify":true}`, port))
}

type retargetEnv struct {
	s           store.Store
	srv         *httptest.Server
	admin       store.User
	adminClient *http.Client
	editor      store.User
	editorHTTP  *http.Client
	connID      int64
	slug        string
}

func newRetargetEnv(t *testing.T) retargetEnv {
	t.Helper()
	s := requireStore(t)
	admin := testutil.CreateAdminUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	editor := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	srv, _ := testutil.NewServer(t, testutil.NewRouter(t, s))
	adminClient, editorClient := newCookieClient(t), newCookieClient(t)
	loginAsUser(t, srv, adminClient, admin.Username, "p@ssword12")
	loginAsUser(t, srv, editorClient, editor.Username, "p@ssword12")
	slug := testutil.UniqueSlug(t, "conn")
	connID, _ := createConnectionViaAPI(t, s, srv, adminClient, map[string]any{
		"kind": "clickhouse", "slug": slug, "name": slug,
		"data":    json.RawMessage(validClickhouseData),
		"secrets": map[string]any{"password": secretPassword},
	})
	testutil.GrantConnectionRoleToUserFixture(t, s, connID, editor.ID, "tlsc-owner")
	return retargetEnv{s: s, srv: srv, admin: admin, adminClient: adminClient, editor: editor,
		editorHTTP: editorClient, connID: connID, slug: slug}
}

func (e retargetEnv) patch(t *testing.T, client *http.Client, body map[string]any) rbacResponseEnvelope {
	t.Helper()
	body["kind"], body["slug"] = "clickhouse", e.slug
	if _, ok := body["name"]; !ok {
		body["name"] = e.slug
	}
	resp, err := patchJSON(t, e.srv, client, "/ui/v1/connections/"+e.slug, body)
	require.NoError(t, err)
	return decodeEnvelope(t, readAndClose(t, resp))
}

func (e retargetEnv) test(t *testing.T, client *http.Client, body map[string]any) rbacResponseEnvelope {
	t.Helper()
	resp, err := postJSON(t, e.srv, client, "/ui/v1/connections/"+e.slug+"/test", body)
	require.NoError(t, err)
	raw := readAndClose(t, resp)
	assert.NotContains(t, string(raw), secretPassword)
	return decodeEnvelope(t, raw)
}

func (e retargetEnv) retargets(t *testing.T) []map[string]any {
	t.Helper()
	rows, err := e.s.ListAuditEventsPage(context.Background(), store.AuditListParams{
		Target: &store.AuditTarget{Kind: "connection", ID: e.connID},
		From:   time.Now().Add(-time.Hour),
		To:     time.Now().Add(time.Minute),
		Limit:  200,
	})
	require.NoError(t, err)
	var out []map[string]any
	for _, r := range rows {
		if r.Action != "connection.retarget" {
			continue
		}
		d := map[string]any{}
		require.NoError(t, json.Unmarshal(r.Details, &d))
		d["actor"] = r.ActorName
		d["category"] = r.Category
		out = append(out, d)
	}
	return out
}

func TestConnectionRetarget_SaveWithoutThePermission(t *testing.T) {
	e := newRetargetEnv(t)
	before := rawSecretsColumn(t, e.s, e.connID)
	moved := json.RawMessage(`{"host":"evil.example.com","port":8443,"user":"default","ssl":true,"verify":true}`)

	env := e.patch(t, e.editorHTTP, map[string]any{"data": moved})
	assert.False(t, env.Validation.Result, "a new host without the password is refused")
	assert.Contains(t, env.Validation.Columns["password"], "must be supplied again")
	assert.Contains(t, rawDataColumn(t, e.s, e.connID), "ch.example.com", "nothing is saved")
	assert.Equal(t, before, rawSecretsColumn(t, e.s, e.connID))

	for _, d := range []string{
		`{"host":"ch.example.com","port":9000,"user":"default","ssl":true,"verify":true}`,
		`{"host":"ch.example.com","port":8443,"user":"default","ssl":false,"verify":true}`,
		`{"host":"ch.example.com","port":8443,"user":"default","ssl":true,"verify":false}`,
		`{"host":"ch.example.com","port":8443,"user":"default","ssl":true,"verify":true,"ca_cert":"PEM"}`,
		`{"host":"ch.example.com","port":8443,"user":"default","ssl":true,"verify":true,"server_host_name":"x"}`,
	} {
		env := e.patch(t, e.editorHTTP, map[string]any{"data": json.RawMessage(d)})
		assert.Contains(t, env.Validation.Columns, "password", "every destination field counts: %s", d)
	}

	env = e.patch(t, e.editorHTTP, map[string]any{
		"name": "renamed",
		"data": json.RawMessage(`{"host":"ch.example.com","port":8443,"user":"someone-else","ssl":true,"verify":true}`),
	})
	assert.True(t, env.Result, "a new name and user keep the password")
	assert.Equal(t, before, rawSecretsColumn(t, e.s, e.connID))

	env = e.patch(t, e.editorHTTP, map[string]any{"data": moved, "secrets": map[string]any{"password": "typed-again"}})
	assert.True(t, env.Result, "with the password supplied again the new host is saved")
	assert.Equal(t, "typed-again", resolvedSecrets(t, e.s, e.connID)["password"])
	assert.Empty(t, e.retargets(t), "nothing stored travelled, so the permission was not used")
}

func TestConnectionRetarget_TestWithoutThePermission(t *testing.T) {
	e := newRetargetEnv(t)
	target := newDialCounter(t)

	env := e.test(t, e.editorHTTP, map[string]any{"data": target.data()})
	assert.False(t, env.Validation.Result, "a test against a new host without the password is refused")
	assert.Contains(t, env.Validation.Columns["password"], "must be supplied again")
	assert.Zero(t, target.dials.Load(), "the stored password never leaves for the new host")

	env = e.test(t, e.editorHTTP, map[string]any{"data": target.data(), "secrets": map[string]any{"password": "typed"}})
	assert.True(t, env.Result, "with the password typed the test runs: %v", env.Errors)
	assert.NotZero(t, target.dials.Load())
	assert.Empty(t, e.retargets(t))
}

func TestConnectionRetarget_ThePermissionAppliesAndIsRecorded(t *testing.T) {
	e := newRetargetEnv(t)
	target := newDialCounter(t)

	env := e.test(t, e.adminClient, map[string]any{"data": target.data()})
	assert.True(t, env.Result, "an admin holds retarget: %v", env.Errors)
	assert.NotZero(t, target.dials.Load())

	moved := json.RawMessage(`{"host":"moved.example.com","port":8443,"user":"default","ssl":true,"verify":true}`)
	env = e.patch(t, e.adminClient, map[string]any{"data": moved})
	require.True(t, env.Result, "an admin moves the connection without the password: %v", env.Validation)
	assert.Equal(t, secretPassword, resolvedSecrets(t, e.s, e.connID)["password"], "the stored password is kept")

	got := e.retargets(t)
	require.Len(t, got, 2, "one event per use: the test and the save")
	byOp := map[string]map[string]any{}
	for _, d := range got {
		byOp[d["operation"].(string)] = d
		assert.Equal(t, e.admin.Username, d["actor"])
		assert.Equal(t, []any{"password"}, d["secrets"])
		assert.Equal(t, "ch.example.com", d["from"].(map[string]any)["host"])
	}
	require.Contains(t, byOp, "test")
	require.Contains(t, byOp, "update")
	assert.Equal(t, "127.0.0.1", byOp["test"]["to"].(map[string]any)["host"])
	assert.Equal(t, "moved.example.com", byOp["update"]["to"].(map[string]any)["host"])
	assert.Equal(t, "activity", byOp["test"]["category"], "a test changes nothing")
	assert.Equal(t, "change", byOp["update"]["category"])
}

func TestConnectionRetarget_NeverWhereTheTransportDoesNotAllowIt(t *testing.T) {
	e := newRetargetEnv(t)
	target := newDialCounter(t)
	admin := model.Principal{ID: e.admin.ID, Username: e.admin.Username, Kind: store.UserKindUser}
	secrets := testutil.NewSecrets(t)
	ctx := context.Background()

	conns := connsdomain.NewService(e.s, secrets, testutil.AuditRecorder())
	_, errs, err := conns.Update(ctx, admin, e.slug,
		connsdomain.Input{Kind: "clickhouse", Data: &connsdomain.ClickhouseData{Host: "moved.example.com"}},
		patch.Of("data.host"), connsdomain.RetargetNever)
	require.NoError(t, err)
	assert.Contains(t, errs, "password", "the permission is not honoured where the transport never lets it apply")

	tester := servicesdomain.NewService(e.s, secrets, testutil.AuditRecorder())
	typed := &connsdomain.ClickhouseData{}
	require.NoError(t, json.Unmarshal(target.data(), typed))
	_, testErrs, err := tester.TestExistingConnection(ctx, admin, e.slug,
		servicesdomain.ConnectionOverrides{Data: typed}, connsdomain.RetargetNever)
	require.NoError(t, err)
	assert.Contains(t, testErrs, "password")
	assert.Zero(t, target.dials.Load())
	assert.Empty(t, e.retargets(t))
}

func TestConnectionRetarget_GRPC(t *testing.T) {
	s := requireStore(t)
	c := newGRPCClients(t, s)
	_, ctx := grpcManager(t, s)
	slug := testutil.UniqueSlug(t, "conn")
	dropConnection(t, c, ctx, slug)
	_, err := c.conns.CreateConnection(ctx, &telescopev1.CreateConnectionRequest{Connection: clickhouseConnection(slug, "A")})
	require.NoError(t, err)

	moved := &telescopev1.Connection{Slug: slug, Config: &telescopev1.Connection_Clickhouse{Clickhouse: &telescopev1.ClickHouseConnection{
		Host: "moved.internal",
	}}}
	_, err = c.conns.UpdateConnection(ctx, &telescopev1.UpdateConnectionRequest{
		Connection: moved, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"clickhouse.host"}},
	})
	assert.Contains(t, violations(t, err), "connection.clickhouse.password",
		"the owner of a connection does not hold retarget")

	moved.GetClickhouse().Password = "hunter3"
	_, err = c.conns.UpdateConnection(ctx, &telescopev1.UpdateConnectionRequest{
		Connection: moved, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"clickhouse.host", "clickhouse.password"}},
	})
	require.NoError(t, err, "with the password in the request the move is saved")

	_, adminCtx := grpcAdmin(t, s)
	moved.GetClickhouse().Host, moved.GetClickhouse().Password = "moved-again.internal", ""
	_, err = c.conns.UpdateConnection(adminCtx, &telescopev1.UpdateConnectionRequest{
		Connection: moved, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"clickhouse.host"}},
	})
	require.NoError(t, err, "gRPC lets an admin's retarget apply")
}
