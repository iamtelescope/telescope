package tele

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/iamtelescope/telescope/api/client"
	"github.com/iamtelescope/telescope/api/client/service/query"
	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
)

// TailRow is one row of a TailLogs stream, its values by column name.
type TailRow struct {
	Time   time.Time
	Values map[string]any
}

func (r TailRow) Text(name string) string {
	v, ok := r.Values[name]
	if !ok || v == nil {
		return ""
	}
	return fmt.Sprint(v)
}

// Number is the n of a body "<marker> <n>"; false for a row of anything else.
func (r TailRow) Number(column, marker string) (int, bool) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(r.Text(column)), marker+" ")
	if !ok {
		return 0, false
	}
	n, err := strconv.Atoi(rest)
	return n, err == nil
}

// Tail is one TailLogs stream read on a goroutine, so that a task can wait for
// a message with a deadline. It keeps what the checks look at: the resume
// token of the last message read, the columns and how many rows messages
// carried them, the heartbeats and the gaps.
type Tail struct {
	cancel         context.CancelFunc
	msgs           chan *telescopev1.TailLogsResponse
	err            error
	done           chan struct{}
	Token          string
	Columns        []*telescopev1.LogColumn
	ColumnMessages int
	RowsMessages   int
	FirstHasCols   bool
	Heartbeats     int
	Gaps           []*telescopev1.TailGap
}

func OpenTail(ctx context.Context, c *client.Client, req *telescopev1.TailLogsRequest) *Tail {
	ctx, cancel := context.WithCancel(ctx)
	t := &Tail{cancel: cancel, msgs: make(chan *telescopev1.TailLogsResponse, 1024), done: make(chan struct{})}
	go func() {
		defer close(t.done)
		stream, err := c.Query.Tail(ctx, req)
		if err != nil {
			t.err = err
			return
		}
		for {
			msg, err := stream.Recv()
			if err != nil {
				t.err = err
				return
			}
			select {
			case t.msgs <- msg:
			case <-ctx.Done():
				t.err = ctx.Err()
				return
			}
		}
	}()
	return t
}

func (t *Tail) Close() {
	t.cancel()
	<-t.done
}

// Next waits up to d for the next message: nil and no error when none came.
// The error is the one the stream ended with.
func (t *Tail) Next(d time.Duration) (*telescopev1.TailLogsResponse, error) {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case msg := <-t.msgs:
		t.note(msg)
		return msg, nil
	case <-t.done:
		select {
		case msg := <-t.msgs:
			t.note(msg)
			return msg, nil
		default:
		}
		return nil, t.err
	case <-timer.C:
		return nil, nil
	}
}

func (t *Tail) note(msg *telescopev1.TailLogsResponse) {
	if tok := msg.GetResumeToken(); tok != "" {
		t.Token = tok
	}
	switch ev := msg.GetEvent().(type) {
	case *telescopev1.TailLogsResponse_Rows:
		if cols := ev.Rows.GetColumns(); len(cols) > 0 {
			if t.RowsMessages == 0 {
				t.FirstHasCols = true
			}
			t.Columns = cols
			t.ColumnMessages++
		}
		t.RowsMessages++
	case *telescopev1.TailLogsResponse_Heartbeat:
		t.Heartbeats++
	case *telescopev1.TailLogsResponse_Gap:
		t.Gaps = append(t.Gaps, ev.Gap)
	}
}

func (t *Tail) rows(msg *telescopev1.TailLogsResponse) []TailRow {
	var out []TailRow
	for _, raw := range msg.GetRows().GetRows() {
		row := TailRow{Time: raw.GetLogTime().AsTime(), Values: map[string]any{}}
		for i, v := range raw.GetValues() {
			if i < len(t.Columns) {
				row.Values[t.Columns[i].GetName()] = query.ValueOf(v)
			}
		}
		out = append(out, row)
	}
	return out
}

// Until reads rows until done says the rows read in this call are enough, or
// d has passed. It returns those rows either way, with an error when the
// stream ended or the time ran out.
func (t *Tail) Until(d time.Duration, done func([]TailRow) bool) ([]TailRow, error) {
	deadline := time.Now().Add(d)
	var got []TailRow
	for !done(got) {
		left := time.Until(deadline)
		if left <= 0 {
			return got, fmt.Errorf("after %s the stream had sent %d rows, not what was waited for", d, len(got))
		}
		msg, err := t.Next(left)
		if err != nil {
			return got, fmt.Errorf("the stream ended: %w", err)
		}
		if msg != nil {
			got = append(got, t.rows(msg)...)
		}
	}
	return got, nil
}

// Quiet reads for d and returns every row that came; an error only when the
// stream ended.
func (t *Tail) Quiet(d time.Duration) ([]TailRow, error) {
	deadline := time.Now().Add(d)
	var got []TailRow
	for {
		left := time.Until(deadline)
		if left <= 0 {
			return got, nil
		}
		msg, err := t.Next(left)
		if err != nil {
			return got, fmt.Errorf("the stream ended: %w", err)
		}
		if msg != nil {
			got = append(got, t.rows(msg)...)
		}
	}
}

// Refusal waits up to d for the stream to end and returns how it ended; rows
// and other messages before the end are skipped.
func (t *Tail) Refusal(d time.Duration) error {
	deadline := time.Now().Add(d)
	for {
		left := time.Until(deadline)
		if left <= 0 {
			return fmt.Errorf("the stream was still open after %s", d)
		}
		msg, err := t.Next(left)
		if err != nil {
			return err
		}
		if msg == nil {
			return fmt.Errorf("the stream was still open after %s", d)
		}
	}
}

// Consecutive is the index of the first number that does not follow the one
// before it by one, or -1.
func Consecutive(nums []int) int {
	for i := 1; i < len(nums); i++ {
		if nums[i] != nums[i-1]+1 {
			return i
		}
	}
	return -1
}
