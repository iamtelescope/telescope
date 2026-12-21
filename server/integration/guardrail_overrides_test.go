package integration

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/iamtelescope/telescope/internal/domain/guardrails"
	"github.com/iamtelescope/telescope/internal/domain/listing"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

func (f limitsFixture) user(t *testing.T) int64 {
	t.Helper()
	return testutil.CreateLocalUser(t, f.s, testutil.UniqueUsername(t), "pw-override-123").ID
}

func (f limitsFixture) override(t *testing.T, onConnection bool, subjectID int64, set func(*store.GuardrailOverride)) {
	t.Helper()
	in := store.GuardrailOverride{SubjectID: subjectID}
	if onConnection {
		in.ConnectionID = &f.connID
	} else {
		in.SourceID = &f.sourceID
	}
	set(&in)
	if _, err := f.s.CreateGuardrailOverride(context.Background(), in); err != nil {
		t.Fatalf("create override: %v", err)
	}
}

func (f limitsFixture) acquireWindow(t *testing.T, subjectID int64, window time.Duration) (store.QueryLease, *store.GuardrailRejection) {
	t.Helper()
	lease, rej, err := f.s.AcquireQuery(context.Background(), store.AcquireQueryParams{
		ConnectionID: f.connID,
		SourceID:     f.sourceID,
		SubjectID:    subjectID,
		Operation:    "logs",
		Window:       window,
	})
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	return lease, rej
}

func (f limitsFixture) acquireN(t *testing.T, subjectID int64, n int) {
	t.Helper()
	for i := range n {
		if _, rej := f.acquire(t, subjectID); rej != nil {
			t.Fatalf("query %d of %d rejected: %+v", i+1, n, rej)
		}
	}
}

func (f limitsFixture) rejectedBy(t *testing.T, subjectID int64, level store.GuardrailLevel, counter store.GuardrailCounter, limit int) {
	t.Helper()
	_, rej := f.acquire(t, subjectID)
	if rej == nil {
		t.Fatalf("want a rejection by %s %s", level, counter)
	}
	if rej.Level != level || rej.Counter != counter || rej.Limit != limit {
		t.Fatalf("rejected by %+v, want %s %s %d", rej, level, counter, limit)
	}
}

func TestOverride_ReplacesThePerUserConcurrencyOfItsEntity(t *testing.T) {
	f := newLimitsFixture(t)
	f.setLimits(t, nil, func(l *store.Guardrails) { l.MaxConcurrentPerUser = iptr(2) })
	more, none, plain := f.user(t), f.user(t), f.user(t)
	f.override(t, false, more, func(o *store.GuardrailOverride) { o.MaxConcurrentPerUser = iptr(4) })
	f.override(t, false, none, func(o *store.GuardrailOverride) { o.MaxConcurrentPerUser = iptr(0) })

	f.acquireN(t, more, 4)
	f.rejectedBy(t, more, store.GuardrailLevelSource, store.GuardrailCounterConcurrentPerUser, 4)
	f.acquireN(t, none, 20)
	f.acquireN(t, plain, 2)
	f.rejectedBy(t, plain, store.GuardrailLevelSource, store.GuardrailCounterConcurrentPerUser, 2)
}

func TestOverride_OnTheSourceLeavesTheConnectionLimitsAlone(t *testing.T) {
	f := newLimitsFixture(t)
	f.setLimits(t, func(l *store.Guardrails) { l.MaxConcurrentPerUser = iptr(2) }, nil)
	u := f.user(t)
	f.override(t, false, u, func(o *store.GuardrailOverride) { o.MaxConcurrentPerUser = iptr(0) })

	f.acquireN(t, u, 2)
	f.rejectedBy(t, u, store.GuardrailLevelConnection, store.GuardrailCounterConcurrentPerUser, 2)

	f.override(t, true, u, func(o *store.GuardrailOverride) { o.MaxConcurrentPerUser = iptr(3) })
	f.acquireN(t, u, 1)
	f.rejectedBy(t, u, store.GuardrailLevelConnection, store.GuardrailCounterConcurrentPerUser, 3)
}

