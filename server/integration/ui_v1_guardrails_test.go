package integration

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

type uiLimits struct {
	limitsFixture
	srv    *httptest.Server
	admin  *http.Client
	viewer *http.Client
}

func newUILimits(t *testing.T) uiLimits {
	t.Helper()
	s := requireStore(t)
	connSlug := testutil.UniqueSlug(t, "ul")
	connID := testutil.CreateConnection(t, s, "clickhouse", connSlug, validClickhouseData)
	sourceSlug := testutil.UniqueSlug(t, "uls")
	sourceID := testutil.CreateSource(t, s, limitFakeKind, sourceSlug, &connID)
	srv, _ := testutil.NewServer(t, testutil.NewRouter(t, s))

	adminName := testutil.UniqueUsername(t)
	testutil.CreateAdminUser(t, s, adminName, "p@ssword12")
	admin := newCookieClient(t)
	loginAsUser(t, srv, admin, adminName, "p@ssword12")

	viewerName := testutil.UniqueUsername(t)
	v := testutil.CreateLocalUser(t, s, viewerName, "p@ssword12")
	testutil.GrantSourceRoleToUserFixture(t, s, sourceID, v.ID, rbac.RoleSourceViewer)
	viewer := newCookieClient(t)
	loginAsUser(t, srv, viewer, viewerName, "p@ssword12")

	return uiLimits{
		limitsFixture: limitsFixture{s: s, connID: connID, connSlug: connSlug, sourceID: sourceID, sourceSlug: sourceSlug},
		srv:           srv,
		admin:         admin,
		viewer:        viewer,
	}
}

func (u uiLimits) get(t *testing.T, client *http.Client, path string) rbacResponseEnvelope {
	t.Helper()
	resp, err := client.Get(u.srv.URL + path)
	require.NoError(t, err)
	return decodeEnvelope(t, readAndClose(t, resp))
}

func (u uiLimits) patch(t *testing.T, client *http.Client, path string, body map[string]any) rbacResponseEnvelope {
	t.Helper()
	resp, err := patchJSON(t, u.srv, client, path, body)
	require.NoError(t, err)
	return decodeEnvelope(t, readAndClose(t, resp))
}

type sourceLimitsWire struct {
	Limits struct {
		MaxConcurrent        *int   `json:"max_concurrent"`
		MaxConcurrentPerUser *int   `json:"max_concurrent_per_user"`
		TimeoutMS            int64  `json:"timeout_ms"`
		MaxTimeRangeMS       *int64 `json:"max_time_range_ms"`
	} `json:"guardrails"`
	Effective struct {
		MaxConcurrentPerUser *struct {
			Value int          `json:"value"`
			From  resourceWire `json:"from"`
		} `json:"max_concurrent_per_user"`
		Timeout struct {
			ValueMS int64        `json:"value_ms"`
			From    resourceWire `json:"from"`
		} `json:"timeout"`
	} `json:"effective"`
}

type resourceWire struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

func decodeData[T any](t *testing.T, env rbacResponseEnvelope) T {
	t.Helper()
	var out T
	require.NoError(t, json.Unmarshal(env.Data, &out), "data: %s", env.Data)
	return out
}

func TestUIv1Limits_ReadEditAndEffective(t *testing.T) {
	u := newUILimits(t)
	srcPath := "/ui/v1/sources/" + u.sourceSlug + "/guardrails"
	connPath := "/ui/v1/connections/" + u.connSlug + "/guardrails"

	env := u.get(t, u.viewer, srcPath)
	require.True(t, env.Result, "%v", env.Errors)
	got := decodeData[sourceLimitsWire](t, env)
	assert.Equal(t, 15, *got.Limits.MaxConcurrentPerUser)
	assert.Equal(t, int64(60000), got.Limits.TimeoutMS)
	assert.Equal(t, resourceWire{Kind: "connection"}, got.Effective.Timeout.From,
		"a tie names the connection, without its name for a caller who cannot see it")

	env = u.get(t, u.admin, srcPath)
	assert.Equal(t, u.connSlug, decodeData[sourceLimitsWire](t, env).Effective.Timeout.From.Name)

	env = u.patch(t, u.viewer, srcPath, map[string]any{"timeout_ms": 30000})
	assert.False(t, env.Result)
	assert.Equal(t, []string{"insufficient permissions"}, env.Errors)

	env = u.patch(t, u.admin, srcPath, map[string]any{"timeout_ms": 3600000, "rate": map[string]any{"requests": 0, "period_ms": 60000}})
	assert.False(t, env.Validation.Result)
	assert.NotEmpty(t, env.Validation.Fields["timeout"])
	assert.NotEmpty(t, env.Validation.Fields["rate.requests"])

	env = u.patch(t, u.admin, srcPath, map[string]any{"timeout_ms": 30000, "max_concurrent": 5})
	require.True(t, env.Result, "%v", env.Errors)
	assert.Nil(t, decodeData[sourceLimitsWire](t, env).Limits.MaxConcurrentPerUser, "a PATCH replaces the whole set")

	env = u.patch(t, u.admin, connPath, map[string]any{"timeout_ms": 20000, "max_concurrent_per_user": 2})
	require.True(t, env.Result, "%v", env.Errors)

	got = decodeData[sourceLimitsWire](t, u.get(t, u.admin, srcPath))
	require.NotNil(t, got.Effective.MaxConcurrentPerUser)
	assert.Equal(t, 2, got.Effective.MaxConcurrentPerUser.Value)
	assert.Equal(t, resourceWire{Kind: "connection", Name: u.connSlug}, got.Effective.MaxConcurrentPerUser.From)
	assert.Equal(t, int64(20000), got.Effective.Timeout.ValueMS)

	env = u.get(t, u.viewer, connPath)
	assert.Equal(t, []string{"not found"}, env.Errors, "the viewer cannot read the connection")
}

