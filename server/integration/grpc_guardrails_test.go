package integration

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/iamtelescope/telescope/api/client"
	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/domain/filtering/filteringtest"
	guardrailsdomain "github.com/iamtelescope/telescope/internal/domain/guardrails"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

type grpcLimits struct {
	limitsFixture
	c        *client.Client
	admin    store.User
	adminCtx context.Context
}

func newGRPCLimits(t *testing.T) grpcLimits {
	t.Helper()
	s := requireStore(t)
	connSlug := testutil.UniqueSlug(t, "gl")
	connID := testutil.CreateConnection(t, s, "clickhouse", connSlug, validClickhouseData)
	sourceSlug := testutil.UniqueSlug(t, "gls")
	sourceID := testutil.CreateSource(t, s, limitFakeKind, sourceSlug, &connID)
	testutil.SetSourceConfig(t, s, sourceSlug, "t", limitFakeColumns, `{}`)
	g := testutil.NewGRPC(t, s)
	admin, ctx := grpcAdmin(t, s)
	return grpcLimits{
		limitsFixture: limitsFixture{s: s, connID: connID, connSlug: connSlug, sourceID: sourceID, sourceSlug: sourceSlug},
		c:             client.NewFromConn(g.Conn),
		admin:         admin,
		adminCtx:      ctx,
	}
}

func (g grpcLimits) source() *telescopev1.Resource {
	return &telescopev1.Resource{Kind: telescopev1.ResourceKind_RESOURCE_KIND_SOURCE, Name: g.sourceSlug}
}

func (g grpcLimits) userCtx(t *testing.T, role string) (store.User, context.Context) {
	t.Helper()
	u := testutil.CreateLocalUser(t, g.s, testutil.UniqueUsername(t), "p@ssword12")
	if role != "" {
		testutil.GrantSourceRoleToUserFixture(t, g.s, g.sourceID, u.ID, role)
	}
	return u, testutil.WithBearer(context.Background(), issueToken(t, g.s, u.ID, store.APITokenModeFull, nil))
}

func fieldsOf(err error) map[string]string {
	var e *client.Error
	if errors.As(err, &e) {
		return e.Fields
	}
	return nil
}

func TestGRPCLimits_Rights(t *testing.T) {
	g := newGRPCLimits(t)
	_, viewer := g.userCtx(t, rbac.RoleSourceViewer)
	_, stranger := g.userCtx(t, "")

	got, err := g.c.Guardrails.Get(viewer, &telescopev1.GetGuardrailsRequest{Resource: g.source()})
	require.NoError(t, err)
	assert.Equal(t, int32(15), got.GetMaxConcurrentPerUser())
	assert.Equal(t, time.Minute, got.GetTimeout().AsDuration())

	_, err = g.c.Guardrails.Update(viewer, &telescopev1.UpdateGuardrailsRequest{
		Guardrails: &telescopev1.Guardrails{Resource: g.source(), MaxConcurrent: proto.Int32(3)},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"max_concurrent"}},
	})
	assert.True(t, errors.Is(err, client.ErrPermissionDenied), "read is not edit: %v", err)

	_, err = g.c.Guardrails.Get(stranger, &telescopev1.GetGuardrailsRequest{Resource: g.source()})
	assert.True(t, errors.Is(err, client.ErrNotFound), "%v", err)

	_, err = g.c.Guardrails.ListUsage(viewer, &telescopev1.ListGuardrailUsageRequest{})
	assert.True(t, errors.Is(err, client.ErrPermissionDenied), "usage needs a global edit permission: %v", err)

	_, err = g.c.Guardrails.Get(g.adminCtx, &telescopev1.GetGuardrailsRequest{Resource: &telescopev1.Resource{Kind: telescopev1.ResourceKind_RESOURCE_KIND_GLOBAL}})
	assert.Contains(t, fieldsOf(err), "resource.kind")
}

