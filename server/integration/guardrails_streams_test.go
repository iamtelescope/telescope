package integration

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iamtelescope/telescope/internal/domain/guardrails"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/store"
	pgstore "github.com/iamtelescope/telescope/internal/store/postgres"
	"github.com/iamtelescope/telescope/internal/testutil"
)

func (f limitsFixture) stream(t *testing.T, subjectID int64) (store.StreamLease, *store.GuardrailRejection) {
	t.Helper()
	lease, rej, err := f.s.AcquireStream(context.Background(), store.AcquireStreamParams{
		ConnectionID: f.connID,
		SourceID:     f.sourceID,
		SubjectID:    subjectID,
		TTL:          guardrails.StreamLeaseTTL,
	})
	if err != nil {
		t.Fatalf("acquire stream: %v", err)
	}
	return lease, rej
}

func (f limitsFixture) ref() guardrails.SourceRef {
	return guardrails.SourceRef{ID: f.sourceID, Slug: f.sourceSlug, ConnectionID: f.connID, ConnectionSlug: f.connSlug}
}

func TestGuardrails_NewSourceHasStreamDefaults(t *testing.T) {
	f := newLimitsFixture(t)
	ctx := context.Background()
	src, err := f.s.GetGuardrails(ctx, store.GuardrailsOwner{SourceID: f.sourceID})
	if err != nil {
		t.Fatalf("source limits: %v", err)
	}
	if src.MaxStreamsPerUser == nil || *src.MaxStreamsPerUser != 3 || src.MaxStreamTargets == nil || *src.MaxStreamTargets != 50 ||
		src.MaxStreams != nil || src.MaxStreamBytesPerMin != nil {
		t.Fatalf("source stream defaults: %+v", src)
	}
	conn, err := f.s.GetGuardrails(ctx, store.GuardrailsOwner{ConnectionID: f.connID})
	if err != nil {
		t.Fatalf("connection limits: %v", err)
	}
	if conn.MaxStreams != nil || conn.MaxStreamsPerUser != nil || conn.MaxStreamBytesPerMin != nil || conn.MaxStreamTargets != nil {
		t.Fatalf("a connection has no stream limits: %+v", conn)
	}
}

func TestGuardrails_MigrationGivesExistingSourcesStreamDefaults(t *testing.T) {
	f := newLimitsFixture(t)
	ctx := context.Background()
	raw, err := os.ReadFile(filepath.Join(testutil.MigrationsDir(), "00005_stream_guardrails.sql"))
	if err != nil {
		t.Fatalf("read migration: %v", err)
	}
	up := string(raw)
	start := strings.Index(up, "UPDATE guardrails")
	if start < 0 {
		t.Fatal("the migration has no UPDATE of guardrails")
	}
	update := up[start : start+strings.Index(up[start:], ";")]

	tx, err := f.s.(*pgstore.Store).Pool().Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `UPDATE guardrails SET max_streams_per_user = NULL, max_stream_targets = NULL
		WHERE source_id = $1 OR connection_id = $2`, f.sourceID, f.connID); err != nil {
		t.Fatalf("clear: %v", err)
	}
	if _, err := tx.Exec(ctx, update); err != nil {
		t.Fatalf("run the migration's update: %v", err)
	}
	var perUser, targets *int
	if err := tx.QueryRow(ctx, `SELECT max_streams_per_user, max_stream_targets FROM guardrails WHERE source_id = $1`, f.sourceID).Scan(&perUser, &targets); err != nil {
		t.Fatalf("read source: %v", err)
	}
	if perUser == nil || *perUser != 3 || targets == nil || *targets != 50 {
		t.Fatalf("an existing source gets 3 streams per user and 50 targets: %v %v", perUser, targets)
	}
	if err := tx.QueryRow(ctx, `SELECT max_streams_per_user, max_stream_targets FROM guardrails WHERE connection_id = $1`, f.connID).Scan(&perUser, &targets); err != nil {
		t.Fatalf("read connection: %v", err)
	}
	if perUser != nil || targets != nil {
		t.Fatalf("a connection gets nothing: %v %v", perUser, targets)
	}
}

func TestStreams_CountApartFromQueries(t *testing.T) {
	f := newLimitsFixture(t)
	f.setLimits(t, nil, func(l *store.Guardrails) {
		l.MaxConcurrent, l.MaxConcurrentPerUser = iptr(1), iptr(1)
		l.MaxStreams, l.MaxStreamsPerUser = iptr(1), iptr(1)
	})
	subject := f.user(t)

	if _, rej := f.acquire(t, subject); rej != nil {
		t.Fatalf("the first query: %+v", rej)
	}
	if _, rej := f.stream(t, subject); rej != nil {
		t.Fatalf("a running query must not count toward the streams: %+v", rej)
	}
	f.rejectedBy(t, subject, store.GuardrailLevelSource, store.GuardrailCounterConcurrent, 1)
	_, rej := f.stream(t, subject)
	if rej == nil || rej.Counter != store.GuardrailCounterStreams || rej.Level != store.GuardrailLevelSource || rej.Limit != 1 {
		t.Fatalf("the second stream is refused by max_streams, got %+v", rej)
	}

	other := newLimitsFixture(t)
	other.setLimits(t, nil, func(l *store.Guardrails) { l.MaxConcurrentPerUser, l.MaxStreamsPerUser = iptr(1), iptr(1) })
	if _, rej := other.stream(t, subject); rej != nil {
		t.Fatalf("stream: %+v", rej)
	}
	if _, rej := other.acquire(t, subject); rej != nil {
		t.Fatalf("an open stream must not count toward the queries: %+v", rej)
	}
	n, err := other.s.CountRunningQueries(context.Background(), other.connID, &other.sourceID)
	if err != nil || n != 1 {
		t.Fatalf("running queries leave the stream out: %d, %v", n, err)
	}
}

