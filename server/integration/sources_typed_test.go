package integration

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	pgstore "github.com/iamtelescope/telescope/internal/store/postgres"
	"github.com/iamtelescope/telescope/internal/testutil"
)

func rawSourceColumn(t *testing.T, s any, slug, column string) string {
	t.Helper()
	var raw string
	err := s.(*pgstore.Store).Pool().QueryRow(context.Background(),
		`SELECT `+column+`::text FROM sources WHERE slug = $1`, slug).Scan(&raw)
	require.NoError(t, err)
	return raw
}

func TestSources_StoredFieldsAreTheDeclaredOnes(t *testing.T) {
	s, _, call, _ := newSlugFixture(t)
	k8sConn := testutil.UniqueSlug(t, "k8s")
	testutil.CreateConnection(t, s, "kubernetes", k8sConn, `{"auth_mode":"kubeconfig","kubeconfig_hash":"y"}`)

	src := testutil.UniqueSlug(t, "src")
	cleanupSourceSlug(t, s, src)
	env := call(http.MethodPost, "/ui/v1/sources", map[string]any{
		"kind":                   "kubernetes",
		"slug":                   src,
		"name":                   src,
		"time_column":            "time",
		"severity_column":        "severity",
		"default_chosen_columns": "pod, body",
		"columns": map[string]any{
			"time":     map[string]any{"type": "datetime", "values": ""},
			"pod":      map[string]any{"type": "String", "values": "web, api,,"},
			"body":     map[string]any{"type": "String"},
			"severity": map[string]any{"type": "String", "values": []string{"INFO", "WARN"}},
		},
		"connection": k8sConn,
		"data": map[string]any{
			"namespace": "prod", "pod_label_selector": "app=web", "pod_field_selector": "spec.nodeName=n1",
			"namespace_label_selector": "", "namespace_field_selector": "", "max_streams": 5,
			"unknown": "dropped",
		},
	})
	require.True(t, env.Result, "create must succeed: %+v", env)

	assert.JSONEq(t, `{"namespace":"prod","pod_label_selector":"app=web","pod_field_selector":"spec.nodeName=n1",`+
		`"namespace_label_selector":"","namespace_field_selector":"","max_streams":5}`,
		rawSourceColumn(t, s, src, "data"),
		"the pod selectors the query path reads are kept, and nothing undeclared is stored")
	assert.JSONEq(t, `["pod","body"]`, rawSourceColumn(t, s, src, "default_chosen_columns"),
		"the comma-separated text the wizard may send is stored as a list")

	var columns map[string]map[string]any
	require.NoError(t, json.Unmarshal([]byte(rawSourceColumn(t, s, src, "columns")), &columns))
	assert.Equal(t, []any{"web", "api"}, columns["pod"]["values"], "values are stored as a list")
	assert.NotContains(t, columns["time"], "values", "empty values are not stored at all")

	env = call(http.MethodGet, "/ui/v1/sources/"+src, nil)
	require.True(t, env.Result)
	var got struct {
		Columns map[string]struct {
			Values string `json:"values"`
		} `json:"columns"`
		DefaultChosenColumns []string       `json:"default_chosen_columns"`
		Data                 map[string]any `json:"data"`
		Connection           struct {
			Slug string `json:"slug"`
		} `json:"connection"`
	}
	require.NoError(t, json.Unmarshal(env.Data, &got))
	assert.Equal(t, "web, api", got.Columns["pod"].Values, "the wizard keeps getting values as text")
	assert.Equal(t, "INFO, WARN", got.Columns["severity"].Values)
	assert.Equal(t, "", got.Columns["body"].Values)
	assert.Equal(t, []string{"pod", "body"}, got.DefaultChosenColumns)
	assert.Equal(t, "app=web", got.Data["pod_label_selector"])
	assert.Equal(t, k8sConn, got.Connection.Slug)
}

func TestSources_UpdateWithoutConnectionKeepsIt(t *testing.T) {
	s, _, call, conn := newSlugFixture(t)
	src := testutil.UniqueSlug(t, "src")
	cleanupSourceSlug(t, s, src)
	createdSlug(t, call(http.MethodPost, "/ui/v1/sources", sourceBody(src, "Logs", conn)))

	body := sourceBody(src, "Renamed", "")
	env := call(http.MethodPatch, "/ui/v1/sources/"+src, body)
	require.True(t, env.Result, "an update that leaves the connection out keeps it: %+v", env)

	row, err := s.GetSourceBySlug(context.Background(), src)
	require.NoError(t, err)
	assert.Equal(t, "Renamed", row.Name)
	require.NotNil(t, row.ConnectionID)
	assert.Equal(t, conn, testutil.ConnectionSlug(t, s, *row.ConnectionID))

	env = call(http.MethodPost, "/ui/v1/sources", sourceBody(testutil.UniqueSlug(t, "src"), "No connection", ""))
	assert.False(t, env.Validation.Result)
	assert.Equal(t, "connection is required", env.Validation.Columns["connection"],
		"only an update may leave it out; a new source must name one")
}

func TestSources_FormatErrorsComeFromTheTransport(t *testing.T) {
	_, _, call, conn := newSlugFixture(t)
	cases := map[string]struct {
		field string
		value any
		want  string
	}{
		"rules not an object": {"severity_rules", "nope", "Severity rules must be a JSON object"},
		"extract not a list":  {"severity_rules", map[string]any{"extract": "x"}, "'extract' must be a list of rules"},
		"columns not a map":   {"columns", []string{"ts"}, "invalid columns shape"},
		"data not an object":  {"data", "x", "invalid data shape"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			body := sourceBody(testutil.UniqueSlug(t, "src"), "Bad", conn)
			body[tc.field] = tc.value
			env := call(http.MethodPost, "/ui/v1/sources", body)
			assert.False(t, env.Validation.Result)
			assert.Contains(t, env.Validation.Columns[tc.field], tc.want)
		})
	}
}
