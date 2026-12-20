package integration

import (
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

const k8sStoredToken = "stored-cluster-token"

type fakeAPIServer struct {
	*httptest.Server
	requests atomic.Int64
	auth     atomic.Value
}

func newFakeAPIServer(t *testing.T) *fakeAPIServer {
	t.Helper()
	f := &fakeAPIServer{}
	f.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.requests.Add(1)
		f.auth.Store(r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"kind":"NamespaceList","apiVersion":"v1","metadata":{},"items":[]}`))
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeAPIServer) caPEM() string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: f.Certificate().Raw}))
}

func (f *fakeAPIServer) data() json.RawMessage {
	raw, _ := json.Marshal(map[string]any{"auth_mode": "credentials", "server": f.URL, "ca_data": f.caPEM()})
	return raw
}

func credentialsConnection(slug, server, ca, token string) *telescopev1.Connection {
	return &telescopev1.Connection{
		Slug: slug, Name: slug,
		Config: &telescopev1.Connection_Kubernetes{Kubernetes: &telescopev1.KubernetesConnection{
			Auth: &telescopev1.KubernetesConnection_Credentials{Credentials: &telescopev1.KubernetesCredentials{
				Server: server, CaData: ca, Token: token,
			}},
		}},
	}
}

func TestKubernetesCredentials_GRPC(t *testing.T) {
	s := requireStore(t)
	c := newGRPCClients(t, s)
	_, ctx := grpcManager(t, s)
	api := newFakeAPIServer(t)
	slug := testutil.UniqueSlug(t, "k8s")
	dropConnection(t, c, ctx, slug)

	_, err := c.conns.CreateConnection(ctx, &telescopev1.CreateConnectionRequest{
		Connection: credentialsConnection(slug, "http://plain.example:6443", "", k8sStoredToken),
	})
	assert.Contains(t, violations(t, err)["connection.kubernetes.credentials.server"], "https")

	created, err := c.conns.CreateConnection(ctx, &telescopev1.CreateConnectionRequest{
		Connection: credentialsConnection(slug, api.URL, api.caPEM(), k8sStoredToken),
	})
	require.NoError(t, err)
	creds := created.GetKubernetes().GetCredentials()
	assert.Equal(t, api.URL, creds.GetServer())
	assert.True(t, creds.GetTokenSet())
	assert.False(t, creds.GetClientKeyDataSet())
	assert.Empty(t, creds.GetToken(), "a token is never sent back")

	moved := credentialsConnection(slug, "https://evil.example:6443", "", "")
	_, err = c.conns.UpdateConnection(ctx, &telescopev1.UpdateConnectionRequest{
		Connection: moved, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"kubernetes.credentials.server"}},
	})
	assert.Contains(t, violations(t, err)["connection.kubernetes.credentials.token"], "must be supplied again",
		"the owner of a connection does not hold retarget")

	_, adminCtx := grpcAdmin(t, s)
	_, err = c.conns.UpdateConnection(adminCtx, &telescopev1.UpdateConnectionRequest{
		Connection: moved, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"kubernetes.credentials.server"}},
	})
	require.NoError(t, err, "an admin's retarget applies")

	other := &telescopev1.Connection{Slug: slug, Config: &telescopev1.Connection_Kubernetes{Kubernetes: &telescopev1.KubernetesConnection{
		Auth: &telescopev1.KubernetesConnection_Kubeconfig{Kubeconfig: &telescopev1.KubernetesKubeconfig{Path: "/etc/hosts"}},
	}}}
	_, err = c.conns.UpdateConnection(ctx, &telescopev1.UpdateConnectionRequest{
		Connection: other, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"kubernetes.kubeconfig"}},
	})
	assert.Contains(t, violations(t, err)["connection.kubernetes.kubeconfig.path"], "outside the allowed paths",
		"a path is checked against the masks of the server config")

	other.GetKubernetes().GetKubeconfig().Path = ""
	_, err = c.conns.UpdateConnection(ctx, &telescopev1.UpdateConnectionRequest{
		Connection: other, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"kubernetes.kubeconfig"}},
	})
	assert.Contains(t, violations(t, err), "connection.kubernetes.kubeconfig.content",
		"a change of branch needs the secret of the new branch")

	other.GetKubernetes().GetKubeconfig().Content = "apiVersion: v1"
	switched, err := c.conns.UpdateConnection(ctx, &telescopev1.UpdateConnectionRequest{
		Connection: other, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"kubernetes.kubeconfig"}},
	})
	require.NoError(t, err)
	assert.True(t, switched.GetKubernetes().GetKubeconfig().GetContentSet())
	assert.Nil(t, switched.GetKubernetes().GetCredentials())

	row, err := s.GetConnectionBySlug(ctx, slug)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"auth_mode": "kubeconfig", "kubeconfig": "apiVersion: v1",
		"kubeconfig_hash": sha256Hex("apiVersion: v1")},
		resolvedSecrets(t, s, row.ID), "the token of the old branch is deleted, and its fields with it")
}

func TestKubernetesCredentials_TheTokenStaysWithItsServer(t *testing.T) {
	s := requireStore(t)
	admin := testutil.CreateAdminUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	editor := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	srv, _ := testutil.NewServer(t, testutil.NewRouter(t, s))
	adminClient, editorClient := newCookieClient(t), newCookieClient(t)
	loginAsUser(t, srv, adminClient, admin.Username, "p@ssword12")
	loginAsUser(t, srv, editorClient, editor.Username, "p@ssword12")

	home, evil := newFakeAPIServer(t), newFakeAPIServer(t)
	slug := testutil.UniqueSlug(t, "k8s")
	connID, _ := createConnectionViaAPI(t, s, srv, adminClient, map[string]any{
		"kind": "kubernetes", "slug": slug, "name": slug,
		"data":    home.data(),
		"secrets": map[string]any{"token": k8sStoredToken},
	})
	testutil.GrantConnectionRoleToUserFixture(t, s, connID, editor.ID, "tlsc-owner")

	test := func(client *http.Client, body map[string]any) rbacResponseEnvelope {
		resp, err := postJSON(t, srv, client, "/ui/v1/connections/"+slug+"/test", body)
		require.NoError(t, err)
		raw := readAndClose(t, resp)
		assert.NotContains(t, string(raw), k8sStoredToken)
		return decodeEnvelope(t, raw)
	}
	save := func(client *http.Client, body map[string]any) rbacResponseEnvelope {
		body["kind"], body["slug"], body["name"] = "kubernetes", slug, slug
		resp, err := patchJSON(t, srv, client, "/ui/v1/connections/"+slug, body)
		require.NoError(t, err)
		return decodeEnvelope(t, readAndClose(t, resp))
	}

	env := test(editorClient, map[string]any{})
	require.True(t, env.Result, "the stored connection tests fine: %v", env.Errors)
	assert.Equal(t, "Bearer "+k8sStoredToken, home.auth.Load())

	env = test(editorClient, map[string]any{"data": evil.data()})
	assert.False(t, env.Validation.Result)
	assert.Contains(t, env.Validation.Columns["token"], "must be supplied again")
	assert.Zero(t, evil.requests.Load(), "the stored token never leaves for the new server")

	env = save(editorClient, map[string]any{"data": evil.data()})
	assert.False(t, env.Validation.Result)
	assert.Contains(t, env.Validation.Columns["token"], "must be supplied again")
	assert.Contains(t, rawDataColumn(t, s, connID), home.URL, "nothing is saved")

	env = test(editorClient, map[string]any{"data": evil.data(), "secrets": map[string]any{"token": "typed"}})
	require.True(t, env.Result, "with a token typed the test runs: %v", env.Errors)
	assert.Equal(t, "Bearer typed", evil.auth.Load())

	env = test(adminClient, map[string]any{"data": evil.data()})
	require.True(t, env.Result, "an admin holds retarget: %v", env.Errors)
	assert.Equal(t, "Bearer "+k8sStoredToken, evil.auth.Load(), "with retarget the stored token goes along")

	env = save(editorClient, map[string]any{"data": json.RawMessage(
		`{"auth_mode":"credentials","server":"` + home.URL + `","ca_data":` + mustJSON(t, home.caPEM()) + `,"context_filter":"name = 'x'"}`)})
	assert.False(t, env.Validation.Result)
	assert.Contains(t, env.Validation.Columns["context_filter"], "not used")

	env = save(editorClient, map[string]any{"data": home.data(), "secrets": map[string]any{"kubeconfig": "apiVersion: v1"}})
	assert.False(t, env.Validation.Result)
	assert.Contains(t, env.Validation.Columns["kubeconfig"], "not used")
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	require.NoError(t, err)
	return string(raw)
}

func TestKubernetesCredentials_UncheckedSecrets(t *testing.T) {
	s := requireStore(t)
	c := newGRPCClients(t, s)
	_, ctx := grpcManager(t, s)
	api := newFakeAPIServer(t)
	slug := testutil.UniqueSlug(t, "k8s")
	dropConnection(t, c, ctx, slug)

	noToken := credentialsConnection(slug, api.URL, api.caPEM(), "")
	_, err := c.conns.CreateConnection(ctx, &telescopev1.CreateConnectionRequest{Connection: noToken, ValidateOnly: true})
	assert.Contains(t, violations(t, err), "connection.kubernetes.credentials.token", "a dry run without the token fails as the real call would")

	_, err = c.conns.CreateConnection(ctx, &telescopev1.CreateConnectionRequest{Connection: noToken, ValidateOnly: true, UncheckedSecrets: []string{"token"}})
	require.NoError(t, err, "a token that the real call will send counts as sent")
	_, err = s.GetConnectionBySlug(ctx, slug)
	require.ErrorIs(t, err, store.ErrNotFound)

	_, err = c.conns.CreateConnection(ctx, &telescopev1.CreateConnectionRequest{Connection: noToken, UncheckedSecrets: []string{"token"}})
	assert.Contains(t, violations(t, err), "unchecked_secrets", "a real call sends its secrets")

	_, err = c.conns.CreateConnection(ctx, &telescopev1.CreateConnectionRequest{Connection: credentialsConnection(slug, api.URL, api.caPEM(), k8sStoredToken)})
	require.NoError(t, err)

	moved := &telescopev1.UpdateConnectionRequest{
		Connection:   credentialsConnection(slug, "https://other.example:6443", "", ""),
		UpdateMask:   &fieldmaskpb.FieldMask{Paths: []string{"kubernetes.credentials.server"}},
		ValidateOnly: true,
	}
	_, err = c.conns.UpdateConnection(ctx, moved)
	assert.Contains(t, violations(t, err)["connection.kubernetes.credentials.token"], "must be supplied again")

	moved.UncheckedSecrets = []string{"token"}
	_, err = c.conns.UpdateConnection(ctx, moved)
	require.NoError(t, err, "the token sent again satisfies the rule in a dry run")

	got, err := c.conns.GetConnection(ctx, &telescopev1.GetConnectionRequest{Slug: slug})
	require.NoError(t, err)
	assert.Equal(t, api.URL, got.GetKubernetes().GetCredentials().GetServer())
	row, err := s.GetConnectionBySlug(ctx, slug)
	require.NoError(t, err)
	assert.Equal(t, k8sStoredToken, resolvedSecrets(t, s, row.ID)["token"], "the stored token is kept")
}
