package kubernetes

import (
	"context"
	"errors"
	"log/slog"
	"math/rand"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/cache"

	flyql "github.com/iamtelescope/flyql/golang/v2"
	flymatcher "github.com/iamtelescope/flyql/golang/v2/matcher"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/store"
)

const (
	pollerFlushInterval    = 2 * time.Second
	pollerWatchPageSize    = 500
	pollerBackoffMin       = time.Second
	pollerBackoffMax       = 15 * time.Minute
	pollerBackoffFactor    = 2.0
	pollerHealthyResetTime = 2 * time.Minute
	pollerStartSlotMax     = 2 * time.Minute
)

type pollerParams struct {
	namespaceLabelSelector string
	namespaceFieldSelector string
	namespaceAST           *flyql.Node

	podLabelSelector string
	podFieldSelector string
}

type ctxWorker struct {
	sourceID   int64
	source     string
	kctx       string
	generation string
	fence      store.LeaseFence
	cfg        *kubeConfig
	params     pollerParams
	st         store.Store
	logger     *slog.Logger
	startSem   chan struct{}

	releaseOnce sync.Once
	release     func()

	stats *pollStats

	mu     sync.Mutex
	synced bool
}

func newCtxWorker(sourceID int64, source, kctx, generation string, cfg *kubeConfig, params pollerParams, st store.Store, fence store.LeaseFence, logger *slog.Logger, startSem chan struct{}) *ctxWorker {
	return &ctxWorker{
		sourceID:   sourceID,
		source:     source,
		kctx:       kctx,
		generation: generation,
		fence:      fence,
		cfg:        cfg,
		params:     params,
		st:         st,
		logger:     logger.With("source_id", sourceID, "context", kctx),
		startSem:   startSem,
		stats:      &pollStats{},
	}
}

func (w *ctxWorker) acquireStartSlot(ctx context.Context) bool {
	if w.startSem == nil {
		return true
	}
	select {
	case w.startSem <- struct{}{}:
	case <-ctx.Done():
		return false
	}
	w.release = func() { <-w.startSem }
	time.AfterFunc(pollerStartSlotMax, w.releaseStartSlot)
	return true
}

func (w *ctxWorker) releaseStartSlot() {
	w.releaseOnce.Do(func() {
		if w.release != nil {
			w.release()
		}
	})
}

func (w *ctxWorker) run(ctx context.Context) {
	defer w.releaseStartSlot()
	defer w.forgetMetrics()

	w.setState(ctx, store.K8sContextStateSyncing, nil, "")

	cs, err := w.cfg.buildClient(w.kctx)
	if err != nil {
		w.logger.LogAttrs(ctx, slog.LevelWarn, "kubernetes poller: client build failed",
			slog.String("error", err.Error()))
		w.setState(ctx, store.K8sContextStateError, nil, (&clientBuildError{err: err}).Error())
		return
	}

	if !w.acquireStartSlot(ctx) {
		return
	}

	podWr := newPodWriter(ctx, w.st, w.fence, w.sourceID, w.kctx, func() {
		w.mu.Lock()
		w.synced = true
		w.mu.Unlock()
		w.releaseStartSlot()
		now := time.Now().UTC()
		w.setState(ctx, store.K8sContextStateReady, &now, "")
	})
	nsWr := newNamespaceWriter(ctx, w.st, w.fence, w.sourceID, w.kctx, w.keepNamespace())
	podWr.stats, nsWr.stats = w.stats, w.stats

	var wg sync.WaitGroup
	wg.Add(3)
	go func() { defer wg.Done(); w.flushLoop(ctx, podWr, nsWr) }()
	go func() { defer wg.Done(); w.reflectLoop(ctx, "namespaces", cs, nsWr, false) }()
	go func() { defer wg.Done(); w.reflectLoop(ctx, "pods", cs, podWr, true) }()
	wg.Wait()
}

