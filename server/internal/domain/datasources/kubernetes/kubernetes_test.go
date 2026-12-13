package kubernetes

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	flymatcher "github.com/iamtelescope/flyql/golang/v2/matcher"
	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

const sampleKubeconfig = `apiVersion: v1
kind: Config
clusters:
- name: c1
  cluster:
    server: https://1.2.3.4
- name: c2
  cluster:
    server: https://5.6.7.8
contexts:
- name: ctx-prod
  context:
    cluster: c1
    user: u1
    namespace: prod
- name: ctx-dev
  context:
    cluster: c2
    user: u2
users:
- name: u1
  user: {}
- name: u2
  user: {}
`

func TestRegistered(t *testing.T) {
	ds, err := datasources.Get("kubernetes")
	require.NoError(t, err)
	require.NotNil(t, ds)
}

func TestSchema(t *testing.T) {
	assert.Len(t, k8sSchema, 11)
	byName := map[string]datasources.SchemaColumn{}
	for _, c := range k8sSchema {
		byName[c.Name] = c
	}

	assert.False(t, byName["time"].Autocomplete)
	assert.False(t, byName["time"].GroupBy)

	assert.False(t, byName["severity"].Autocomplete)
	assert.True(t, byName["status"].GroupBy)
	assert.Equal(t, "json", byName["labels"].Type)
}

func TestListContexts(t *testing.T) {
	cfg, err := newKubeConfig([]byte(sampleKubeconfig))
	require.NoError(t, err)
	ctxs := cfg.listContexts()
	require.Len(t, ctxs, 2)

	assert.Equal(t, "ctx-dev", ctxs[0].Name)
	assert.Equal(t, "ctx-prod", ctxs[1].Name)

	assert.Equal(t, "default", ctxs[0].Namespace)
	assert.Equal(t, "prod", ctxs[1].Namespace)
	assert.Equal(t, "c1", ctxs[1].Cluster)
	assert.Equal(t, "u1", ctxs[1].User)
}

func TestNewKubeConfig_LocalReadErrorDoesNotEchoTheKubeconfig(t *testing.T) {
	_, err := newConfigFromConn(connData{KubeconfigPath: sampleKubeconfig})
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "apiVersion",
		"a kubeconfig misread as a path must never be echoed back in the error")
	assert.NotContains(t, err.Error(), "1.2.3.4")
}

func TestNewKubeConfig_HashIsDerivedFromContent(t *testing.T) {
	a, err := newKubeConfig([]byte(sampleKubeconfig))
	require.NoError(t, err)
	b, err := newKubeConfig([]byte(strings.Replace(sampleKubeconfig, "https://1.2.3.4", "https://9.9.9.9", 1)))
	require.NoError(t, err)
	assert.NotEqual(t, a.hash, b.hash,
		"the client cache key must follow the kubeconfig, not a client-supplied hash")

	again, err := newKubeConfig([]byte(sampleKubeconfig))
	require.NoError(t, err)
	assert.Equal(t, a.hash, again.hash)
}

func TestContextFilter(t *testing.T) {
	cfg, err := newKubeConfig([]byte(sampleKubeconfig))
	require.NoError(t, err)
	helper, err := newKubeHelper(cfg, helperParams{
		maxConcurrent: 1,
		contextFilter: `name="ctx-prod"`,
	})
	require.NoError(t, err)
	matched := helper.getAllowedContexts()
	require.Len(t, matched, 1)
	assert.Equal(t, "ctx-prod", matched[0].Name)
}

func TestContextFilter_NoMatch(t *testing.T) {
	cfg, err := newKubeConfig([]byte(sampleKubeconfig))
	require.NoError(t, err)
	helper, err := newKubeHelper(cfg, helperParams{
		maxConcurrent: 1,
		contextFilter: `name="does-not-exist"`,
	})
	require.NoError(t, err)
	assert.Empty(t, helper.getAllowedContexts())
}

func TestObjToMap_CamelCase(t *testing.T) {
	pod := &corev1.Pod{
		Spec: corev1.PodSpec{NodeName: "node-1"},
	}
	pod.Name = "p1"
	m := objToMap(pod)

	meta, ok := m["metadata"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "p1", meta["name"])
	spec, ok := m["spec"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "node-1", spec["nodeName"], "must be camelCase nodeName, not node_name")
}

func TestParseK8sTimestamp(t *testing.T) {
	ts, ok := parseK8sTimestamp("2024-01-02T15:04:05.123456789Z")
	require.True(t, ok)
	assert.Equal(t, 2024, ts.Year())
	assert.Equal(t, 4, ts.Minute())

	_, ok = parseK8sTimestamp("not-a-timestamp")
	assert.False(t, ok)
}

