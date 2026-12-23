package integration

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/iamtelescope/telescope/api/client"
	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/domain/filtering/filteringtest"
	guardrailsdomain "github.com/iamtelescope/telescope/internal/domain/guardrails"
	"github.com/iamtelescope/telescope/internal/domain/model"
	settingsdomain "github.com/iamtelescope/telescope/internal/domain/settings"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

const hourMS = int64(time.Hour / time.Millisecond)

func resetSystem(t *testing.T, s store.Store) {
	t.Helper()
	reset := func() {
		ctx := context.Background()
		_, err := s.UpdateSystemGuardrails(ctx, store.SystemGuardrails{})
		require.NoError(t, err)
		_, err = s.UpdateSystemSettings(ctx, store.SystemSettings{MCPAccess: store.MCPAccessEveryone})
		require.NoError(t, err)
	}
	reset()
	t.Cleanup(reset)
}

func systemOverride(t *testing.T, s store.Store, subjectID int64, set func(*store.SystemGuardrailOverride)) {
	t.Helper()
	o := store.SystemGuardrailOverride{SubjectID: subjectID}
	set(&o)
	ctx := context.Background()
	if _, err := s.GetSystemGuardrailOverride(ctx, subjectID); err == nil {
		_, err = s.UpdateSystemGuardrailOverride(ctx, o)
		require.NoError(t, err)
		return
	}
	_, err := s.CreateSystemGuardrailOverride(ctx, o)
	require.NoError(t, err)
}

func apiPerHour(n int) func(*store.SystemGuardrailOverride) {
	return func(o *store.SystemGuardrailOverride) {
		o.APIRateRequests, o.APIRatePeriodMS = iptr(n), i64ptr(hourMS)
	}
}

func mcpPerHour(n int) func(*store.SystemGuardrailOverride) {
	return func(o *store.SystemGuardrailOverride) {
		o.MCPRateRequests, o.MCPRatePeriodMS = iptr(n), i64ptr(hourMS)
	}
}

func systemCall(t *testing.T, s store.Store, op string, subjectID int64) *store.SystemRateRejection {
	t.Helper()
	rej, err := s.AcquireSystemCall(context.Background(), op, subjectID)
	require.NoError(t, err)
	return rej
}

func TestSystemRate_NotSetMeansNoLimit(t *testing.T) {
	s := requireStore(t)
	resetSystem(t, s)
	u := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	for range 20 {
		require.Nil(t, systemCall(t, s, store.SystemOperationAPI, u.ID))
		require.Nil(t, systemCall(t, s, store.SystemOperationMCP, u.ID))
	}
	q, err := s.GetSystemQuota(context.Background(), u.ID)
	require.NoError(t, err)
	assert.Nil(t, q.APIRateRequests)
	assert.Nil(t, q.APITat, "a call with no limit keeps no state")
}

func TestSystemRate_RefusesAtTheLimitWithRetryAfter(t *testing.T) {
	s := requireStore(t)
	resetSystem(t, s)
	u := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	systemOverride(t, s, u.ID, apiPerHour(2))

	require.Nil(t, systemCall(t, s, store.SystemOperationAPI, u.ID))
	require.Nil(t, systemCall(t, s, store.SystemOperationAPI, u.ID))
	rej := systemCall(t, s, store.SystemOperationAPI, u.ID)
	require.NotNil(t, rej)
	assert.Equal(t, 2, rej.Limit)
	assert.Equal(t, time.Hour, rej.Period)
	assert.Greater(t, rej.RetryAfter, 29*time.Minute)
	assert.LessOrEqual(t, rej.RetryAfter, 30*time.Minute)

	again := systemCall(t, s, store.SystemOperationAPI, u.ID)
	require.NotNil(t, again)
	assert.InDelta(t, float64(rej.RetryAfter), float64(again.RetryAfter), float64(5*time.Second), "a refused call spends nothing")

	assert.Nil(t, systemCall(t, s, store.SystemOperationMCP, u.ID), "MCP has its own allowance")
	other := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	assert.Nil(t, systemCall(t, s, store.SystemOperationAPI, other.ID), "the allowance is per subject")
}

func TestSystemRate_TheLimitForEveryoneAndItsOverrides(t *testing.T) {
	s := requireStore(t)
	resetSystem(t, s)
	_, err := s.UpdateSystemGuardrails(context.Background(), store.SystemGuardrails{MCPRateRequests: iptr(1), MCPRatePeriodMS: i64ptr(hourMS)})
	require.NoError(t, err)

	plain := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	require.Nil(t, systemCall(t, s, store.SystemOperationMCP, plain.ID))
	rej := systemCall(t, s, store.SystemOperationMCP, plain.ID)
	require.NotNil(t, rej)
	assert.Equal(t, 1, rej.Limit)
	assert.Nil(t, systemCall(t, s, store.SystemOperationAPI, plain.ID), "the API limit is not set")

	free := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	systemOverride(t, s, free.ID, func(o *store.SystemGuardrailOverride) {
		o.MCPRateRequests, o.MCPRatePeriodMS = iptr(0), i64ptr(0)
	})
	for range 5 {
		require.Nil(t, systemCall(t, s, store.SystemOperationMCP, free.ID), "0 in an override is no limit")
	}

	more := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	systemOverride(t, s, more.ID, mcpPerHour(3))
	for range 3 {
		require.Nil(t, systemCall(t, s, store.SystemOperationMCP, more.ID))
	}
	rej = systemCall(t, s, store.SystemOperationMCP, more.ID)
	require.NotNil(t, rej)
	assert.Equal(t, 3, rej.Limit)

	apiOnly := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	systemOverride(t, s, apiOnly.ID, apiPerHour(5))
	require.Nil(t, systemCall(t, s, store.SystemOperationMCP, apiOnly.ID))
	require.NotNil(t, systemCall(t, s, store.SystemOperationMCP, apiOnly.ID), "a limit the override does not set is the one for everyone")
}

