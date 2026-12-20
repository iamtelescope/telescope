package integration

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iamtelescope/telescope/internal/domain/guardrails"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
	pgstore "github.com/iamtelescope/telescope/internal/store/postgres"
	"github.com/iamtelescope/telescope/internal/testutil"
)

type limitsFixture struct {
	s          store.Store
	connID     int64
	connSlug   string
	sourceID   int64
	sourceSlug string
}

func newLimitsFixture(t *testing.T) limitsFixture {
	t.Helper()
	s := requireStore(t)
	connSlug := testutil.UniqueSlug(t, "ql")
	connID := testutil.CreateConnection(t, s, "clickhouse", connSlug, `{}`)
	sourceSlug := testutil.UniqueSlug(t, "qls")
	sourceID := testutil.CreateSource(t, s, "clickhouse", sourceSlug, &connID)
	return limitsFixture{s: s, connID: connID, connSlug: connSlug, sourceID: sourceID, sourceSlug: sourceSlug}
}

func (f limitsFixture) setLimits(t *testing.T, conn, src func(*store.Guardrails)) {
	t.Helper()
	ctx := context.Background()
	if conn != nil {
		row, err := f.s.GetGuardrails(ctx, store.GuardrailsOwner{ConnectionID: f.connID})
		if err != nil {
			t.Fatalf("get connection limits: %v", err)
		}
		conn(&row)
		if _, err := f.s.UpdateGuardrails(ctx, row); err != nil {
			t.Fatalf("update connection limits: %v", err)
		}
	}
	if src != nil {
		row, err := f.s.GetGuardrails(ctx, store.GuardrailsOwner{SourceID: f.sourceID})
		if err != nil {
			t.Fatalf("get source limits: %v", err)
		}
		src(&row)
		if _, err := f.s.UpdateGuardrails(ctx, row); err != nil {
			t.Fatalf("update source limits: %v", err)
		}
	}
}

func (f limitsFixture) acquire(t *testing.T, subjectID int64) (store.QueryLease, *store.GuardrailRejection) {
	t.Helper()
	lease, rej, err := f.s.AcquireQuery(context.Background(), store.AcquireQueryParams{
		ConnectionID: f.connID,
		SourceID:     f.sourceID,
		SubjectID:    subjectID,
		Operation:    "logs",
	})
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	return lease, rej
}

func (f limitsFixture) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := f.s.(*pgstore.Store).Pool().Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("exec %q: %v", sql, err)
	}
}

func (f limitsFixture) count(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := f.s.(*pgstore.Store).Pool().QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatalf("count %q: %v", sql, err)
	}
	return n
}

func iptr(v int) *int       { return &v }
func i64ptr(v int64) *int64 { return &v }

func TestGuardrails_RowsAreCreatedWithDefaults(t *testing.T) {
	f := newLimitsFixture(t)
	ctx := context.Background()

	conn, err := f.s.GetGuardrails(ctx, store.GuardrailsOwner{ConnectionID: f.connID})
	if err != nil {
		t.Fatalf("connection limits: %v", err)
	}
	if conn.TimeoutMS != 60000 || conn.MaxConcurrent != nil || conn.MaxConcurrentPerUser != nil || conn.RateRequests != nil {
		t.Fatalf("connection defaults: %+v", conn)
	}

	src, err := f.s.GetGuardrails(ctx, store.GuardrailsOwner{SourceID: f.sourceID})
	if err != nil {
		t.Fatalf("source limits: %v", err)
	}
	if src.TimeoutMS != 60000 || src.MaxConcurrentPerUser == nil || *src.MaxConcurrentPerUser != 15 || src.MaxConcurrent != nil {
		t.Fatalf("source defaults: %+v", src)
	}
}

