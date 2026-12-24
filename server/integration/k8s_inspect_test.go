package integration

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/domain/datasources/kubernetes"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

func (e authModeEnv) post(t *testing.T, client *http.Client, path string, body map[string]any) (rbacResponseEnvelope, string) {
	t.Helper()
	resp, err := postJSON(t, e.srv, client, path, body)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	raw := readAndClose(t, resp)
	return decodeEnvelope(t, raw), string(raw)
}

func TestKubeContexts_OwnerCannotInspectAKubeconfigTheyMayNotSave(t *testing.T) {
	e := newAuthModeEnv(t)
	marker := filepath.Join(t.TempDir(), "ran")
	for _, path := range []string{"/contexts", "/test-context"} {
		env, _ := e.post(t, e.editorHTTP, "/ui/v1/connections/"+e.slug+path, map[string]any{
			"data":    map[string]any{"auth_mode": "kubeconfig"},
			"secrets": map[string]any{"kubeconfig": execKubeconfig(marker)},
			"context": "lab",
		})
		assert.Contains(t, env.Validation.Columns["auth_mode"], "global_create_connection", path)
	}
	assert.NoFileExists(t, marker, "the exec plugin never ran")
}

func TestKubeContexts_ADraftNeedsTheRightToCreate(t *testing.T) {
	e := newAuthModeEnv(t)
	marker := filepath.Join(t.TempDir(), "ran")
	body := map[string]any{
		"data":    map[string]any{"auth_mode": "kubeconfig"},
		"secrets": map[string]any{"kubeconfig": execKubeconfig(marker)},
		"context": "lab",
	}
	for _, path := range []string{"list-contexts", "test-context"} {
		env, _ := e.post(t, e.editorHTTP, "/ui/v1/services/"+path+"/kubernetes", body)
		assert.False(t, env.Result, path)
		assert.Contains(t, env.Errors, "insufficient permissions", path)
	}
	assert.NoFileExists(t, marker)

	env, raw := e.post(t, e.adminClient, "/ui/v1/services/list-contexts/kubernetes", body)
	require.True(t, env.Result, raw)
	assert.Contains(t, raw, `"lab"`)
	assert.NoFileExists(t, marker, "a list of contexts asks no cluster and runs no plugin")

	_, raw = e.post(t, e.adminClient, "/ui/v1/services/test-context/kubernetes", body)
	assert.NotContains(t, raw, "insufficient permissions")
	assert.FileExists(t, marker, "a test does run it, for those who may")
}

func TestKubeContexts_AStrangerDoesNotLearnThatTheConnectionExists(t *testing.T) {
	e := newAuthModeEnv(t)
	stranger := testutil.CreateLocalUser(t, e.s, testutil.UniqueUsername(t), "p@ssword12")
	client := newCookieClient(t)
	loginAsUser(t, e.srv, client, stranger.Username, "p@ssword12")
	for _, path := range []string{"/contexts", "/test-context"} {
		known, _ := e.post(t, client, "/ui/v1/connections/"+e.slug+path, map[string]any{"context": "lab"})
		unknown, _ := e.post(t, client, "/ui/v1/connections/no-such-connection"+path, map[string]any{"context": "lab"})
		assert.False(t, known.Result, path)
		assert.Equal(t, unknown.Errors, known.Errors, path)
	}
}

func TestKubeContexts_AStoredSecretStaysWithItsAddress(t *testing.T) {
	e := newAuthModeEnv(t)
	evil := newFakeAPIServer(t)
	body := map[string]any{"data": evil.data(), "context": "default"}

	for _, path := range []string{"/contexts", "/test-context"} {
		env, raw := e.post(t, e.editorHTTP, "/ui/v1/connections/"+e.slug+path, body)
		assert.False(t, env.Validation.Result, path)
		assert.Contains(t, env.Validation.Columns["token"], "must be supplied again", "%s: %s", path, raw)
	}
	assert.Empty(t, e.retargets(t))
	assert.Zero(t, evil.requests.Load())

	env, raw := e.post(t, e.adminClient, "/ui/v1/connections/"+e.slug+"/contexts", body)
	require.True(t, env.Result, raw)
	assert.Empty(t, e.retargets(t), "a list of contexts sends no secret, so there is nothing to record")
	assert.Zero(t, evil.requests.Load())

	_, raw = e.post(t, e.adminClient, "/ui/v1/connections/"+e.slug+"/test-context", body)
	assert.Contains(t, raw, "has no context")
	assert.Empty(t, e.retargets(t), "a context that is not there gets no request, so no secret either")

	body["context"] = "127.0.0.1"
	_, raw = e.post(t, e.adminClient, "/ui/v1/connections/"+e.slug+"/test-context", body)
	assert.Len(t, e.retargets(t), 1, raw)
	assert.Positive(t, evil.requests.Load())
}

