package kubernetes

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"strconv"
	"sync"
	"time"

	flyql "github.com/iamtelescope/flyql/golang/v2"
	flymatcher "github.com/iamtelescope/flyql/golang/v2/matcher"

	"github.com/iamtelescope/telescope/internal/background"
	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/store"
)

const (
	pollerReconcileInterval = 30 * time.Second
	pollerStartConcurrency  = 12

	pollerWorkerName = "kubernetes-poller"
)

func leaseScope(sourceID int64) string {
	return "source:" + strconv.FormatInt(sourceID, 10)
}

type ConnectionResolver interface {
	ResolveConnectionData(ctx context.Context, connectionID int64) (json.RawMessage, error)
}

type Manager struct {
	st       store.Store
	resolver ConnectionResolver
	logger   *slog.Logger
	leases   *background.Leases
	startSem chan struct{}
	nudge    chan struct{}

	// Undoes the configuration-change subscription. The manager owns it so
	// that a stopped manager stops being called back, rather than staying
	// subscribed for the life of the process.
	unsubscribe func()

	mu      sync.Mutex
	running map[int64]*supervisor
}

type supervisor struct {
	key    string
	cancel context.CancelFunc
	done   chan struct{}
	lease  *background.Held
}

type desiredSource struct {
	slug     string
	key      string
	cfg      *kubeConfig
	contexts []string
	params   pollerParams
}

func NewManager(st store.Store, resolver ConnectionResolver, logger *slog.Logger) *Manager {
	return &Manager{
		st:       st,
		resolver: resolver,
		logger:   logger,
		leases:   background.NewLeases(st, logger),
		startSem: make(chan struct{}, pollerStartConcurrency),
		nudge:    make(chan struct{}, 1),
		running:  map[int64]*supervisor{},
	}
}

// SubscribeConfigChanges asks to be reconciled early when a connection or
// source is edited, instead of waiting out the interval. Run releases it.
func (m *Manager) SubscribeConfigChanges() {
	if m.unsubscribe != nil {
		return
	}
	m.unsubscribe = datasources.OnConfigChange(m.Nudge)
}

func (m *Manager) Nudge() {
	select {
	case m.nudge <- struct{}{}:
	default:
	}
}

func (m *Manager) Run(ctx context.Context) {
	if m.unsubscribe != nil {
		defer m.unsubscribe()
	}
	ticker := time.NewTicker(pollerReconcileInterval)
	defer ticker.Stop()
	for {
		m.reconcile(ctx)
		select {
		case <-ctx.Done():
			m.stopAll()
			return
		case <-ticker.C:
		case <-m.nudge:
		}
	}
}

func (m *Manager) reconcile(ctx context.Context) {
	desired, err := m.desiredState(ctx)
	if err != nil {
		m.logger.LogAttrs(ctx, slog.LevelWarn, "kubernetes poller: reconcile failed",
			slog.String("error", err.Error()))
		return
	}

	m.mu.Lock()
	var toStop []int64
	for id, sup := range m.running {
		d, ok := desired[id]
		if !ok || d.key != sup.key {
			toStop = append(toStop, id)
		}
	}
	m.mu.Unlock()

	for _, id := range toStop {
		m.stopSourceThen(id, func(fence store.LeaseFence) {
			m.deleteSourceData(ctx, id, fence, "kubernetes poller: stale data cleanup failed")
		})
	}

	for id, d := range desired {
		m.mu.Lock()
		_, running := m.running[id]
		m.mu.Unlock()
		if running {
			continue
		}

		lease, ok, err := m.leases.Acquire(ctx, pollerWorkerName, leaseScope(id))
		if err != nil {
			m.logger.LogAttrs(ctx, slog.LevelWarn, "kubernetes poller: lease acquire failed",
				slog.Int64("source_id", id), slog.String("error", err.Error()))
			continue
		}
		if !ok {
			continue
		}

		m.startSource(ctx, id, d, lease)
	}
}

func (m *Manager) desiredState(ctx context.Context) (map[int64]desiredSource, error) {
	srcs, err := m.st.ListSources(ctx)
	if err != nil {
		return nil, err
	}
	out := map[int64]desiredSource{}
	for _, src := range srcs {
		if src.Kind != "kubernetes" || src.ConnectionID == nil {
			continue
		}
		d, err := m.describeSource(ctx, src)
		if err != nil {
			m.logger.LogAttrs(ctx, slog.LevelWarn, "kubernetes poller: source skipped",
				slog.Int64("source_id", src.ID),
				slog.String("slug", src.Slug),
				slog.String("error", err.Error()))
			continue
		}
		out[src.ID] = d
	}
	return out, nil
}

func (m *Manager) describeSource(ctx context.Context, src store.Source) (desiredSource, error) {
	connRaw, err := m.resolver.ResolveConnectionData(ctx, *src.ConnectionID)
	if err != nil {
		return desiredSource{}, err
	}
	cd, err := decodeConnData(connRaw)
	if err != nil {
		return desiredSource{}, err
	}
	cfg, err := newConfigFromConn(cd)
	if err != nil {
		return desiredSource{}, err
	}
	sd := decodeSourceData(src.Data)

	var contextAST, namespaceAST *flyql.Node
	if cd.ContextFilter != "" {
		if contextAST, err = parseFilter(cd.ContextFilter); err != nil {
			return desiredSource{}, err
		}
	}
	if sd.Namespace != "" {
		if namespaceAST, err = parseFilter(sd.Namespace); err != nil {
			return desiredSource{}, err
		}
	}

	return desiredSource{
		slug: src.Slug,
		key: scopeGeneration(cfg.hash, cd.ContextFilter, sd.Namespace,
			sd.NamespaceLabelSelector, sd.NamespaceFieldSelector,
			sd.PodLabelSelector, sd.PodFieldSelector),
		cfg:      cfg,
		contexts: filterContexts(cfg, contextAST),
		params: pollerParams{
			namespaceLabelSelector: sd.NamespaceLabelSelector,
			namespaceFieldSelector: sd.NamespaceFieldSelector,
			namespaceAST:           namespaceAST,
			podLabelSelector:       sd.PodLabelSelector,
			podFieldSelector:       sd.PodFieldSelector,
		},
	}, nil
}