func TestSystemRate_AChangedOverrideGivesAFreshAllowance(t *testing.T) {
	s := requireStore(t)
	resetSystem(t, s)
	ctx := context.Background()
	u := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	systemOverride(t, s, u.ID, apiPerHour(1))
	require.Nil(t, systemCall(t, s, store.SystemOperationAPI, u.ID))
	require.NotNil(t, systemCall(t, s, store.SystemOperationAPI, u.ID))

	systemOverride(t, s, u.ID, apiPerHour(1))
	require.Nil(t, systemCall(t, s, store.SystemOperationAPI, u.ID))
	require.NotNil(t, systemCall(t, s, store.SystemOperationAPI, u.ID))

	require.NoError(t, s.DeleteSystemGuardrailOverride(ctx, u.ID))
	require.Nil(t, systemCall(t, s, store.SystemOperationAPI, u.ID))
	assert.ErrorIs(t, s.DeleteSystemGuardrailOverride(ctx, u.ID), store.ErrNotFound)

	_, err := s.CreateSystemGuardrailOverride(ctx, store.SystemGuardrailOverride{SubjectID: u.ID})
	require.NoError(t, err)
	_, err = s.CreateSystemGuardrailOverride(ctx, store.SystemGuardrailOverride{SubjectID: u.ID})
	assert.ErrorIs(t, err, store.ErrGuardrailOverrideExists)
}

func TestSystemRate_ComesBackOverThePeriod(t *testing.T) {
	s := requireStore(t)
	resetSystem(t, s)
	u := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	systemOverride(t, s, u.ID, func(o *store.SystemGuardrailOverride) {
		o.APIRateRequests, o.APIRatePeriodMS = iptr(2), i64ptr(1000)
	})
	require.Nil(t, systemCall(t, s, store.SystemOperationAPI, u.ID))
	require.Nil(t, systemCall(t, s, store.SystemOperationAPI, u.ID))
	rej := systemCall(t, s, store.SystemOperationAPI, u.ID)
	require.NotNil(t, rej)
	time.Sleep(rej.RetryAfter + 50*time.Millisecond)
	assert.Nil(t, systemCall(t, s, store.SystemOperationAPI, u.ID), "one call is back after retry_after")
	assert.NotNil(t, systemCall(t, s, store.SystemOperationAPI, u.ID))
}

type grpcSystem struct {
	s        store.Store
	c        *client.Client
	admin    store.User
	adminCtx context.Context
	from     time.Time
}

func newGRPCSystem(t *testing.T) grpcSystem {
	t.Helper()
	s := requireStore(t)
	resetSystem(t, s)
	g := testutil.NewGRPC(t, s)
	admin, ctx := grpcAdmin(t, s)
	return grpcSystem{s: s, c: client.NewFromConn(g.Conn), admin: admin, adminCtx: ctx, from: time.Now().Add(-time.Minute)}
}

func (g grpcSystem) globalActions(t *testing.T, actorID int64) []string {
	t.Helper()
	rows, err := g.s.ListAuditEventsPage(context.Background(), store.AuditListParams{
		Where: "target_kind = 'global' AND actor_id = " + strconv.FormatInt(actorID, 10),
		From:  g.from, To: time.Now().Add(time.Minute), Limit: 200,
	})
	require.NoError(t, err)
	return actions(rows)
}

func perMinute(n int32) *telescopev1.RateLimit {
	return &telescopev1.RateLimit{Requests: n, Period: durationpb.New(time.Minute)}
}

func TestGRPCSystem_ReadAndUpdate(t *testing.T) {
	g := newGRPCSystem(t)
	_, nobody := grpcNobody(t, g.s)

	_, err := g.c.Guardrails.GetSystem(nobody, &telescopev1.GetSystemGuardrailsRequest{})
	assert.Equal(t, codes.PermissionDenied, status.Code(err))
	_, err = g.c.Guardrails.UpdateSystem(nobody, &telescopev1.UpdateSystemGuardrailsRequest{
		SystemGuardrails: &telescopev1.SystemGuardrails{McpRatePerUser: perMinute(10)},
	})
	assert.Equal(t, codes.PermissionDenied, status.Code(err))

	got, err := g.c.Guardrails.GetSystem(g.adminCtx, &telescopev1.GetSystemGuardrailsRequest{})
	require.NoError(t, err)
	assert.Nil(t, got.GetApiRatePerUser(), "no limit is set on a new installation")
	assert.Nil(t, got.GetMcpRatePerUser())

	_, err = g.c.Guardrails.UpdateSystem(g.adminCtx, &telescopev1.UpdateSystemGuardrailsRequest{
		SystemGuardrails: &telescopev1.SystemGuardrails{McpRatePerUser: &telescopev1.RateLimit{Requests: 0, Period: durationpb.New(time.Minute)}},
		UpdateMask:       &fieldmaskpb.FieldMask{Paths: []string{"mcp_rate_per_user"}},
	})
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
	assert.NotEmpty(t, fieldsOf(err)["system_guardrails.mcp_rate_per_user.requests"])
	_, err = g.c.Guardrails.UpdateSystem(g.adminCtx, &telescopev1.UpdateSystemGuardrailsRequest{
		SystemGuardrails: &telescopev1.SystemGuardrails{},
		UpdateMask:       &fieldmaskpb.FieldMask{Paths: []string{"timeout"}},
	})
	assert.NotEmpty(t, fieldsOf(err)["update_mask"])

	updated, err := g.c.Guardrails.UpdateSystem(g.adminCtx, &telescopev1.UpdateSystemGuardrailsRequest{
		SystemGuardrails: &telescopev1.SystemGuardrails{McpRatePerUser: perMinute(120)},
		UpdateMask:       &fieldmaskpb.FieldMask{Paths: []string{"mcp_rate_per_user"}},
	})
	require.NoError(t, err)
	assert.Equal(t, int32(120), updated.GetMcpRatePerUser().GetRequests())
	assert.Equal(t, time.Minute, updated.GetMcpRatePerUser().GetPeriod().AsDuration())
	assert.Nil(t, updated.GetApiRatePerUser(), "outside the mask stays")

	cleared, err := g.c.Guardrails.UpdateSystem(g.adminCtx, &telescopev1.UpdateSystemGuardrailsRequest{
		SystemGuardrails: &telescopev1.SystemGuardrails{},
	})
	require.NoError(t, err)
	assert.Nil(t, cleared.GetMcpRatePerUser(), "an empty mask replaces every limit")

	assert.Equal(t, []string{"global.guardrails.update", "global.guardrails.update"}, g.globalActions(t, g.admin.ID))
}