func TestStreams_OpeningCountsAgainstTheRate(t *testing.T) {
	f := newLimitsFixture(t)
	f.setLimits(t, nil, func(l *store.Guardrails) {
		l.RatePerUserRequests, l.RatePerUserPeriodMS = iptr(1), i64ptr(3600000)
		l.MaxStreamsPerUser = nil
	})
	subject := f.user(t)
	if _, rej := f.stream(t, subject); rej != nil {
		t.Fatalf("stream: %+v", rej)
	}
	f.rejectedBy(t, subject, store.GuardrailLevelSource, store.GuardrailCounterRatePerUser, 1)
}

func TestLimitsService_StreamsPerUserRefusalAndOverride(t *testing.T) {
	f := newLimitsFixture(t)
	ctx := context.Background()
	svc := guardrails.NewService(f.s, testutil.AuditRecorder())
	f.setLimits(t, func(l *store.Guardrails) { l.MaxStreamBytesPerMin = iptr(4096) }, nil)
	subject := f.user(t)
	u := model.Principal{ID: subject, Username: "streamer", TokenSlug: "tail-cli"}

	var grants []guardrails.StreamGrant
	defer func() {
		for _, g := range grants {
			g.Release()
		}
	}()
	for i := range 3 {
		g, err := svc.AcquireStream(ctx, u, f.ref(), 0)
		if err != nil {
			t.Fatalf("stream %d: %v", i+1, err)
		}
		grants = append(grants, g)
	}
	g := grants[0]
	if g.BytesPerMinute != 4096 || g.BytesFrom != (guardrails.Resource{Kind: guardrails.ResourceConnection, Name: f.connSlug}) {
		t.Fatalf("bytes per minute: %d from %+v", g.BytesPerMinute, g.BytesFrom)
	}
	if g.MaxTargets != 50 || g.TargetsFrom != (guardrails.Resource{Kind: guardrails.ResourceSource, Name: f.sourceSlug}) {
		t.Fatalf("targets: %d from %+v", g.MaxTargets, g.TargetsFrom)
	}
	if n := f.count(t, `SELECT count(*) FROM guardrail_leases WHERE source_id = $1 AND operation = 'tail' AND token_slug = 'tail-cli'`, f.sourceID); n != 3 {
		t.Fatalf("stream leases: %d", n)
	}

	_, err := svc.AcquireStream(ctx, u, f.ref(), 0)
	var qe *guardrails.QuotaError
	if !errors.As(err, &qe) {
		t.Fatalf("want a QuotaError, got %v", err)
	}
	if qe.Counter != guardrails.CounterStreamsPerUser || qe.Limit != 3 || qe.Resource != (guardrails.Resource{Kind: guardrails.ResourceSource, Name: f.sourceSlug}) {
		t.Fatalf("quota error: %+v", qe)
	}

	f.override(t, false, subject, func(o *store.GuardrailOverride) { o.MaxStreamsPerUser = iptr(0) })
	g4, err := svc.AcquireStream(ctx, u, f.ref(), 0)
	if err != nil {
		t.Fatalf("an override of 0 lifts max_streams_per_user: %v", err)
	}
	grants = append(grants, g4)

	f.setLimits(t, func(l *store.Guardrails) { l.MaxStreamsPerUser = iptr(4) }, nil)
	_, err = svc.AcquireStream(ctx, u, f.ref(), 0)
	if !errors.As(err, &qe) || qe.Counter != guardrails.CounterStreamsPerUser || qe.Resource.Kind != guardrails.ResourceConnection || qe.Limit != 4 {
		t.Fatalf("an override on the source never lifts the connection's limit: %v", err)
	}
}

func TestLimitsService_StreamWindowIsCheckedLikeAQuery(t *testing.T) {
	f := newLimitsFixture(t)
	ctx := context.Background()
	svc := guardrails.NewService(f.s, testutil.AuditRecorder())
	f.setLimits(t, nil, func(l *store.Guardrails) { l.MaxTimeRangeMS = i64ptr(int64(time.Hour / time.Millisecond)) })
	u := model.Principal{ID: f.user(t), Username: "streamer"}

	_, err := svc.AcquireStream(ctx, u, f.ref(), 2*time.Hour)
	var we *guardrails.WindowError
	if !errors.As(err, &we) || we.Max != time.Hour || we.Resource.Kind != guardrails.ResourceSource {
		t.Fatalf("want a WindowError, got %v", err)
	}
	if n := f.count(t, `SELECT count(*) FROM guardrail_leases WHERE source_id = $1`, f.sourceID); n != 0 {
		t.Fatalf("a refused stream leaves no lease: %d", n)
	}
	g, err := svc.AcquireStream(ctx, u, f.ref(), time.Minute)
	if err != nil {
		t.Fatalf("a short backfill passes: %v", err)
	}
	g.Release()
}