func TestGuardrails_DeletingTheSourceDropsItsLimitsAndCounters(t *testing.T) {
	f := newLimitsFixture(t)
	ctx := context.Background()
	f.setLimits(t, nil, func(l *store.Guardrails) { l.RateRequests, l.RatePeriodMS = iptr(10), i64ptr(60000) })
	if _, rej := f.acquire(t, 1); rej != nil {
		t.Fatalf("unexpected rejection: %+v", rej)
	}

	if err := f.s.DeleteSourceBySlug(ctx, f.sourceSlug); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if n := f.count(t, `SELECT count(*) FROM guardrails WHERE source_id = $1`, f.sourceID); n != 0 {
		t.Fatalf("limits left behind: %d", n)
	}
	if n := f.count(t, `SELECT count(*) FROM guardrail_leases WHERE source_id = $1`, f.sourceID); n != 0 {
		t.Fatalf("leases left behind: %d", n)
	}
	if n := f.count(t, `SELECT count(*) FROM guardrail_rate_state WHERE source_id = $1`, f.sourceID); n != 0 {
		t.Fatalf("rate state left behind: %d", n)
	}
}

func TestAcquireQuery_EachCounterRejectsAtItsLimit(t *testing.T) {
	cases := []struct {
		name    string
		conn    func(*store.Guardrails)
		src     func(*store.Guardrails)
		level   store.GuardrailLevel
		counter store.GuardrailCounter
		perUser bool
	}{
		{"connection concurrent", func(l *store.Guardrails) { l.MaxConcurrent = iptr(2) }, nil,
			store.GuardrailLevelConnection, store.GuardrailCounterConcurrent, false},
		{"connection concurrent per user", func(l *store.Guardrails) { l.MaxConcurrentPerUser = iptr(2) }, nil,
			store.GuardrailLevelConnection, store.GuardrailCounterConcurrentPerUser, true},
		{"source concurrent", nil, func(l *store.Guardrails) { l.MaxConcurrent, l.MaxConcurrentPerUser = iptr(2), nil },
			store.GuardrailLevelSource, store.GuardrailCounterConcurrent, false},
		{"source concurrent per user", nil, func(l *store.Guardrails) { l.MaxConcurrentPerUser = iptr(2) },
			store.GuardrailLevelSource, store.GuardrailCounterConcurrentPerUser, true},
		{"connection rate", func(l *store.Guardrails) { l.RateRequests, l.RatePeriodMS = iptr(2), i64ptr(3600000) }, nil,
			store.GuardrailLevelConnection, store.GuardrailCounterRate, false},
		{"connection rate per user", func(l *store.Guardrails) { l.RatePerUserRequests, l.RatePerUserPeriodMS = iptr(2), i64ptr(3600000) }, nil,
			store.GuardrailLevelConnection, store.GuardrailCounterRatePerUser, true},
		{"source rate", nil, func(l *store.Guardrails) { l.RateRequests, l.RatePeriodMS = iptr(2), i64ptr(3600000) },
			store.GuardrailLevelSource, store.GuardrailCounterRate, false},
		{"source rate per user", nil, func(l *store.Guardrails) { l.RatePerUserRequests, l.RatePerUserPeriodMS = iptr(2), i64ptr(3600000) },
			store.GuardrailLevelSource, store.GuardrailCounterRatePerUser, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newLimitsFixture(t)
			f.setLimits(t, tc.conn, tc.src)

			for i := range 2 {
				if _, rej := f.acquire(t, 1); rej != nil {
					t.Fatalf("query %d rejected: %+v", i+1, rej)
				}
			}
			_, rej := f.acquire(t, 1)
			if rej == nil {
				t.Fatal("the third query must be rejected")
			}
			if rej.Level != tc.level || rej.Counter != tc.counter || rej.Limit != 2 {
				t.Fatalf("rejected by %+v, want %s %s", rej, tc.level, tc.counter)
			}

			_, rej = f.acquire(t, 2)
			if tc.perUser && rej != nil {
				t.Fatalf("a per-user limit must not stop another user: %+v", rej)
			}
			if !tc.perUser && rej == nil {
				t.Fatal("a limit on everyone must stop another user too")
			}
		})
	}
}