func TestUIv1Limits_QuotaUsageAndRefusal(t *testing.T) {
	u := newUILimits(t)
	u.setLimits(t, nil, func(l *store.Guardrails) { l.RatePerUserRequests, l.RatePerUserPeriodMS = iptr(1), i64ptr(3600000) })

	body := map[string]any{"columns": "n", "from": "now-30m", "to": "now", "limit": 10}
	resp, err := postJSON(t, u.srv, u.admin, "/ui/v1/sources/"+u.sourceSlug+"/data", body)
	require.NoError(t, err)
	require.True(t, decodeEnvelope(t, readAndClose(t, resp)).Result)

	resp, err = postJSON(t, u.srv, u.admin, "/ui/v1/sources/"+u.sourceSlug+"/data", body)
	require.NoError(t, err)
	env := decodeEnvelope(t, readAndClose(t, resp))
	assert.False(t, env.Result)
	refusal := decodeData[struct {
		Limit struct {
			Kind         string `json:"kind"`
			Name         string `json:"name"`
			Counter      string `json:"counter"`
			Limit        int    `json:"limit"`
			PeriodMS     int64  `json:"period_ms"`
			RetryAfterMS int64  `json:"retry_after_ms"`
		} `json:"limit"`
	}](t, env)
	assert.Equal(t, "source", refusal.Limit.Kind)
	assert.Equal(t, u.sourceSlug, refusal.Limit.Name)
	assert.Equal(t, "rate_per_user", refusal.Limit.Counter)
	assert.Equal(t, int64(3600000), refusal.Limit.PeriodMS)
	assert.Greater(t, refusal.Limit.RetryAfterMS, int64(3500000))

	quota := decodeData[struct {
		TimeoutMS int64 `json:"timeout_ms"`
		Counters  []struct {
			Counter string `json:"counter"`
			Used    int    `json:"used"`
			Limit   int    `json:"limit"`
		} `json:"counters"`
	}](t, u.get(t, u.admin, "/ui/v1/sources/"+u.sourceSlug+"/quota"))
	assert.Equal(t, int64(60000), quota.TimeoutMS)
	require.Len(t, quota.Counters, 3)
	assert.Equal(t, "streams_per_user", quota.Counters[2].Counter)
	assert.Equal(t, "rate_per_user", quota.Counters[1].Counter)
	assert.Equal(t, 1, quota.Counters[1].Used)

	env = u.get(t, u.viewer, "/ui/v1/guardrails/usage")
	assert.Equal(t, []string{"insufficient permissions"}, env.Errors, "usage needs view_guardrail_usage")

	page := decodeData[struct {
		Items []struct {
			Resource resourceWire `json:"resource"`
			Counter  string       `json:"counter"`
			Subject  *struct {
				Kind string `json:"kind"`
			} `json:"subject"`
			Used int `json:"used"`
		} `json:"items"`
		Total int `json:"total"`
	}](t, u.get(t, u.admin, "/ui/v1/guardrails/usage?kind=source&name="+u.sourceSlug))
	require.Equal(t, 1, page.Total)
	assert.Equal(t, "rate_per_user", page.Items[0].Counter)
	assert.Equal(t, "user", page.Items[0].Subject.Kind)

	searched := decodeData[struct {
		Total int `json:"total"`
	}](t, u.get(t, u.admin, "/ui/v1/guardrails/usage?q="+u.sourceSlug[len(u.sourceSlug)-8:]))
	assert.Equal(t, 1, searched.Total, "q finds a part of the source's slug")

	env = u.get(t, u.admin, "/ui/v1/guardrails/usage?kind=group")
	assert.False(t, env.Result)

	assert.Equal(t, []string{"insufficient permissions"}, u.get(t, u.viewer, "/ui/v1/guardrails").Errors)
	configured := decodeData[struct {
		Items []struct {
			Resource resourceWire `json:"resource"`
			Limits   struct {
				MaxConcurrentPerUser *int `json:"max_concurrent_per_user"`
				RatePerUser          *struct {
					Requests int `json:"requests"`
				} `json:"rate_per_user"`
			} `json:"guardrails"`
		} `json:"items"`
		Total int `json:"total"`
	}](t, u.get(t, u.admin, "/ui/v1/guardrails?kind=source&q="+u.sourceSlug[len(u.sourceSlug)-8:]))
	require.Equal(t, 1, configured.Total, "every source has a row, idle or not")
	assert.Equal(t, resourceWire{Kind: "source", Name: u.sourceSlug}, configured.Items[0].Resource)
	assert.Equal(t, 15, *configured.Items[0].Limits.MaxConcurrentPerUser)
	assert.Equal(t, 1, configured.Items[0].Limits.RatePerUser.Requests)
}

