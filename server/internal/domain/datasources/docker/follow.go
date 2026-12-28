package docker

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/moby/moby/client"

	flyql "github.com/iamtelescope/flyql/golang/v2"
	flymatcher "github.com/iamtelescope/flyql/golang/v2/matcher"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/domain/datasources/severity"
)

const (
	followRelist   = 10 * time.Second
	followBatchAge = 200 * time.Millisecond
	followBatchMax = 500
	maxFrameBytes  = 1 << 20
)

type follow struct {
	cli     *client.Client
	in      datasources.FollowInput
	sink    datasources.FollowSink
	cols    []datasources.ParsedColumn
	root    *flyql.Node
	rules   *severity.Extractor
	mu      sync.Mutex
	running map[string]bool
	cursors map[string]datasources.StreamCursor
	refused map[string]bool
	wg      sync.WaitGroup
}

func (f *fetcher) Follow(ctx context.Context, src datasources.SourceContext, connData json.RawMessage, in datasources.FollowInput, sink datasources.FollowSink) (datasources.FieldErrors, error) {
	cols, fe, err := parseColumns(in.Columns)
	if err != nil || fe != nil {
		return fe, err
	}
	var root *flyql.Node
	if strings.TrimSpace(in.Query) != "" {
		res, perr := flyql.Parse(in.Query)
		if perr != nil {
			return datasources.FieldErrors{"query": perr.Error()}, nil
		}
		root = res.Root
	}
	addr, err := decodeAddress(connData)
	if err != nil {
		return nil, err
	}
	cli, err := client.New(client.WithHost(addr))
	if err != nil {
		return nil, fmt.Errorf("docker: build client: %w", err)
	}
	defer cli.Close()

	fl := &follow{
		cli: cli, in: in, sink: sink, cols: cols, root: root,
		rules:   severity.Compile(src.SeverityRules),
		running: map[string]bool{},
		cursors: map[string]datasources.StreamCursor{},
		refused: map[string]bool{},
	}
	for k, v := range in.Cursors {
		fl.cursors[k] = v
	}
	if err := sink.Rows(ctx, "", readResult(nil, cols, streamFailures{})); err != nil {
		return nil, err
	}
	defer fl.wg.Wait()
	nameFilter := containerNameFilter(in.ContextColumns)
	ticker := time.NewTicker(followRelist)
	defer ticker.Stop()
	for {
		if err := fl.relist(ctx, nameFilter); err != nil && ctx.Err() == nil {
			if gerr := sink.Gap(ctx, datasources.TailGap{
				Reason:  datasources.GapStreamFailed,
				Message: "The containers could not be listed: " + err.Error(),
				From:    time.Now().UTC(),
				To:      time.Now().UTC(),
			}); gerr != nil {
				return nil, gerr
			}
		}
		select {
		case <-ctx.Done():
			return nil, nil
		case <-ticker.C:
		}
	}
}

func (fl *follow) relist(ctx context.Context, nameFilter []string) error {
	listed, err := fl.cli.ContainerList(ctx, client.ContainerListOptions{})
	if err != nil {
		return err
	}
	for _, c := range listed.Items {
		if !matchesNameFilter(c.Names, nameFilter) {
			continue
		}
		fl.mu.Lock()
		busy := fl.running[c.ID]
		count := len(fl.running)
		fl.mu.Unlock()
		if busy {
			continue
		}
		if fl.in.MaxTargets > 0 && count >= fl.in.MaxTargets {
			if !fl.refused[c.ID] {
				fl.refused[c.ID] = true
				now := time.Now().UTC()
				if err := fl.sink.Gap(ctx, datasources.TailGap{
					Reason:  datasources.GapTargetsLimit,
					Message: fmt.Sprintf("Container %s is not followed: the stream already follows %d containers, the most it may.", primaryName(c.Names), fl.in.MaxTargets),
					Stream:  c.ID,
					From:    now,
					To:      now,
				}); err != nil {
					return err
				}
			}
			continue
		}
		delete(fl.refused, c.ID)
		info := containerInfo{id: c.ID, names: c.Names, state: string(c.State), labels: c.Labels}
		fl.mu.Lock()
		fl.running[c.ID] = true
		fl.mu.Unlock()
		fl.wg.Add(1)
		go func() {
			defer fl.wg.Done()
			defer func() {
				fl.mu.Lock()
				delete(fl.running, info.id)
				fl.mu.Unlock()
			}()
			if err := fl.container(ctx, info); err != nil && ctx.Err() == nil {
				now := time.Now().UTC()
				_ = fl.sink.Gap(ctx, datasources.TailGap{
					Reason:  datasources.GapStreamFailed,
					Message: fmt.Sprintf("The log of container %s could not be read: %v. It is read again on the next try.", primaryName(info.names), err),
					Stream:  info.id,
					From:    now,
					To:      now,
				})
			}
		}()
	}
	return nil
}