func TestGRPCLimits_UpdateMasks(t *testing.T) {
	g := newGRPCLimits(t)
	ctx := g.adminCtx

	got, err := g.c.Guardrails.Update(ctx, &telescopev1.UpdateGuardrailsRequest{
		Guardrails: &telescopev1.Guardrails{Resource: g.source(), MaxConcurrent: proto.Int32(5)},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"max_concurrent"}},
	})
	require.NoError(t, err)
	assert.Equal(t, int32(5), got.GetMaxConcurrent())
	assert.Equal(t, int32(15), got.GetMaxConcurrentPerUser(), "a limit outside the mask is kept")
	assert.NotNil(t, got.GetUpdateTime())

	got, err = g.c.Guardrails.Update(ctx, &telescopev1.UpdateGuardrailsRequest{
		Guardrails: &telescopev1.Guardrails{Resource: g.source()},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"max_concurrent_per_user"}},
	})
	require.NoError(t, err)
	assert.Nil(t, got.MaxConcurrentPerUser, "in the mask and not set: removed")
	assert.Equal(t, int32(5), got.GetMaxConcurrent())

	got, err = g.c.Guardrails.Update(ctx, &telescopev1.UpdateGuardrailsRequest{
		Guardrails: &telescopev1.Guardrails{
			Resource: g.source(),
			Timeout:  durationpb.New(30 * time.Second),
			Rate:     &telescopev1.RateLimit{Requests: 100, Period: durationpb.New(time.Minute)},
		},
	})
	require.NoError(t, err)
	assert.Nil(t, got.MaxConcurrent, "an empty mask replaces every limit")
	assert.Equal(t, int32(100), got.GetRate().GetRequests())
	assert.Equal(t, 30*time.Second, got.GetTimeout().AsDuration())

	_, err = g.c.Guardrails.Update(ctx, &telescopev1.UpdateGuardrailsRequest{Guardrails: &telescopev1.Guardrails{Resource: g.source()}})
	assert.Equal(t, "This field is required.", fieldsOf(err)["guardrails.timeout"], "the timeout cannot be removed")

	_, err = g.c.Guardrails.Update(ctx, &telescopev1.UpdateGuardrailsRequest{
		Guardrails: &telescopev1.Guardrails{
			Resource:    g.source(),
			Timeout:     durationpb.New(time.Hour),
			RatePerUser: &telescopev1.RateLimit{Requests: 1, Period: durationpb.New(500 * time.Millisecond)},
		},
	})
	fields := fieldsOf(err)
	assert.Contains(t, fields, "guardrails.timeout")
	assert.Contains(t, fields, "guardrails.rate_per_user.period")

	_, err = g.c.Guardrails.Update(ctx, &telescopev1.UpdateGuardrailsRequest{
		Guardrails: &telescopev1.Guardrails{Resource: g.source()},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"rate.requests"}},
	})
	assert.Contains(t, fieldsOf(err), "update_mask")

	conn := &telescopev1.Resource{Kind: telescopev1.ResourceKind_RESOURCE_KIND_CONNECTION, Name: g.connSlug}
	got, err = g.c.Guardrails.Update(ctx, &telescopev1.UpdateGuardrailsRequest{
		Guardrails: &telescopev1.Guardrails{Resource: conn, MaxTimeRange: durationpb.New(24 * time.Hour)},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"max_time_range"}},
	})
	require.NoError(t, err)
	assert.Equal(t, 24*time.Hour, got.GetMaxTimeRange().AsDuration())
	assert.True(t, proto.Equal(conn, got.GetResource()))
}

