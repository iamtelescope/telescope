package guardrails

import (
	"time"

	"github.com/iamtelescope/telescope/internal/domain/managed"
	"github.com/iamtelescope/telescope/internal/store"
)

func ms(v int64) time.Duration { return time.Duration(v) * time.Millisecond }

func toMS(d time.Duration) int64 { return int64(d / time.Millisecond) }

func limitsFromStore(row store.Guardrails) Limits {
	out := Limits{
		MaxConcurrent:        row.MaxConcurrent,
		MaxConcurrentPerUser: row.MaxConcurrentPerUser,
		Timeout:              ms(row.TimeoutMS),
		MCPLogsMaxRows:       row.MCPLogsMaxRows,
		MCPLogsMaxBytes:      row.MCPLogsMaxBytes,
		MaxStreams:           row.MaxStreams,
		MaxStreamsPerUser:    row.MaxStreamsPerUser,
		MaxStreamBytesPerMin: row.MaxStreamBytesPerMin,
		MaxStreamTargets:     row.MaxStreamTargets,
		UpdateTime:           row.UpdatedAt,
		ManagedBy:            label(row.ManagedBy),
		Etag:                 row.Etag,
	}
	if row.RateRequests != nil && row.RatePeriodMS != nil {
		out.Rate = &Rate{Requests: *row.RateRequests, Period: ms(*row.RatePeriodMS)}
	}
	if row.RatePerUserRequests != nil && row.RatePerUserPeriodMS != nil {
		out.RatePerUser = &Rate{Requests: *row.RatePerUserRequests, Period: ms(*row.RatePerUserPeriodMS)}
	}
	if row.MaxTimeRangeMS != nil {
		d := ms(*row.MaxTimeRangeMS)
		out.MaxTimeRange = &d
	}
	return out
}

func limitsToStore(owner store.GuardrailsOwner, l Limits) store.Guardrails {
	out := store.Guardrails{
		MaxConcurrent:        l.MaxConcurrent,
		MaxConcurrentPerUser: l.MaxConcurrentPerUser,
		TimeoutMS:            toMS(l.Timeout),
		MCPLogsMaxRows:       l.MCPLogsMaxRows,
		MCPLogsMaxBytes:      l.MCPLogsMaxBytes,
		MaxStreams:           l.MaxStreams,
		MaxStreamsPerUser:    l.MaxStreamsPerUser,
		MaxStreamBytesPerMin: l.MaxStreamBytesPerMin,
		MaxStreamTargets:     l.MaxStreamTargets,
		ManagedBy:            managed.Initial(l.ManagedBy),
	}
	if owner.ConnectionID != 0 {
		out.ConnectionID = &owner.ConnectionID
	} else {
		out.SourceID = &owner.SourceID
	}
	if l.Rate != nil {
		n, p := l.Rate.Requests, toMS(l.Rate.Period)
		out.RateRequests, out.RatePeriodMS = &n, &p
	}
	if l.RatePerUser != nil {
		n, p := l.RatePerUser.Requests, toMS(l.RatePerUser.Period)
		out.RatePerUserRequests, out.RatePerUserPeriodMS = &n, &p
	}
	if l.MaxTimeRange != nil {
		v := toMS(*l.MaxTimeRange)
		out.MaxTimeRangeMS = &v
	}
	return out
}

func rateUsed(tat *time.Time, now time.Time, r Rate) (used int, resetIn time.Duration) {
	if tat == nil || !tat.After(now) {
		return 0, 0
	}
	backlog := tat.Sub(now)
	emission := r.Period / time.Duration(r.Requests)
	used = int((backlog + emission - 1) / emission)
	return min(used, r.Requests), backlog
}

func mcpLogLimits(cfg MCPLogConfig, conn, src Limits, cr, sr Resource) MCPLogLimits {
	out := MCPLogLimits{MaxRows: cfg.MaxRows, MaxBytes: cfg.MaxBytes}
	if e := strictCount(conn.MCPLogsMaxRows, src.MCPLogsMaxRows, cr, sr); e != nil && e.Value < cfg.MaxRows {
		out.MaxRows, out.MaxRowsFrom = e.Value, &e.From
	}
	if e := strictCount(conn.MCPLogsMaxBytes, src.MCPLogsMaxBytes, cr, sr); e != nil && e.Value < cfg.MaxBytes {
		out.MaxBytes, out.MaxBytesFrom = e.Value, &e.From
	}
	out.DefaultRows = min(cfg.DefaultRows, out.MaxRows)
	out.DefaultBytes = min(cfg.DefaultBytes, out.MaxBytes)
	return out
}

