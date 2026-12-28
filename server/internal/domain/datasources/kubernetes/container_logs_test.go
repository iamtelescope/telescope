package kubernetes

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/store"
)

var logBase = time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)

func at(seconds int) *time.Time {
	t := logBase.Add(time.Duration(seconds) * time.Second)
	return &t
}

func logText(from int, words ...string) string {
	var b strings.Builder
	for i, w := range words {
		fmt.Fprintf(&b, "%s %s\n", at(from+i).Format(time.RFC3339Nano), w)
	}
	return b.String()
}

type logAnswer struct {
	code int
	body string
}

type logServer struct {
	mu       sync.Mutex
	answers  map[string]logAnswer
	requests []string
}

func (l *logServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	key := r.URL.Query().Get("container")
	if r.URL.Query().Get("previous") == "true" {
		key += "/previous"
	}
	l.mu.Lock()
	l.requests = append(l.requests, key)
	answer, ok := l.answers[key]
	l.mu.Unlock()
	if !ok {
		answer = logAnswer{http.StatusBadRequest, statusBody(400, "BadRequest", "no such log")}
	}
	if answer.code != 0 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(answer.code)
	}
	_, _ = w.Write([]byte(answer.body))
}

func statusBody(code int, reason, message string) string {
	return fmt.Sprintf(`{"kind":"Status","apiVersion":"v1","status":"Failure","message":%q,"reason":%q,"code":%d}`, message, reason, code)
}

func podGone() logAnswer {
	return logAnswer{http.StatusNotFound, statusBody(404, "NotFound", `pods "api-1" not found`)}
}

func logHelper(t *testing.T, answers map[string]logAnswer) (*kubeHelper, *logServer) {
	t.Helper()
	l := &logServer{answers: answers}
	server := httptest.NewServer(l)
	t.Cleanup(server.Close)
	conn, err := decodeConnData(kubeconfigData(t, "", map[string]*fakeCluster{"ctx-a": {server: server}}))
	require.NoError(t, err)
	cfg, err := newConfigFromConn(conn)
	require.NoError(t, err)
	h, err := newKubeHelper(cfg, helperParams{maxConcurrent: 4})
	require.NoError(t, err)
	return h, l
}

func container(name, state string, finished, previous *time.Time) store.K8sPodContainer {
	return store.K8sPodContainer{
		Context: "ctx-a", Namespace: "default", Pod: "api-1", Container: name, Phase: "Running",
		State: state, FinishedAt: finished, PreviousFinishedAt: previous,
	}
}

func messages(entries []logEntry) []string {
	out := []string{}
	for _, e := range entries {
		out = append(out, e.message)
	}
	return out
}

func TestGetLogs_ReadsWhatKubernetesStillHas(t *testing.T) {
	window := datasources.TimeRange{From: *at(0), To: *at(100)}
	first, second := logText(1, "start", "panic"), logText(10, "start again")
	for _, tc := range []struct {
		name      string
		container store.K8sPodContainer
		answers   map[string]logAnswer
		messages  []string
		requests  []string
		attempted int
		failure   string
	}{
		{
			name:      "the run before a restart, then the current one",
			container: container("app", store.K8sContainerRunning, nil, at(3)),
			answers:   map[string]logAnswer{"app/previous": {body: first}, "app": {body: second}},
			messages:  []string{"start", "panic", "start again"},
			requests:  []string{"app/previous", "app"}, attempted: 1,
		},
		{
			name:      "one log behind both answers is shown once",
			container: container("app", store.K8sContainerRunning, nil, at(3)),
			answers:   map[string]logAnswer{"app/previous": {body: first}, "app": {body: first}},
			messages:  []string{"start", "panic"},
			requests:  []string{"app/previous", "app"}, attempted: 1,
		},
		{
			name:      "a run that ended before the window is not asked for",
			container: container("app", store.K8sContainerRunning, nil, at(-60)),
			answers:   map[string]logAnswer{"app": {body: second}},
			messages:  []string{"start again"},
			requests:  []string{"app"}, attempted: 1,
		},
		{
			name:      "a container that ended before the window is not read",
			container: container("init", store.K8sContainerFinished, at(-60), nil),
			messages:  []string{},
		},
		{
			name:      "a container that never started is not read",
			container: container("app", store.K8sContainerWaiting, nil, nil),
			messages:  []string{},
		},
		{
			name:      "a container that has not started yet is not a failure",
			container: container("app", "", nil, nil),
			messages:  []string{},
			requests:  []string{"app"}, attempted: 1,
		},
		{
			name:      "a previous run that is gone from the node is not a failure",
			container: container("app", store.K8sContainerRunning, nil, at(3)),
			answers:   map[string]logAnswer{"app": {body: second}},
			messages:  []string{"start again"},
			requests:  []string{"app/previous", "app"}, attempted: 1,
		},
		{
			name:      "a previous run that cannot be read keeps the current one",
			container: container("app", store.K8sContainerRunning, nil, at(3)),
			answers: map[string]logAnswer{
				"app/previous": {http.StatusForbidden, statusBody(403, "Forbidden", "no access")},
				"app":          {body: second},
			},
			messages: []string{"start again"},
			requests: []string{"app/previous", "app"}, attempted: 1,
			failure: "previous instance",
		},
		{
			name:      "a deleted pod is named as deleted",
			container: container("app", store.K8sContainerRunning, nil, at(3)),
			answers:   map[string]logAnswer{"app/previous": podGone(), "app": podGone()},
			messages:  []string{},
			requests:  []string{"app/previous", "app"}, attempted: 1,
			failure: "the pod default/api-1 was deleted",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, l := logHelper(t, tc.answers)
			entries, attempted := h.getLogs(t.Context(), []store.K8sPodContainer{tc.container}, window)
			assert.Equal(t, tc.messages, messages(entries))
			assert.Equal(t, tc.attempted, attempted)
			assert.Equal(t, tc.requests, l.requests)
			failed, reason := h.logReadFailures()
			if tc.failure == "" {
				assert.Zero(t, failed, reason)
				return
			}
			assert.Equal(t, 1, failed, "one container is one failure")
			assert.Contains(t, reason, tc.failure)
		})
	}
}