func TestAcquireQuery_RateRejectionCarriesRetryAfter(t *testing.T) {
	f := newLimitsFixture(t)
	f.setLimits(t, nil, func(l *store.Guardrails) {
		l.RatePerUserRequests, l.RatePerUserPeriodMS = iptr(2), i64ptr(3600000)
	})
	f.acquire(t, 1)
	f.acquire(t, 1)
	_, rej := f.acquire(t, 1)
	if rej == nil {
		t.Fatal("the third query must be rejected")
	}
	if rej.Period != time.Hour {
		t.Fatalf("period: %s", rej.Period)
	}
	if rej.RetryAfter < 29*time.Minute || rej.RetryAfter > 30*time.Minute {
		t.Fatalf("2 per hour frees a slot every 30m; retry after %s", rej.RetryAfter)
	}
}

func TestAcquireQuery_RejectionLeavesNoTrace(t *testing.T) {
	f := newLimitsFixture(t)
	f.setLimits(t, nil, func(l *store.Guardrails) {
		l.MaxConcurrentPerUser = iptr(1)
		l.RatePerUserRequests, l.RatePerUserPeriodMS = iptr(100), i64ptr(3600000)
	})
	f.acquire(t, 1)
	tatBefore := f.count(t, `SELECT extract(epoch FROM tat)::bigint FROM guardrail_rate_state WHERE source_id = $1 AND subject_id = 1`, f.sourceID)

	_, rej := f.acquire(t, 1)
	if rej == nil || rej.Counter != store.GuardrailCounterConcurrentPerUser {
		t.Fatalf("want a concurrency rejection, got %+v", rej)
	}
	if n := f.count(t, `SELECT count(*) FROM guardrail_leases WHERE source_id = $1`, f.sourceID); n != 1 {
		t.Fatalf("a rejected query must not leave a lease, have %d", n)
	}
	tatAfter := f.count(t, `SELECT extract(epoch FROM tat)::bigint FROM guardrail_rate_state WHERE source_id = $1 AND subject_id = 1`, f.sourceID)
	if tatAfter != tatBefore {
		t.Fatalf("a concurrency rejection must not spend rate: tat %d -> %d", tatBefore, tatAfter)
	}
}

func TestAcquireQuery_ReleaseAndExpiryFreeTheSlot(t *testing.T) {
	f := newLimitsFixture(t)
	ctx := context.Background()
	f.setLimits(t, nil, func(l *store.Guardrails) { l.MaxConcurrentPerUser = iptr(1) })

	lease, _ := f.acquire(t, 1)
	if lease.Timeout != time.Minute {
		t.Fatalf("timeout: %s", lease.Timeout)
	}
	if _, rej := f.acquire(t, 1); rej == nil {
		t.Fatal("the slot is taken")
	}
	if err := f.s.ReleaseQuery(ctx, lease.ID); err != nil {
		t.Fatalf("release: %v", err)
	}
	lease, rej := f.acquire(t, 1)
	if rej != nil {
		t.Fatalf("a released slot must be free: %+v", rej)
	}

	f.exec(t, `UPDATE guardrail_leases SET expires_at = now() - interval '1 second' WHERE id = $1`, lease.ID)
	if _, rej := f.acquire(t, 1); rej != nil {
		t.Fatalf("an expired lease must not count: %+v", rej)
	}
	if n := f.count(t, `SELECT count(*) FROM guardrail_leases WHERE id = $1`, lease.ID); n != 0 {
		t.Fatal("the expired lease must be swept on the way")
	}
}

func TestAcquireQuery_TimeoutIsTheStricterOne(t *testing.T) {
	f := newLimitsFixture(t)
	f.setLimits(t, func(l *store.Guardrails) { l.TimeoutMS = 20000 }, func(l *store.Guardrails) { l.TimeoutMS = 45000 })
	lease, _ := f.acquire(t, 1)
	if lease.Timeout != 20*time.Second {
		t.Fatalf("timeout: %s", lease.Timeout)
	}
}