func TestLimitsService_StreamLeaseRenewAndRelease(t *testing.T) {
	f := newLimitsFixture(t)
	ctx := context.Background()
	svc := guardrails.NewService(f.s, testutil.AuditRecorder())
	u := model.Principal{ID: f.user(t), Username: "streamer"}

	g, err := svc.AcquireStream(ctx, u, f.ref(), 0)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	if n := f.count(t, `SELECT count(*) FROM guardrail_leases WHERE source_id = $1 AND operation = 'tail'
		AND expires_at BETWEEN now() + interval '80 seconds' AND now() + interval '100 seconds'`, f.sourceID); n != 1 {
		t.Fatal("a stream lease lives 90s")
	}
	f.exec(t, `UPDATE guardrail_leases SET expires_at = now() + interval '5 seconds' WHERE source_id = $1`, f.sourceID)
	if err := g.Renew(ctx); err != nil {
		t.Fatalf("renew: %v", err)
	}
	if n := f.count(t, `SELECT count(*) FROM guardrail_leases WHERE source_id = $1 AND expires_at > now() + interval '80 seconds'`, f.sourceID); n != 1 {
		t.Fatal("renew must push the expiry out by 90s")
	}

	f.exec(t, `DELETE FROM guardrail_leases WHERE source_id = $1`, f.sourceID)
	if err := g.Renew(ctx); !errors.Is(err, guardrails.ErrStreamLeaseLost) {
		t.Fatalf("renew of a deleted lease: want ErrStreamLeaseLost, got %v", err)
	}
	g.Release()
	g.Release()

	g2, err := svc.AcquireStream(ctx, u, f.ref(), 0)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	g2.Release()
	if n := f.count(t, `SELECT count(*) FROM guardrail_leases WHERE source_id = $1`, f.sourceID); n != 0 {
		t.Fatal("release frees the stream lease")
	}
	if err := g2.Renew(ctx); !errors.Is(err, guardrails.ErrStreamLeaseLost) {
		t.Fatalf("renew after release: %v", err)
	}
}

func TestLimitsService_QuotaAndUsageShowStreams(t *testing.T) {
	f := newLimitsFixture(t)
	ctx := context.Background()
	svc := guardrails.NewService(f.s, testutil.AuditRecorder())
	admin := testutil.CreateAdminUser(t, f.s, testutil.UniqueUsername(t), "pw-streams-123")
	asAdmin := model.Principal{ID: admin.ID, Username: admin.Username}
	f.setLimits(t, func(l *store.Guardrails) { l.MaxStreams = iptr(10) }, nil)

	g, err := svc.AcquireStream(ctx, asAdmin, f.ref(), 0)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	defer g.Release()

	q, err := svc.Quota(ctx, asAdmin, f.sourceSlug)
	if err != nil {
		t.Fatalf("quota: %v", err)
	}
	seen := map[guardrails.Counter]guardrails.QuotaCounter{}
	for _, c := range q.Counters {
		if c.Counter == guardrails.CounterStreams || c.Counter == guardrails.CounterStreamsPerUser {
			seen[c.Counter] = c
		}
		if c.Counter == guardrails.CounterConcurrentPerUser && c.Used != 0 {
			t.Fatalf("a stream is not a running query: %+v", c)
		}
	}
	if c := seen[guardrails.CounterStreams]; c.Used != 1 || c.Limit != 10 || c.Resource.Kind != guardrails.ResourceConnection {
		t.Fatalf("streams counter: %+v", c)
	}
	if c := seen[guardrails.CounterStreamsPerUser]; c.Used != 1 || c.Limit != 3 || c.Resource.Kind != guardrails.ResourceSource {
		t.Fatalf("streams per user counter: %+v", c)
	}
	if q.StreamTargets == nil || q.StreamTargets.Value != 50 || q.StreamBytes != nil {
		t.Fatalf("stream targets and bytes: %+v %+v", q.StreamTargets, q.StreamBytes)
	}

	usage, err := svc.ListUsage(ctx, asAdmin, guardrails.UsageQuery{Name: f.sourceSlug})
	if err != nil {
		t.Fatalf("usage: %v", err)
	}
	found := false
	for _, u := range usage.Items {
		if u.Counter == guardrails.CounterStreamsPerUser && u.Subject == admin.Username && u.Used == 1 && u.Limit == 3 {
			found = true
		}
		if u.Counter == guardrails.CounterConcurrentPerUser {
			t.Fatalf("a stream lease must not show as a running query: %+v", u)
		}
	}
	if !found {
		t.Fatalf("usage lacks the stream: %+v", usage.Items)
	}
}