func TestOverride_UnsetFieldsFollowTheEntity(t *testing.T) {
	f := newLimitsFixture(t)
	f.setLimits(t, nil, func(l *store.Guardrails) {
		l.MaxConcurrentPerUser = nil
		l.RatePerUserRequests, l.RatePerUserPeriodMS = iptr(2), i64ptr(3600000)
	})
	timeoutOnly, moreRate := f.user(t), f.user(t)
	f.override(t, false, timeoutOnly, func(o *store.GuardrailOverride) { o.TimeoutMS = i64ptr(30000) })
	f.override(t, false, moreRate, func(o *store.GuardrailOverride) {
		o.RatePerUserRequests, o.RatePerUserPeriodMS = iptr(3), i64ptr(3600000)
	})

	f.acquireN(t, timeoutOnly, 2)
	f.rejectedBy(t, timeoutOnly, store.GuardrailLevelSource, store.GuardrailCounterRatePerUser, 2)
	f.acquireN(t, moreRate, 3)
	f.rejectedBy(t, moreRate, store.GuardrailLevelSource, store.GuardrailCounterRatePerUser, 3)

	f.setLimits(t, nil, func(l *store.Guardrails) { l.RatePerUserRequests, l.RatePerUserPeriodMS = iptr(5), i64ptr(3600000) })
	fresh := f.user(t)
	f.override(t, false, fresh, func(o *store.GuardrailOverride) { o.TimeoutMS = i64ptr(30000) })
	f.acquireN(t, fresh, 5)
	f.rejectedBy(t, fresh, store.GuardrailLevelSource, store.GuardrailCounterRatePerUser, 5)
}

func TestOverride_TimeoutAndTimeRange(t *testing.T) {
	f := newLimitsFixture(t)
	f.setLimits(t, func(l *store.Guardrails) { l.TimeoutMS = 300000 }, func(l *store.Guardrails) {
		l.TimeoutMS = 60000
		l.MaxTimeRangeMS = i64ptr(3600000)
	})
	u, plain := f.user(t), f.user(t)
	f.override(t, false, u, func(o *store.GuardrailOverride) {
		o.TimeoutMS = i64ptr(120000)
		o.MaxTimeRangeMS = i64ptr(0)
	})

	lease, rej := f.acquireWindow(t, u, 48*time.Hour)
	if rej != nil {
		t.Fatalf("no time range limit for the override: %+v", rej)
	}
	if lease.Timeout != 2*time.Minute || lease.TimeoutLevel != store.GuardrailLevelSource {
		t.Fatalf("timeout %s from %s, want 2m from source", lease.Timeout, lease.TimeoutLevel)
	}

	lease, rej = f.acquireWindow(t, plain, 30*time.Minute)
	if rej != nil || lease.Timeout != time.Minute {
		t.Fatalf("plain user: %+v %s", rej, lease.Timeout)
	}
	if _, rej := f.acquireWindow(t, plain, 2*time.Hour); rej == nil || rej.Counter != store.GuardrailCounterMaxTimeRange {
		t.Fatalf("plain user over the range: %+v", rej)
	}
}

func TestOverride_BypassCountsButDoesNotRefuseOnItsEntityOnly(t *testing.T) {
	f := newLimitsFixture(t)
	f.setLimits(t, func(l *store.Guardrails) { l.MaxConcurrent = iptr(4) }, func(l *store.Guardrails) {
		l.MaxConcurrent, l.MaxConcurrentPerUser = iptr(2), nil
	})
	admin, other := f.user(t), f.user(t)
	f.override(t, false, admin, func(o *store.GuardrailOverride) { o.BypassShared = true })

	f.acquireN(t, other, 2)
	f.acquireN(t, admin, 1)
	f.rejectedBy(t, other, store.GuardrailLevelSource, store.GuardrailCounterConcurrent, 2)
	if n := f.count(t, `SELECT count(*) FROM guardrail_leases WHERE source_id = $1`, f.sourceID); n != 3 {
		t.Fatalf("the bypassing query must be counted: %d leases", n)
	}
	f.acquireN(t, admin, 1)
	f.rejectedBy(t, admin, store.GuardrailLevelConnection, store.GuardrailCounterConcurrent, 4)
}

