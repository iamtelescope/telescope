package kubernetes

import (
	"context"
	"fmt"
	"io"
	"regexp"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/store"
)

type logEntry struct {
	context     string
	namespace   string
	pod         string
	container   string
	timestamp   time.Time
	message     string
	node        string
	labels      map[string]string
	annotations map[string]string
	status      string
}

var ansiEscape = regexp.MustCompile(`\x1B(?:[@-Z\\-_]|\[[0-?]*[ -/]*[@-~])`)

// Returns how many streams it set out to read alongside the entries: a caller
// that cannot tell an empty window from a failed read has no way to say which
// one the user is looking at.
func (h *kubeHelper) getLogs(ctx context.Context, streams []store.K8sPodContainer, window datasources.TimeRange) ([]logEntry, int) {
	var (
		mu  sync.Mutex
		all []logEntry
	)

	byContext := groupByContext(streams)
	ctxNames := map[string]struct{}{}
	for c := range byContext {
		ctxNames[c] = struct{}{}
	}

	h.forEachContext(ctxNames, 10, func(name string, cs *kubernetes.Clientset) {
		entries := h.logsForContext(ctx, cs, name, byContext[name], window)
		mu.Lock()
		all = append(all, entries...)
		mu.Unlock()
	})
	return all, len(streams)
}

type logTask struct {
	namespace string
	pod       string
	container string
	stream    store.K8sPodContainer
}

func (h *kubeHelper) logsForContext(ctx context.Context, cs *kubernetes.Clientset, contextName string, streams []store.K8sPodContainer, window datasources.TimeRange) []logEntry {
	tasks := make([]logTask, 0, len(streams))
	for _, s := range streams {
		tasks = append(tasks, logTask{
			namespace: s.Namespace,
			pod:       s.Pod,
			container: s.Container,
			stream:    s,
		})
	}

	limit := h.params.maxConcurrent
	if limit <= 0 {
		limit = 20
	}
	sem := make(chan struct{}, limit)
	var wg sync.WaitGroup
	var mu sync.Mutex
	out := make([]logEntry, 0)

	for _, t := range tasks {
		wg.Add(1)
		sem <- struct{}{}
		go func(t logTask) {
			defer wg.Done()
			defer func() { <-sem }()
			entries := h.fetchContainerLogs(ctx, cs, contextName, t, window)
			if len(entries) == 0 {
				return
			}
			mu.Lock()
			out = append(out, entries...)
			mu.Unlock()
		}(t)
	}
	wg.Wait()
	return out
}

func (h *kubeHelper) fetchContainerLogs(ctx context.Context, cs *kubernetes.Clientset, contextName string, t logTask, window datasources.TimeRange) []logEntry {
	raw, err := h.readPodLog(ctx, cs, t, window, false)
	if err != nil {
		h.storeError("get_logs", fmt.Sprintf("%s/%s/%s: %v", t.namespace, t.pod, t.container, err))
		return nil
	}

	if raw == "" && (t.stream.Phase == "Succeeded" || t.stream.Phase == "Failed" || t.stream.Phase == "Error") {
		prev, perr := h.readPodLog(ctx, cs, t, window, true)
		switch {
		case perr == nil:
			raw = prev
		case !noPreviousContainer(perr):
			// For a terminated container with nothing in its current log, the
			// previous instance is the content. A read of it that failed used
			// to be dropped here, so the container came back looking empty.
			h.storeError("get_logs", fmt.Sprintf("%s/%s/%s (previous instance): %v",
				t.namespace, t.pod, t.container, perr))
			return nil
		}
	}
	if raw == "" {
		return nil
	}

	entries := make([]logEntry, 0)
	for _, line := range strings.Split(raw, "\n") {
		if line == "" {
			continue
		}

		parts := strings.SplitN(line, " ", 2)
		ts, ok := parseK8sTimestamp(parts[0])
		if !ok {
			continue
		}
		if !window.Contains(ts) {
			continue
		}
		message := ""
		if len(parts) > 1 {
			message = parts[1]
		}
		message = ansiEscape.ReplaceAllString(message, "")
		if message == "" {
			continue
		}
		entries = append(entries, logEntry{
			context:     contextName,
			namespace:   t.namespace,
			pod:         t.pod,
			container:   t.container,
			timestamp:   ts,
			message:     message,
			node:        t.stream.Node,
			labels:      decodeStringMap(t.stream.Labels),
			annotations: decodeStringMap(t.stream.Annotations),
			status:      t.stream.Phase,
		})
	}
	return entries
}

func (h *kubeHelper) readPodLog(ctx context.Context, cs *kubernetes.Clientset, t logTask, window datasources.TimeRange, previous bool) (string, error) {
	since := metav1.NewTime(time.Unix(window.FromSecondFloor(), 0).UTC())
	opts := &corev1.PodLogOptions{
		Container:  t.container,
		Timestamps: true,
		Previous:   previous,
		SinceTime:  &since,
	}
	stream, err := cs.CoreV1().Pods(t.namespace).GetLogs(t.pod, opts).Stream(ctx)
	if err != nil {
		return "", err
	}
	defer stream.Close()
	b, err := io.ReadAll(stream)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func parseK8sTimestamp(s string) (time.Time, bool) {
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

// A terminated container that never restarted has no previous instance, and
// the API says so with a 400. Counting that as a failure would mark every such
// container unreadable, which is most of them. Anything else -- a timeout, a
// refused connection, a permission error -- is a read that failed, and the
// difference is the whole point: one is the expected answer, the other is the
// reason the user is looking at an empty container.
func noPreviousContainer(err error) bool {
	return apierrors.IsBadRequest(err) || apierrors.IsNotFound(err)
}
