package sources

import (
	"context"
	"strings"
	"time"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/domain/guardrails"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/store"
)

const tailPollTimeout = 30 * time.Second

type TailInput struct {
	Columns        string
	DefaultColumns bool
	Query          string
	RawQuery       string
	ContextColumns map[string]any
}

type Tail struct {
	t  fetchTarget
	in datasources.ReadInput
}

func (svc *service) PrepareTail(ctx context.Context, u model.Principal, slug string, req TailInput) (*Tail, map[string]string, error) {
	t, err := svc.prepareFetch(ctx, u, slug)
	if err != nil {
		return nil, nil, err
	}
	in := datasources.ReadInput{
		Columns:        req.Columns,
		Query:          req.Query,
		ContextColumns: req.ContextColumns,
	}
	if req.DefaultColumns {
		in.Columns = strings.Join(t.src.DefaultColumns, ", ")
	}
	var fe map[string]string
	if strings.TrimSpace(req.RawQuery) != "" {
		fe = map[string]string{"raw_query": "A stream takes a FlyQL query only, not a raw query."}
	}
	if strings.TrimSpace(in.Columns) == "" {
		fe = mergeErrs(fe, map[string]string{"columns": "This field may not be blank."})
	} else if len(in.Columns) > datasources.MaxColumnsBytes {
		fe = mergeErrs(fe, map[string]string{"columns": "must be at most 16384 bytes"})
	}
	if fe = withContextCheck(&t, in, fe); fe != nil {
		return nil, fe, nil
	}
	if err := precheck(t, datasources.QueryCheck{Query: in.Query, Columns: in.Columns}); err != nil {
		return nil, nil, err
	}
	return &Tail{t: t, in: in}, nil, nil
}

func (t *Tail) Same(src store.Source, conn store.Connection) bool {
	return src.ID == t.t.sourceID && src.Etag == t.t.sourceEtag && conn.ID == t.t.connectionID && conn.Etag == t.t.connectionEtag
}

func mergeErrs(a, b map[string]string) map[string]string {
	if a == nil {
		return b
	}
	for k, v := range b {
		a[k] = v
	}
	return a
}

func (tl *Tail) Ref() guardrails.SourceRef { return tl.t.ref }

func (tl *Tail) Kind() string { return tl.t.src.Kind }

func (tl *Tail) Follows() bool {
	_, ok := datasources.Follows(tl.t.ds)
	return ok
}

func (tl *Tail) Poll(ctx context.Context, window datasources.TimeRange, limit int) (datasources.ReadResult, map[string]string, error) {
	in := tl.in
	in.Range = window
	in.Limit = limit
	in.MaxBytes = datasources.MaxReadBytes
	in.OldestFirst = true
	ctx, cancel := context.WithTimeout(ctx, tailPollTimeout)
	defer cancel()
	res, fe, err := tl.t.ds.FetchData(ctx, tl.t.src, tl.t.connData, in)
	if err != nil {
		return datasources.ReadResult{}, nil, dataSourceError(ctx, tl.t.src.Slug, tl.t.src.Kind, err)
	}
	return res, fe, nil
}

func (tl *Tail) Follow(ctx context.Context, start time.Time, cursors map[string]datasources.StreamCursor, maxTargets int, sink datasources.FollowSink) (map[string]string, error) {
	f, ok := datasources.Follows(tl.t.ds)
	if !ok {
		return nil, ErrNotLogs
	}
	fe, err := f.Follow(ctx, tl.t.src, tl.t.connData, datasources.FollowInput{
		Columns:        tl.in.Columns,
		Query:          tl.in.Query,
		ContextColumns: tl.in.ContextColumns,
		Start:          start,
		Cursors:        cursors,
		MaxTargets:     maxTargets,
	}, sink)
	if err != nil {
		return nil, dataSourceError(ctx, tl.t.src.Slug, tl.t.src.Kind, err)
	}
	return fe, nil
}

func (tl *Tail) Project(res datasources.ReadResult) (datasources.Projection, error) {
	return datasources.Project(res, tl.in.Columns)
}