func TestOverride_BypassOnRateCountsUpToAFullBucket(t *testing.T) {
	f := newLimitsFixture(t)
	f.setLimits(t, nil, func(l *store.Guardrails) {
		l.MaxConcurrentPerUser = nil
		l.RateRequests, l.RatePeriodMS = iptr(2), i64ptr(3600000)
	})
	admin, other := f.user(t), f.user(t)
	f.override(t, false, admin, func(o *store.GuardrailOverride) { o.BypassShared = true })

	f.acquireN(t, admin, 10)
	f.rejectedBy(t, other, store.GuardrailLevelSource, store.GuardrailCounterRate, 2)
	ahead := f.count(t, `SELECT ceil(extract(epoch FROM tat - now()))::int FROM guardrail_rate_state
		WHERE source_id = $1 AND subject_id = 0`, f.sourceID)
	if ahead > 3600 {
		t.Fatalf("the shared bucket is pushed %d s ahead, more than one period", ahead)
	}
}

func TestOverride_CRUDAndListing(t *testing.T) {
	f := newLimitsFixture(t)
	ctx := context.Background()
	u := f.user(t)
	f.override(t, false, u, func(o *store.GuardrailOverride) { o.MaxConcurrentPerUser = iptr(5) })

	dup := store.GuardrailOverride{SourceID: &f.sourceID, SubjectID: u}
	if _, err := f.s.CreateGuardrailOverride(ctx, dup); !errors.Is(err, store.ErrGuardrailOverrideExists) {
		t.Fatalf("duplicate: %v", err)
	}

	owner := store.GuardrailsOwner{SourceID: f.sourceID}
	got, err := f.s.GetGuardrailOverride(ctx, owner, u)
	if err != nil || got.Level != store.GuardrailLevelSource || got.Slug != f.sourceSlug || got.SubjectKind != "user" {
		t.Fatalf("get: %+v, %v", got, err)
	}

	upd := got.GuardrailOverride
	upd.MaxConcurrentPerUser, upd.BypassShared = nil, true
	got, err = f.s.UpdateGuardrailOverride(ctx, upd)
	if err != nil || got.MaxConcurrentPerUser != nil || !got.BypassShared {
		t.Fatalf("update: %+v, %v", got, err)
	}

	f.override(t, true, u, func(o *store.GuardrailOverride) { o.TimeoutMS = i64ptr(90000) })
	all, total, err := f.s.ListGuardrailOverridesPage(ctx, store.GuardrailOverrideListParams{
		SubjectID:            u,
		ConnectionVisibility: store.Visibility{All: true},
		SourceVisibility:     store.Visibility{All: true},
		Window:               store.Window{Limit: 10},
	})
	if err != nil || total != 2 || all[0].Level != store.GuardrailLevelConnection {
		t.Fatalf("by subject: %d %+v %v", total, all, err)
	}
	onlySources, total, err := f.s.ListGuardrailOverridesPage(ctx, store.GuardrailOverrideListParams{
		SubjectID:            u,
		ConnectionVisibility: store.Visibility{},
		SourceVisibility:     store.Visibility{All: true},
		Window:               store.Window{Limit: 10},
	})
	if err != nil || total != 1 || onlySources[0].Level != store.GuardrailLevelSource {
		t.Fatalf("visibility hides the connection: %d %+v %v", total, onlySources, err)
	}
	_, total, err = f.s.ListGuardrailOverridesPage(ctx, store.GuardrailOverrideListParams{
		Owner:                owner,
		ConnectionVisibility: store.Visibility{All: true},
		SourceVisibility:     store.Visibility{All: true},
		Window:               store.Window{Limit: 10},
	})
	if err != nil || total != 1 {
		t.Fatalf("by entity: %d %v", total, err)
	}

	if err := f.s.DeleteGuardrailOverride(ctx, owner, u); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if err := f.s.DeleteGuardrailOverride(ctx, owner, u); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("delete twice: %v", err)
	}
	if _, err := f.s.UpdateGuardrailOverride(ctx, upd); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("update a deleted one: %v", err)
	}

	if err := f.s.DeleteSourceBySlug(ctx, f.sourceSlug); err != nil {
		t.Fatalf("delete source: %v", err)
	}
	if err := f.s.DeleteConnection(ctx, f.connID); err != nil {
		t.Fatalf("delete connection: %v", err)
	}
	if n := f.count(t, `SELECT count(*) FROM guardrail_overrides WHERE subject_id = $1`, u); n != 0 {
		t.Fatalf("overrides left behind: %d", n)
	}
}

