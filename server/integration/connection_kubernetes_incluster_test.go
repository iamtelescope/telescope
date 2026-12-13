package integration

import (
	"net"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/domain/datasources/incluster"
	"github.com/iamtelescope/telescope/internal/testutil"
)

func runInPodOf(t *testing.T, api *fakeAPIServer, token string) {
	t.Helper()
	d := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(d, "token"), []byte(token), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(d, "ca.crt"), []byte(api.caPEM()), 0o600))
	t.Cleanup(incluster.SetServiceAccountDir(d))
	u, err := url.Parse(api.URL)
	require.NoError(t, err)
	host, port, err := net.SplitHostPort(u.Host)
	require.NoError(t, err)
	t.Setenv("KUBERNETES_SERVICE_HOST", host)
	t.Setenv("KUBERNETES_SERVICE_PORT", port)
}

func inClusterConnection(slug string) *telescopev1.Connection {
	return &telescopev1.Connection{
		Slug: slug, Name: slug,
		Config: &telescopev1.Connection_Kubernetes{Kubernetes: &telescopev1.KubernetesConnection{
			Auth: &telescopev1.KubernetesConnection_InCluster{InCluster: &telescopev1.KubernetesInCluster{}},
		}},
	}
}

func TestKubernetesInCluster_GRPC(t *testing.T) {
	s := requireStore(t)
	c := newGRPCClients(t, s)
	_, ctx := grpcManager(t, s)
	api := newFakeAPIServer(t)
	slug := testutil.UniqueSlug(t, "k8s")
	dropConnection(t, c, ctx, slug)

	t.Cleanup(incluster.SetServiceAccountDir(t.TempDir()))
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	_, err := c.conns.CreateConnection(ctx, &telescopev1.CreateConnectionRequest{Connection: inClusterConnection(slug)})
	assert.Contains(t, violations(t, err)["connection.kubernetes.auth"], "needs the server to run in a Kubernetes pod")

	runInPodOf(t, api, "pod-token")
	_, err = c.conns.CreateConnection(ctx, &telescopev1.CreateConnectionRequest{
		Connection: credentialsConnection(slug, api.URL, api.caPEM(), k8sStoredToken),
	})
	require.NoError(t, err)

	switched, err := c.conns.UpdateConnection(ctx, &telescopev1.UpdateConnectionRequest{
		Connection: inClusterConnection(slug), UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"kubernetes.in_cluster"}},
	})
	require.NoError(t, err)
	assert.NotNil(t, switched.GetKubernetes().GetInCluster())
	assert.Nil(t, switched.GetKubernetes().GetCredentials())

	row, err := s.GetConnectionBySlug(ctx, slug)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"auth_mode": "in_cluster"}, resolvedSecrets(t, s, row.ID),
		"the token and the fields of the old branch are deleted")
}

func TestKubernetesInCluster_TestUsesThePodToken(t *testing.T) {
	s := requireStore(t)
	admin := testutil.CreateAdminUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	srv, _ := testutil.NewServer(t, testutil.NewRouter(t, s))
	client := newCookieClient(t)
	loginAsUser(t, srv, client, admin.Username, "p@ssword12")
	api := newFakeAPIServer(t)
	runInPodOf(t, api, "pod-token")

	slug := testutil.UniqueSlug(t, "k8s")
	createConnectionViaAPI(t, s, srv, client, map[string]any{
		"kind": "kubernetes", "slug": slug, "name": slug,
		"data": map[string]any{"auth_mode": "in_cluster"},
	})

	resp, err := postJSON(t, srv, client, "/ui/v1/connections/"+slug+"/test", map[string]any{})
	require.NoError(t, err)
	env := decodeEnvelope(t, readAndClose(t, resp))
	require.True(t, env.Result, "%v", env.Errors)
	assert.Equal(t, "Bearer pod-token", api.auth.Load())
}