func TestGRPCLimits_UsageAndQuota(t *testing.T) {
	g := newGRPCLimits(t)
	g.setLimits(t, nil, func(l *store.Guardrails) {
		l.MaxConcurrentPerUser = iptr(3)
		l.RatePerUserRequests, l.RatePerUserPeriodMS = iptr(60), i64ptr(60000)
	})
	lease, rej := g.acquire(t, g.admin.ID)
	require.Nil(t, rej)
	defer func() { _ = g.s.ReleaseQuery(context.Background(), lease.ID) }()

	quota, err := g.c.Guardrails.Quota(g.adminCtx, &telescopev1.GetQuotaRequest{Source: g.sourceSlug})
	require.NoError(t, err)
	assert.Equal(t, time.Minute, quota.GetTimeout().AsDuration())
	assert.True(t, proto.Equal(&telescopev1.Resource{Kind: telescopev1.ResourceKind_RESOURCE_KIND_CONNECTION, Name: g.connSlug}, quota.GetTimeoutResource()),
		"equal timeouts: the connection's is reported")
	require.Len(t, quota.GetCounters(), 3)
	assert.Equal(t, telescopev1.GuardrailCounter_GUARDRAIL_COUNTER_STREAMS_PER_USER, quota.GetCounters()[2].GetCounter())
	assert.Equal(t, int32(3), quota.GetCounters()[2].GetLimit())
	assert.Equal(t, int32(50), quota.GetMaxStreamTargets())
	assert.Equal(t, g.sourceSlug, quota.GetMaxStreamTargetsResource().GetName())
	assert.Nil(t, quota.MaxStreamBytesPerMinute)
	assert.Equal(t, telescopev1.GuardrailCounter_GUARDRAIL_COUNTER_CONCURRENT_PER_USER, quota.GetCounters()[0].GetCounter())
	assert.Equal(t, int32(1), quota.GetCounters()[0].GetUsed())
	assert.Equal(t, int32(3), quota.GetCounters()[0].GetLimit())
	assert.Equal(t, telescopev1.GuardrailCounter_GUARDRAIL_COUNTER_RATE_PER_USER, quota.GetCounters()[1].GetCounter())
	assert.Equal(t, time.Minute, quota.GetCounters()[1].GetPeriod().AsDuration())

	onSource := `resource.kind = "RESOURCE_KIND_SOURCE" and resource.name = "` + g.sourceSlug + `"`
	req := &telescopev1.ListGuardrailUsageRequest{Filter: onSource, PageSize: 1}
	first, err := g.c.Guardrails.ListUsage(g.adminCtx, req)
	require.NoError(t, err)
	assert.Equal(t, int32(2), first.GetTotalSize())
	require.Len(t, first.GetCounters(), 1)
	require.NotEmpty(t, first.GetNextPageToken())

	var all []*telescopev1.GuardrailUsage
	for u, err := range g.c.Guardrails.ListUsageAll(g.adminCtx, &telescopev1.ListGuardrailUsageRequest{Filter: onSource, PageSize: 1}) {
		require.NoError(t, err)
		all = append(all, u)
	}
	require.Len(t, all, 2)
	for _, u := range all {
		assert.Equal(t, telescopev1.SubjectKind_SUBJECT_KIND_USER, u.GetSubject().GetKind())
		assert.Equal(t, g.admin.Username, u.GetSubject().GetName())
		assert.Equal(t, int32(1), u.GetUsed())
	}

	other, err := g.c.Guardrails.ListUsage(g.adminCtx, &telescopev1.ListGuardrailUsageRequest{
		Filter: onSource + ` and subject.name = "nobody-at-all"`,
	})
	require.NoError(t, err)
	assert.Empty(t, other.GetCounters())

	_, err = g.c.Guardrails.ListUsage(g.adminCtx, &telescopev1.ListGuardrailUsageRequest{Filter: `subject.kind = "group"`})
	assert.Contains(t, fieldsOf(err), "filter")

	listUsage := func(filter string) ([]*telescopev1.GuardrailUsage, error) {
		res, err := g.c.Guardrails.ListUsage(g.adminCtx, &telescopev1.ListGuardrailUsageRequest{Filter: filter, PageSize: 200})
		return res.GetCounters(), err
	}
	sameUsage := func(a, b *telescopev1.GuardrailUsage) bool {
		return a.GetCounter() == b.GetCounter() && a.GetResource().GetName() == b.GetResource().GetName() && a.GetSubject().GetName() == b.GetSubject().GetName()
	}
	for _, u := range all {
		filteringtest.FindsByEveryField(t, guardrailsdomain.UsageFilter, u, listUsage, sameUsage, "used")
	}
	byUse, err := g.c.Guardrails.ListUsage(g.adminCtx, &telescopev1.ListGuardrailUsageRequest{Filter: onSource, OrderBy: "counter desc"})
	require.NoError(t, err)
	require.Len(t, byUse.GetCounters(), 2)
	assert.Equal(t, telescopev1.GuardrailCounter_GUARDRAIL_COUNTER_RATE_PER_USER, byUse.GetCounters()[0].GetCounter())
}

