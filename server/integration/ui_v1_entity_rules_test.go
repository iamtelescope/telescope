package integration

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/testutil"
)

func getEnvelope(t *testing.T, srv *httptest.Server, client *http.Client, path string) ([]byte, rbacResponseEnvelope) {
	t.Helper()
	resp, err := client.Get(srv.URL + path)
	require.NoError(t, err)
	body := readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, body)
	return body, decodeEnvelope(t, body)
}

func sendEnvelope(t *testing.T, send func() (*http.Response, error)) rbacResponseEnvelope {
	t.Helper()
	resp, err := send()
	require.NoError(t, err)
	body := readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, body)
	return decodeEnvelope(t, body)
}

func TestUIv1Sources_CreateDefaultsAndPermissions(t *testing.T) {
	s := requireStore(t)
	adminUser := testutil.CreateAdminUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	viewer := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	connID := testutil.CreateConnection(t, s, "clickhouse", testutil.UniqueGroupName(t), validClickhouseData)
	srv, _ := testutil.NewServer(t, testutil.NewRouter(t, s))
	admin := sessionFor(t, srv, adminUser)
	other := sessionFor(t, srv, viewer)
	slug := testutil.UniqueSlug(t, "src")

	create := map[string]any{
		"kind":                   "clickhouse",
		"slug":                   slug,
		"name":                   "Prod logs",
		"time_column":            "ts",
		"severity_column":        "severity",
		"default_chosen_columns": []string{"ts", "body"},
		"columns":                json.RawMessage(validClickhouseColumns),
		"connection":             testutil.ConnectionSlug(t, s, connID),
		"data":                   json.RawMessage(validClickhouseSourceData),
	}
	env := sendEnvelope(t, func() (*http.Response, error) { return postJSON(t, srv, other, "/ui/v1/sources", create) })
	assert.Contains(t, env.Errors, "insufficient permissions", "creating a source needs the global permission")

	env = sendEnvelope(t, func() (*http.Response, error) { return postJSON(t, srv, admin, "/ui/v1/sources", create) })
	require.True(t, env.Result, env.Errors)
	t.Cleanup(func() { _ = s.DeleteSourceBySlug(context.Background(), slug) })
	assert.True(t, hasSourceRoleBinding(t, s, slug, adminUser.ID, "tlsc-owner"), "the creator owns the new source")

	var det struct {
		Data sourceListEntry `json:"data"`
	}
	body, _ := getEnvelope(t, srv, admin, "/ui/v1/sources/"+slug)
	require.NoError(t, json.Unmarshal(body, &det))
	assert.Equal(t, "separate", det.Data.QueryMode, "clickhouse defaults to query_mode=separate")
	assert.True(t, det.Data.SupportRawQuery, "clickhouse defaults to support_raw_query=true")
	assert.JSONEq(t, validClickhouseSourceData, string(det.Data.Data))
	for _, perm := range []string{"read", "edit", "delete", "use", "grant", "raw_query"} {
		assert.Contains(t, det.Data.Permissions, perm, "an admin holds every source permission")
	}

	_, env = getEnvelope(t, srv, other, "/ui/v1/sources/"+slug)
	assert.Contains(t, env.Errors, "source not found or you have no permission to read it")

	srcID, _ := getSourceIDBySlug(t, s, slug)
	testutil.GrantSourceRoleToUserFixture(t, s, srcID, viewer.ID, "tlsc-viewer")
	var list struct {
		Data struct {
			Items []sourceListEntry `json:"items"`
		} `json:"data"`
	}
	body, _ = getEnvelope(t, srv, other, "/ui/v1/sources?q="+slug)
	require.NoError(t, json.Unmarshal(body, &list))
	require.Len(t, list.Data.Items, 1)
	assert.Equal(t, []string{"read"}, list.Data.Items[0].Permissions, "the viewer role grants read only")
}

