package query

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"runtime/debug"
	"sync"
	"time"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/domain/guardrails"
	"github.com/iamtelescope/telescope/internal/domain/model"
	svdomain "github.com/iamtelescope/telescope/internal/domain/savedviews"
	sourcesdomain "github.com/iamtelescope/telescope/internal/domain/sources"
	"github.com/iamtelescope/telescope/internal/rbac"
)

var ErrStreamEnded = errors.New("The server ended the stream. Open it again with the last resume_token.")

const (
	defaultRecheck   = 30 * time.Second
	tailPollRows     = 1000
	tailMaxSeen      = 10 * tailPollRows
	tailBuffer       = 64
	tailSlowWait     = 5 * time.Second
	tailPollFailures = 5
	defaultTailStart = "now"
)

type TailConfig struct {
	MaxDuration  time.Duration
	PollInterval time.Duration
	Lookback     time.Duration
	Heartbeat    time.Duration
	Recheck      time.Duration
}

type StreamLimiter interface {
	AcquireStream(ctx context.Context, u model.Principal, src guardrails.SourceRef, window time.Duration) (guardrails.StreamGrant, error)
}

type TailCursor struct {
	Start       time.Time                           `json:"st"`
	Poll        *datasources.StreamCursor           `json:"p,omitempty"`
	Streams     map[string]datasources.StreamCursor `json:"s,omitempty"`
	ViewVersion int                                 `json:"v,omitempty"`
}

type TailRequest struct {
	Source    string
	Query     *LogQuery
	SavedView string
	Start     string
	Resume    *TailCursor
	Recheck   func(ctx context.Context) (model.Principal, error)
}

type TailEvent struct {
	Columns   []Column
	Rows      []datasources.ProjectedRow
	Gap       *datasources.TailGap
	Heartbeat time.Time
	Cursor    TailCursor
}

type TailService interface {
	Tail(ctx context.Context, u model.Principal, req TailRequest, send func(TailEvent) error) (map[string]string, error)
	Drain()
}

type tailService struct {
	*service
	limiter StreamLimiter
	cfg     TailConfig
	drainMu sync.Mutex
	drained chan struct{}
}

func NewTailService(sources sourcesdomain.Service, views svdomain.Service, limiter StreamLimiter, cfg TailConfig) TailService {
	if cfg.Recheck <= 0 {
		cfg.Recheck = defaultRecheck
	}
	return &tailService{
		service: &service{sources: sources, views: views, now: time.Now},
		limiter: limiter,
		cfg:     cfg,
		drained: make(chan struct{}),
	}
}

func (svc *tailService) Drain() {
	svc.drainMu.Lock()
	defer svc.drainMu.Unlock()
	select {
	case <-svc.drained:
	default:
		close(svc.drained)
	}
}

