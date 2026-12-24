package kubernetes

import (
	"context"
	"sync"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/tools/cache"

	"github.com/iamtelescope/telescope/internal/store"
)

type podWriter struct {
	ctx      context.Context
	st       store.Store
	fence    store.LeaseFence
	sourceID int64
	kctx     string
	onSynced func()
	stats    *pollStats

	writeMu sync.Mutex

	mu      sync.Mutex
	pending map[store.K8sPodKey]*store.K8sPod
}

func newPodWriter(ctx context.Context, st store.Store, fence store.LeaseFence, sourceID int64, kctx string, onSynced func()) *podWriter {
	return &podWriter{
		ctx:      ctx,
		st:       st,
		fence:    fence,
		sourceID: sourceID,
		kctx:     kctx,
		onSynced: onSynced,
		pending:  map[store.K8sPodKey]*store.K8sPod{},
	}
}

func (w *podWriter) Add(obj any) error    { return w.stage(obj, false) }
func (w *podWriter) Update(obj any) error { return w.stage(obj, false) }
func (w *podWriter) Delete(obj any) error { return w.stage(obj, true) }
func (w *podWriter) Resync() error        { return nil }

func (w *podWriter) stage(obj any, deleted bool) error {
	pod, ok := podFromEvent(obj)
	if !ok {
		return nil
	}
	w.stats.event()
	key := store.K8sPodKey{Namespace: pod.Namespace, Name: pod.Name}
	w.mu.Lock()
	defer w.mu.Unlock()
	if deleted {
		w.pending[key] = nil
		return nil
	}
	p := projectPod(pod)
	w.pending[key] = &p
	return nil
}

func (w *podWriter) Replace(list []any, _ string) error {
	w.stats.event()
	w.writeMu.Lock()
	defer w.writeMu.Unlock()

	pods := make([]store.K8sPod, 0, len(list))
	for _, obj := range list {
		if pod, ok := podFromEvent(obj); ok {
			pods = append(pods, projectPod(pod))
		}
	}

	w.mu.Lock()
	w.pending = map[store.K8sPodKey]*store.K8sPod{}
	w.mu.Unlock()

	if err := w.st.WithLease(w.ctx, w.fence, func(tx store.Store) error {
		return tx.ReplaceK8sContextPods(w.ctx, w.sourceID, w.kctx, pods)
	}); err != nil {
		return err
	}
	if w.onSynced != nil {
		w.onSynced()
	}
	return nil
}

func (w *podWriter) flush() error {
	w.writeMu.Lock()
	defer w.writeMu.Unlock()

	counters, counted := w.stats.take()
	w.mu.Lock()
	if len(w.pending) == 0 && !counted {
		w.mu.Unlock()
		return nil
	}
	pending := w.pending
	w.pending = map[store.K8sPodKey]*store.K8sPod{}
	w.mu.Unlock()

	upserts := make([]store.K8sPod, 0, len(pending))
	deletes := make([]store.K8sPodKey, 0)
	for key, pod := range pending {
		if pod == nil {
			deletes = append(deletes, key)
			continue
		}
		upserts = append(upserts, *pod)
	}

	if err := w.st.WithLease(w.ctx, w.fence, func(tx store.Store) error {
		if err := tx.UpsertK8sPods(w.ctx, w.sourceID, w.kctx, upserts); err != nil {
			return err
		}
		if err := tx.DeleteK8sPods(w.ctx, w.sourceID, w.kctx, deletes); err != nil {
			return err
		}
		if !counted {
			return nil
		}
		return tx.AddK8sContextCounters(w.ctx, w.sourceID, w.kctx, counters)
	}); err != nil {
		w.stats.putBack(counters)
		w.requeue(pending)
		return err
	}
	return nil
}

// A batch is taken out of `pending` before it is written, so a failed write
// used to end with the events simply gone: the reflector had already handed
// them over, the next flush found nothing, and a pod that appeared or was
// deleted stayed wrong until an unrelated relist happened to correct it. The
// source went on reporting itself healthy throughout.
//
// Putting the batch back makes the next tick retry it. Re-sending an upsert
// that did land is harmless -- the row hash matches and it is skipped -- so
// the whole batch goes back rather than only the part that failed.
//
// Events staged while the write was in flight are newer than what is being
// returned and win: for a key that already has one, the old event is dropped.
func (w *podWriter) requeue(batch map[store.K8sPodKey]*store.K8sPod) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for key, pod := range batch {
		if _, newer := w.pending[key]; newer {
			continue
		}
		w.pending[key] = pod
	}
}