func TestUIv1Sources_CreateValidation(t *testing.T) {
	s := requireStore(t)
	adminUser := testutil.CreateAdminUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	connID := testutil.CreateConnection(t, s, "clickhouse", testutil.UniqueGroupName(t), validClickhouseData)
	srv, _ := testutil.NewServer(t, testutil.NewRouter(t, s))
	admin := sessionFor(t, srv, adminUser)

	base := map[string]any{
		"kind":                   "clickhouse",
		"slug":                   "valid-slug",
		"name":                   "ok",
		"time_column":            "ts",
		"severity_column":        "severity",
		"default_chosen_columns": []string{"ts"},
		"columns":                json.RawMessage(validClickhouseColumns),
		"connection":             testutil.ConnectionSlug(t, s, connID),
		"data":                   json.RawMessage(validClickhouseSourceData),
	}

	tests := []struct {
		name           string
		mutate         func(map[string]any)
		expectColumn   string
		expectContains string
	}{
		{"unsupported kind", func(b map[string]any) { b["kind"] = "redis" }, "kind", "Only these kinds are supported"},
		{"blank name", func(b map[string]any) { b["name"] = "" }, "name", "required"},
		{"time_column not in columns", func(b map[string]any) { b["time_column"] = "nope" }, "time_column", "not found in columns list"},
		{"time_column has wrong type", func(b map[string]any) { b["time_column"] = "body" }, "time_column", "valid time-related type"},
		{"missing data.table", func(b map[string]any) { b["data"] = json.RawMessage(`{"database":"logs"}`) }, "data", "table"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			body := cloneMap(base)
			tc.mutate(body)
			env := sendEnvelope(t, func() (*http.Response, error) { return postJSON(t, srv, admin, "/ui/v1/sources", body) })
			assert.False(t, env.Validation.Result, "validation must fail for %s", tc.name)
			assert.Contains(t, env.Validation.Columns[tc.expectColumn], tc.expectContains,
				"expected %s.%s ⊃ %q, got %v", tc.name, tc.expectColumn, tc.expectContains, env.Validation.Columns)
		})
	}
}

func TestUIv1Sources_DockerKubernetesDefaults(t *testing.T) {
	s := requireStore(t)
	adminUser := testutil.CreateAdminUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	dockerConn := testutil.CreateConnection(t, s, "docker",
		testutil.UniqueGroupName(t), `{"address":"unix:///var/run/docker.sock"}`)
	k8sConn := testutil.CreateConnection(t, s, "kubernetes",
		testutil.UniqueGroupName(t), `{"auth_mode":"kubeconfig","kubeconfig":"x","kubeconfig_hash":"y"}`)
	srv, _ := testutil.NewServer(t, testutil.NewRouter(t, s))
	admin := sessionFor(t, srv, adminUser)
	dockerSlug := testutil.UniqueSlug(t, "docker")
	k8sSlug := testutil.UniqueSlug(t, "k8s")

	columnsOf := map[string]string{
		"docker": `{
		"body": {"display_name":"Body","type":"json","autocomplete":false,"suggest":false,"jsonstring":false,"group_by":false,"values":[]},
		"severity": {"display_name":"Sev","type":"string","autocomplete":false,"suggest":false,"jsonstring":false,"group_by":false,"values":[]},
		"stream": {"display_name":"Stream","type":"string","autocomplete":false,"suggest":false,"jsonstring":false,"group_by":false,"values":[]},
		"container_name": {"display_name":"Container","type":"string","autocomplete":false,"suggest":false,"jsonstring":false,"group_by":false,"values":[]}
	}`,
		"kubernetes": `{
		"body": {"display_name":"Body","type":"json","autocomplete":false,"suggest":false,"jsonstring":false,"group_by":false,"values":[]},
		"severity": {"display_name":"Sev","type":"string","autocomplete":false,"suggest":false,"jsonstring":false,"group_by":false,"values":[]},
		"pod": {"display_name":"Pod","type":"string","autocomplete":false,"suggest":false,"jsonstring":false,"group_by":false,"values":[]},
		"container": {"display_name":"Container","type":"string","autocomplete":false,"suggest":false,"jsonstring":false,"group_by":false,"values":[]}
	}`,
	}
	create := func(kind, slug string, connID int64, chosen []string) {
		t.Helper()
		env := sendEnvelope(t, func() (*http.Response, error) {
			return postJSON(t, srv, admin, "/ui/v1/sources", map[string]any{
				"kind":                   kind,
				"slug":                   slug,
				"name":                   slug,
				"time_column":            "time",
				"severity_column":        "severity",
				"default_chosen_columns": chosen,
				"columns":                json.RawMessage(columnsOf[kind]),
				"connection":             testutil.ConnectionSlug(t, s, connID),
				"data":                   json.RawMessage(`{}`),
			})
		})
		require.True(t, env.Result, env.Errors)
		require.True(t, env.Validation.Result, "%+v", env.Validation)
		t.Cleanup(func() { _ = s.DeleteSourceBySlug(context.Background(), slug) })
	}
	var det struct {
		Data sourceListEntry `json:"data"`
	}

	create("docker", dockerSlug, dockerConn, []string{"stream", "container_name", "body"})
	body, _ := getEnvelope(t, srv, admin, "/ui/v1/sources/"+dockerSlug)
	require.NoError(t, json.Unmarshal(body, &det))
	assert.False(t, det.Data.SupportRawQuery, "a docker source defaults to support_raw_query=false")
	assert.Equal(t, "combined", det.Data.QueryMode, "a docker source defaults to query_mode=combined")
	assert.NotContains(t, string(body), "context_columns", "the stored default is never read back, so the API does not carry it")
	dockerRow, err := s.GetSourceBySlug(context.Background(), dockerSlug)
	require.NoError(t, err)
	assert.JSONEq(t, `{"container":{}}`, string(dockerRow.ContextColumns))

	create("kubernetes", k8sSlug, k8sConn, []string{"pod", "container", "body"})
	body, _ = getEnvelope(t, srv, admin, "/ui/v1/sources/"+k8sSlug)
	require.NoError(t, json.Unmarshal(body, &det))
	assert.False(t, det.Data.SupportRawQuery, "a kubernetes source defaults to support_raw_query=false")
	assert.False(t, det.Data.ExecuteQueryOnOpen, "a kubernetes source defaults to execute_query_on_open=false")
	k8sRow, err := s.GetSourceBySlug(context.Background(), k8sSlug)
	require.NoError(t, err)
	assert.Contains(t, string(k8sRow.ContextColumns), "pods_flyql_filter", "the kubernetes context columns include the pod selector")
	assert.NotContains(t, string(k8sRow.ContextColumns), "pods_label_selector",
		"pod label and field selectors are source configuration, not query parameters")
}