func TestGRPCSystem_Overrides(t *testing.T) {
	g := newGRPCSystem(t)
	_, nobody := grpcNobody(t, g.s)
	target := testutil.CreateLocalUser(t, g.s, testutil.UniqueUsername(t), "p@ssword12")
	subject := &telescopev1.Subject{Kind: telescopev1.SubjectKind_SUBJECT_KIND_USER, Name: target.Username}

	_, err := g.c.Guardrails.CreateSystemOverride(nobody, &telescopev1.CreateSystemGuardrailOverrideRequest{
		SystemGuardrailOverride: &telescopev1.SystemGuardrailOverride{Subject: subject},
	})
	assert.Equal(t, codes.PermissionDenied, status.Code(err))
	_, err = g.c.Guardrails.ListSystemOverrides(nobody, &telescopev1.ListSystemGuardrailOverridesRequest{})
	assert.Equal(t, codes.PermissionDenied, status.Code(err))

	_, err = g.c.Guardrails.CreateSystemOverride(g.adminCtx, &telescopev1.CreateSystemGuardrailOverrideRequest{
		SystemGuardrailOverride: &telescopev1.SystemGuardrailOverride{},
	})
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
	assert.NotEmpty(t, fieldsOf(err)["system_guardrail_override.subject.kind"])
	_, err = g.c.Guardrails.CreateSystemOverride(g.adminCtx, &telescopev1.CreateSystemGuardrailOverrideRequest{
		SystemGuardrailOverride: &telescopev1.SystemGuardrailOverride{
			Subject: &telescopev1.Subject{Kind: telescopev1.SubjectKind_SUBJECT_KIND_USER, Name: "nobody-such"},
		},
	})
	assert.NotEmpty(t, fieldsOf(err)["system_guardrail_override.subject"])
	_, err = g.c.Guardrails.CreateSystemOverride(g.adminCtx, &telescopev1.CreateSystemGuardrailOverrideRequest{
		SystemGuardrailOverride: &telescopev1.SystemGuardrailOverride{
			Subject:        subject,
			ApiRatePerUser: &telescopev1.RateLimit{Requests: 5, Period: durationpb.New(time.Millisecond)},
		},
	})
	assert.NotEmpty(t, fieldsOf(err)["system_guardrail_override.api_rate_per_user.period"])

	created, err := g.c.Guardrails.CreateSystemOverride(g.adminCtx, &telescopev1.CreateSystemGuardrailOverrideRequest{
		SystemGuardrailOverride: &telescopev1.SystemGuardrailOverride{
			Subject:        subject,
			ApiRatePerUser: perMinute(7),
			McpRatePerUser: &telescopev1.RateLimit{Requests: 0},
		},
	})
	require.NoError(t, err)
	assert.Equal(t, int32(7), created.GetApiRatePerUser().GetRequests())
	require.NotNil(t, created.GetMcpRatePerUser(), "no limit is a set value, not an absent one")
	assert.Equal(t, int32(0), created.GetMcpRatePerUser().GetRequests())
	assert.NotNil(t, created.GetCreateTime())

	_, err = g.c.Guardrails.CreateSystemOverride(g.adminCtx, &telescopev1.CreateSystemGuardrailOverrideRequest{
		SystemGuardrailOverride: &telescopev1.SystemGuardrailOverride{Subject: subject},
	})
	assert.NotEmpty(t, fieldsOf(err)["system_guardrail_override.subject"], "one override per subject")

	list := func(filter string) ([]*telescopev1.SystemGuardrailOverride, error) {
		res, err := g.c.Guardrails.ListSystemOverrides(g.adminCtx, &telescopev1.ListSystemGuardrailOverridesRequest{Filter: filter})
		return res.GetSystemGuardrailOverrides(), err
	}
	same := func(a, b *telescopev1.SystemGuardrailOverride) bool {
		return a.GetSubject().GetName() == b.GetSubject().GetName()
	}
	filteringtest.FindsByEveryField(t, guardrailsdomain.SystemOverrideFilter, created, list, same)
	var all []*telescopev1.SystemGuardrailOverride
	for o, err := range g.c.Guardrails.ListSystemOverridesAll(g.adminCtx, &telescopev1.ListSystemGuardrailOverridesRequest{
		Filter: `subject.name = "` + target.Username + `"`, PageSize: 1,
	}) {
		require.NoError(t, err)
		all = append(all, o)
	}
	require.Len(t, all, 1)

	updated, err := g.c.Guardrails.UpdateSystemOverride(g.adminCtx, &telescopev1.UpdateSystemGuardrailOverrideRequest{
		SystemGuardrailOverride: &telescopev1.SystemGuardrailOverride{Subject: subject},
		UpdateMask:              &fieldmaskpb.FieldMask{Paths: []string{"mcp_rate_per_user"}},
	})
	require.NoError(t, err)
	assert.Nil(t, updated.GetMcpRatePerUser(), "in the mask and not set: back to the limit for everyone")
	assert.Equal(t, int32(7), updated.GetApiRatePerUser().GetRequests(), "outside the mask stays")

	got, err := g.c.Guardrails.GetSystemOverride(g.adminCtx, &telescopev1.GetSystemGuardrailOverrideRequest{Subject: subject})
	require.NoError(t, err)
	assert.Equal(t, telescopev1.SubjectKind_SUBJECT_KIND_USER, got.GetSubject().GetKind())

	require.NoError(t, g.c.Guardrails.DeleteSystemOverride(g.adminCtx, &telescopev1.DeleteSystemGuardrailOverrideRequest{Subject: subject}))
	_, err = g.c.Guardrails.GetSystemOverride(g.adminCtx, &telescopev1.GetSystemGuardrailOverrideRequest{Subject: subject})
	assert.Equal(t, codes.NotFound, status.Code(err))
	err = g.c.Guardrails.DeleteSystemOverride(g.adminCtx, &telescopev1.DeleteSystemGuardrailOverrideRequest{Subject: subject})
	assert.Equal(t, codes.NotFound, status.Code(err))

	assert.Equal(t, []string{"global.override.create", "global.override.update", "global.override.delete"}, g.globalActions(t, g.admin.ID))
}

