package kubernetes

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	flyql "github.com/iamtelescope/flyql/golang/v2"
	flymatcher "github.com/iamtelescope/flyql/golang/v2/matcher"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/domain/datasources/severity"
	"github.com/iamtelescope/telescope/internal/store"
)

const (
	followRelist      = 10 * time.Second
	followMaxLineSize = 1 << 20
)

type follow struct {
	helper  *kubeHelper
	src     datasources.SourceContext
	in      datasources.FollowInput
	sink    datasources.FollowSink
	cols    []datasources.ParsedColumn
	root    *flyql.Node
	cond    *flyql.Node
	rules   *severity.Extractor
	limit   int
	mu      sync.Mutex
	running map[string]bool
	cursors map[string]datasources.StreamCursor
	refused map[string]bool
	read    map[string]time.Time
	wg      sync.WaitGroup
}

func streamKey(s store.K8sPodContainer) string {
	return s.Context + "/" + s.Namespace + "/" + s.Pod + "/" + s.Container
}

func (k *kubernetesDS) Follow(ctx context.Context, src datasources.SourceContext, connData json.RawMessage, in datasources.FollowInput, sink datasources.FollowSink) (datasources.FieldErrors, error) {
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
	helper, err := k.buildHelper(src.ID, connData, src.Data, in.ContextColumns)
	if err != nil {
		return nil, err
	}
	if err := helper.validate(); err != nil {
		return nil, err
	}
	ctxSet := helper.scopedContexts()
	if len(ctxSet) == 0 {
		return nil, errors.New("No contexts available")
	}
	if pending := helper.pendingContexts(ctx, ctxSet); len(pending) > 0 {
		return nil, errMetadataNotReady(pending)
	}
	limit := in.MaxTargets
	if m := helper.params.maxStreams; m > 0 && (limit == 0 || m < limit) {
		limit = m
	}
	fl := &follow{
		helper: helper, src: src, in: in, sink: sink, cols: cols, root: root,
		cond:    streamCondition(root),
		rules:   severity.Compile(src.SeverityRules),
		limit:   limit,
		running: map[string]bool{},
		cursors: map[string]datasources.StreamCursor{},
		refused: map[string]bool{},
		read:    map[string]time.Time{},
	}
	for key, c := range in.Cursors {
		fl.cursors[key] = c
	}
	if err := sink.Rows(ctx, "", readResult(nil, cols, datasources.StreamFailures{})); err != nil {
		return nil, err
	}
	defer fl.wg.Wait()
	ticker := time.NewTicker(followRelist)
	defer ticker.Stop()
	for {
		if err := fl.relist(ctx); err != nil && ctx.Err() == nil {
			now := time.Now().UTC()
			if gerr := sink.Gap(ctx, datasources.TailGap{
				Reason:  datasources.GapStreamFailed,
				Message: "The pods could not be listed: " + err.Error(),
				From:    now,
				To:      now,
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

func (fl *follow) relist(ctx context.Context) error {
	fl.helper.getNamespaces(ctx)
	streams, _, err := fl.helper.matchPodContainers(ctx, 0)
	if err != nil {
		return err
	}
	streams = narrowStreams(streams, fl.cond)
	for _, s := range streams {
		key := streamKey(s)
		if !fl.wanted(key, s) {
			continue
		}
		fl.mu.Lock()
		busy := fl.running[key]
		count := len(fl.running)
		fl.mu.Unlock()
		if busy {
			continue
		}
		if fl.limit > 0 && count >= fl.limit {
			if !fl.refused[key] {
				fl.refused[key] = true
				now := time.Now().UTC()
				if err := fl.sink.Gap(ctx, datasources.TailGap{
					Reason:  datasources.GapTargetsLimit,
					Message: fmt.Sprintf("Container %s/%s/%s is not followed: the stream already follows %d containers, the most it may.", s.Namespace, s.Pod, s.Container, fl.limit),
					Stream:  key,
					From:    now,
					To:      now,
				}); err != nil {
					return err
				}
			}
			continue
		}
		delete(fl.refused, key)
		fl.mu.Lock()
		fl.running[key] = true
		fl.mu.Unlock()
		fl.wg.Add(1)
		go func(s store.K8sPodContainer) {
			defer fl.wg.Done()
			defer func() {
				fl.mu.Lock()
				delete(fl.running, key)
				fl.mu.Unlock()
			}()
			if err := fl.follow(ctx, key, s); err != nil && ctx.Err() == nil {
				message := fmt.Sprintf("The log of %s/%s/%s could not be read: %v. It is read again on the next try.", s.Namespace, s.Pod, s.Container, err)
				if podDeleted(err, s.Pod) {
					message = fmt.Sprintf("The log of %s/%s/%s could not be read: %v.", s.Namespace, s.Pod, s.Container, errPodDeleted(s.Namespace, s.Pod))
				}
				now := time.Now().UTC()
				_ = fl.sink.Gap(ctx, datasources.TailGap{
					Reason:  datasources.GapStreamFailed,
					Message: message,
					Stream:  key,
					From:    now,
					To:      now,
				})
			}
		}(s)
	}
	return nil
}

func (fl *follow) wanted(key string, s store.K8sPodContainer) bool {
	switch s.State {
	case store.K8sContainerRunning:
		return true
	case store.K8sContainerWaiting:
		return false
	case store.K8sContainerFinished:
		return fl.unread(key, s.FinishedAt)
	}
	return s.Phase == "Running"
}

func (fl *follow) unread(key string, finished *time.Time) bool {
	fl.mu.Lock()
	defer fl.mu.Unlock()
	last, done := fl.read[key]
	if finished == nil {
		return !done
	}
	if done && !finished.After(last) {
		return false
	}
	from := fl.in.Start
	if c, ok := fl.cursors[key]; ok {
		from = c.Time
	}
	return !endedBefore(finished, from)
}

func (fl *follow) markRead(key string, finished *time.Time) {
	var at time.Time
	if finished != nil {
		at = *finished
	}
	fl.mu.Lock()
	fl.read[key] = at
	fl.mu.Unlock()
}

func (fl *follow) follow(ctx context.Context, key string, s store.K8sPodContainer) error {
	if s.PreviousFinishedAt != nil && fl.unread(key, s.PreviousFinishedAt) {
		if err := fl.stream(ctx, key, s, true); err != nil && !noPreviousContainer(err) {
			return err
		}
		if ctx.Err() != nil {
			return nil
		}
		fl.markRead(key, s.PreviousFinishedAt)
	}
	err := fl.stream(ctx, key, s, false)
	if apierrors.IsBadRequest(err) {
		return nil
	}
	if err == nil && ctx.Err() == nil && s.State == store.K8sContainerFinished {
		fl.markRead(key, s.FinishedAt)
	}
	return err
}

func (fl *follow) cursor(key string) datasources.StreamCursor {
	fl.mu.Lock()
	defer fl.mu.Unlock()
	if c, ok := fl.cursors[key]; ok {
		return c
	}
	return datasources.StreamCursor{Time: fl.in.Start}
}

func (fl *follow) setCursor(key string, c datasources.StreamCursor) {
	fl.mu.Lock()
	if c.After(fl.cursors[key]) {
		fl.cursors[key] = c
	}
	fl.mu.Unlock()
}

type cursorRow struct {
	row    k8sRow
	cursor datasources.StreamCursor
}

func (fl *follow) stream(ctx context.Context, key string, s store.K8sPodContainer, previous bool) error {
	cs, err := fl.helper.cfg.clientForContext(s.Context)
	if err != nil {
		return err
	}
	start := fl.cursor(key)
	since := metav1.NewTime(start.Time.Truncate(time.Second))
	body, err := cs.CoreV1().Pods(s.Namespace).GetLogs(s.Pod, &corev1.PodLogOptions{
		Container:  s.Container,
		Timestamps: true,
		Follow:     !previous,
		Previous:   previous,
		SinceTime:  &since,
	}).Stream(ctx)
	if err != nil {
		return err
	}
	defer body.Close()
	stop := context.AfterFunc(ctx, func() { _ = body.Close() })
	defer stop()

	filter := datasources.NewCursorFilter(start)
	tracker := datasources.CursorTracker{Cursor: start}
	evaluator := flymatcher.NewEvaluator()
	labels, annotations := decodeStringMap(s.Labels), decodeStringMap(s.Annotations)
	rows := make(chan cursorRow, datasources.FollowBatchMax)
	readErr := make(chan error, 1)
	go func() {
		defer close(rows)
		reader := bufio.NewReaderSize(body, 64*1024)
		for {
			line, err := reader.ReadString('\n')
			if len(line) > followMaxLineSize {
				line = line[:followMaxLineSize]
			}
			if row, ok := fl.row(line, s, labels, annotations, filter, &tracker, evaluator); ok {
				select {
				case rows <- cursorRow{row: row, cursor: tracker.Cursor}:
				case <-ctx.Done():
					readErr <- nil
					return
				}
			} else {
				fl.setCursor(key, tracker.Cursor)
			}
			if err != nil {
				readErr <- err
				return
			}
		}
	}()
	if err := datasources.Batch(ctx, rows, func(batch []cursorRow) error {
		fl.setCursor(key, batch[len(batch)-1].cursor)
		out := make([]k8sRow, len(batch))
		for i, b := range batch {
			out[i] = b.row
		}
		return fl.sink.Rows(ctx, key, readResult(out, fl.cols, datasources.StreamFailures{}))
	}); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return nil
	}
	if err := <-readErr; err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}

func (fl *follow) row(line string, s store.K8sPodContainer, labels, annotations map[string]string, filter *datasources.CursorFilter, tracker *datasources.CursorTracker, evaluator *flymatcher.Evaluator) (k8sRow, bool) {
	line = strings.TrimRight(line, "\r\n")
	if line == "" {
		return k8sRow{}, false
	}
	parts := strings.SplitN(line, " ", 2)
	ts, ok := parseK8sTimestamp(parts[0])
	if !ok || !filter.Keep(ts) {
		return k8sRow{}, false
	}
	tracker.Advance(ts)
	message := ""
	if len(parts) > 1 {
		message = ansiEscape.ReplaceAllString(parts[1], "")
	}
	if message == "" {
		return k8sRow{}, false
	}
	data := entryToRowData(logEntry{
		context: s.Context, namespace: s.Namespace, pod: s.Pod, container: s.Container,
		timestamp: ts, message: message, node: s.Node,
		labels: labels, annotations: annotations, status: s.Phase,
	})
	sev := severityFor(data, fl.src.SeverityColumn, fl.rules, message)
	data["severity"] = severityValue(sev)
	if fl.root != nil {
		match, err := evaluator.Evaluate(fl.root, flymatcher.NewRecord(data))
		if err != nil || !match {
			return k8sRow{}, false
		}
	}
	return k8sRow{t: ts, severity: sev, message: message, data: data}, true
}
