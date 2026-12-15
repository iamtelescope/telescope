package integration

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/testutil"
)

func execKubeconfig(marker string) string {
	return fmt.Sprintf(`apiVersion: v1
kind: Config
clusters:
- name: lab
  cluster:
    server: https://127.0.0.1:1
contexts:
- name: lab
  context:
    cluster: lab
    user: lab
current-context: lab
users:
- name: lab
  user:
    exec:
      apiVersion: client.authentication.k8s.io/v1beta1
      command: /bin/sh
      args: ["-c", "touch %s"]
`, marker)
}

type authModeEnv struct {
	retargetEnv
}

func newAuthModeEnv(t *testing.T) authModeEnv {
	t.Helper()
	s := requireStore(t)
	admin := testutil.CreateAdminUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	owner := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	srv, _ := testutil.NewServer(t, testutil.NewRouter(t, s))
	adminClient, ownerClient := newCookieClient(t), newCookieClient(t)
	loginAsUser(t, srv, adminClient, admin.Username, "p@ssword12")
	loginAsUser(t, srv, ownerClient, owner.Username, "p@ssword12")
	slug := testutil.UniqueSlug(t, "conn")
	connID, _ := createConnectionViaAPI(t, s, srv, adminClient, map[string]any{
		"kind": "kubernetes", "slug": slug, "name": slug,
		"data":    map[string]any{"auth_mode": "credentials", "server": "https://k8s.example.com"},
		"secrets": map[string]any{"token": "cluster-token"},
	})
	testutil.GrantConnectionRoleToUserFixture(t, s, connID, owner.ID, "tlsc-owner")
	return authModeEnv{retargetEnv{s: s, srv: srv, admin: admin, adminClient: adminClient, editor: owner,
		editorHTTP: ownerClient, connID: connID, slug: slug}}
}

func (e authModeEnv) patchK8s(t *testing.T, body map[string]any) rbacResponseEnvelope {
	t.Helper()
	body["kind"], body["slug"], body["name"] = "kubernetes", e.slug, e.slug
	resp, err := patchJSON(t, e.srv, e.editorHTTP, "/ui/v1/connections/"+e.slug, body)
	require.NoError(t, err)
	return decodeEnvelope(t, readAndClose(t, resp))
}

func TestConnectionAuthMode_OwnerCannotSwitchToKubeconfig(t *testing.T) {
	e := newAuthModeEnv(t)
	marker := filepath.Join(t.TempDir(), "ran")
	before := rawDataColumn(t, e.s, e.connID)

	env := e.patchK8s(t, map[string]any{
		"data":    map[string]any{"auth_mode": "kubeconfig"},
		"secrets": map[string]any{"kubeconfig": execKubeconfig(marker)},
	})
	assert.False(t, env.Validation.Result, "an owner without create_connection cannot switch to kubeconfig")
	assert.Contains(t, env.Validation.Columns["auth_mode"], "global_create_connection")
	assert.Equal(t, before, rawDataColumn(t, e.s, e.connID), "nothing is saved")

	env = e.test(t, e.editorHTTP, map[string]any{
		"data":    map[string]any{"auth_mode": "kubeconfig"},
		"secrets": map[string]any{"kubeconfig": execKubeconfig(marker)},
	})
	assert.False(t, env.Validation.Result, "nor test the connection in kubeconfig mode")
	assert.Contains(t, env.Validation.Columns["auth_mode"], "global_create_connection")
	assert.NoFileExists(t, marker, "the exec plugin never ran")
}

func TestConnectionAuthMode_OwnerCannotSwitchToInCluster(t *testing.T) {
	e := newAuthModeEnv(t)
	env := e.patchK8s(t, map[string]any{"data": map[string]any{"auth_mode": "in_cluster"}})
	assert.False(t, env.Validation.Result)
	assert.Contains(t, env.Validation.Columns["auth_mode"], "global_create_connection",
		"the right is checked before the pod is looked for")
}

func TestConnectionAuthMode_OwnerKeepsEditingInTheSameMode(t *testing.T) {
	e := newAuthModeEnv(t)
	env := e.patchK8s(t, map[string]any{
		"data":    map[string]any{"auth_mode": "credentials", "server": "https://k8s.example.com", "max_concurrent_requests": 5},
		"secrets": map[string]any{},
	})
	assert.True(t, env.Result, "a change within the mode needs only edit: %v", env.Validation)
}

func TestConnectionAuthMode_CreatorMaySwitch(t *testing.T) {
	e := newAuthModeEnv(t)
	marker := filepath.Join(t.TempDir(), "ran")
	resp, err := postJSON(t, e.srv, e.adminClient, "/ui/v1/connections/"+e.slug+"/test", map[string]any{
		"data":    map[string]any{"auth_mode": "kubeconfig"},
		"secrets": map[string]any{"kubeconfig": execKubeconfig(marker)},
	})
	require.NoError(t, err)
	env := decodeEnvelope(t, readAndClose(t, resp))
	assert.Empty(t, env.Validation.Columns["auth_mode"], "whoever may create connections may switch the mode")
	_, statErr := os.Stat(marker)
	assert.NoError(t, statErr, "the plugin runs for them: it is the gate above that stops the others")

	data, _ := json.Marshal(map[string]any{"auth_mode": "kubeconfig"})
	resp, err = patchJSON(t, e.srv, e.adminClient, "/ui/v1/connections/"+e.slug, map[string]any{
		"kind": "kubernetes", "slug": e.slug, "name": e.slug,
		"data":    json.RawMessage(data),
		"secrets": map[string]any{"kubeconfig": execKubeconfig(marker)},
	})
	require.NoError(t, err)
	env = decodeEnvelope(t, readAndClose(t, resp))
	assert.True(t, env.Result, "%v", env.Validation)
}