func TestGRPCSystem_TheClientSeesTheRefusal(t *testing.T) {
	g := newGRPCSystem(t)
	u, ctx := grpcNobody(t, g.s)
	systemOverride(t, g.s, u.ID, apiPerHour(3))

	_, err := g.c.Identity.WhoAmI(ctx, &telescopev1.WhoAmiRequest{})
	require.NoError(t, err)
	quota, err := g.c.Guardrails.SystemQuota(ctx, &telescopev1.GetSystemQuotaRequest{})
	require.NoError(t, err)
	require.Len(t, quota.GetCounters(), 1, "only the limits that are set")
	counter := quota.GetCounters()[0]
	assert.Equal(t, telescopev1.SystemOperation_SYSTEM_OPERATION_API, counter.GetOperation())
	assert.Equal(t, int32(2), counter.GetUsed(), "the call for the quota is counted too")
	assert.Equal(t, int32(3), counter.GetLimit())
	assert.Equal(t, time.Hour, counter.GetPeriod().AsDuration())
	assert.True(t, counter.GetPersonal())
	_, err = g.c.Identity.WhoAmI(ctx, &telescopev1.WhoAmiRequest{})
	require.NoError(t, err)

	_, err = g.c.Identity.WhoAmI(ctx, &telescopev1.WhoAmiRequest{})
	require.True(t, errors.Is(err, client.ErrQuotaExceeded), "%v", err)
	assert.Equal(t, codes.ResourceExhausted, status.Code(err))
	var e *client.Error
	require.True(t, errors.As(err, &e))
	assert.Greater(t, e.RetryAfter, 19*time.Minute)
	require.Len(t, e.Quota, 1)
	assert.Equal(t, "system/api", e.Quota[0].Subject)
	assert.Equal(t, "api_rate_per_user = 3 per 1h", e.Quota[0].Description)

	_, err = g.c.Guardrails.SystemQuota(ctx, &telescopev1.GetSystemQuotaRequest{})
	assert.Equal(t, codes.ResourceExhausted, status.Code(err), "every method is behind the limit")
	_, err = g.c.Identity.WhoAmI(g.adminCtx, &telescopev1.WhoAmiRequest{})
	assert.NoError(t, err, "another subject has its own allowance")
}

func TestSystem_TheAPIAndTheUISpendOneAllowance(t *testing.T) {
	g := newGRPCSystem(t)
	name := testutil.UniqueUsername(t)
	u := testutil.CreateLocalUser(t, g.s, name, "p@ssword12")
	ctx := testutil.WithBearer(context.Background(), issueToken(t, g.s, u.ID, store.APITokenModeFull, nil))
	srv, _ := testutil.NewServer(t, testutil.NewRouter(t, g.s))
	web := newCookieClient(t)
	loginAsUser(t, srv, web, name, "p@ssword12")
	systemOverride(t, g.s, u.ID, apiPerHour(2))

	get := func(path string) rbacResponseEnvelope {
		resp, err := web.Get(srv.URL + path)
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		return decodeEnvelope(t, readAndClose(t, resp))
	}

	_, err := g.c.Identity.WhoAmI(ctx, &telescopev1.WhoAmiRequest{})
	require.NoError(t, err)
	env := get("/ui/v1/guardrails/system/quota")
	require.True(t, env.Result, "%v", env.Errors)
	quota := decodeData[struct {
		Counters []struct {
			Operation string `json:"operation"`
			Used      int    `json:"used"`
			Limit     int    `json:"limit"`
			PeriodMS  int64  `json:"period_ms"`
			Personal  bool   `json:"personal"`
		} `json:"counters"`
	}](t, env)
	require.Len(t, quota.Counters, 1)
	assert.Equal(t, "api", quota.Counters[0].Operation)
	assert.Equal(t, 2, quota.Counters[0].Used, "one call to gRPC and one request of the UI")
	assert.Equal(t, hourMS, quota.Counters[0].PeriodMS)

	env = get("/ui/v1/guardrails/system/quota")
	assert.False(t, env.Result)
	refused := decodeData[struct {
		Limit struct {
			Kind         string `json:"kind"`
			Name         string `json:"name"`
			Counter      string `json:"counter"`
			Limit        int    `json:"limit"`
			PeriodMS     int64  `json:"period_ms"`
			RetryAfterMS int64  `json:"retry_after_ms"`
		} `json:"limit"`
	}](t, env)
	assert.Equal(t, "system", refused.Limit.Kind)
	assert.Empty(t, refused.Limit.Name)
	assert.Equal(t, "api_rate_per_user", refused.Limit.Counter)
	assert.Equal(t, 2, refused.Limit.Limit)
	assert.Equal(t, hourMS, refused.Limit.PeriodMS)
	assert.Positive(t, refused.Limit.RetryAfterMS)

	_, err = g.c.Identity.WhoAmI(ctx, &telescopev1.WhoAmiRequest{})
	assert.Equal(t, codes.ResourceExhausted, status.Code(err))

	resp, err := web.Get(srv.URL + "/healthz")
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode, "only /ui/v1 is behind the limit")
	resp.Body.Close()
}