func TestGRPCLimits_ClientSeesTheRejection(t *testing.T) {
	g := newGRPCLimits(t)
	_, err := g.c.Guardrails.Update(g.adminCtx, &telescopev1.UpdateGuardrailsRequest{
		Guardrails: &telescopev1.Guardrails{
			Resource:    g.source(),
			RatePerUser: &telescopev1.RateLimit{Requests: 1, Period: durationpb.New(time.Hour)},
		},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"rate_per_user"}},
	})
	require.NoError(t, err)

	read := func() error {
		_, err := g.c.Query.Srv.QueryLogs(g.adminCtx, &telescopev1.QueryLogsRequest{
			Source: g.sourceSlug,
			Spec:   &telescopev1.QueryLogsRequest_Query{Query: &telescopev1.LogQuery{Columns: proto.String("n")}},
			Start:  "now-30m",
			End:    "now",
		})
		return err
	}
	require.NoError(t, read())
	err = read()
	require.True(t, errors.Is(err, client.ErrQuotaExceeded), "%v", err)
	assert.Equal(t, codes.ResourceExhausted, status.Code(err))
	var e *client.Error
	require.True(t, errors.As(err, &e))
	assert.Greater(t, e.RetryAfter, 59*time.Minute)
	require.Len(t, e.Quota, 1)
	assert.Equal(t, "source/"+g.sourceSlug, e.Quota[0].Subject)
}

func TestGRPCLimits_Overrides(t *testing.T) {
	g := newGRPCLimits(t)
	_, editor := g.userCtx(t, rbac.RoleSourceEditor)
	_, viewer := g.userCtx(t, rbac.RoleSourceViewer)
	subjectUser, subjectCtx := g.userCtx(t, rbac.RoleSourceUser)
	subject := &telescopev1.Subject{Kind: telescopev1.SubjectKind_SUBJECT_KIND_USER, Name: subjectUser.Username}

	_, err := g.c.Guardrails.CreateOverride(viewer, &telescopev1.CreateGuardrailOverrideRequest{
		GuardrailOverride: &telescopev1.GuardrailOverride{Resource: g.source(), Subject: subject},
	})
	assert.Equal(t, codes.PermissionDenied, status.Code(err))

	_, err = g.c.Guardrails.CreateOverride(editor, &telescopev1.CreateGuardrailOverrideRequest{
		GuardrailOverride: &telescopev1.GuardrailOverride{Resource: g.source(), Subject: subject, Timeout: durationpb.New(time.Hour)},
	})
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
	assert.NotEmpty(t, fieldsOf(err)["guardrail_override.timeout"])

	created, err := g.c.Guardrails.CreateOverride(editor, &telescopev1.CreateGuardrailOverrideRequest{
		GuardrailOverride: &telescopev1.GuardrailOverride{
			Resource:             g.source(),
			Subject:              subject,
			MaxConcurrentPerUser: proto.Int32(0),
			RatePerUser:          &telescopev1.RateLimit{Requests: 0},
			BypassShared:         true,
		},
	})
	require.NoError(t, err)
	assert.Equal(t, int32(0), created.GetMaxConcurrentPerUser())
	assert.Equal(t, int32(0), created.GetRatePerUser().GetRequests())
	assert.Nil(t, created.GetTimeout(), "not set is as on the source")
	assert.NotNil(t, created.GetCreateTime())

	_, err = g.c.Guardrails.CreateOverride(editor, &telescopev1.CreateGuardrailOverrideRequest{
		GuardrailOverride: &telescopev1.GuardrailOverride{Resource: g.source(), Subject: subject},
	})
	assert.NotEmpty(t, fieldsOf(err)["guardrail_override.subject"], "one override per subject and resource")

	_, err = g.c.Guardrails.ListOverrides(viewer, &telescopev1.ListGuardrailOverridesRequest{Resource: g.source()})
	assert.Equal(t, codes.PermissionDenied, status.Code(err))
	listOverrides := func(filter string) ([]*telescopev1.GuardrailOverride, error) {
		res, err := g.c.Guardrails.ListOverrides(editor, &telescopev1.ListGuardrailOverridesRequest{Resource: g.source(), Filter: filter})
		return res.GetGuardrailOverrides(), err
	}
	sameOverride := func(a, b *telescopev1.GuardrailOverride) bool {
		return a.GetSubject().GetName() == b.GetSubject().GetName()
	}
	filteringtest.FindsByEveryField(t, guardrailsdomain.OverrideFilter, created, listOverrides, sameOverride)
	bypass, err := listOverrides(`bypass_shared = true and rate_per_user.requests = 0`)
	require.NoError(t, err)
	assert.Len(t, bypass, 1)
	var listed []*telescopev1.GuardrailOverride
	for o, err := range g.c.Guardrails.ListOverridesAll(editor, &telescopev1.ListGuardrailOverridesRequest{Subject: subject}) {
		require.NoError(t, err)
		listed = append(listed, o)
	}
	require.Len(t, listed, 1)
	_, err = g.c.Guardrails.ListOverrides(editor, &telescopev1.ListGuardrailOverridesRequest{Resource: g.source(), Subject: subject})
	assert.Equal(t, codes.InvalidArgument, status.Code(err))

	quota, err := g.c.Guardrails.Quota(subjectCtx, &telescopev1.GetQuotaRequest{Source: g.sourceSlug})
	require.NoError(t, err)
	require.Len(t, quota.GetPersonalResources(), 1)

	updated, err := g.c.Guardrails.UpdateOverride(editor, &telescopev1.UpdateGuardrailOverrideRequest{
		GuardrailOverride: &telescopev1.GuardrailOverride{Resource: g.source(), Subject: subject, Timeout: durationpb.New(2 * time.Minute)},
		UpdateMask:        &fieldmaskpb.FieldMask{Paths: []string{"timeout"}},
	})
	require.NoError(t, err)
	assert.Equal(t, 2*time.Minute, updated.GetTimeout().AsDuration())
	assert.True(t, updated.GetBypassShared(), "outside the mask stays")

	got, err := g.c.Guardrails.GetOverride(g.adminCtx, &telescopev1.GetGuardrailOverrideRequest{Resource: g.source(), Subject: subject})
	require.NoError(t, err)
	assert.Equal(t, telescopev1.SubjectKind_SUBJECT_KIND_USER, got.GetSubject().GetKind())

	require.NoError(t, g.c.Guardrails.DeleteOverride(editor, &telescopev1.DeleteGuardrailOverrideRequest{Resource: g.source(), Subject: subject}))
	_, err = g.c.Guardrails.GetOverride(editor, &telescopev1.GetGuardrailOverrideRequest{Resource: g.source(), Subject: subject})
	assert.Equal(t, codes.NotFound, status.Code(err))
}