func podFromEvent(obj any) (*corev1.Pod, bool) {
	switch v := obj.(type) {
	case *corev1.Pod:
		return v, true
	case cache.DeletedFinalStateUnknown:
		pod, ok := v.Obj.(*corev1.Pod)
		return pod, ok
	default:
		return nil, false
	}
}

type namespaceWriter struct {
	ctx      context.Context
	st       store.Store
	fence    store.LeaseFence
	sourceID int64
	kctx     string
	keep     func(*corev1.Namespace) bool
	stats    *pollStats

	writeMu sync.Mutex

	mu      sync.Mutex
	pending map[string]bool
}

func newNamespaceWriter(ctx context.Context, st store.Store, fence store.LeaseFence, sourceID int64, kctx string, keep func(*corev1.Namespace) bool) *namespaceWriter {
	return &namespaceWriter{
		ctx:      ctx,
		st:       st,
		fence:    fence,
		sourceID: sourceID,
		kctx:     kctx,
		keep:     keep,
		pending:  map[string]bool{},
	}
}

func (w *namespaceWriter) Add(obj any) error    { return w.stage(obj, false) }
func (w *namespaceWriter) Update(obj any) error { return w.stage(obj, false) }
func (w *namespaceWriter) Delete(obj any) error { return w.stage(obj, true) }
func (w *namespaceWriter) Resync() error        { return nil }

func (w *namespaceWriter) stage(obj any, deleted bool) error {
	ns, ok := namespaceFromEvent(obj)
	if !ok {
		return nil
	}
	w.stats.event()
	present := !deleted && (w.keep == nil || w.keep(ns))
	w.mu.Lock()
	defer w.mu.Unlock()
	w.pending[ns.Name] = present
	return nil
}

func (w *namespaceWriter) Replace(list []any, _ string) error {
	w.stats.event()
	w.writeMu.Lock()
	defer w.writeMu.Unlock()

	names := make([]string, 0, len(list))
	for _, obj := range list {
		ns, ok := namespaceFromEvent(obj)
		if !ok {
			continue
		}
		if w.keep != nil && !w.keep(ns) {
			continue
		}
		names = append(names, ns.Name)
	}

	w.mu.Lock()
	w.pending = map[string]bool{}
	w.mu.Unlock()

	return w.st.WithLease(w.ctx, w.fence, func(tx store.Store) error {
		return tx.ReplaceK8sContextNamespaces(w.ctx, w.sourceID, w.kctx, names)
	})
}

func (w *namespaceWriter) flush() error {
	w.writeMu.Lock()
	defer w.writeMu.Unlock()

	w.mu.Lock()
	if len(w.pending) == 0 {
		w.mu.Unlock()
		return nil
	}
	pending := w.pending
	w.pending = map[string]bool{}
	w.mu.Unlock()

	var add, del []string
	for name, present := range pending {
		if present {
			add = append(add, name)
		} else {
			del = append(del, name)
		}
	}
	if err := w.st.WithLease(w.ctx, w.fence, func(tx store.Store) error {
		if err := tx.UpsertK8sNamespaces(w.ctx, w.sourceID, w.kctx, add); err != nil {
			return err
		}
		return tx.DeleteK8sNamespaces(w.ctx, w.sourceID, w.kctx, del)
	}); err != nil {
		w.requeue(pending)
		return err
	}
	return nil
}

// As podWriter.requeue: a failed namespace batch goes back so the next tick
// retries it, and an event staged meanwhile wins.
func (w *namespaceWriter) requeue(batch map[string]bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for name, present := range batch {
		if _, newer := w.pending[name]; newer {
			continue
		}
		w.pending[name] = present
	}
}

func namespaceFromEvent(obj any) (*corev1.Namespace, bool) {
	switch v := obj.(type) {
	case *corev1.Namespace:
		return v, true
	case cache.DeletedFinalStateUnknown:
		ns, ok := v.Obj.(*corev1.Namespace)
		return ns, ok
	default:
		return nil, false
	}
}