func TestUIv1System_GuardrailsOverridesAndSettings(t *testing.T) {
	s := requireStore(t)
	resetSystem(t, s)
	srv, _ := testutil.NewServer(t, testutil.NewRouter(t, s))
	adminName := testutil.UniqueUsername(t)
	testutil.CreateAdminUser(t, s, adminName, "p@ssword12")
	admin := newCookieClient(t)
	loginAsUser(t, srv, admin, adminName, "p@ssword12")
	plainName := testutil.UniqueUsername(t)
	testutil.CreateLocalUser(t, s, plainName, "p@ssword12")
	plain := newCookieClient(t)
	loginAsUser(t, srv, plain, plainName, "p@ssword12")

	do := func(resp *http.Response, err error) rbacResponseEnvelope {
		require.NoError(t, err)
		return decodeEnvelope(t, readAndClose(t, resp))
	}
	get := func(c *http.Client, path string) rbacResponseEnvelope { return do(c.Get(srv.URL + path)) }

	for _, path := range []string{"/ui/v1/guardrails/system", "/ui/v1/guardrails/system/overrides", "/ui/v1/system-settings"} {
		env := get(plain, path)
		assert.Equal(t, []string{"insufficient permissions"}, env.Errors, path)
	}
	env := do(patchJSON(t, srv, plain, "/ui/v1/system-settings", map[string]any{"mcp_access": "off"}))
	assert.Equal(t, []string{"insufficient permissions"}, env.Errors)
	env = get(plain, "/ui/v1/guardrails/system/quota")
	assert.True(t, env.Result, "everyone may read their own system quota")

	env = do(patchJSON(t, srv, admin, "/ui/v1/guardrails/system", map[string]any{
		"mcp_rate_per_user": map[string]any{"requests": 0, "period_ms": 60000},
	}))
	assert.NotEmpty(t, env.Validation.Fields["mcp_rate_per_user.requests"])
	env = do(patchJSON(t, srv, admin, "/ui/v1/guardrails/system", map[string]any{
		"mcp_rate_per_user": map[string]any{"requests": 90, "period_ms": 60000},
	}))
	require.True(t, env.Result, "%v", env.Errors)
	type limitsWire struct {
		API *struct {
			Requests int `json:"requests"`
		} `json:"api_rate_per_user"`
		MCP *struct {
			Requests int   `json:"requests"`
			PeriodMS int64 `json:"period_ms"`
		} `json:"mcp_rate_per_user"`
	}
	limits := decodeData[limitsWire](t, get(admin, "/ui/v1/guardrails/system"))
	assert.Nil(t, limits.API)
	require.NotNil(t, limits.MCP)
	assert.Equal(t, 90, limits.MCP.Requests)
	assert.Equal(t, int64(60000), limits.MCP.PeriodMS)

	body := map[string]any{"subject": plainName, "subject_kind": "user", "api_rate_per_user": map[string]any{"requests": 500, "period_ms": 60000}}
	env = do(postJSON(t, srv, admin, "/ui/v1/guardrails/system/overrides", body))
	require.True(t, env.Result, "%v %v", env.Errors, env.Validation.Fields)
	env = do(postJSON(t, srv, admin, "/ui/v1/guardrails/system/overrides", body))
	assert.NotEmpty(t, env.Validation.Fields["subject"])
	type overridesWire struct {
		Items []struct {
			Subject struct {
				Kind string `json:"kind"`
				Name string `json:"name"`
			} `json:"subject"`
			API *struct {
				Requests int `json:"requests"`
			} `json:"api_rate_per_user"`
		} `json:"items"`
	}
	listed := decodeData[overridesWire](t, get(admin, "/ui/v1/guardrails/system/overrides?q="+plainName))
	require.Len(t, listed.Items, 1)
	assert.Equal(t, "user", listed.Items[0].Subject.Kind)
	assert.Equal(t, 500, listed.Items[0].API.Requests)

	one := "/ui/v1/guardrails/system/overrides/user/" + plainName
	env = do(patchJSON(t, srv, admin, one, map[string]any{"api_rate_per_user": map[string]any{"requests": 0, "period_ms": 0}}))
	require.True(t, env.Result, "%v %v", env.Errors, env.Validation.Fields)
	env = do(deleteRequest(t, srv, admin, one))
	require.True(t, env.Result, "%v", env.Errors)
	env = do(deleteRequest(t, srv, admin, one))
	assert.Equal(t, []string{"not found"}, env.Errors)

	type settingsWire struct {
		MCPAccess string `json:"mcp_access"`
	}
	assert.Equal(t, "everyone", decodeData[settingsWire](t, get(admin, "/ui/v1/system-settings")).MCPAccess)
	env = do(patchJSON(t, srv, admin, "/ui/v1/system-settings", map[string]any{"mcp_access": "sometimes"}))
	assert.NotEmpty(t, env.Validation.Fields["mcp_access"])
	env = do(patchJSON(t, srv, admin, "/ui/v1/system-settings", map[string]any{"mcp_access": "permission"}))
	require.True(t, env.Result, "%v", env.Errors)
	assert.Equal(t, "permission", decodeData[settingsWire](t, get(admin, "/ui/v1/system-settings")).MCPAccess)
}