func TestOverride_UsageAndQuotaShowTheSubjectsValue(t *testing.T) {
	f := newLimitsFixture(t)
	ctx := context.Background()
	f.setLimits(t, nil, func(l *store.Guardrails) { l.MaxConcurrentPerUser = iptr(2) })
	u := f.user(t)
	f.override(t, false, u, func(o *store.GuardrailOverride) { o.MaxConcurrentPerUser = iptr(7) })
	f.acquireN(t, u, 1)

	rows, _, err := f.s.ListGuardrailUsagePage(ctx, store.GuardrailUsageListParams{
		Level: store.GuardrailLevelSource, Slug: f.sourceSlug, Window: store.Window{Limit: 10},
	})
	if err != nil || len(rows) != 1 || rows[0].Limit != 7 || !rows[0].HasOverride {
		t.Fatalf("usage: %+v %v", rows, err)
	}

	quota, err := f.s.GuardrailQuota(ctx, f.connID, f.sourceID, u)
	if err != nil || quota.Source.MaxConcurrentPerUser == nil || *quota.Source.MaxConcurrentPerUser != 7 || !quota.Source.HasOverride {
		t.Fatalf("quota: %+v %v", quota.Source, err)
	}
	if quota.Connection.HasOverride {
		t.Fatal("no override on the connection")
	}
}