func (svc *tailService) Tail(ctx context.Context, u model.Principal, req TailRequest, send func(TailEvent) error) (map[string]string, error) {
	sp, fe, err := svc.resolveSpec(ctx, u, specRequest{source: req.Source, query: req.Query, savedView: req.SavedView})
	if err != nil {
		return nil, err
	}
	if fe != nil {
		if _, _, _, err := svc.sources.ResolveForFetch(ctx, u, req.Source); err != nil {
			return nil, err
		}
		return fe, nil
	}
	if req.Resume != nil && req.SavedView != "" && req.Resume.ViewVersion != sp.viewVersion {
		return nil, ErrViewChanged
	}
	now := svc.now().UTC()
	start := now
	if req.Resume != nil && !req.Resume.Start.IsZero() && !req.Resume.Start.After(now) {
		start = req.Resume.Start
	}
	if req.Resume == nil {
		value := req.Start
		if value == "" {
			value = defaultTailStart
		}
		t, err := ParseTimePoint(value, now)
		if err != nil {
			return map[string]string{"start": err.Error()}, nil
		}
		if t.After(now) {
			return map[string]string{"start": "The start must not be in the future."}, nil
		}
		start = t
	}
	in := sourcesdomain.TailInput{
		Query:          sp.query,
		RawQuery:       sp.rawQuery,
		ContextColumns: sp.contextColumns,
		DefaultColumns: sp.columns == nil,
	}
	if sp.columns != nil {
		in.Columns = *sp.columns
	}
	tail, fe, err := svc.sources.PrepareTail(ctx, u, req.Source, in)
	if err != nil || fe != nil {
		return fe, err
	}
	resume := req.Resume
	grant, err := svc.limiter.AcquireStream(ctx, u, tail.Ref(), now.Sub(earliest(start, resume)))
	var we *guardrails.WindowError
	if err != nil && resume != nil && errors.As(err, &we) && we.Max > 0 {
		floor := now.Add(-we.Max)
		start, resume = clampResume(start, resume, floor)
		grant, err = svc.limiter.AcquireStream(ctx, u, tail.Ref(), now.Sub(earliest(start, resume)))
	}
	if err != nil {
		if errors.As(err, &we) || errors.Is(err, guardrails.ErrReversedWindow) {
			return map[string]string{"start": err.Error()}, nil
		}
		return nil, err
	}
	defer grant.Release()
	streamsOpen.WithLabelValues(tail.Kind()).Inc()
	defer streamsOpen.WithLabelValues(tail.Kind()).Dec()

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	em := newEmitter(tail.Project, grant, sp.viewVersion, start, resume)
	done := make(chan producerResult, 1)
	go func() {
		var r producerResult
		defer func() {
			if p := recover(); p != nil {
				slog.Default().LogAttrs(ctx, slog.LevelError, "live stream panicked",
					slog.String("source", req.Source), slog.Any("panic", p), slog.String("stack", string(debug.Stack())))
				r = producerResult{err: errors.New("internal error")}
			}
			done <- r
		}()
		if tail.Follows() {
			r.fe, r.err = tail.Follow(ctx, start, em.streamCursors(), grant.MaxTargets, em)
		} else {
			r.fe, r.err = svc.poll(ctx, tail, em, start)
		}
	}()
	return svc.loop(ctx, cancel, req, tail, grant, em, done, send)
}

func earliest(start time.Time, resume *TailCursor) time.Time {
	out := start
	if resume == nil {
		return out
	}
	if resume.Poll != nil && resume.Poll.Time.Before(out) {
		out = resume.Poll.Time
	}
	for _, c := range resume.Streams {
		if c.Time.Before(out) {
			out = c.Time
		}
	}
	return out
}

func clampResume(start time.Time, resume *TailCursor, floor time.Time) (time.Time, *TailCursor) {
	if start.Before(floor) {
		start = floor
	}
	out := &TailCursor{Start: start, ViewVersion: resume.ViewVersion}
	if resume.Poll != nil {
		c := *resume.Poll
		if c.Time.Before(floor) {
			c = datasources.StreamCursor{Time: floor}
		}
		out.Poll = &c
	}
	if len(resume.Streams) > 0 {
		out.Streams = make(map[string]datasources.StreamCursor, len(resume.Streams))
		for k, c := range resume.Streams {
			if c.Time.Before(floor) {
				c = datasources.StreamCursor{Time: floor}
			}
			out.Streams[k] = c
		}
	}
	return start, out
}

type producerResult struct {
	fe  map[string]string
	err error
}