func (w *ctxWorker) reflectLoop(ctx context.Context, resource string, cs *kubernetes.Clientset, rs cache.ReflectorStore, reportState bool) {
	var (
		expected any = &corev1.Pod{}
		modifier     = func(o *metav1.ListOptions) {
			o.LabelSelector = w.params.podLabelSelector
			o.FieldSelector = w.params.podFieldSelector
		}
	)
	if resource == "namespaces" {
		expected = &corev1.Namespace{}
		modifier = func(o *metav1.ListOptions) {
			o.LabelSelector = w.params.namespaceLabelSelector
			o.FieldSelector = w.params.namespaceFieldSelector
		}
	}

	lw := cache.NewFilteredListWatchFromClient(
		cs.CoreV1().RESTClient(), resource, metav1.NamespaceAll, modifier)

	reflector := cache.NewReflectorWithOptions(lw, expected, rs, cache.ReflectorOptions{
		Name: "telescope/" + resource,
	})
	reflector.WatchListPageSize = pollerWatchPageSize

	backoff := pollerBackoffMin
	failures := 0
	for ctx.Err() == nil {
		start := time.Now()
		err := reflector.ListAndWatchWithContext(ctx)
		if ctx.Err() != nil {
			return
		}
		if reportState {
			w.releaseStartSlot()
		}
		if time.Since(start) > pollerHealthyResetTime {
			backoff = pollerBackoffMin
			failures = 0
		}

		failures++
		if err != nil {
			pollerWatchFailures.WithLabelValues(w.source, w.kctx, resource).Inc()
			w.stats.watchFailed()
			w.logReflectorError(ctx, resource, err, failures)
			if reportState {
				w.setState(ctx, w.failureState(), nil, datasources.HideAddress(err).Error())
			}
		}

		if !sleepCtx(ctx, jitter(backoff)) {
			return
		}
		backoff = time.Duration(float64(backoff) * pollerBackoffFactor)
		if backoff > pollerBackoffMax {
			backoff = pollerBackoffMax
		}
	}
}

func (w *ctxWorker) failureState() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.synced {
		return store.K8sContextStateDegraded
	}
	return store.K8sContextStateError
}

func (w *ctxWorker) logReflectorError(ctx context.Context, resource string, err error, failures int) {
	level := slog.LevelDebug
	if failures <= 3 {
		level = slog.LevelWarn
	}
	w.logger.LogAttrs(ctx, level, "kubernetes poller: list/watch failed",
		slog.String("resource", resource),
		slog.Int("consecutive_failures", failures),
		slog.String("error", err.Error()))
}

func (w *ctxWorker) flushLoop(ctx context.Context, podWr *podWriter, nsWr *namespaceWriter) {
	ticker := time.NewTicker(pollerFlushInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			nsErr, podErr := nsWr.flush(), podWr.flush()
			if errors.Is(nsErr, store.ErrLeaseLost) || errors.Is(podErr, store.ErrLeaseLost) {
				w.logger.LogAttrs(ctx, slog.LevelWarn, "kubernetes poller: lease no longer held, writes stopped")
				return
			}
			if err := nsErr; err != nil {
				pollerFlushFailures.WithLabelValues(w.source, w.kctx, "namespaces").Inc()
				w.stats.writeFailed()
				w.logger.LogAttrs(ctx, slog.LevelWarn, "kubernetes poller: namespace flush failed",
					slog.String("error", err.Error()))
			}
			if err := podErr; err != nil {
				pollerFlushFailures.WithLabelValues(w.source, w.kctx, "pods").Inc()
				w.stats.writeFailed()
				w.logger.LogAttrs(ctx, slog.LevelWarn, "kubernetes poller: pod flush failed",
					slog.String("error", err.Error()))
			}
		}
	}
}

func (w *ctxWorker) keepNamespace() func(*corev1.Namespace) bool {
	if w.params.namespaceAST == nil {
		return nil
	}
	return func(ns *corev1.Namespace) bool {
		ok, err := flymatcher.NewEvaluator().Evaluate(
			w.params.namespaceAST, flymatcher.NewRecord(objToMap(ns)))
		if err != nil {
			return false
		}
		return ok
	}
}

func (w *ctxWorker) setState(ctx context.Context, state string, syncedAt *time.Time, errMsg string) {
	if ctx.Err() != nil {
		return
	}
	w.reportState(state, syncedAt)
	err := w.st.WithLease(ctx, w.fence, func(tx store.Store) error {
		return tx.UpsertK8sContextState(ctx, store.K8sContextState{
			SourceID:   w.sourceID,
			Context:    w.kctx,
			State:      state,
			SyncedAt:   syncedAt,
			Error:      errMsg,
			Generation: w.generation,
		})
	})
	if err != nil {
		w.logger.LogAttrs(ctx, slog.LevelWarn, "kubernetes poller: context state write failed",
			slog.String("error", err.Error()))
	}
}

func jitter(d time.Duration) time.Duration {
	return d + time.Duration(rand.Int63n(int64(d/2)+1))
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