// Rows cached under a configuration that no longer applies have to go before
// anything is served from them. While the manager is running, reconcile
// catches this by comparing the desired key with the running one -- but that
// comparison lives in memory, so a configuration changed while the collector
// was down had nothing to compare against on the way back up, and the old
// scope stayed queryable. The persisted generation is what a fresh manager
// compares against.
func (m *Manager) purgeOtherGenerations(ctx context.Context, id int64, generation string, fence store.LeaseFence) {
	states, err := m.st.ListK8sContextStates(ctx, id)
	if err != nil {
		m.logger.LogAttrs(ctx, slog.LevelWarn, "kubernetes poller: generation check failed",
			slog.Int64("source_id", id), slog.String("error", err.Error()))
		return
	}
	stale := false
	for _, st := range states {
		if st.Generation != generation {
			stale = true
			break
		}
	}
	if !stale {
		return
	}

	m.logger.LogAttrs(ctx, slog.LevelInfo, "kubernetes poller: configuration changed while stopped, dropping cached metadata",
		slog.Int64("source_id", id))
	m.deleteSourceData(ctx, id, fence, "kubernetes poller: stale generation cleanup failed")
}

func (m *Manager) deleteSourceData(ctx context.Context, id int64, fence store.LeaseFence, message string) {
	err := m.st.WithLease(ctx, fence, func(tx store.Store) error {
		return tx.DeleteK8sSourceData(ctx, id)
	})
	if err != nil && !errors.Is(err, store.ErrLeaseLost) {
		m.logger.LogAttrs(ctx, slog.LevelWarn, message,
			slog.Int64("source_id", id), slog.String("error", err.Error()))
	}
}

func (m *Manager) startSource(ctx context.Context, id int64, d desiredSource, lease *background.Held) {
	m.purgeOtherGenerations(ctx, id, d.key, lease.Fence())

	sctx, cancel := context.WithCancel(ctx)
	sup := &supervisor{key: d.key, cancel: cancel, done: make(chan struct{}), lease: lease}

	m.mu.Lock()
	m.running[id] = sup
	m.mu.Unlock()

	go func() {
		select {
		case <-sup.done:
		case <-lease.Lost():
			m.stopSource(id)
		}
	}()

	m.logger.LogAttrs(ctx, slog.LevelInfo, "kubernetes poller: source started",
		slog.Int64("source_id", id), slog.Int("contexts", len(d.contexts)))

	go func() {
		defer close(sup.done)
		var wg sync.WaitGroup
		for _, kctx := range d.contexts {
			w := newCtxWorker(id, d.slug, kctx, d.key, d.cfg, d.params, m.st, lease.Fence(), m.logger, m.startSem)
			wg.Add(1)
			go func() {
				defer wg.Done()
				w.run(sctx)
			}()
		}
		wg.Wait()
	}()
}

func (m *Manager) stopSource(id int64) {
	m.stopSourceThen(id, nil)
}

func (m *Manager) stopSourceThen(id int64, fn func(store.LeaseFence)) {
	m.mu.Lock()
	sup, ok := m.running[id]
	if ok {
		delete(m.running, id)
	}
	m.mu.Unlock()
	if !ok {
		return
	}
	sup.cancel()
	<-sup.done
	if fn != nil && sup.lease != nil {
		fn(sup.lease.Fence())
	}
	if sup.lease != nil {
		sup.lease.Release(context.Background())
	}
	m.logger.LogAttrs(context.Background(), slog.LevelInfo, "kubernetes poller: source stopped",
		slog.Int64("source_id", id))
}

func (m *Manager) stopAll() {
	m.mu.Lock()
	ids := make([]int64, 0, len(m.running))
	for id := range m.running {
		ids = append(ids, id)
	}
	m.mu.Unlock()
	for _, id := range ids {
		m.stopSource(id)
	}
}

func filterContexts(cfg *kubeConfig, ast *flyql.Node) []string {
	all := cfg.listContexts()
	out := make([]string, 0, len(all))
	if ast == nil {
		for _, c := range all {
			out = append(out, c.Name)
		}
		return out
	}
	ev := flymatcher.NewEvaluator()
	for _, c := range all {
		ok, err := ev.Evaluate(ast, flymatcher.NewRecord(contextToMap(c)))
		if err != nil || !ok {
			continue
		}
		out = append(out, c.Name)
	}
	return out
}

func watchKey(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		writeHashField(h, p)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// The collector writes this as the generation on every context state row, and
// a reader recomputes it from the same source configuration. Both sides must
// call this one function: a reader that derived the fingerprint differently
// would either serve rows the current scope excludes, or refuse rows that are
// perfectly current.
func scopeGeneration(cfgHash, contextFilter, namespaceFilter, namespaceLabelSelector, namespaceFieldSelector, podLabelSelector, podFieldSelector string) string {
	return watchKey(cfgHash, contextFilter, namespaceFilter,
		namespaceLabelSelector, namespaceFieldSelector,
		podLabelSelector, podFieldSelector)
}