type followRows struct {
	mu   sync.Mutex
	rows []string
}

func (f *followRows) Rows(_ context.Context, _ string, res datasources.ReadResult) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range res.Rows {
		f.rows = append(f.rows, r.Time.Format("05"))
	}
	return nil
}

func (f *followRows) Gap(context.Context, datasources.TailGap) error { return nil }

func TestFollow_ReadsEachRunOnce(t *testing.T) {
	h, l := logHelper(t, map[string]logAnswer{"app": {body: logText(1, "a", "b")}})
	sink := &followRows{}
	fl := &follow{
		helper: h, sink: sink, in: datasources.FollowInput{Start: *at(0)},
		cursors: map[string]datasources.StreamCursor{}, read: map[string]time.Time{},
	}
	step := func(c store.K8sPodContainer) {
		t.Helper()
		key := streamKey(c)
		if fl.wanted(key, c) {
			require.NoError(t, fl.follow(t.Context(), key, c))
		}
	}

	assert.False(t, fl.wanted("x", container("app", store.K8sContainerWaiting, nil, nil)))
	assert.False(t, fl.wanted("x", container("app", store.K8sContainerFinished, at(-60), nil)), "it ended before the stream began")

	short := container("app", store.K8sContainerFinished, at(2), nil)
	short.Phase = "Succeeded"
	step(short)
	assert.Equal(t, []string{"01", "02"}, sink.rows, "a job that ended between two looks is read")
	step(short)
	assert.Equal(t, []string{"app"}, l.requests, "and it is not read again")

	l.answers["app/previous"] = logAnswer{body: logText(5, "c", "d")}
	l.answers["app"] = logAnswer{body: logText(9, "e")}
	step(container("app", store.K8sContainerRunning, nil, at(6)))
	assert.Equal(t, []string{"01", "02", "05", "06", "09"}, sink.rows, "the run between two looks comes before the current one")
	step(container("app", store.K8sContainerRunning, nil, at(6)))
	assert.Equal(t, []string{"app", "app/previous", "app", "app"}, l.requests)
	assert.Len(t, sink.rows, 5)
}

func TestFollow_AsksOnceForALogThatIsGone(t *testing.T) {
	for name, finished := range map[string]*time.Time{"with a finish time": at(2), "without a finish time": nil} {
		t.Run(name, func(t *testing.T) {
			h, l := logHelper(t, nil)
			sink := &followRows{}
			fl := &follow{
				helper: h, sink: sink, in: datasources.FollowInput{Start: *at(0)},
				cursors: map[string]datasources.StreamCursor{}, read: map[string]time.Time{},
			}
			gone := container("app", store.K8sContainerFinished, finished, nil)
			key := streamKey(gone)
			require.True(t, fl.wanted(key, gone))
			require.NoError(t, fl.follow(t.Context(), key, gone))
			assert.False(t, fl.wanted(key, gone), "the log of a finished container does not come back")
			assert.Equal(t, []string{"app"}, l.requests)

			l.mu.Lock()
			l.answers = map[string]logAnswer{"app": {body: logText(5, "a")}}
			l.mu.Unlock()
			again := container("app", store.K8sContainerFinished, at(6), nil)
			require.True(t, fl.wanted(key, again), "a later run is read")
			require.NoError(t, fl.follow(t.Context(), key, again))
			assert.Equal(t, []string{"05"}, sink.rows)
		})
	}
}