func (svc *tailService) loop(ctx context.Context, cancel context.CancelFunc, req TailRequest, tail *sourcesdomain.Tail, grant guardrails.StreamGrant, em *emitter, done <-chan producerResult, send func(TailEvent) error) (map[string]string, error) {
	maxTimer := time.NewTimer(svc.cfg.MaxDuration)
	defer maxTimer.Stop()
	recheck := time.NewTicker(svc.cfg.Recheck)
	defer recheck.Stop()
	heartbeat := time.NewTimer(svc.cfg.Heartbeat)
	defer heartbeat.Stop()
	sent := false
	busy := false
	sendDone := make(chan error, 1)
	deliver := func(ev TailEvent) {
		busy = true
		go func() { sendDone <- send(ev) }()
	}
	delivered := func(err error) error {
		busy = false
		if err != nil {
			return err
		}
		sent = true
		if !heartbeat.Stop() {
			select {
			case <-heartbeat.C:
			default:
			}
		}
		heartbeat.Reset(svc.cfg.Heartbeat)
		return nil
	}
	checked := svc.now()
	check := func() error {
		if err := grant.Renew(ctx); err != nil {
			if errors.Is(err, guardrails.ErrStreamLeaseLost) {
				return ErrStreamEnded
			}
			return err
		}
		fresh, err := req.Recheck(ctx)
		if err != nil {
			return err
		}
		src, conn, _, err := svc.sources.ResolveForFetch(rbac.WithRoleBook(ctx), fresh, req.Source)
		if err != nil {
			return err
		}
		if !tail.Same(src, conn) {
			return ErrStreamEnded
		}
		checked = svc.now()
		return nil
	}
	stop := func(err error) (map[string]string, error) {
		cancel()
		return nil, err
	}
	due := func() error {
		if svc.now().Sub(checked) < svc.cfg.Recheck {
			return nil
		}
		recheck.Reset(svc.cfg.Recheck)
		return check()
	}
	finish := func(err error) (map[string]string, error) {
		cancel()
		em.flushGaps(ctx)
		limit := time.NewTimer(tailSlowWait)
		defer limit.Stop()
		for {
			if !busy {
				select {
				case ev := <-em.out:
					deliver(ev)
				default:
					return nil, err
				}
			}
			select {
			case serr := <-sendDone:
				if serr = delivered(serr); serr != nil {
					return nil, serr
				}
			case <-limit.C:
				return nil, err
			}
		}
	}
	for {
		out, beat := em.out, heartbeat.C
		if busy {
			out, beat = nil, nil
		}
		select {
		case ev := <-out:
			if err := due(); err != nil {
				return stop(err)
			}
			deliver(ev)
		case <-beat:
			if err := due(); err != nil {
				return stop(err)
			}
			deliver(TailEvent{Heartbeat: time.Now().UTC(), Cursor: em.snapshot()})
		case err := <-sendDone:
			if err := delivered(err); err != nil {
				cancel()
				return nil, err
			}
			em.flushGaps(ctx)
		case r := <-done:
			if r.fe != nil && !sent && !busy {
				cancel()
				return r.fe, nil
			}
			if r.err != nil {
				return finish(r.err)
			}
			if ctx.Err() != nil {
				return finish(ctx.Err())
			}
			return finish(ErrStreamEnded)
		case <-recheck.C:
			if err := check(); err != nil {
				return stop(err)
			}
		case <-maxTimer.C:
			return finish(ErrStreamEnded)
		case <-svc.drained:
			return finish(ErrStreamEnded)
		case <-ctx.Done():
			return finish(ctx.Err())
		}
	}
}

func (svc *tailService) poll(ctx context.Context, tail *sourcesdomain.Tail, em *emitter, start time.Time) (map[string]string, error) {
	cursor := em.pollCursor(start)
	sent := newSentRows(svc.cfg.Lookback, cursor)
	lookBack := true
	failures := 0
	ticker := time.NewTicker(svc.cfg.PollInterval)
	defer ticker.Stop()
	first := true
	for {
		now := svc.now().UTC()
		from := cursor.Time
		if lookBack {
			from = sent.floor
		}
		limit := min(sent.since(from), tailMaxSeen) + tailPollRows
		res, fe, err := tail.Poll(ctx, datasources.TimeRange{From: from, To: now.Add(time.Nanosecond)}, limit)
		switch {
		case ctx.Err() != nil:
			return nil, nil
		case fe != nil:
			if first {
				return fe, nil
			}
			return nil, fmt.Errorf("the source refused the query: %v", fe)
		case err != nil:
			failures++
			if failures >= tailPollFailures || first {
				return nil, err
			}
			em.gap(ctx, datasources.TailGap{Reason: datasources.GapStreamFailed, Message: "The source could not be read: " + err.Error() + ". It is read again.", From: cursor.Time, To: now})
		default:
			failures = 0
			first = false
			full := len(res.Rows) > 0 && (len(res.Rows) >= limit || res.Cut)
			res.Rows = sent.fresh(res.Rows)
			stuck := full && len(res.Rows) == 0 && !from.Before(cursor.Time)
			allDropped, err := em.rows(ctx, "", res)
			if err != nil {
				return nil, err
			}
			cursor = em.pollCursor(start)
			sent.trim(cursor.Time)
			if stuck || full && allDropped {
				em.gap(ctx, datasources.TailGap{Reason: datasources.GapBacklog, Message: "The source writes more than the stream may send; the stream jumped ahead to now.", From: cursor.Time, To: now})
				cursor = em.setPollCursor(datasources.StreamCursor{Time: now})
				sent = newSentRows(svc.cfg.Lookback, cursor)
			} else if full {
				lookBack = false
				continue
			}
		}
		select {
		case <-ctx.Done():
			return nil, nil
		case <-ticker.C:
			lookBack = true
		}
	}
}