func TestPreviewNamespaces_NeedsUseOfTheConnection(t *testing.T) {
	e := newAuthModeEnv(t)
	path := "/ui/v1/services/preview-namespaces/kubernetes"
	body := map[string]any{"connection": e.slug, "data": map[string]any{}}

	reader := testutil.CreateLocalUser(t, e.s, testutil.UniqueUsername(t), "p@ssword12")
	client := newCookieClient(t)
	loginAsUser(t, e.srv, client, reader.Username, "p@ssword12")

	known, _ := e.post(t, client, path, body)
	unknown, _ := e.post(t, client, path, map[string]any{"connection": "no-such-connection", "data": map[string]any{}})
	assert.False(t, known.Result)
	assert.Equal(t, unknown.Errors, known.Errors, "a hidden connection answers as one that does not exist")

	testutil.GrantConnectionRoleToUserFixture(t, e.s, e.connID, reader.ID, "tlsc-viewer")
	env, raw := e.post(t, client, path, body)
	assert.False(t, env.Result, "to see a connection is not to use it: %s", raw)

	home := newFakeAPIServer(t)
	own := testutil.UniqueSlug(t, "k8s")
	ownID, _ := createConnectionViaAPI(t, e.s, e.srv, e.adminClient, map[string]any{
		"kind": "kubernetes", "slug": own, "name": own,
		"data": home.data(), "secrets": map[string]any{"token": k8sStoredToken},
	})
	testutil.GrantConnectionRoleToUserFixture(t, e.s, ownID, reader.ID, "tlsc-user")
	env, raw = e.post(t, client, path, map[string]any{"connection": own, "data": map[string]any{}})
	assert.True(t, env.Result, "use is enough: %s", raw)
	assert.Contains(t, raw, `"namespaces":[]`)
	assert.NotContains(t, raw, home.URL)
	assert.NotContains(t, raw, k8sStoredToken)
	asked := home.requests.Load()
	assert.Positive(t, asked)
	home.Close()
	_, raw = e.post(t, client, path, map[string]any{"connection": own, "data": map[string]any{}})
	assert.Contains(t, raw, "The data source could not be reached")
	assert.NotContains(t, raw, home.Listener.Addr().String(), "an error does not name the address of the cluster")

	ch := testutil.UniqueSlug(t, "ch")
	createConnectionViaAPI(t, e.s, e.srv, e.adminClient, map[string]any{
		"kind": "clickhouse", "slug": ch, "name": ch,
		"data": json.RawMessage(validClickhouseData), "secrets": map[string]any{"password": secretPassword},
	})
	env, _ = e.post(t, e.adminClient, path, map[string]any{"connection": ch, "data": map[string]any{}})
	assert.NotEmpty(t, env.Validation.Columns["connection"], "a connection of another kind")
}

func TestCollection_NeedsReadOfTheSource(t *testing.T) {
	e := newAuthModeEnv(t)
	kubernetes.SetMetadataCache(e.s)
	t.Cleanup(func() { kubernetes.SetMetadataCache(nil) })
	slug := testutil.UniqueSlug(t, "k8s")
	srcID := testutil.CreateSource(t, e.s, "kubernetes", slug, &e.connID)
	reader := testutil.CreateLocalUser(t, e.s, testutil.UniqueUsername(t), "p@ssword12")
	client := newCookieClient(t)
	loginAsUser(t, e.srv, client, reader.Username, "p@ssword12")

	get := func(path string) string {
		t.Helper()
		resp, err := client.Get(e.srv.URL + path)
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		return string(readAndClose(t, resp))
	}
	for _, tail := range []string{"/collection", "/collected-pods"} {
		hidden := decodeEnvelope(t, []byte(get("/ui/v1/sources/"+slug+tail)))
		unknown := decodeEnvelope(t, []byte(get("/ui/v1/sources/no-such-source"+tail)))
		assert.False(t, hidden.Result, tail)
		assert.Equal(t, unknown.Errors, hidden.Errors, tail)
	}

	testutil.GrantSourceRoleToUserFixture(t, e.s, srcID, reader.ID, "tlsc-viewer")
	status := get("/ui/v1/sources/" + slug + "/collection")
	assert.True(t, decodeEnvelope(t, []byte(status)).Result, status)
	assert.Contains(t, status, `"state":"pending"`)
	assert.NotContains(t, status, "cluster-token")
	pods := get("/ui/v1/sources/" + slug + "/collected-pods?sort=pod&order=desc&limit=10")
	assert.True(t, decodeEnvelope(t, []byte(pods)).Result, pods)
	assert.Contains(t, pods, `"total":0`)
	assert.False(t, decodeEnvelope(t, []byte(get("/ui/v1/sources/"+slug+"/collected-pods?sort=labels"))).Result)

	other := testutil.UniqueSlug(t, "docker")
	otherID := testutil.CreateSource(t, e.s, "docker", other, nil)
	testutil.GrantSourceRoleToUserFixture(t, e.s, otherID, reader.ID, "tlsc-viewer")
	assert.False(t, decodeEnvelope(t, []byte(get("/ui/v1/sources/"+other+"/collection"))).Result, "only Kubernetes is collected")
}

func TestK8sCollectorCounters_GoWithTheCollectedData(t *testing.T) {
	s := requireStore(t)
	ctx := t.Context()
	srcID := testutil.CreateSource(t, s, "kubernetes", testutil.UniqueSlug(t, "k8s"), nil)
	state := store.K8sContextState{SourceID: srcID, Context: "ctx-a", State: store.K8sContextStateReady, Generation: "g"}
	require.NoError(t, s.UpsertK8sContextState(ctx, state))
	require.NoError(t, s.AddK8sContextCounters(ctx, srcID, "ctx-a", store.K8sCollectorCounters{WatchFailures: 3}))
	require.NoError(t, s.DeleteK8sSourceData(ctx, srcID))
	require.NoError(t, s.UpsertK8sContextState(ctx, state))
	states, err := s.ListK8sContextStates(ctx, srcID)
	require.NoError(t, err)
	require.Len(t, states, 1)
	assert.Zero(t, states[0].WatchFailures)
	assert.Nil(t, states[0].LastEventAt)
}
