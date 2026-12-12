package kubernetes

import (
	"encoding/json"
	"testing"

	flyql "github.com/iamtelescope/flyql/golang/v2"
	flymatcher "github.com/iamtelescope/flyql/golang/v2/matcher"

	"github.com/iamtelescope/telescope/internal/store"
)

func scopeStreams() []store.K8sPodContainer {
	return []store.K8sPodContainer{
		{Context: "prod", Namespace: "shop", Pod: "api-1", Container: "api", Phase: "Running", Node: "n1", Labels: json.RawMessage(`{"app":"api"}`)},
		{Context: "prod", Namespace: "shop", Pod: "web-1", Container: "web", Phase: "Running", Node: "n2", Labels: json.RawMessage(`{"app":"web"}`)},
		{Context: "prod", Namespace: "infra", Pod: "dns-1", Container: "dns", Phase: "Failed", Node: "n1", Labels: json.RawMessage(`{}`)},
	}
}

func narrowedPods(t *testing.T, query string) []string {
	t.Helper()
	res, err := flyql.Parse(query)
	if err != nil {
		t.Fatalf("parse %q: %v", query, err)
	}
	out := []string{}
	for _, s := range narrowStreams(scopeStreams(), streamCondition(res.Root)) {
		out = append(out, s.Pod)
	}
	return out
}

func TestNarrowStreams_AConditionOnAStreamColumnInTheQueryNarrowsTheScope(t *testing.T) {
	all := []string{"api-1", "web-1", "dns-1"}
	cases := []struct {
		name  string
		query string
		want  []string
	}{
		{"a namespace without quotes", `namespace=shop`, []string{"api-1", "web-1"}},
		{"a namespace in quotes", `namespace='shop'`, []string{"api-1", "web-1"}},
		{"a not-equal", `namespace!='shop'`, []string{"dns-1"}},
		{"a label", `labels.app='api'`, []string{"api-1"}},
		{"a regular expression", `pod~'^(api|dns)-'`, []string{"api-1", "dns-1"}},
		{"a list", `container in ['web', 'dns']`, []string{"web-1", "dns-1"}},
		{"and with a row condition keeps the stream part", `namespace='shop' and body~'error'`, []string{"api-1", "web-1"}},
		{"two stream conditions", `namespace='shop' and node='n2'`, []string{"web-1"}},
		{"or of two stream conditions", `pod='api-1' or status='Failed'`, []string{"api-1", "dns-1"}},
		{"or with a row condition narrows nothing", `namespace='shop' or body~'error'`, all},
		{"a row condition only narrows nothing", `body~'error'`, all},
		{"severity is not a stream column", `severity='error'`, all},
		{"not of a stream condition", `not namespace='shop'`, []string{"dns-1"}},
		{"not of a mixed group narrows nothing", `not (namespace='shop' and body~'error')`, all},
		{"not of a stream group", `not (namespace='shop' and node='n1')`, []string{"web-1", "dns-1"}},
		{"a group inside and", `(pod='api-1' or pod='dns-1') and time>0`, []string{"api-1", "dns-1"}},
		{"a column as the value narrows nothing", `pod=body`, all},
		{"nothing matches", `namespace='none'`, []string{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := narrowedPods(t, tc.query)
			if len(got) != len(tc.want) {
				t.Fatalf("query %q: got %v, want %v", tc.query, got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("query %q: got %v, want %v", tc.query, got, tc.want)
				}
			}
		})
	}
}

func TestEntryToRowData_AQueryReadsAKeyOfLabelsAndAnnotations(t *testing.T) {
	data := entryToRowData(logEntry{
		labels:      map[string]string{"app": "api"},
		annotations: map[string]string{"team": "core"},
	})
	for query, want := range map[string]bool{
		`labels.app='api'`:       true,
		`labels.app='web'`:       false,
		`annotations.team~'^co'`: true,
	} {
		res, err := flyql.Parse(query)
		if err != nil {
			t.Fatalf("parse %q: %v", query, err)
		}
		got, err := flymatcher.NewEvaluator().Evaluate(res.Root, flymatcher.NewRecord(data))
		if err != nil {
			t.Fatalf("evaluate %q: %v", query, err)
		}
		if got != want {
			t.Fatalf("query %q: got %v, want %v", query, got, want)
		}
	}
}
