package sources_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
	sourcesdomain "github.com/iamtelescope/telescope/internal/domain/sources"
)

func post(t *testing.T, svc *fakeSvc, path, body string) string {
	t.Helper()
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)
	return w.Body.String()
}

func extract(t *testing.T, body, key string) string {
	t.Helper()
	var env struct {
		Data map[string]json.RawMessage `json:"data"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &env))
	return string(env.Data[key])
}

func TestFetchFacets_PassesTheColumnsAndShapesTheReply(t *testing.T) {
	info := "INFO"
	svc := &fakeSvc{facetsData: datasources.Facets{Total: 5, Columns: []datasources.FacetColumn{{
		Name:      "level",
		Values:    []datasources.FacetValue{{Value: &info, Count: 3}, {Count: 1}},
		Other:     1,
		Truncated: true,
	}}}}
	body := post(t, svc, "/ui/v1/sources/s/facets", `{"facet_columns":["level"],"facet_limit":10,"facet_key":"k","facet_search":"inf"}`)
	assert.JSONEq(t, `{"total":5,"columns":[{"name":"level","values":[{"value":"INFO","count":3},{"value":null,"count":1}],"other":1,"truncated":true}]}`,
		extract(t, body, "facets"))
	assert.Equal(t, []string{"level"}, svc.facetsIn.FacetColumns)
	assert.Equal(t, 10, svc.facetsIn.FacetLimit)
	require.NotNil(t, svc.facetsIn.FacetKey)
	assert.Equal(t, "k", *svc.facetsIn.FacetKey)
	assert.Equal(t, "inf", svc.facetsIn.FacetSearch)
	assert.True(t, svc.facetsIn.AllFacetValues)
}

func TestFetchFacets_FieldErrorsAreValidation(t *testing.T) {
	svc := &fakeSvc{facetsFE: map[string]string{"facet_limit": "bad"}}
	body := post(t, svc, "/ui/v1/sources/s/facets", `{}`)
	assert.Contains(t, body, `"facet_limit":"bad"`)
	assert.Contains(t, body, `"result":false`)
}

func TestFetchDataAndGraph_CarriesFacetsOnlyWhenThereAreSome(t *testing.T) {
	svc := &fakeSvc{}
	assert.NotContains(t, post(t, svc, "/ui/v1/sources/s/data-and-graph", `{}`), `"facets"`)

	svc.combData = sourcesdomain.DataAndGraph{Facets: &datasources.Facets{Total: 2, Columns: []datasources.FacetColumn{{Name: "stream", Values: []datasources.FacetValue{}}}}}
	assert.Contains(t, post(t, svc, "/ui/v1/sources/s/data-and-graph", `{}`), `"facets":{"total":2,"columns":[{"name":"stream","values":[],"other":0,"truncated":false}]}`)
}

func TestFetchFacets_NarrowedCountsGoOnlyWhenAsked(t *testing.T) {
	info := "INFO"
	svc := &fakeSvc{facetsData: datasources.Facets{Total: 5, Narrowed: true, NarrowedTotal: 1, Columns: []datasources.FacetColumn{{
		Name: "level", Values: []datasources.FacetValue{{Value: &info, Count: 5}}, NarrowedOther: 1,
	}}}}
	body := post(t, svc, "/ui/v1/sources/s/facets", `{"from":1000,"to":2000,"narrow_query":"service = \"a\""}`)
	assert.Equal(t, "1000", extract(t, body, "from"))
	assert.Equal(t, "2000", extract(t, body, "to"))
	assert.JSONEq(t, `{"total":5,"columns":[{"name":"level","values":[{"value":"INFO","count":5,"narrowed":0}],"other":0,"truncated":false,"narrowed_other":1}]}`,
		extract(t, body, "facets"))
	assert.Equal(t, `service = "a"`, svc.facetsIn.NarrowQuery)
}