func TestAcquireQuery_RaceForTheLastSlots(t *testing.T) {
	f := newLimitsFixture(t)
	f.setLimits(t, func(l *store.Guardrails) { l.MaxConcurrent = iptr(5) }, nil)

	var granted atomic.Int32
	var wg sync.WaitGroup
	errs := make(chan error, 50)
	for i := range 50 {
		wg.Add(1)
		go func(subject int64) {
			defer wg.Done()
			_, rej, err := f.s.AcquireQuery(context.Background(), store.AcquireQueryParams{
				ConnectionID: f.connID, SourceID: f.sourceID, SubjectID: subject, Operation: "logs",
			})
			if err != nil {
				errs <- err
				return
			}
			if rej == nil {
				granted.Add(1)
			}
		}(int64(i + 1))
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("acquire: %v", err)
	}
	if got := granted.Load(); got != 5 {
		t.Fatalf("exactly 5 of 50 must get a slot, got %d", got)
	}
}

func TestLimitsService_PermissionsAndUsage(t *testing.T) {
	f := newLimitsFixture(t)
	ctx := context.Background()
	svc := guardrails.NewService(f.s, testutil.AuditRecorder())

	admin := testutil.CreateAdminUser(t, f.s, testutil.UniqueUsername(t), "pw-admin-123")
	viewer := testutil.CreateLocalUser(t, f.s, testutil.UniqueUsername(t), "pw-viewer-123")
	testutil.GrantSourceRoleToUserFixture(t, f.s, f.sourceID, viewer.ID, rbac.RoleSourceViewer)
	stranger := testutil.CreateLocalUser(t, f.s, testutil.UniqueUsername(t), "pw-stranger-123")

	asAdmin := model.Principal{ID: admin.ID, Username: admin.Username}
	asViewer := model.Principal{ID: viewer.ID, Username: viewer.Username}
	asStranger := model.Principal{ID: stranger.ID, Username: stranger.Username}
	src := guardrails.Resource{Kind: guardrails.ResourceSource, Name: f.sourceSlug}

	if _, err := svc.Get(ctx, asStranger, src); !errors.Is(err, guardrails.ErrNotFound) {
		t.Fatalf("a source the caller cannot read is not found, got %v", err)
	}
	got, err := svc.Get(ctx, asViewer, src)
	if err != nil || got.MaxConcurrentPerUser == nil || *got.MaxConcurrentPerUser != 15 {
		t.Fatalf("viewer reads the limits: %+v, %v", got, err)
	}
	if _, _, err := svc.Update(ctx, asViewer, src, guardrails.Limits{MaxConcurrent: iptr(3)}, []string{guardrails.FieldMaxConcurrent}); !errors.Is(err, guardrails.ErrInsufficientPermissions) {
		t.Fatalf("read is not edit, got %v", err)
	}
	if _, fe, _ := svc.Update(ctx, asAdmin, src, guardrails.Limits{Timeout: time.Hour}, []string{guardrails.FieldTimeout}); fe[guardrails.FieldTimeout] == "" {
		t.Fatalf("the 300s ceiling must hold, got %v", fe)
	}
	updated, fe, err := svc.Update(ctx, asAdmin, src, guardrails.Limits{
		MaxConcurrentPerUser: iptr(3),
		RatePerUser:          &guardrails.Rate{Requests: 60, Period: time.Minute},
	}, []string{guardrails.FieldMaxConcurrentPerUser, guardrails.FieldRatePerUser})
	if err != nil || fe != nil {
		t.Fatalf("update: %v %v", fe, err)
	}
	if *updated.MaxConcurrentPerUser != 3 || updated.RatePerUser.Requests != 60 || updated.Timeout != time.Minute {
		t.Fatalf("updated: %+v", updated)
	}

	grant, err := svc.Acquire(ctx, asAdmin, guardrails.SourceRef{
		ID: f.sourceID, Slug: f.sourceSlug, ConnectionID: f.connID, ConnectionSlug: f.connSlug,
	}, guardrails.OperationLogs, 0)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	defer grant.Release()

	quota, err := svc.Quota(ctx, asAdmin, f.sourceSlug)
	if err != nil {
		t.Fatalf("quota: %v", err)
	}
	if quota.Timeout != time.Minute || len(quota.Counters) != 3 {
		t.Fatalf("quota: %+v", quota)
	}
	if c := quota.Counters[0]; c.Counter != guardrails.CounterConcurrentPerUser || c.Used != 1 || c.Limit != 3 {
		t.Fatalf("concurrency counter: %+v", c)
	}
	if c := quota.Counters[1]; c.Counter != guardrails.CounterRatePerUser || c.Used != 1 || c.Limit != 60 {
		t.Fatalf("rate counter: %+v", c)
	}
	if _, err := svc.Quota(ctx, asViewer, f.sourceSlug); !errors.Is(err, guardrails.ErrInsufficientPermissions) {
		t.Fatalf("a viewer cannot use the source, got %v", err)
	}

	if _, err := svc.ListUsage(ctx, asViewer, guardrails.UsageQuery{}); !errors.Is(err, guardrails.ErrInsufficientPermissions) {
		t.Fatalf("usage needs a global edit permission, got %v", err)
	}
	usage, err := svc.ListUsage(ctx, asAdmin, guardrails.UsageQuery{Kind: guardrails.ResourceSource, Name: f.sourceSlug})
	if err != nil {
		t.Fatalf("usage: %v", err)
	}
	if usage.Total != 2 {
		t.Fatalf("usage rows: %+v", usage)
	}
	for _, u := range usage.Items {
		if u.Subject != admin.Username || u.Used != 1 {
			t.Fatalf("usage row: %+v", u)
		}
	}

	grant.Release()
	quota, _ = svc.Quota(ctx, asAdmin, f.sourceSlug)
	if quota.Counters[0].Used != 0 {
		t.Fatalf("release must free the slot: %+v", quota.Counters[0])
	}
}