func (fl *follow) cursor(id string) datasources.StreamCursor {
	fl.mu.Lock()
	defer fl.mu.Unlock()
	if c, ok := fl.cursors[id]; ok {
		return c
	}
	return datasources.StreamCursor{Time: fl.in.Start}
}

func (fl *follow) setCursor(id string, c datasources.StreamCursor) {
	fl.mu.Lock()
	if c.After(fl.cursors[id]) {
		fl.cursors[id] = c
	}
	fl.mu.Unlock()
}

func (fl *follow) container(ctx context.Context, info containerInfo) error {
	inspected, err := fl.cli.ContainerInspect(ctx, info.id, client.ContainerInspectOptions{})
	if err != nil {
		return err
	}
	tty := inspected.Container.Config != nil && inspected.Container.Config.Tty
	start := fl.cursor(info.id)
	stream, err := fl.cli.ContainerLogs(ctx, info.id, client.ContainerLogsOptions{
		ShowStdout: true,
		ShowStderr: true,
		Since:      fmt.Sprintf("%d.%09d", start.Time.Unix(), start.Time.Nanosecond()),
		Timestamps: true,
		Follow:     true,
	})
	if err != nil {
		return err
	}
	defer stream.Close()
	stop := context.AfterFunc(ctx, func() { _ = stream.Close() })
	defer stop()

	filter := datasources.NewCursorFilter(start)
	tracker := datasources.CursorTracker{Cursor: start}
	evaluator := flymatcher.NewEvaluator()
	lines := make(chan frameLine, followBatchMax)
	readErr := make(chan error, 1)
	go func() {
		defer close(lines)
		readErr <- readFrames(ctx, stream, tty, lines)
	}()

	var batch []dockerRow
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		res := readResult(batch, fl.cols, streamFailures{})
		batch = nil
		fl.setCursor(info.id, tracker.Cursor)
		return fl.sink.Rows(ctx, info.id, res)
	}
	timer := time.NewTimer(followBatchAge)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case line, ok := <-lines:
			if !ok {
				if err := flush(); err != nil {
					return err
				}
				err := <-readErr
				if ctx.Err() != nil || errors.Is(err, io.EOF) {
					return nil
				}
				return err
			}
			p := parseLogLine(line.line)
			if !p.OK || !filter.Keep(p.Time) {
				continue
			}
			tracker.Advance(p.Time)
			row := makeRow(info, line.stream, p, fl.rules)
			if fl.root != nil {
				match, err := evaluator.Evaluate(fl.root, flymatcher.NewRecord(row.data))
				if err != nil || !match {
					fl.setCursor(info.id, tracker.Cursor)
					continue
				}
			}
			batch = append(batch, row)
			if len(batch) >= followBatchMax {
				if err := flush(); err != nil {
					return err
				}
			}
		case <-timer.C:
			if err := flush(); err != nil {
				return err
			}
			timer.Reset(followBatchAge)
		}
	}
}

func readFrames(ctx context.Context, r io.Reader, tty bool, out chan<- frameLine) error {
	send := func(l frameLine) bool {
		select {
		case out <- l:
			return true
		case <-ctx.Done():
			return false
		}
	}
	br := bufio.NewReaderSize(r, 64*1024)
	if tty {
		for {
			line, err := br.ReadString('\n')
			if s := strings.TrimRight(line, "\r\n"); s != "" && !send(frameLine{stream: "stdout", line: s}) {
				return ctx.Err()
			}
			if err != nil {
				return err
			}
		}
	}
	header := make([]byte, 8)
	var joiner lineJoiner
	for {
		if _, err := io.ReadFull(br, header); err != nil {
			if errors.Is(err, io.EOF) {
				for _, l := range joiner.rest() {
					if !send(l) {
						return ctx.Err()
					}
				}
			}
			return err
		}
		size := binary.BigEndian.Uint32(header[4:8])
		if size > maxFrameBytes {
			return fmt.Errorf("docker: a log frame of %d bytes is too large", size)
		}
		payload := make([]byte, size)
		if _, err := io.ReadFull(br, payload); err != nil {
			return err
		}
		name := "stdout"
		if header[0] == 2 {
			name = "stderr"
		}
		for _, l := range joiner.add(name, string(payload)) {
			if !send(l) {
				return ctx.Err()
			}
		}
	}
}