type pendingGap struct {
	gap datasources.TailGap
	set bool
}

func (p *pendingGap) add(reason datasources.GapReason, message, stream string, from, to time.Time, n int64) {
	if !p.set {
		p.gap = datasources.TailGap{Reason: reason, Message: message, Stream: stream, From: from, To: to}
		p.set = true
	}
	if from.Before(p.gap.From) {
		p.gap.From = from
	}
	if to.After(p.gap.To) {
		p.gap.To = to
	}
	p.gap.Dropped += n
}

type emitter struct {
	project     func(datasources.ReadResult) (datasources.Projection, error)
	out         chan TailEvent
	mu          sync.Mutex
	cursor      TailCursor
	trackers    map[string]*datasources.CursorTracker
	columnsSent bool
	bucket      *byteBucket
	bytesFrom   guardrails.Resource
	bytesGap    pendingGap
	slowGap     pendingGap
}

func newEmitter(project func(datasources.ReadResult) (datasources.Projection, error), grant guardrails.StreamGrant, viewVersion int, start time.Time, resume *TailCursor) *emitter {
	em := &emitter{
		project:   project,
		out:       make(chan TailEvent, tailBuffer),
		trackers:  map[string]*datasources.CursorTracker{},
		bytesFrom: grant.BytesFrom,
	}
	em.cursor.ViewVersion = viewVersion
	em.cursor.Start = start
	if resume != nil {
		if resume.Poll != nil {
			c := *resume.Poll
			em.cursor.Poll = &c
		}
		if len(resume.Streams) > 0 {
			em.cursor.Streams = maps.Clone(resume.Streams)
		}
	}
	if grant.BytesPerMinute > 0 {
		em.bucket = newByteBucket(grant.BytesPerMinute)
	}
	return em
}

func (em *emitter) streamCursors() map[string]datasources.StreamCursor {
	em.mu.Lock()
	defer em.mu.Unlock()
	return maps.Clone(em.cursor.Streams)
}

func (em *emitter) pollCursor(start time.Time) datasources.StreamCursor {
	em.mu.Lock()
	defer em.mu.Unlock()
	if em.cursor.Poll == nil {
		return datasources.StreamCursor{Time: start}
	}
	return *em.cursor.Poll
}

func (em *emitter) setPollCursor(c datasources.StreamCursor) datasources.StreamCursor {
	em.mu.Lock()
	defer em.mu.Unlock()
	em.cursor.Poll = &c
	delete(em.trackers, "")
	return c
}

func (em *emitter) snapshot() TailCursor {
	em.mu.Lock()
	defer em.mu.Unlock()
	return em.snapshotLocked()
}

func (em *emitter) snapshotLocked() TailCursor {
	out := TailCursor{Start: em.cursor.Start, ViewVersion: em.cursor.ViewVersion}
	if em.cursor.Poll != nil {
		c := *em.cursor.Poll
		out.Poll = &c
	}
	if len(em.cursor.Streams) > 0 {
		out.Streams = maps.Clone(em.cursor.Streams)
	}
	return out
}

func (em *emitter) advance(stream string, t time.Time) {
	tr, ok := em.trackers[stream]
	if !ok {
		var c datasources.StreamCursor
		if stream == "" {
			if em.cursor.Poll != nil {
				c = *em.cursor.Poll
			}
		} else if em.cursor.Streams != nil {
			c = em.cursor.Streams[stream]
		}
		tr = &datasources.CursorTracker{Cursor: c}
		em.trackers[stream] = tr
	}
	tr.Advance(t)
	if stream == "" {
		c := tr.Cursor
		em.cursor.Poll = &c
		return
	}
	if em.cursor.Streams == nil {
		em.cursor.Streams = map[string]datasources.StreamCursor{}
	}
	em.cursor.Streams[stream] = tr.Cursor
}

func (em *emitter) Rows(ctx context.Context, stream string, res datasources.ReadResult) error {
	_, err := em.rows(ctx, stream, res)
	return err
}

func (em *emitter) Gap(ctx context.Context, gap datasources.TailGap) error {
	em.gap(ctx, gap)
	return nil
}