func TestUIv1Limits_Overrides(t *testing.T) {
	u := newUILimits(t)
	subjectName := testutil.UniqueUsername(t)
	subject := testutil.CreateLocalUser(t, u.s, subjectName, "p@ssword12")
	testutil.GrantSourceRoleToUserFixture(t, u.s, u.sourceID, subject.ID, rbac.RoleSourceUser)
	asSubject := newCookieClient(t)
	loginAsUser(t, u.srv, asSubject, subjectName, "p@ssword12")

	base := "/ui/v1/sources/" + u.sourceSlug + "/guardrails/overrides"
	post := func(client *http.Client, body map[string]any) rbacResponseEnvelope {
		resp, err := postJSON(t, u.srv, client, base, body)
		require.NoError(t, err)
		return decodeEnvelope(t, readAndClose(t, resp))
	}

	assert.Equal(t, []string{"insufficient permissions"}, post(u.viewer, map[string]any{"subject": subjectName, "subject_kind": "user"}).Errors)

	env := post(u.admin, map[string]any{"subject": subjectName, "subject_kind": "user", "timeout_ms": 0})
	require.True(t, env.Result)
	assert.NotEmpty(t, env.Validation.Fields["timeout"])

	env = post(u.admin, map[string]any{
		"subject":                 subjectName,
		"subject_kind":            "user",
		"max_concurrent_per_user": 0,
		"rate_per_user":           map[string]any{"requests": 5, "period_ms": 60000},
		"bypass_shared":           true,
	})
	require.True(t, env.Result, env.Errors)
	type overrideWire struct {
		Subject struct {
			Kind string `json:"kind"`
			Name string `json:"name"`
		} `json:"subject"`
		MaxConcurrentPerUser *int   `json:"max_concurrent_per_user"`
		TimeoutMS            *int64 `json:"timeout_ms"`
		BypassShared         bool   `json:"bypass_shared"`
	}
	created := decodeData[overrideWire](t, env)
	assert.Equal(t, "user", created.Subject.Kind)
	require.NotNil(t, created.MaxConcurrentPerUser)
	assert.Equal(t, 0, *created.MaxConcurrentPerUser, "0 is no limit")
	assert.Nil(t, created.TimeoutMS, "null is as on the source")

	assert.Equal(t, []string{"insufficient permissions"}, u.get(t, u.viewer, base).Errors)
	list := decodeData[struct {
		Items []overrideWire `json:"items"`
		Total int            `json:"total"`
	}](t, u.get(t, u.admin, base))
	require.Equal(t, 1, list.Total)

	mine := decodeData[struct {
		Items []overrideWire `json:"items"`
	}](t, u.get(t, u.admin, "/ui/v1/rbac/users/"+subjectName+"/guardrail-overrides"))
	require.Len(t, mine.Items, 1)
	viewerSees := decodeData[struct {
		Items []overrideWire `json:"items"`
	}](t, u.get(t, u.viewer, "/ui/v1/rbac/users/"+subjectName+"/guardrail-overrides"))
	assert.Empty(t, viewerSees.Items, "someone else's overrides are not shown")

	quota := decodeData[struct {
		Personal []resourceWire `json:"personal"`
	}](t, u.get(t, asSubject, "/ui/v1/sources/"+u.sourceSlug+"/quota"))
	assert.Equal(t, []resourceWire{{Kind: "source", Name: u.sourceSlug}}, quota.Personal)

	env = u.patch(t, u.admin, base+"/"+subjectName+"?subject_kind=user", map[string]any{"timeout_ms": 120000})
	require.True(t, env.Result, env.Errors)
	updated := decodeData[overrideWire](t, env)
	assert.Nil(t, updated.MaxConcurrentPerUser, "PATCH replaces the whole set")
	assert.Equal(t, int64(120000), *updated.TimeoutMS)
	assert.False(t, updated.BypassShared)

	resp, err := deleteRequest(t, u.srv, u.viewer, base+"/"+subjectName+"?subject_kind=user")
	require.NoError(t, err)
	assert.Equal(t, []string{"insufficient permissions"}, decodeEnvelope(t, readAndClose(t, resp)).Errors)
	resp, err = deleteRequest(t, u.srv, u.admin, base+"/"+subjectName+"?subject_kind=user")
	require.NoError(t, err)
	assert.True(t, decodeEnvelope(t, readAndClose(t, resp)).Result)
	assert.Equal(t, 0, decodeData[struct {
		Total int `json:"total"`
	}](t, u.get(t, u.admin, base)).Total)
}