func TestGRPCLimits_AnOverrideSubjectKeepsItsKind(t *testing.T) {
	g := newGRPCLimits(t)
	robot := grpcServiceAccount(t, g.s, g.admin.ID)
	asUser := &telescopev1.Subject{Kind: telescopev1.SubjectKind_SUBJECT_KIND_USER, Name: robot.Username}
	asRobot := &telescopev1.Subject{Kind: telescopev1.SubjectKind_SUBJECT_KIND_SERVICE_ACCOUNT, Name: robot.Username}

	_, err := g.c.Guardrails.CreateOverride(g.adminCtx, &telescopev1.CreateGuardrailOverrideRequest{
		GuardrailOverride: &telescopev1.GuardrailOverride{Resource: g.source(), Subject: asUser, BypassShared: true},
	})
	assert.Contains(t, fieldsOf(err), "guardrail_override.subject", "a user of that name does not exist, whatever else does")

	created, err := g.c.Guardrails.CreateOverride(g.adminCtx, &telescopev1.CreateGuardrailOverrideRequest{
		GuardrailOverride: &telescopev1.GuardrailOverride{Resource: g.source(), Subject: asRobot, BypassShared: true},
	})
	require.NoError(t, err)
	assert.Equal(t, telescopev1.SubjectKind_SUBJECT_KIND_SERVICE_ACCOUNT, created.GetSubject().GetKind())

	_, err = g.c.Guardrails.GetOverride(g.adminCtx, &telescopev1.GetGuardrailOverrideRequest{Resource: g.source(), Subject: asUser})
	assert.Equal(t, codes.NotFound, status.Code(err))
	_, err = g.c.Guardrails.UpdateOverride(g.adminCtx, &telescopev1.UpdateGuardrailOverrideRequest{
		GuardrailOverride: &telescopev1.GuardrailOverride{Resource: g.source(), Subject: asUser, BypassShared: false},
		UpdateMask:        &fieldmaskpb.FieldMask{Paths: []string{"bypass_shared"}},
	})
	assert.Equal(t, codes.NotFound, status.Code(err))
	err = g.c.Guardrails.DeleteOverride(g.adminCtx, &telescopev1.DeleteGuardrailOverrideRequest{Resource: g.source(), Subject: asUser})
	assert.Equal(t, codes.NotFound, status.Code(err))
	wrong, err := g.c.Guardrails.ListOverrides(g.adminCtx, &telescopev1.ListGuardrailOverridesRequest{Subject: asUser})
	require.NoError(t, err)
	assert.Empty(t, wrong.GetGuardrailOverrides())

	kept, err := g.c.Guardrails.GetOverride(g.adminCtx, &telescopev1.GetGuardrailOverrideRequest{Resource: g.source(), Subject: asRobot})
	require.NoError(t, err)
	assert.True(t, kept.GetBypassShared(), "nothing done under the wrong kind reached the account's override")
}

