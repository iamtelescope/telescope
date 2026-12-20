package main

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/iamtelescope/telescope/api/client"
	"github.com/iamtelescope/telescope/api/client/service/query"
	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
)

// tailEvent is a line of the producer, or a gap the stream reported.
type tailEvent struct {
	n   int
	gap *telescopev1.TailGap
}

// tailWatch follows the producer's lines with TailAll for as long as its
// context lives.
type tailWatch struct {
	cancel context.CancelFunc
	done   chan struct{}
	mu     sync.Mutex
	events []tailEvent
	lines  int
	high   int
	err    error
}

func watchTail(ctx context.Context, c *client.Client, source, pod, marker string) *tailWatch {
	ctx, cancel := context.WithCancel(ctx)
	w := &tailWatch{cancel: cancel, done: make(chan struct{}), high: -1}
	req := &telescopev1.TailLogsRequest{
		Source: source, Start: "now-3s",
		Spec: &telescopev1.TailLogsRequest_Query{Query: &telescopev1.LogQuery{
			Query: "container='writer'", Columns: proto.String("pod, container, body"),
		}},
	}
	go func() {
		defer close(w.done)
		for item, err := range c.Query.TailAll(ctx, req, query.TailReconnects(8)) {
			w.mu.Lock()
			switch {
			case err != nil:
				w.err = err
			case item.Gap != nil:
				w.events = append(w.events, tailEvent{gap: item.Gap})
			case item.Row != nil:
				n, perr := producerLine(*item.Row, pod, marker)
				if perr != nil {
					w.err = perr
					break
				}
				w.events = append(w.events, tailEvent{n: n})
				w.lines++
				w.high = max(w.high, n)
			}
			stop := w.err != nil
			w.mu.Unlock()
			if stop {
				return
			}
		}
	}()
	return w
}

func producerLine(row query.LogRow, pod, marker string) (int, error) {
	text := func(name string) string {
		v, _ := row.Get(name)
		if v == nil {
			return ""
		}
		return fmt.Sprint(v)
	}
	if text("pod") != pod || text("container") != "writer" {
		return 0, fmt.Errorf("a row of %s/%s", text("pod"), text("container"))
	}
	num, ok := strings.CutPrefix(strings.TrimSpace(text("body")), marker+" ")
	if !ok {
		return 0, fmt.Errorf("a row that is not the producer's: %q", text("body"))
	}
	return strconv.Atoi(num)
}

func (w *tailWatch) highest() (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.high, w.err
}

// waitPast waits until the stream has a line above n.
func (w *tailWatch) waitPast(n int, d time.Duration) error {
	deadline := time.Now().Add(d)
	for {
		high, err := w.highest()
		if err != nil {
			return err
		}
		if high > n {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("no line above %d in %s (highest %d)", n, d, high)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// stop ends the stream and checks what it got: it ended only because it was
// stopped, no line came twice or out of order, and a line is missing only
// where a gap was reported.
func (w *tailWatch) stop() error {
	w.cancel()
	<-w.done
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.err != nil && !errors.Is(w.err, context.Canceled) {
		return fmt.Errorf("the stream failed: %w", w.err)
	}
	prev, gapSince := -1, false
	for _, ev := range w.events {
		if ev.gap != nil {
			gapSince = true
			continue
		}
		switch {
		case prev >= 0 && ev.n <= prev:
			return fmt.Errorf("line %d came after line %d: a line twice or out of order", ev.n, prev)
		case prev >= 0 && ev.n != prev+1 && !gapSince:
			return fmt.Errorf("lines %d to %d are missing and no gap was reported", prev+1, ev.n-1)
		}
		prev, gapSince = ev.n, false
	}
	return nil
}

func (w *tailWatch) gaps() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []string
	for _, ev := range w.events {
		if ev.gap != nil {
			out = append(out, ev.gap.GetReason().String()+": "+ev.gap.GetMessage())
		}
	}
	return out
}