func TestLimitsService_QuotaErrorNamesTheLimit(t *testing.T) {
	f := newLimitsFixture(t)
	ctx := context.Background()
	svc := guardrails.NewService(f.s, testutil.AuditRecorder())
	f.setLimits(t, func(l *store.Guardrails) { l.MaxConcurrentPerUser = iptr(1) }, nil)

	u := model.Principal{ID: 1, Username: "bob", TokenSlug: "nightly"}
	ref := guardrails.SourceRef{ID: f.sourceID, Slug: f.sourceSlug, ConnectionID: f.connID, ConnectionSlug: f.connSlug}
	grant, err := svc.Acquire(ctx, u, ref, guardrails.OperationHistogram, 0)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	defer grant.Release()
	if n := f.count(t, `SELECT count(*) FROM guardrail_leases WHERE source_id = $1 AND token_slug = 'nightly' AND operation = 'histogram'`, f.sourceID); n != 1 {
		t.Fatal("the lease must record the token and the operation")
	}

	refused := map[string]string{"resource_kind": "connection", "resource": f.connSlug, "limit": "concurrent_per_user"}
	before := metricValue(t, "telescope_guardrail_refusals_total", refused)
	_, err = svc.Acquire(ctx, u, ref, guardrails.OperationLogs, 0)
	var qe *guardrails.QuotaError
	if !errors.As(err, &qe) {
		t.Fatalf("want a QuotaError, got %v", err)
	}
	if qe.Resource != (guardrails.Resource{Kind: guardrails.ResourceConnection, Name: f.connSlug}) || qe.Counter != guardrails.CounterConcurrentPerUser || qe.Limit != 1 {
		t.Fatalf("quota error: %+v", qe)
	}
	if got := metricValue(t, "telescope_guardrail_refusals_total", refused); got != before+1 {
		t.Fatalf("refusals metric: want %v, got %v", before+1, got)
	}
}