func TestBuildGraph_SeverityGrouping(t *testing.T) {
	base := time.UnixMilli(1_000_000_000_000).UTC()
	rows := []k8sRow{
		{t: base, severity: "ERROR"},
		{t: base.Add(100 * time.Millisecond), severity: "ERROR"},
		{t: base.Add(200 * time.Millisecond), severity: ""},
	}
	in := datasources.ReadInput{Range: datasources.TimeRange{From: base, To: base.Add(time.Second)}, Step: time.Second}
	g := buildGraph(rows, in, "", true, datasources.StreamFailures{})
	assert.Equal(t, int64(3), g.Total)
	assert.True(t, g.Grouped)
	require.Len(t, g.Buckets, 2)
	assert.Nil(t, g.Buckets[0].Group, "an empty severity has no group")
	assert.Equal(t, int64(1), g.Buckets[0].Count)
	assert.Equal(t, "ERROR", *g.Buckets[1].Group)
	assert.Equal(t, int64(2), g.Buckets[1].Count)
}

func TestBuildGraph_BucketsByStep(t *testing.T) {
	from := time.Unix(0, 0).UTC()
	rows := []k8sRow{
		{t: from.Add(1000 * time.Millisecond), severity: "x"},
		{t: from.Add(1500 * time.Millisecond), severity: "x"},
		{t: from.Add(2500 * time.Millisecond), severity: "x"},
	}
	in := datasources.ReadInput{Range: datasources.TimeRange{From: from, To: from.Add(5 * time.Minute)}, Step: 2 * time.Second}
	g := buildGraph(rows, in, "", false, datasources.StreamFailures{Attempted: 2, Failed: 1})
	assert.False(t, g.Grouped)
	require.Len(t, g.Buckets, 2)
	assert.Equal(t, from, g.Buckets[0].Time)
	assert.Equal(t, int64(2), g.Buckets[0].Count)
	assert.Equal(t, from.Add(2*time.Second), g.Buckets[1].Time)
	assert.Equal(t, 1, g.Failures.Failed, "failures travel with the graph")
}

func TestGetStringList(t *testing.T) {
	assert.Equal(t, []string{"a", "b"},
		getStringList(map[string]any{"k": []any{"a", "b"}}, "k"))
	assert.Equal(t, []string{"a", "b"},
		getStringList(map[string]any{"k": "a, b"}, "k"))
	assert.Nil(t, getStringList(map[string]any{}, "k"))
}

func TestDecodeConnData(t *testing.T) {
	_, err := decodeConnData(nil)
	require.Error(t, err)

	cd, err := decodeConnData(json.RawMessage(`{"kubeconfig":"x","kubeconfig_hash":"h"}`))
	require.NoError(t, err)
	assert.Equal(t, 20, cd.MaxConcurrentRequests, "absent max_concurrent defaults to 20")

	cd, err = decodeConnData(json.RawMessage(`{"kubeconfig":"x","max_concurrent_requests":5}`))
	require.NoError(t, err)
	assert.Equal(t, 5, cd.MaxConcurrentRequests)
}

func TestTestConnection_BadKubeconfig(t *testing.T) {
	res, _, err := New().TestConnection(context.Background(),
		json.RawMessage(`{"kubeconfig":":::not yaml:::","kubeconfig_hash":"bad"}`))
	require.NoError(t, err)
	assert.False(t, res.Result)
	assert.NotEmpty(t, res.Error)
}

func TestDiscoverJSONKeys_NonLabelColumn(t *testing.T) {
	res, _, err := New().DiscoverJSONKeys(context.Background(),
		datasources.SourceContext{}, nil,
		json.RawMessage(`{"column":"body","segments":["body"]}`))
	require.NoError(t, err)
	assert.NotNil(t, res.Keys)
	assert.Empty(t, res.Keys)
}

func TestAutocompleteEmpty(t *testing.T) {
	res, _, err := New().Autocomplete(context.Background(), datasources.SourceContext{}, nil, nil)
	require.NoError(t, err)
	assert.NotNil(t, res.Items)
	assert.Empty(t, res.Items)
}