func TestLimitsService_Overrides(t *testing.T) {
	f := newLimitsFixture(t)
	ctx := context.Background()
	svc := guardrails.NewService(f.s, testutil.AuditRecorder())

	admin := testutil.CreateAdminUser(t, f.s, testutil.UniqueUsername(t), "pw-admin-123")
	editor := testutil.CreateLocalUser(t, f.s, testutil.UniqueUsername(t), "pw-editor-123")
	testutil.GrantSourceRoleToUserFixture(t, f.s, f.sourceID, editor.ID, rbac.RoleSourceEditor)
	testutil.GrantConnectionRoleToUserFixture(t, f.s, f.connID, editor.ID, rbac.RoleConnectionViewer)
	viewer := testutil.CreateLocalUser(t, f.s, testutil.UniqueUsername(t), "pw-viewer-123")
	testutil.GrantSourceRoleToUserFixture(t, f.s, f.sourceID, viewer.ID, rbac.RoleSourceViewer)
	stranger := testutil.CreateLocalUser(t, f.s, testutil.UniqueUsername(t), "pw-stranger-123")
	subject := testutil.CreateLocalUser(t, f.s, testutil.UniqueUsername(t), "pw-subject-123")
	testutil.GrantSourceRoleToUserFixture(t, f.s, f.sourceID, subject.ID, rbac.RoleSourceUser)

	asAdmin := model.Principal{ID: admin.ID, Username: admin.Username}
	asEditor := model.Principal{ID: editor.ID, Username: editor.Username}
	asViewer := model.Principal{ID: viewer.ID, Username: viewer.Username}
	asStranger := model.Principal{ID: stranger.ID, Username: stranger.Username}
	asSubject := model.Principal{ID: subject.ID, Username: subject.Username}
	src := guardrails.Resource{Kind: guardrails.ResourceSource, Name: f.sourceSlug}
	conn := guardrails.Resource{Kind: guardrails.ResourceConnection, Name: f.connSlug}
	byEntity := func(r guardrails.Resource) guardrails.OverridesQuery {
		return guardrails.OverridesQuery{Resource: &r, Page: listing.Page{Limit: 10}}
	}
	who := guardrails.Subject{Kind: store.UserKindUser, Name: subject.Username}
	bySubject := guardrails.OverridesQuery{Subject: who, Page: listing.Page{Limit: 10}}

	_, fe, err := svc.CreateOverride(ctx, asViewer, src, who, guardrails.OverrideLimits{})
	if !errors.Is(err, guardrails.ErrInsufficientPermissions) {
		t.Fatalf("read is not edit: %v %v", fe, err)
	}
	if _, _, err := svc.CreateOverride(ctx, asStranger, src, who, guardrails.OverrideLimits{}); !errors.Is(err, guardrails.ErrNotFound) {
		t.Fatalf("a source the caller cannot read is not found: %v", err)
	}
	if _, fe, _ := svc.CreateOverride(ctx, asEditor, src, guardrails.Subject{Kind: store.UserKindUser, Name: "nobody-such"}, guardrails.OverrideLimits{}); fe[guardrails.FieldSubject] == "" {
		t.Fatalf("unknown subject: %v", fe)
	}
	zero := time.Duration(0)
	if _, fe, _ := svc.CreateOverride(ctx, asEditor, src, who, guardrails.OverrideLimits{Timeout: &zero}); fe[guardrails.FieldTimeout] == "" {
		t.Fatalf("a timeout has no 'no limit': %v", fe)
	}

	seven := 7
	created, fe, err := svc.CreateOverride(ctx, asEditor, src, who, guardrails.OverrideLimits{MaxConcurrentPerUser: &seven, BypassShared: true})
	if err != nil || fe != nil || created.Subject != subject.Username || *created.Limits.MaxConcurrentPerUser != 7 {
		t.Fatalf("create: %+v %v %v", created, fe, err)
	}
	if _, fe, _ := svc.CreateOverride(ctx, asEditor, src, who, guardrails.OverrideLimits{}); fe[guardrails.FieldSubject] == "" {
		t.Fatalf("a second override for the same subject: %v", fe)
	}
	if _, _, err := svc.CreateOverride(ctx, asAdmin, conn, who, guardrails.OverrideLimits{}); err != nil {
		t.Fatalf("admin on the connection: %v", err)
	}

	if _, err := svc.ListOverrides(ctx, asViewer, byEntity(src)); !errors.Is(err, guardrails.ErrInsufficientPermissions) {
		t.Fatalf("a viewer does not see the overrides: %v", err)
	}
	if _, err := svc.ListOverrides(ctx, asSubject, byEntity(src)); err == nil {
		t.Fatal("the subject itself does not list them either")
	}
	if res, err := svc.ListOverrides(ctx, asEditor, byEntity(src)); err != nil || res.Total != 1 {
		t.Fatalf("editor lists the source's overrides: %+v %v", res, err)
	}
	if _, err := svc.ListOverrides(ctx, asEditor, byEntity(conn)); !errors.Is(err, guardrails.ErrInsufficientPermissions) {
		t.Fatalf("connection viewer does not: %v", err)
	}
	if res, err := svc.ListOverrides(ctx, asEditor, bySubject); err != nil || res.Total != 1 || res.Items[0].Resource != src {
		t.Fatalf("on the subject page the editor sees only what they edit: %+v %v", res, err)
	}
	if res, err := svc.ListOverrides(ctx, asAdmin, bySubject); err != nil || res.Total != 2 {
		t.Fatalf("view_guardrail_usage sees them all: %+v %v", res, err)
	}
	if res, err := svc.ListOverrides(ctx, asViewer, bySubject); err != nil || res.Total != 0 {
		t.Fatalf("a viewer sees none: %+v %v", res, err)
	}
	if res, err := svc.ListOverrides(ctx, asViewer, guardrails.OverridesQuery{Subject: guardrails.Subject{Kind: store.UserKindUser, Name: "nobody-such"}, Page: listing.Page{Limit: 10}}); err != nil || res.Total != 0 {
		t.Fatalf("an unknown subject is an empty list: %+v %v", res, err)
	}

	updated, fe, err := svc.UpdateOverride(ctx, asEditor, src, who, guardrails.OverrideLimits{}, []string{guardrails.FieldMaxConcurrentPerUser})
	if err != nil || fe != nil || updated.Limits.MaxConcurrentPerUser != nil || !updated.Limits.BypassShared {
		t.Fatalf("the mask keeps the flag: %+v %v %v", updated, fe, err)
	}

	f.setLimits(t, nil, func(l *store.Guardrails) { l.MaxConcurrent = iptr(5) })
	quota, err := svc.Quota(ctx, asSubject, f.sourceSlug)
	if err != nil {
		t.Fatalf("quota: %v", err)
	}
	if len(quota.Personal) != 2 {
		t.Fatalf("personal levels: %+v", quota.Personal)
	}
	for _, c := range quota.Counters {
		if c.Resource == src && c.Counter == guardrails.CounterConcurrent {
			t.Fatalf("a bypassed limit on everyone is not the subject's quota: %+v", c)
		}
	}

	if err := svc.DeleteOverride(ctx, asViewer, src, who, ""); !errors.Is(err, guardrails.ErrInsufficientPermissions) {
		t.Fatalf("viewer delete: %v", err)
	}
	if err := svc.DeleteOverride(ctx, asEditor, src, who, ""); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := svc.GetOverride(ctx, asEditor, src, who); !errors.Is(err, guardrails.ErrNotFound) {
		t.Fatalf("deleted: %v", err)
	}
}