func TestAcquireQuery_RateComesBackOverThePeriod(t *testing.T) {
	f := newLimitsFixture(t)
	f.setLimits(t, nil, func(l *store.Guardrails) { l.RatePerUserRequests, l.RatePerUserPeriodMS = iptr(2), i64ptr(1000) })

	f.acquire(t, 1)
	f.acquire(t, 1)
	if _, rej := f.acquire(t, 1); rej == nil {
		t.Fatal("the burst of 2 is spent")
	}
	time.Sleep(600 * time.Millisecond)
	if _, rej := f.acquire(t, 1); rej != nil {
		t.Fatalf("2 per second gives one back every 500ms: %+v", rej)
	}
	if _, rej := f.acquire(t, 1); rej == nil {
		t.Fatal("only one came back so far")
	}
}

func TestCountRunningQueries_OfAConnectionAndOfOneSource(t *testing.T) {
	f := newLimitsFixture(t)
	ctx := context.Background()
	otherSlug := testutil.UniqueSlug(t, "qls")
	otherID := testutil.CreateSource(t, f.s, "clickhouse", otherSlug, &f.connID)

	count := func(sourceID *int64) int {
		t.Helper()
		n, err := f.s.CountRunningQueries(ctx, f.connID, sourceID)
		if err != nil {
			t.Fatalf("count: %v", err)
		}
		return n
	}
	if count(nil) != 0 || count(&f.sourceID) != 0 {
		t.Fatal("nothing runs yet")
	}

	f.exec(t, `UPDATE guardrails SET max_concurrent = NULL WHERE source_id = $1 OR connection_id = $2`, f.sourceID, f.connID)
	if limit, err := f.s.GetMaxConcurrentQueries(ctx, f.connID, &f.sourceID); err != nil || limit != nil {
		t.Fatalf("a source without the limit: %v, %v", limit, err)
	}
	f.exec(t, `UPDATE guardrails SET max_concurrent = 5 WHERE source_id = $1`, f.sourceID)
	f.exec(t, `UPDATE guardrails SET max_concurrent = 9 WHERE connection_id = $1`, f.connID)
	if limit, err := f.s.GetMaxConcurrentQueries(ctx, f.connID, &f.sourceID); err != nil || limit == nil || *limit != 5 {
		t.Fatalf("the limit of the source: %v, %v", limit, err)
	}
	if limit, err := f.s.GetMaxConcurrentQueries(ctx, f.connID, nil); err != nil || limit == nil || *limit != 9 {
		t.Fatalf("the limit of the connection: %v, %v", limit, err)
	}
	f.exec(t, `UPDATE guardrails SET max_concurrent = NULL WHERE source_id = $1 OR connection_id = $2`, f.sourceID, f.connID)

	first, _ := f.acquire(t, 1)
	second, _ := f.acquire(t, 2)
	if _, rej, err := f.s.AcquireQuery(ctx, store.AcquireQueryParams{ConnectionID: f.connID, SourceID: otherID, SubjectID: 1, Operation: "logs"}); err != nil || rej != nil {
		t.Fatalf("acquire on the other source: %v %+v", err, rej)
	}
	if n := count(nil); n != 3 {
		t.Fatalf("the connection runs %d queries, want 3", n)
	}
	if n := count(&f.sourceID); n != 2 {
		t.Fatalf("the source runs %d queries, want 2", n)
	}

	if err := f.s.ReleaseQuery(ctx, first.ID); err != nil {
		t.Fatalf("release: %v", err)
	}
	f.exec(t, `UPDATE guardrail_leases SET expires_at = now() - interval '1 second' WHERE id = $1`, second.ID)
	if n := count(&f.sourceID); n != 0 {
		t.Fatalf("a released query and an expired one do not run: got %d", n)
	}
	if n := count(nil); n != 1 {
		t.Fatalf("the connection runs %d queries, want 1", n)
	}
}
