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

	streams = streamsSince(streams, window.From)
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
	previous, failure := "", error(nil)
	if at := t.stream.PreviousFinishedAt; at != nil && !endedBefore(at, window.From) {
		raw, err := h.readPodLog(ctx, cs, t, window, true)
		switch {
		case err == nil:
			previous = raw
		case !noPreviousContainer(err):
			failure = fmt.Errorf("%s (previous instance): %w", t.name(), err)
		}
	}

	current, err := h.readPodLog(ctx, cs, t, window, false)
	switch {
	case err == nil, apierrors.IsBadRequest(err):
	case podDeleted(err, t.pod):
		failure = errPodDeleted(t.namespace, t.pod)
	default:
		failure = fmt.Errorf("%s: %w", t.name(), err)
	}
	if failure != nil {
		h.storeError("get_logs", failure.Error())
	}

	if sameLog(previous, current) {
		previous = ""
	}
	return append(t.entries(contextName, previous, window), t.entries(contextName, current, window)...)
}

func (t logTask) name() string {
	return t.namespace + "/" + t.pod + "/" + t.container
}

func (t logTask) entries(contextName, raw string, window datasources.TimeRange) []logEntry {
	if raw == "" {
		return nil
	}
	labels, annotations := decodeStringMap(t.stream.Labels), decodeStringMap(t.stream.Annotations)
	var entries []logEntry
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
			labels:      labels,
			annotations: annotations,
			status:      t.stream.Phase,
		})
	}
	return entries
}

const logFinishSlack = 5 * time.Second

func endedBefore(at *time.Time, from time.Time) bool {
	return at != nil && at.Add(logFinishSlack).Before(from)
}

func streamsSince(streams []store.K8sPodContainer, from time.Time) []store.K8sPodContainer {
	out := make([]store.K8sPodContainer, 0, len(streams))
	for _, s := range streams {
		switch s.State {
		case store.K8sContainerWaiting:
			continue
		case store.K8sContainerFinished:
			if endedBefore(s.FinishedAt, from) {
				continue
			}
		}
		out = append(out, s)
	}
	return out
}

func sameLog(a, b string) bool {
	first, _, _ := strings.Cut(a, "\n")
	other, _, _ := strings.Cut(b, "\n")
	return first != "" && first == other
}

func podDeleted(err error, pod string) bool {
	return apierrors.IsNotFound(err) && strings.Contains(err.Error(), fmt.Sprintf("pods %q not found", pod))
}

func errPodDeleted(namespace, pod string) error {
	return fmt.Errorf("the pod %s/%s was deleted, and Kubernetes does not keep the logs of a deleted pod", namespace, pod)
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

// A container whose previous instance is gone from the node has nothing to
// read, and the API says so with a 400. Anything else -- a timeout, a
// refused connection, a permission error -- is a read that failed, and the
// difference is the whole point: one is the expected answer, the other is the
// reason the user is looking at an empty container.
func noPreviousContainer(err error) bool {
	return apierrors.IsBadRequest(err) || apierrors.IsNotFound(err)
}