func TestSystemSettings_WhoMayUseMCP(t *testing.T) {
	s := requireStore(t)
	resetSystem(t, s)
	ctx := context.Background()
	now := time.Now()
	clock := func() time.Time { return now }
	svc := settingsdomain.NewService(s, testutil.AuditRecorder(), settingsdomain.WithClock(clock))
	other := settingsdomain.NewService(s, testutil.AuditRecorder(), settingsdomain.WithClock(clock))

	adminRow := testutil.CreateAdminUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	plainRow := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	admin := model.Principal{ID: adminRow.ID, Username: adminRow.Username, Kind: store.UserKindUser}
	plain := model.Principal{ID: plainRow.ID, Username: plainRow.Username, Kind: store.UserKindUser}
	scoped := admin
	scoped.TokenScope = &common.TokenScope{Global: []string{}}
	allowed := func(svc settingsdomain.Service, u model.Principal) bool {
		ok, err := svc.IsMCPAllowed(ctx, u)
		require.NoError(t, err)
		return ok
	}

	got, err := svc.Get(ctx, admin)
	require.NoError(t, err)
	assert.Equal(t, settingsdomain.MCPAccessEveryone, got.MCPAccess, "the default")
	assert.True(t, allowed(svc, plain))
	assert.True(t, allowed(other, plain))

	_, err = svc.Get(ctx, plain)
	assert.ErrorIs(t, err, settingsdomain.ErrInsufficientPermissions)
	_, _, err = svc.Update(ctx, plain, settingsdomain.Settings{MCPAccess: settingsdomain.MCPAccessOff}, nil)
	assert.ErrorIs(t, err, settingsdomain.ErrInsufficientPermissions)
	_, _, err = svc.Update(ctx, scoped, settingsdomain.Settings{MCPAccess: settingsdomain.MCPAccessOff}, nil)
	assert.ErrorIs(t, err, settingsdomain.ErrInsufficientPermissions, "the scope of a token does narrow who may change the settings")

	_, fieldErrs, err := svc.Update(ctx, admin, settingsdomain.Settings{MCPAccess: "sometimes"}, nil)
	require.NoError(t, err)
	assert.NotEmpty(t, fieldErrs[settingsdomain.FieldMCPAccess])
	_, fieldErrs, err = svc.Update(ctx, admin, settingsdomain.Settings{MCPAccess: settingsdomain.MCPAccessOff}, []string{"mcp"})
	require.NoError(t, err)
	assert.NotEmpty(t, fieldErrs["update_mask"])

	_, fieldErrs, err = svc.Update(ctx, admin, settingsdomain.Settings{MCPAccess: settingsdomain.MCPAccessPermission}, nil)
	require.NoError(t, err)
	require.Empty(t, fieldErrs)
	assert.False(t, allowed(svc, plain), "the process that made the change sees it at once")
	assert.True(t, allowed(svc, admin))
	assert.True(t, allowed(svc, scoped), "use_mcp is checked on the owner, whatever the scope of the token")
	assert.True(t, allowed(other, plain), "another process keeps its answer for a few seconds")
	now = now.Add(settingsdomain.CacheTTL + time.Second)
	assert.False(t, allowed(other, plain))

	_, _, err = svc.Update(ctx, admin, settingsdomain.Settings{MCPAccess: settingsdomain.MCPAccessOff}, nil)
	require.NoError(t, err)
	assert.False(t, allowed(svc, admin), "off is off for everybody")

	rows, err := s.ListAuditEventsPage(ctx, store.AuditListParams{
		Where: "action = 'global.settings.update' AND actor_id = " + strconv.FormatInt(adminRow.ID, 10),
		From:  time.Now().Add(-time.Minute), To: time.Now().Add(time.Minute), Limit: 200,
	})
	require.NoError(t, err)
	var ok, denied int
	for _, r := range rows {
		if r.Outcome == "denied" {
			denied++
		} else {
			ok++
		}
	}
	assert.Equal(t, 2, ok, "each change is recorded")
	assert.Equal(t, 1, denied, "and so is the refusal of the scoped token")
	assert.False(t, rbac.IsTokenScopePermission(rbac.RoleKindGlobal, rbac.PermUseMCP), "use_mcp is not a token scope")
}