func quotaFromStore(row store.GuardrailQuotaRow, ref SourceRef, cfg MCPLogConfig) Quota {
	conn := Resource{Kind: ResourceConnection, Name: ref.ConnectionSlug}
	src := Resource{Kind: ResourceSource, Name: ref.Slug}
	cl, sl := limitsFromStore(row.Connection), limitsFromStore(row.Source)

	q := Quota{
		Timeout:       cl.Timeout,
		TimeoutFrom:   conn,
		MCPLogs:       mcpLogLimits(cfg, cl, sl, conn, src),
		StreamBytes:   strictCount(cl.MaxStreamBytesPerMin, sl.MaxStreamBytesPerMin, conn, src),
		StreamTargets: strictCount(cl.MaxStreamTargets, sl.MaxStreamTargets, conn, src),
	}
	if sl.Timeout < cl.Timeout {
		q.Timeout, q.TimeoutFrom = sl.Timeout, src
	}
	switch {
	case cl.MaxTimeRange != nil && (sl.MaxTimeRange == nil || *cl.MaxTimeRange <= *sl.MaxTimeRange):
		q.MaxTimeRange, q.MaxTimeRangeFrom = cl.MaxTimeRange, &conn
	case sl.MaxTimeRange != nil:
		q.MaxTimeRange, q.MaxTimeRangeFrom = sl.MaxTimeRange, &src
	}

	addConc := func(r Resource, c Counter, limit *int, used int) {
		if limit != nil {
			q.Counters = append(q.Counters, QuotaCounter{Resource: r, Counter: c, Used: used, Limit: *limit})
		}
	}
	addRate := func(r Resource, c Counter, rate *Rate, tat *time.Time) {
		if rate == nil {
			return
		}
		used, reset := rateUsed(tat, row.Now, *rate)
		q.Counters = append(q.Counters, QuotaCounter{Resource: r, Counter: c, Used: used, Limit: rate.Requests, Period: rate.Period, ResetIn: reset})
	}
	if !row.Connection.BypassShared {
		addConc(conn, CounterConcurrent, cl.MaxConcurrent, row.Counts.ConnectionAll)
	}
	addConc(conn, CounterConcurrentPerUser, cl.MaxConcurrentPerUser, row.Counts.ConnectionUser)
	if !row.Source.BypassShared {
		addConc(src, CounterConcurrent, sl.MaxConcurrent, row.Counts.SourceAll)
	}
	addConc(src, CounterConcurrentPerUser, sl.MaxConcurrentPerUser, row.Counts.SourceUser)
	if !row.Connection.BypassShared {
		addRate(conn, CounterRate, cl.Rate, row.Tats.ConnectionAll)
	}
	addRate(conn, CounterRatePerUser, cl.RatePerUser, row.Tats.ConnectionUser)
	if !row.Source.BypassShared {
		addRate(src, CounterRate, sl.Rate, row.Tats.SourceAll)
	}
	addRate(src, CounterRatePerUser, sl.RatePerUser, row.Tats.SourceUser)
	if !row.Connection.BypassShared {
		addConc(conn, CounterStreams, cl.MaxStreams, row.Streams.ConnectionAll)
	}
	addConc(conn, CounterStreamsPerUser, cl.MaxStreamsPerUser, row.Streams.ConnectionUser)
	if !row.Source.BypassShared {
		addConc(src, CounterStreams, sl.MaxStreams, row.Streams.SourceAll)
	}
	addConc(src, CounterStreamsPerUser, sl.MaxStreamsPerUser, row.Streams.SourceUser)
	if row.Connection.HasOverride {
		q.Personal = append(q.Personal, conn)
	}
	if row.Source.HasOverride {
		q.Personal = append(q.Personal, src)
	}
	return q
}

func usageFromStore(row store.GuardrailUsageRow) Usage {
	u := Usage{
		Resource:    Resource{Kind: ResourceKind(row.Level), Name: row.Slug},
		Counter:     Counter(row.Counter),
		TokenSlugs:  row.TokenSlugs,
		Used:        row.Used,
		Limit:       row.Limit,
		OldestStart: row.OldestAt,
		ResetTime:   row.ResetAt,
		HasOverride: row.HasOverride,
	}
	if row.Subject != nil {
		u.Subject = *row.Subject
	}
	if row.SubjectKind != nil {
		u.SubjectKind = *row.SubjectKind
	}
	if row.PeriodMS != nil {
		u.Period = ms(*row.PeriodMS)
	}
	if u.TokenSlugs == nil {
		u.TokenSlugs = []string{}
	}
	return u
}