func TestGRPCLimits_StreamFields(t *testing.T) {
	g := newGRPCLimits(t)
	ctx := g.adminCtx

	got, err := g.c.Guardrails.Get(ctx, &telescopev1.GetGuardrailsRequest{Resource: g.source()})
	require.NoError(t, err)
	assert.Equal(t, int32(3), got.GetMaxStreamsPerUser())
	assert.Equal(t, int32(50), got.GetMaxStreamTargets())
	assert.Nil(t, got.MaxStreams)
	assert.Nil(t, got.MaxStreamBytesPerMinute)

	got, err = g.c.Guardrails.Update(ctx, &telescopev1.UpdateGuardrailsRequest{
		Guardrails: &telescopev1.Guardrails{Resource: g.source(), MaxStreams: proto.Int32(20), MaxStreamBytesPerMinute: proto.Int32(1 << 20)},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"max_streams", "max_stream_bytes_per_minute", "max_stream_targets"}},
	})
	require.NoError(t, err)
	assert.Equal(t, int32(20), got.GetMaxStreams())
	assert.Equal(t, int32(1<<20), got.GetMaxStreamBytesPerMinute())
	assert.Nil(t, got.MaxStreamTargets, "in the mask and not set: removed")
	assert.Equal(t, int32(3), got.GetMaxStreamsPerUser(), "outside the mask: kept")

	_, err = g.c.Guardrails.Update(ctx, &telescopev1.UpdateGuardrailsRequest{
		Guardrails: &telescopev1.Guardrails{Resource: g.source(), MaxStreamBytesPerMinute: proto.Int32(10), MaxStreamsPerUser: proto.Int32(0)},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"max_stream_bytes_per_minute", "max_streams_per_user"}},
	})
	fields := fieldsOf(err)
	assert.Contains(t, fields, "guardrails.max_stream_bytes_per_minute")
	assert.Contains(t, fields, "guardrails.max_streams_per_user")

	subjectUser, _ := g.userCtx(t, rbac.RoleSourceUser)
	created, err := g.c.Guardrails.CreateOverride(ctx, &telescopev1.CreateGuardrailOverrideRequest{
		GuardrailOverride: &telescopev1.GuardrailOverride{
			Resource:                g.source(),
			Subject:                 &telescopev1.Subject{Kind: telescopev1.SubjectKind_SUBJECT_KIND_USER, Name: subjectUser.Username},
			MaxStreamsPerUser:       proto.Int32(0),
			MaxStreamBytesPerMinute: proto.Int32(2048),
			MaxStreamTargets:        proto.Int32(7),
		},
	})
	require.NoError(t, err)
	assert.Equal(t, int32(0), created.GetMaxStreamsPerUser())
	assert.NotNil(t, created.MaxStreamsPerUser)
	assert.Equal(t, int32(2048), created.GetMaxStreamBytesPerMinute())
	assert.Equal(t, int32(7), created.GetMaxStreamTargets())

	list, err := g.c.Guardrails.List(ctx, &telescopev1.ListGuardrailsRequest{
		Filter: `resource.name = "` + g.sourceSlug + `" and max_streams = 20`,
	})
	require.NoError(t, err)
	require.Len(t, list.GetGuardrails(), 1)
}