func TestGRPCSystemSettings(t *testing.T) {
	g := newGRPCSystem(t)
	_, nobody := grpcNobody(t, g.s)

	_, err := g.c.SystemSettings.Get(nobody, &telescopev1.GetSystemSettingsRequest{})
	assert.Equal(t, codes.PermissionDenied, status.Code(err))
	got, err := g.c.SystemSettings.Get(g.adminCtx, &telescopev1.GetSystemSettingsRequest{})
	require.NoError(t, err)
	assert.Equal(t, telescopev1.McpAccess_MCP_ACCESS_EVERYONE, got.GetMcpAccess())

	_, err = g.c.SystemSettings.Update(g.adminCtx, &telescopev1.UpdateSystemSettingsRequest{SystemSettings: &telescopev1.SystemSettings{}})
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
	assert.NotEmpty(t, fieldsOf(err)["system_settings.mcp_access"])

	updated, err := g.c.SystemSettings.Update(g.adminCtx, &telescopev1.UpdateSystemSettingsRequest{
		SystemSettings: &telescopev1.SystemSettings{McpAccess: telescopev1.McpAccess_MCP_ACCESS_OFF},
		UpdateMask:     &fieldmaskpb.FieldMask{Paths: []string{"mcp_access"}},
	})
	require.NoError(t, err)
	assert.Equal(t, telescopev1.McpAccess_MCP_ACCESS_OFF, updated.GetMcpAccess())
	assert.NotNil(t, updated.GetUpdateTime())
	assert.Equal(t, []string{"global.settings.update"}, g.globalActions(t, g.admin.ID))
}

func TestGRPCLimits_MCPLogCeilings(t *testing.T) {
	g := newGRPCLimits(t)
	viewerRow, viewer := g.userCtx(t, rbac.RoleSourceUser)
	conn := &telescopev1.Resource{Kind: telescopev1.ResourceKind_RESOURCE_KIND_CONNECTION, Name: g.connSlug}
	mask := func(paths ...string) *fieldmaskpb.FieldMask { return &fieldmaskpb.FieldMask{Paths: paths} }

	quota, err := g.c.Guardrails.Quota(viewer, &telescopev1.GetQuotaRequest{Source: g.sourceSlug})
	require.NoError(t, err)
	assert.Equal(t, int32(guardrailsdomain.DefaultMCPLogConfig.MaxRows), quota.GetMcpLogsMaxRows(), "not set: the server's maximum")
	assert.Equal(t, int32(guardrailsdomain.DefaultMCPLogConfig.MaxBytes), quota.GetMcpLogsMaxBytes())
	assert.Nil(t, quota.GetMcpLogsMaxRowsResource())

	_, err = g.c.Guardrails.Update(g.adminCtx, &telescopev1.UpdateGuardrailsRequest{
		Guardrails: &telescopev1.Guardrails{Resource: g.source(), McpLogsMaxRows: proto.Int32(501), McpLogsMaxBytes: proto.Int32(1000)},
		UpdateMask: mask("mcp_logs_max_rows", "mcp_logs_max_bytes"),
	})
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
	assert.NotEmpty(t, fieldsOf(err)["guardrails.mcp_logs_max_rows"], "a resource cannot raise the server's maximum")
	assert.NotEmpty(t, fieldsOf(err)["guardrails.mcp_logs_max_bytes"])

	updated, err := g.c.Guardrails.Update(g.adminCtx, &telescopev1.UpdateGuardrailsRequest{
		Guardrails: &telescopev1.Guardrails{Resource: g.source(), McpLogsMaxRows: proto.Int32(100)},
		UpdateMask: mask("mcp_logs_max_rows"),
	})
	require.NoError(t, err)
	assert.Equal(t, int32(100), updated.GetMcpLogsMaxRows())
	assert.Nil(t, updated.McpLogsMaxBytes)
	_, err = g.c.Guardrails.Update(g.adminCtx, &telescopev1.UpdateGuardrailsRequest{
		Guardrails: &telescopev1.Guardrails{Resource: conn, McpLogsMaxRows: proto.Int32(200), McpLogsMaxBytes: proto.Int32(4096)},
		UpdateMask: mask("mcp_logs_max_rows", "mcp_logs_max_bytes"),
	})
	require.NoError(t, err)

	quota, err = g.c.Guardrails.Quota(viewer, &telescopev1.GetQuotaRequest{Source: g.sourceSlug})
	require.NoError(t, err)
	assert.Equal(t, int32(100), quota.GetMcpLogsMaxRows(), "the lowest of the connection, the source and the server")
	assert.Equal(t, telescopev1.ResourceKind_RESOURCE_KIND_SOURCE, quota.GetMcpLogsMaxRowsResource().GetKind())
	assert.Equal(t, int32(4096), quota.GetMcpLogsMaxBytes())
	assert.Equal(t, telescopev1.ResourceKind_RESOURCE_KIND_CONNECTION, quota.GetMcpLogsMaxBytesResource().GetKind())

	subject := &telescopev1.Subject{Kind: telescopev1.SubjectKind_SUBJECT_KIND_USER, Name: viewerRow.Username}
	_, err = g.c.Guardrails.CreateOverride(g.adminCtx, &telescopev1.CreateGuardrailOverrideRequest{
		GuardrailOverride: &telescopev1.GuardrailOverride{Resource: g.source(), Subject: subject, McpLogsMaxRows: proto.Int32(0)},
	})
	assert.NotEmpty(t, fieldsOf(err)["guardrail_override.mcp_logs_max_rows"], "an override has no \"no limit\" here")
	created, err := g.c.Guardrails.CreateOverride(g.adminCtx, &telescopev1.CreateGuardrailOverrideRequest{
		GuardrailOverride: &telescopev1.GuardrailOverride{Resource: g.source(), Subject: subject, McpLogsMaxRows: proto.Int32(150)},
	})
	require.NoError(t, err)
	assert.Equal(t, int32(150), created.GetMcpLogsMaxRows())

	quota, err = g.c.Guardrails.Quota(viewer, &telescopev1.GetQuotaRequest{Source: g.sourceSlug})
	require.NoError(t, err)
	assert.Equal(t, int32(150), quota.GetMcpLogsMaxRows(), "the override replaces the source's value; the connection's 200 is higher")

	limits, err := guardrailsdomain.NewService(g.s, testutil.AuditRecorder()).MCPLogLimits(context.Background(),
		model.Principal{ID: viewerRow.ID, Username: viewerRow.Username, Kind: store.UserKindUser},
		guardrailsdomain.SourceRef{ID: g.sourceID, Slug: g.sourceSlug, ConnectionID: g.connID, ConnectionSlug: g.connSlug})
	require.NoError(t, err)
	assert.Equal(t, 150, limits.MaxRows)
	assert.Equal(t, 4096, limits.MaxBytes)
	assert.Equal(t, 50, limits.DefaultRows)
	assert.Equal(t, 4096, limits.DefaultBytes, "a default never goes above the maximum")
}