func TestOverride_GivesAFreshRateAllowance(t *testing.T) {
	f := newLimitsFixture(t)
	f.setLimits(t, nil, func(l *store.Guardrails) {
		l.MaxConcurrentPerUser = nil
		l.RatePerUserRequests, l.RatePerUserPeriodMS = iptr(2), i64ptr(3600000)
	})
	u, other := f.user(t), f.user(t)
	f.acquireN(t, u, 2)
	f.acquireN(t, other, 2)
	f.rejectedBy(t, u, store.GuardrailLevelSource, store.GuardrailCounterRatePerUser, 2)

	f.override(t, false, u, func(o *store.GuardrailOverride) {
		o.RatePerUserRequests, o.RatePerUserPeriodMS = iptr(4), i64ptr(3600000)
	})
	f.acquireN(t, u, 4)
	f.rejectedBy(t, u, store.GuardrailLevelSource, store.GuardrailCounterRatePerUser, 4)
	f.rejectedBy(t, other, store.GuardrailLevelSource, store.GuardrailCounterRatePerUser, 2)

	if err := f.s.DeleteGuardrailOverride(context.Background(), store.GuardrailsOwner{SourceID: f.sourceID}, u); err != nil {
		t.Fatalf("delete: %v", err)
	}
	f.acquireN(t, u, 2)
	f.rejectedBy(t, u, store.GuardrailLevelSource, store.GuardrailCounterRatePerUser, 2)
}
