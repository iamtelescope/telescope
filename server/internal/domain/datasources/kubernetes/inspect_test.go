package kubernetes

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

func TestContextFilter_SharedCases(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "..", "tests-data", "context-filter", "cases.json"))
	require.NoError(t, err)
	var shared struct {
		Contexts []kubeContext `json:"contexts"`
		Cases    []struct {
			Filter  string   `json:"filter"`
			Matched []string `json:"matched"`
		} `json:"cases"`
		Invalid []string `json:"invalid"`
	}
	require.NoError(t, json.Unmarshal(raw, &shared))
	require.NotEmpty(t, shared.Cases)

	api := clientcmdapi.NewConfig()
	for _, c := range shared.Contexts {
		api.Contexts[c.Name] = &clientcmdapi.Context{Cluster: c.Cluster, AuthInfo: c.User, Namespace: c.Namespace}
	}
	cfg := &kubeConfig{hash: "shared-cases", apiCfg: api}
	for _, tc := range shared.Cases {
		t.Run(tc.Filter, func(t *testing.T) {
			list := listContexts(cfg, tc.Filter)
			assert.Empty(t, list.Error)
			assert.Len(t, list.Contexts, len(shared.Contexts), "the ones left out are listed too")
			assert.ElementsMatch(t, tc.Matched, matchedNames(list))
		})
	}
	for _, filter := range shared.Invalid {
		t.Run("invalid "+filter, func(t *testing.T) {
			list := listContexts(cfg, filter)
			assert.Contains(t, list.Error, "context_filter")
			assert.Len(t, list.Contexts, len(shared.Contexts))
			assert.Empty(t, matchedNames(list))
		})
	}
	assert.Len(t, matchedNames(listContexts(cfg, "")), len(shared.Contexts))
}

func matchedNames(list datasources.ContextList) []string {
	out := []string{}
	for _, c := range list.Contexts {
		if c.Matched {
			out = append(out, c.Name)
		}
	}
	return out
}

type fakeCluster struct {
	requests int
	server   *httptest.Server
}