func TestUIv1Sources_DockerColumnDescriptionsFromTheForm(t *testing.T) {
	s := requireStore(t)
	adminUser := testutil.CreateAdminUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	dockerConn := testutil.CreateConnection(t, s, "docker",
		testutil.UniqueGroupName(t), `{"address":"unix:///var/run/docker.sock"}`)
	srv, _ := testutil.NewServer(t, testutil.NewRouter(t, s))
	admin := sessionFor(t, srv, adminUser)
	slug := testutil.UniqueSlug(t, "docker")
	columns := json.RawMessage(`{
		"time": {"type":"datetime","description":""},
		"body": {"type":"json","description":"What the payments service printed"},
		"stream": {"type":"string"},
		"severity": {"type":"string"}
	}`)
	env := sendEnvelope(t, func() (*http.Response, error) {
		return postJSON(t, srv, admin, "/ui/v1/sources", map[string]any{
			"kind": "docker", "slug": slug, "name": slug, "time_column": "time", "severity_column": "severity",
			"default_chosen_columns": []string{"body"}, "columns": columns,
			"connection": testutil.ConnectionSlug(t, s, dockerConn), "data": json.RawMessage(`{}`),
		})
	})
	require.True(t, env.Result, env.Errors)
	require.True(t, env.Validation.Result, "%+v", env.Validation)
	t.Cleanup(func() { _ = s.DeleteSourceBySlug(context.Background(), slug) })

	described := func() map[string]string {
		var det struct {
			Data struct {
				Columns map[string]struct {
					Description string `json:"description"`
				} `json:"columns"`
			} `json:"data"`
		}
		body, _ := getEnvelope(t, srv, admin, "/ui/v1/sources/"+slug)
		require.NoError(t, json.Unmarshal(body, &det))
		out := map[string]string{}
		for name, c := range det.Data.Columns {
			out[name] = c.Description
		}
		return out
	}
	got := described()
	assert.Equal(t, "What the payments service printed", got["body"], "the form's text is kept")
	assert.Equal(t, "When the line was written", got["time"], "an empty one reads the default")
	assert.Equal(t, "stdout or stderr", got["stream"])
	assert.Equal(t, "Container labels", got["labels"], "a column the form left out is there, with its default")

	env = sendEnvelope(t, func() (*http.Response, error) {
		return patchJSON(t, srv, admin, "/ui/v1/sources/"+slug, map[string]any{"name": "Renamed"})
	})
	require.True(t, env.Result, env.Errors)
	assert.Equal(t, "What the payments service printed", described()["body"], "a change elsewhere keeps the descriptions")
}

func TestUIv1Sources_DockerColumnsAreTheKindsOwn(t *testing.T) {
	s := requireStore(t)
	adminUser := testutil.CreateAdminUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	dockerConn := testutil.CreateConnection(t, s, "docker",
		testutil.UniqueGroupName(t), `{"address":"unix:///var/run/docker.sock"}`)
	srv, _ := testutil.NewServer(t, testutil.NewRouter(t, s))
	admin := sessionFor(t, srv, adminUser)
	slug := testutil.UniqueSlug(t, "docker")
	env := sendEnvelope(t, func() (*http.Response, error) {
		return postJSON(t, srv, admin, "/ui/v1/sources", map[string]any{
			"kind": "docker", "slug": slug, "name": slug, "time_column": "time", "severity_column": "severity",
			"default_chosen_columns": []string{"body"},
			"columns":                json.RawMessage(`{"body":{"type":"json"},"pod":{"type":"string"}}`),
			"connection":             testutil.ConnectionSlug(t, s, dockerConn), "data": json.RawMessage(`{}`),
		})
	})
	t.Cleanup(func() { _ = s.DeleteSourceBySlug(context.Background(), slug) })
	assert.False(t, env.Validation.Result)
	assert.Equal(t, `a docker source has no column "pod": its columns are fixed`, env.Validation.Fields["columns"])
}