func TestGRPCSystem_ViewGuardrailUsageReadsButDoesNotChange(t *testing.T) {
	g := newGRPCSystem(t)
	role := customRole(t, g.s, rbac.RoleKindGlobal, rbac.PermViewGuardrailUsage)
	u, ctx := grpcNobody(t, g.s)
	require.NoError(t, g.s.GrantGlobalRoleToUser(context.Background(), u.ID, role.Slug))
	subject := &telescopev1.Subject{Kind: telescopev1.SubjectKind_SUBJECT_KIND_USER, Name: u.Username}
	systemOverride(t, g.s, u.ID, mcpPerHour(9))

	_, err := g.c.Guardrails.GetSystem(ctx, &telescopev1.GetSystemGuardrailsRequest{})
	assert.NoError(t, err)
	_, err = g.c.Guardrails.ListSystemOverrides(ctx, &telescopev1.ListSystemGuardrailOverridesRequest{})
	assert.NoError(t, err)
	got, err := g.c.Guardrails.GetSystemOverride(ctx, &telescopev1.GetSystemGuardrailOverrideRequest{Subject: subject})
	require.NoError(t, err)
	assert.Equal(t, int32(9), got.GetMcpRatePerUser().GetRequests())

	_, err = g.c.Guardrails.UpdateSystem(ctx, &telescopev1.UpdateSystemGuardrailsRequest{SystemGuardrails: &telescopev1.SystemGuardrails{}})
	assert.Equal(t, codes.PermissionDenied, status.Code(err))
	_, err = g.c.Guardrails.UpdateSystemOverride(ctx, &telescopev1.UpdateSystemGuardrailOverrideRequest{
		SystemGuardrailOverride: &telescopev1.SystemGuardrailOverride{Subject: subject},
	})
	assert.Equal(t, codes.PermissionDenied, status.Code(err))
	err = g.c.Guardrails.DeleteSystemOverride(ctx, &telescopev1.DeleteSystemGuardrailOverrideRequest{Subject: subject})
	assert.Equal(t, codes.PermissionDenied, status.Code(err))
	_, err = g.c.SystemSettings.Get(ctx, &telescopev1.GetSystemSettingsRequest{})
	assert.Equal(t, codes.PermissionDenied, status.Code(err), "the settings have their own permission")
}

func TestGRPCSystem_CallsWithoutACallerAreNotCounted(t *testing.T) {
	s := requireStore(t)
	resetSystem(t, s)
	f := limitsFixture{s: s}
	g := testutil.NewGRPC(t, s)
	ctx := context.Background()
	_, err := s.UpdateSystemGuardrails(ctx, store.SystemGuardrails{APIRateRequests: iptr(1), APIRatePeriodMS: i64ptr(hourMS)})
	require.NoError(t, err)
	before := f.count(t, `SELECT count(*) FROM system_rate_state`)

	for range 3 {
		health, err := healthpb.NewHealthClient(g.Conn).Check(ctx, &healthpb.HealthCheckRequest{})
		require.NoError(t, err)
		assert.Equal(t, healthpb.HealthCheckResponse_SERVING, health.GetStatus())
		_, err = telescopev1.NewIdentityServiceClient(g.Conn).WhoAmi(ctx, &telescopev1.WhoAmiRequest{})
		assert.Equal(t, codes.Unauthenticated, status.Code(err), "a call without a token is refused before the limit")
	}
	assert.Equal(t, before, f.count(t, `SELECT count(*) FROM system_rate_state`))

	_, caller := grpcNobody(t, s)
	_, err = telescopev1.NewIdentityServiceClient(g.Conn).WhoAmi(caller, &telescopev1.WhoAmiRequest{})
	require.NoError(t, err)
	_, err = telescopev1.NewIdentityServiceClient(g.Conn).WhoAmi(caller, &telescopev1.WhoAmiRequest{})
	assert.Equal(t, codes.ResourceExhausted, status.Code(err), "the limit for everyone applies with no override")
}

func TestSystemRate_ADeletedSubjectLeavesNothing(t *testing.T) {
	s := requireStore(t)
	resetSystem(t, s)
	f := limitsFixture{s: s}
	owner := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	sa := grpcServiceAccount(t, s, owner.ID)
	systemOverride(t, s, sa.ID, apiPerHour(5))
	require.Nil(t, systemCall(t, s, store.SystemOperationAPI, sa.ID))
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM system_rate_state WHERE subject_id = $1`, sa.ID))

	require.NoError(t, s.DeleteUser(context.Background(), sa.ID))
	assert.Zero(t, f.count(t, `SELECT count(*) FROM system_rate_state WHERE subject_id = $1`, sa.ID))
	assert.Zero(t, f.count(t, `SELECT count(*) FROM system_guardrail_overrides WHERE subject_id = $1`, sa.ID))
}