func (em *emitter) rows(ctx context.Context, stream string, res datasources.ReadResult) (bool, error) {
	proj, err := em.project(res)
	if err != nil {
		return false, err
	}
	em.mu.Lock()
	var ev TailEvent
	if !em.columnsSent {
		ev.Columns = make([]Column, len(proj.Columns))
		for i, c := range proj.Columns {
			ev.Columns[i] = columnOf(c)
		}
	}
	kept := make([]datasources.ProjectedRow, 0, len(proj.Rows))
	for _, r := range proj.Rows {
		em.advance(stream, r.Time)
		size := datasources.RowSize(r)
		if em.bucket != nil && !em.bucket.take(size) {
			em.bytesGap.add(datasources.GapBytesLimit, em.bytesMessage(), stream, r.Time, r.Time, 1)
			continue
		}
		kept = append(kept, r)
	}
	allDropped := len(proj.Rows) > 0 && len(kept) == 0
	if len(kept) == 0 && em.columnsSent {
		em.mu.Unlock()
		return allDropped, nil
	}
	ev.Rows = kept
	ev.Cursor = em.snapshotLocked()
	em.mu.Unlock()
	if em.push(ctx, ev) {
		em.mu.Lock()
		em.columnsSent = true
		em.mu.Unlock()
		return allDropped, nil
	}
	if len(kept) > 0 {
		em.mu.Lock()
		em.slowGap.add(datasources.GapSlowClient, "The client read too slowly; rows were skipped.", stream, kept[0].Time, kept[len(kept)-1].Time, int64(len(kept)))
		em.mu.Unlock()
	}
	return allDropped, nil
}

func (em *emitter) bytesMessage() string {
	if em.bytesFrom.Name == "" {
		return "The stream sent more bytes per minute than its guardrail allows; rows were skipped. Narrow the query."
	}
	return fmt.Sprintf("The stream sent more bytes per minute than max_stream_bytes_per_minute of %s %s allows; rows were skipped. Narrow the query.", em.bytesFrom.Kind, em.bytesFrom.Name)
}

func (em *emitter) gap(ctx context.Context, gap datasources.TailGap) {
	em.mu.Lock()
	ev := TailEvent{Gap: &gap, Cursor: em.snapshotLocked()}
	em.mu.Unlock()
	if !em.push(ctx, ev) {
		em.mu.Lock()
		em.slowGap.add(datasources.GapSlowClient, "The client read too slowly; rows were skipped.", gap.Stream, gap.From, gap.To, gap.Dropped)
		em.mu.Unlock()
	}
}

func (em *emitter) flushGaps(ctx context.Context) {
	em.mu.Lock()
	var gaps []datasources.TailGap
	if em.slowGap.set {
		gaps = append(gaps, em.slowGap.gap)
		em.slowGap = pendingGap{}
	}
	if em.bytesGap.set && (em.bucket == nil || em.bucket.has()) {
		gaps = append(gaps, em.bytesGap.gap)
		em.bytesGap = pendingGap{}
	}
	cur := em.snapshotLocked()
	em.mu.Unlock()
	for _, g := range gaps {
		select {
		case em.out <- TailEvent{Gap: &g, Cursor: cur}:
			gapsSent.WithLabelValues(string(g.Reason)).Inc()
		default:
			em.mu.Lock()
			em.slowGap.add(g.Reason, g.Message, g.Stream, g.From, g.To, g.Dropped)
			em.mu.Unlock()
		}
	}
}

func (em *emitter) push(ctx context.Context, ev TailEvent) bool {
	select {
	case em.out <- ev:
		return true
	default:
	}
	timer := time.NewTimer(tailSlowWait)
	defer timer.Stop()
	select {
	case em.out <- ev:
		return true
	case <-timer.C:
		return false
	case <-ctx.Done():
		return false
	}
}

type byteBucket struct {
	perMinute int
	tokens    float64
	last      time.Time
}

func newByteBucket(perMinute int) *byteBucket {
	return &byteBucket{perMinute: perMinute, tokens: float64(perMinute), last: time.Now()}
}

func (b *byteBucket) refill() {
	now := time.Now()
	b.tokens += now.Sub(b.last).Minutes() * float64(b.perMinute)
	if b.tokens > float64(b.perMinute) {
		b.tokens = float64(b.perMinute)
	}
	b.last = now
}

func (b *byteBucket) take(n int) bool {
	b.refill()
	if b.tokens < float64(n) {
		return false
	}
	b.tokens -= float64(n)
	return true
}

func (b *byteBucket) has() bool {
	b.refill()
	return b.tokens > 0
}