func newFakeCluster(t *testing.T, namespaces ...string) *fakeCluster {
	t.Helper()
	f := &fakeCluster{}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.requests++
		if len(namespaces) == 0 {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		items := make([]string, len(namespaces))
		for i, n := range namespaces {
			items[i] = `{"metadata":{"name":"` + n + `"}}`
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"kind":"NamespaceList","apiVersion":"v1","items":[` + strings.Join(items, ",") + `]}`))
	}))
	t.Cleanup(f.server.Close)
	return f
}

func kubeconfigData(t *testing.T, filter string, clusters map[string]*fakeCluster) json.RawMessage {
	t.Helper()
	cfg := `{"apiVersion":"v1","kind":"Config","users":[{"name":"u","user":{"token":"t"}}],"clusters":[`
	contexts := `],"contexts":[`
	first := true
	for name, c := range clusters {
		if !first {
			cfg += ","
			contexts += ","
		}
		first = false
		cfg += `{"name":"` + name + `","cluster":{"server":"` + c.server.URL + `"}}`
		contexts += `{"name":"` + name + `","context":{"cluster":"` + name + `","user":"u"}}`
	}
	raw, err := json.Marshal(map[string]any{"auth_mode": "kubeconfig", "kubeconfig": cfg + contexts + `]}`, "context_filter": filter})
	require.NoError(t, err)
	return raw
}

func TestListContexts_AsksNoCluster(t *testing.T) {
	good, bad := newFakeCluster(t, "default"), newFakeCluster(t)
	list, fieldErrs, err := (&kubernetesDS{}).ListContexts(t.Context(),
		kubeconfigData(t, `name = "good"`, map[string]*fakeCluster{"good": good, "bad": bad}))
	require.NoError(t, err)
	require.Empty(t, fieldErrs)
	assert.Equal(t, []string{"good"}, matchedNames(list))
	assert.Len(t, list.Contexts, 2)
	assert.Zero(t, good.requests+bad.requests)
}

func TestTestContext_AsksTheNamedCluster(t *testing.T) {
	good, bad := newFakeCluster(t, "default"), newFakeCluster(t)
	data := kubeconfigData(t, "", map[string]*fakeCluster{"good": good, "bad": bad})
	ds := &kubernetesDS{}

	res, _, err := ds.TestContext(t.Context(), data, "good")
	require.NoError(t, err)
	assert.True(t, res.Result)
	assert.Zero(t, bad.requests)

	res, _, err = ds.TestContext(t.Context(), data, "bad")
	require.NoError(t, err)
	assert.False(t, res.Result)
	assert.NotEmpty(t, res.Error)

	res, _, err = ds.TestContext(t.Context(), data, "absent")
	require.NoError(t, err)
	assert.Equal(t, `the kubeconfig has no context "absent"`, res.Error)
}

func TestPreviewNamespaces_ReportsEachContext(t *testing.T) {
	good, bad, out := newFakeCluster(t, "web", "api", "kube-system"), newFakeCluster(t), newFakeCluster(t, "hidden")
	data := kubeconfigData(t, `name != "out"`, map[string]*fakeCluster{"good": good, "bad": bad, "out": out})
	ds := &kubernetesDS{}

	preview, fieldErrs, err := ds.PreviewNamespaces(t.Context(), data, json.RawMessage(`{"namespace":"metadata.name != \"kube-system\""}`))
	require.NoError(t, err)
	require.Empty(t, fieldErrs)
	assert.Empty(t, preview.Error)
	require.Len(t, preview.Contexts, 2)
	assert.Equal(t, "bad", preview.Contexts[0].Context)
	assert.NotEmpty(t, preview.Contexts[0].Error)
	assert.Equal(t, datasources.ContextNamespaces{Context: "good", Namespaces: []string{"api", "web"}}, preview.Contexts[1])
	assert.Zero(t, out.requests, "the context filter of the connection binds the preview")

	_, fieldErrs, err = ds.PreviewNamespaces(t.Context(), data, json.RawMessage(`{"namespace":"(metadata.name = 1"}`))
	require.NoError(t, err)
	assert.Contains(t, fieldErrs, "namespace")
}

func TestInspect_AnErrorDoesNotNameTheCluster(t *testing.T) {
	gone := newFakeCluster(t, "web")
	address := gone.server.Listener.Addr().String()
	data := kubeconfigData(t, "", map[string]*fakeCluster{"gone": gone})
	gone.server.Close()
	ds := &kubernetesDS{}

	res, _, err := ds.TestContext(t.Context(), data, "gone")
	require.NoError(t, err)
	assert.Contains(t, res.Error, "the connection was refused")
	assert.NotContains(t, res.Error, address)

	preview, _, err := ds.PreviewNamespaces(t.Context(), data, json.RawMessage(`{}`))
	require.NoError(t, err)
	require.Len(t, preview.Contexts, 1)
	assert.Contains(t, preview.Contexts[0].Error, "the connection was refused")
	assert.NotContains(t, preview.Contexts[0].Error, address)
}

func TestPreviewNamespaces_DoesNotNameTheFilesOfTheServer(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "ca.crt")
	cfg := `{"apiVersion":"v1","kind":"Config","users":[{"name":"u","user":{"token":"t"}}],` +
		`"clusters":[{"name":"c","cluster":{"server":"https://127.0.0.1:1","certificate-authority":"` + missing + `"}}],` +
		`"contexts":[{"name":"c","context":{"cluster":"c","user":"u"}}]}`
	raw, err := json.Marshal(map[string]any{"auth_mode": "kubeconfig", "kubeconfig": cfg})
	require.NoError(t, err)
	preview, _, err := (&kubernetesDS{}).PreviewNamespaces(t.Context(), raw, json.RawMessage(`{}`))
	require.NoError(t, err)
	out, err := json.Marshal(preview)
	require.NoError(t, err)
	assert.Contains(t, string(out), "The server log has the details")
	assert.NotContains(t, string(out), missing)
}

func TestPreviewNamespaces_GivesWhatItHasWhenTheTimeIsUp(t *testing.T) {
	fast := newFakeCluster(t, "web")
	slow := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	t.Cleanup(slow.Close)
	raw := kubeconfigData(t, "", map[string]*fakeCluster{"fast": fast, "slow": {server: slow}})
	helper, err := (&kubernetesDS{}).buildHelper(0, raw, nil, nil)
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	preview := helper.previewNamespaces(ctx)
	require.Len(t, preview.Contexts, 2)
	assert.Equal(t, []string{"web"}, preview.Contexts[0].Namespaces)
	assert.Equal(t, "no answer within 30s", preview.Contexts[1].Error)
}

func TestNamespacesCacheKey_KnowsTheContextFilter(t *testing.T) {
	cfg := &kubeConfig{hash: "same", apiCfg: clientcmdapi.NewConfig()}
	key := func(p helperParams) string {
		h, err := newKubeHelper(cfg, p)
		require.NoError(t, err)
		return h.namespacesCacheKey
	}
	one := key(helperParams{contextFilter: `name = "a"`})
	assert.Equal(t, one, key(helperParams{contextFilter: `name = "a"`}))
	assert.NotEqual(t, one, key(helperParams{contextFilter: `name = "b"`}))
	assert.NotEqual(t, makeCacheKey("a:b", "c"), makeCacheKey("a", "b:c"))
}