func TestSafeEvaluate_ConcurrentRegexTime(t *testing.T) {
	cfg, err := newKubeConfig([]byte(sampleKubeconfig))
	require.NoError(t, err)

	h, err := newKubeHelper(cfg, helperParams{
		maxConcurrent:   8,
		namespaceFilter: `metadata.name~"^ns-[0-9]+$"`,
	})
	require.NoError(t, err)
	require.NotNil(t, h.namespaceAST)

	const workers, iters = 16, 200
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			ev := flymatcher.NewEvaluator()
			for i := 0; i < iters; i++ {
				data := map[string]any{
					"metadata": map[string]any{"name": fmt.Sprintf("ns-%d", i)},
				}
				h.safeEvaluate(ev, h.namespaceAST, data, "namespace")
			}
		}(w)
	}
	wg.Wait()
}

func TestSourceData_MaxStreamsDefaults(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  string
		want int
	}{
		{"absent", `{"namespace":"default"}`, defaultMaxStreams},
		{"zero", `{"max_streams":0}`, defaultMaxStreams},
		{"negative", `{"max_streams":-5}`, defaultMaxStreams},
		{"set", `{"max_streams":500}`, 500},
		{"empty data", ``, defaultMaxStreams},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := decodeSourceData(json.RawMessage(tc.raw)).MaxStreams
			require.Equal(t, tc.want, got)
		})
	}
}

func TestParseColumns_Segmented(t *testing.T) {
	cols, fieldErrs, err := parseColumns("time, body.msg")
	require.NoError(t, err)
	require.Nil(t, fieldErrs)
	require.Len(t, cols, 2)

	assert.Equal(t, "time", cols[0].Name)
	assert.Equal(t, "time", cols[0].RootName)
	assert.False(t, cols[0].IsSegmented)
	assert.Equal(t, "datetime", cols[0].Type)

	assert.Equal(t, "body.msg", cols[1].Name)
	assert.Equal(t, "body", cols[1].RootName)
	assert.True(t, cols[1].IsSegmented)
	assert.Equal(t, []string{"body", "msg"}, cols[1].Segments)
	assert.Equal(t, "json", cols[1].Type)
}

func TestParseColumns_QuotedSegmentAndAlias(t *testing.T) {
	cols, fieldErrs, err := parseColumns(`labels.'app.kubernetes.io/name' as app`)
	require.NoError(t, err)
	require.Nil(t, fieldErrs)
	require.Len(t, cols, 1)

	assert.Equal(t, "labels", cols[0].RootName)
	assert.Equal(t, []string{"labels", "app.kubernetes.io/name"}, cols[0].Segments)
	assert.Equal(t, "app", cols[0].DisplayName)
}

func TestEntryToRowData_ParsesJSONBody(t *testing.T) {
	line := `{"time":"2026-08-18T11:16:51Z","level":"INFO","msg":"http request","status":200}`
	data := entryToRowData(logEntry{message: line})

	body, ok := data["body"].(map[string]any)
	require.True(t, ok, "a JSON log line must reach the row as an object so body.msg resolves")
	assert.Equal(t, "http request", body["msg"])
	assert.Equal(t, float64(200), body["status"])
}

func TestEntryToRowData_LeavesPlainBodyAlone(t *testing.T) {
	data := entryToRowData(logEntry{message: "plain text line"})
	assert.Equal(t, "plain text line", data["body"])

	data = entryToRowData(logEntry{message: "{not json after all}"})
	assert.Equal(t, "{not json after all}", data["body"])
}

func TestParseColumns_UnknownRootIsAFieldError(t *testing.T) {
	_, fieldErrs, err := parseColumns("pod, nosuchcolumn")
	require.NoError(t, err)
	require.NotNil(t, fieldErrs, "an undeclared column used to be accepted and render as a silently empty column")
	assert.Contains(t, fieldErrs["columns"], "nosuchcolumn")
}

func TestParseColumns_UnknownChildOfKnownRootIsAccepted(t *testing.T) {
	cols, fieldErrs, err := parseColumns("body.whatever, annotations.foo")
	require.NoError(t, err)
	require.Nil(t, fieldErrs)
	require.Len(t, cols, 2)
}

func groupsOf(h datasources.Histogram) []string {
	var out []string
	for _, b := range h.Buckets {
		if b.Group == nil {
			out = append(out, "<null>")
			continue
		}
		out = append(out, *b.Group)
	}
	return out
}

func TestBuildGraph_ExplicitSeverityGroupByReadsRowData(t *testing.T) {
	base := time.UnixMilli(1_000_000_000_000).UTC()
	rows := []k8sRow{
		{t: base, severity: "ERROR", data: map[string]any{"severity": "ERROR"}},
		{t: base.Add(100 * time.Millisecond), severity: "INFO", data: map[string]any{"severity": "INFO"}},
		{t: base.Add(200 * time.Millisecond), severity: "ERROR", data: map[string]any{"severity": "ERROR"}},
	}
	in := datasources.ReadInput{Range: datasources.TimeRange{From: base, To: base.Add(time.Second)}, Step: time.Second}

	g := buildGraph(rows, in, "severity", false, datasources.StreamFailures{})

	assert.Equal(t, int64(3), g.Total)
	assert.Equal(t, []string{"ERROR", "INFO"}, groupsOf(g),
		"severity must resolve from row data when named explicitly as group_by")
}