func TestFollow_AsksAgainForAContainerThatStarts(t *testing.T) {
	h, _ := logHelper(t, nil)
	fl := &follow{
		helper: h, sink: &followRows{}, in: datasources.FollowInput{Start: *at(0)},
		cursors: map[string]datasources.StreamCursor{}, read: map[string]time.Time{},
	}
	starting := container("app", "", nil, nil)
	key := streamKey(starting)
	require.NoError(t, fl.follow(t.Context(), key, starting))
	assert.True(t, fl.wanted(key, starting))
	assert.True(t, fl.wanted(key, container("app", store.K8sContainerFinished, nil, nil)))
}

func TestProjectPod_EveryKindOfContainerWithItsState(t *testing.T) {
	ended := func(s int) *corev1.ContainerStateTerminated {
		return &corev1.ContainerStateTerminated{FinishedAt: metav1.NewTime(*at(s))}
	}
	running := corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}
	waiting := corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{}}
	pod := &corev1.Pod{
		Spec: corev1.PodSpec{
			InitContainers: []corev1.Container{{Name: "a-init"}, {Name: "b-sidecar"}},
			Containers:     []corev1.Container{{Name: "c-restarted"}, {Name: "d-backoff"}, {Name: "e-waiting"}, {Name: "f-unknown"}},
			EphemeralContainers: []corev1.EphemeralContainer{
				{EphemeralContainerCommon: corev1.EphemeralContainerCommon{Name: "g-debug"}},
			},
		},
		Status: corev1.PodStatus{
			InitContainerStatuses: []corev1.ContainerStatus{
				{Name: "a-init", State: corev1.ContainerState{Terminated: ended(1)}},
				{Name: "b-sidecar", State: running},
			},
			ContainerStatuses: []corev1.ContainerStatus{
				{Name: "c-restarted", State: running, LastTerminationState: corev1.ContainerState{Terminated: ended(2)}},
				{Name: "d-backoff", State: waiting, LastTerminationState: corev1.ContainerState{Terminated: ended(3)}},
				{Name: "e-waiting", State: waiting},
			},
			EphemeralContainerStatuses: []corev1.ContainerStatus{{Name: "g-debug", State: running}},
		},
	}
	got := projectPod(pod)
	assert.Equal(t, []store.K8sContainer{
		{Name: "a-init", State: store.K8sContainerFinished, FinishedAt: at(1)},
		{Name: "b-sidecar", State: store.K8sContainerRunning},
		{Name: "c-restarted", State: store.K8sContainerRunning, PreviousFinishedAt: at(2)},
		{Name: "d-backoff", State: store.K8sContainerFinished, FinishedAt: at(3)},
		{Name: "e-waiting", State: store.K8sContainerWaiting},
		{Name: "f-unknown"},
		{Name: "g-debug", State: store.K8sContainerRunning},
	}, got.Containers)

	pod.Status.ContainerStatuses[0].LastTerminationState.Terminated = ended(4)
	assert.NotEqual(t, got.RowHash, projectPod(pod).RowHash, "a restart must reach the cache")
}

func TestUpsertK8sPods_KeepsTheStateOfAContainer(t *testing.T) {
	s := cacheTestStore(t)
	id := seedCachedSource(t, s, store.K8sContextStateReady)
	pod := podWithContainers("api-7d9f8b6c4-x2klm", "Running")
	pod.Containers = []store.K8sContainer{
		{Name: "app", State: store.K8sContainerRunning, PreviousFinishedAt: at(1)},
		{Name: "init", State: store.K8sContainerFinished, FinishedAt: at(2)},
	}
	require.NoError(t, s.UpsertK8sPods(t.Context(), id, "ctx-a", []store.K8sPod{pod}))

	rows, _, err := newCacheHelper(t, s, id).matchPodContainers(t.Context(), 0)
	require.NoError(t, err)
	require.Len(t, rows, 2)
	assert.Equal(t, store.K8sContainerRunning, rows[0].State)
	assert.Nil(t, rows[0].FinishedAt)
	assert.True(t, at(1).Equal(*rows[0].PreviousFinishedAt))
	assert.Equal(t, store.K8sContainerFinished, rows[1].State)
	assert.True(t, at(2).Equal(*rows[1].FinishedAt))
	assert.Nil(t, rows[1].PreviousFinishedAt)
}