func TestBuildGraph_ExplicitGroupByOnMetadataColumn(t *testing.T) {
	base := time.UnixMilli(1_000_000_000_000).UTC()
	rows := []k8sRow{
		{t: base, data: map[string]any{"pod": "api-1"}},
		{t: base.Add(100 * time.Millisecond), data: map[string]any{"pod": "api-2"}},
		{t: base.Add(200 * time.Millisecond), data: map[string]any{}},
	}
	in := datasources.ReadInput{Range: datasources.TimeRange{From: base, To: base.Add(time.Second)}, Step: time.Second}

	g := buildGraph(rows, in, "pod", false, datasources.StreamFailures{})

	assert.Equal(t, []string{"<null>", "api-1", "api-2"}, groupsOf(g))
}

func TestSeverityFor_ColumnWinsOverRules(t *testing.T) {
	data := map[string]any{"level": "WARN"}
	got := severityFor(data, "level", nil, "some message")
	assert.Equal(t, "WARN", got)
}

func TestSeverityFor_FallsBackToRules(t *testing.T) {
	data := map[string]any{}
	got := severityFor(data, "", nil, "some message")
	assert.Equal(t, "", got, "no rules and no column yields no severity")
}

func TestDeriveWorkload(t *testing.T) {
	pod := func(name string, labels map[string]string, refs ...metav1.OwnerReference) *corev1.Pod {
		return &corev1.Pod{ObjectMeta: metav1.ObjectMeta{
			Name: name, Namespace: "d", Labels: labels, OwnerReferences: refs,
		}}
	}
	controller := func(kind, name string) metav1.OwnerReference {
		yes := true
		return metav1.OwnerReference{Kind: kind, Name: name, Controller: &yes}
	}

	for _, tc := range []struct {
		name     string
		pod      *corev1.Pod
		wantKind string
		wantName string
	}{
		{
			name: "deployment resolves through its replicaset",
			pod: pod("api-58d5d98db8-x2k", map[string]string{"pod-template-hash": "58d5d98db8"},
				controller("ReplicaSet", "api-58d5d98db8")),
			wantKind: "Deployment", wantName: "api",
		},
		{
			name: "long deployment name is not truncated by the trim",
			pod: pod("clickhouse-server-configuration-webhook-controller-managerwcgns",
				map[string]string{"pod-template-hash": "6775c6fbfb"},
				controller("ReplicaSet", "clickhouse-server-configuration-webhook-controller-manager-6775c6fbfb")),
			wantKind: "Deployment", wantName: "clickhouse-server-configuration-webhook-controller-manager",
		},
		{
			name:     "replicaset without a pod-template-hash stays a replicaset",
			pod:      pod("mcp-6dc5bd6fc5-s2mhd", nil, controller("ReplicaSet", "mcp-6dc5bd6fc5")),
			wantKind: "ReplicaSet", wantName: "mcp-6dc5bd6fc5",
		},
		{
			name:     "statefulset owns its pods directly",
			pod:      pod("pg-0", nil, controller("StatefulSet", "pg")),
			wantKind: "StatefulSet", wantName: "pg",
		},
		{
			name:     "operator custom resource is a workload like any other",
			pod:      pod("chi-0-0-0", nil, controller("ClickHouseInstallation", "analytics")),
			wantKind: "ClickHouseInstallation", wantName: "analytics",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			kind, name := deriveWorkload(tc.pod)
			require.NotNil(t, kind)
			require.NotNil(t, name)
			assert.Equal(t, tc.wantKind, *kind)
			assert.Equal(t, tc.wantName, *name)
		})
	}

	t.Run("a pod with no controller has no workload", func(t *testing.T) {
		kind, name := deriveWorkload(pod("debug-shell", nil))
		assert.Nil(t, kind)
		assert.Nil(t, name)
	})

	t.Run("a non-controller owner does not count", func(t *testing.T) {
		kind, name := deriveWorkload(pod("odd", nil, metav1.OwnerReference{Kind: "Foo", Name: "bar"}))
		assert.Nil(t, kind, "only the ownerReference with controller=true is the workload")
		assert.Nil(t, name)
	})
}
