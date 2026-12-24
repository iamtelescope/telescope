package kubernetes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	flyql "github.com/iamtelescope/flyql/golang/v2"
	flymatcher "github.com/iamtelescope/flyql/golang/v2/matcher"

	"github.com/iamtelescope/telescope/internal/store"
)

type helperParams struct {
	maxConcurrent int
	contextFilter string

	namespaceLabelSelector string
	namespaceFieldSelector string
	namespaceFilter        string

	podLabelSelector string
	podFieldSelector string

	maxStreams int

	containersFilter string

	selectedScope []string

	sourceID      int64
	metadataCache store.Store
}

type kubeHelper struct {
	cfg    *kubeConfig
	params helperParams

	contextAST   *flyql.Node
	namespaceAST *flyql.Node

	scopePaths         []store.K8sScopePath
	containerFilterSQL string

	generation string

	contextsCacheKey   string
	namespacesCacheKey string

	mu               sync.Mutex
	allowedContexts  []kubeContext
	allowedCtxSet    map[string]struct{}
	namespaces       map[string][]string
	validationCalled bool
	filterErrs       map[string]string
	errs             []helperError

	syncedOnce sync.Once
	syncedSet  map[string]struct{}
}

type helperError struct {
	Operation string
	Data      string
}

func newKubeHelper(cfg *kubeConfig, p helperParams) (*kubeHelper, error) {
	h := &kubeHelper{
		cfg:        cfg,
		params:     p,
		scopePaths: parseScopePaths(p.selectedScope),
		filterErrs: map[string]string{},
	}
	var err error
	if p.contextFilter != "" {
		if h.contextAST, err = parseFilter(p.contextFilter); err != nil {
			return nil, fmt.Errorf("context_filter: %w", err)
		}
	}
	if p.containersFilter != "" {
		if h.containerFilterSQL, err = buildContainerFilterSQL(p.containersFilter); err != nil {
			return nil, fmt.Errorf("containers filter: %w", err)
		}
	}
	if p.namespaceFilter != "" {
		if h.namespaceAST, err = parseFilter(p.namespaceFilter); err != nil {
			return nil, fmt.Errorf("namespace filter: %w", err)
		}
	}

	h.generation = scopeGeneration(cfg.hash, p.contextFilter, p.namespaceFilter,
		p.namespaceLabelSelector, p.namespaceFieldSelector,
		p.podLabelSelector, p.podFieldSelector)

	h.contextsCacheKey = makeCacheKey("k8s_contexts", p.contextFilter, cfg.hash)
	h.namespacesCacheKey = makeCacheKey("k8s_namespaces", p.contextFilter,
		p.namespaceLabelSelector, p.namespaceFieldSelector, p.namespaceFilter,
		joinSorted(p.selectedScope), cfg.hash)
	return h, nil
}

func parseFilter(q string) (*flyql.Node, error) {
	res, err := flyql.Parse(q)
	if err != nil {
		return nil, err
	}
	return res.Root, nil
}

func (h *kubeHelper) safeEvaluate(ev *flymatcher.Evaluator, ast *flyql.Node, data map[string]any, name string) bool {
	ok, err := ev.Evaluate(ast, flymatcher.NewRecord(data))
	if err != nil {
		h.mu.Lock()
		h.filterErrs[name] = err.Error()
		h.mu.Unlock()
		return false
	}
	return ok
}

func (h *kubeHelper) storeError(op, data string) {
	h.mu.Lock()
	h.errs = append(h.errs, helperError{Operation: op, Data: data})
	h.mu.Unlock()
}

// Errors from reading a pod's log, as opposed to everything else that lands in
// errs. They used to be recorded and never read, so a stream that could not be
// fetched simply contributed no rows and the query looked like it had found
// nothing.
func (h *kubeHelper) logReadFailures() (int, string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	first := ""
	for _, e := range h.errs {
		if e.Operation != "get_logs" {
			continue
		}
		n++
		if first == "" {
			first = e.Data
		}
	}
	return n, first
}

func (h *kubeHelper) namespaceErrors() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.errs) == 0 {
		return ""
	}
	parts := make([]string, 0, len(h.errs))
	for _, e := range h.errs {
		parts = append(parts, fmt.Sprintf("%s: %s", e.Operation, e.Data))
	}
	return strings.Join(parts, "; ")
}

func (h *kubeHelper) getAllowedContexts() []kubeContext {
	h.mu.Lock()
	if h.allowedContexts != nil {
		defer h.mu.Unlock()
		return h.allowedContexts
	}
	h.mu.Unlock()

	if cached, ok := globalCache.get(h.contextsCacheKey); ok {
		v := cached.([]kubeContext)
		h.mu.Lock()
		h.allowedContexts = v
		h.mu.Unlock()
		return v
	}

	all := h.cfg.listContexts()
	var matched []kubeContext
	if h.contextAST != nil {
		ev := flymatcher.NewEvaluator()
		for _, c := range all {
			if h.safeEvaluate(ev, h.contextAST, contextToMap(c), "context") {
				matched = append(matched, c)
			}
		}
	} else {
		matched = all
	}
	if matched == nil {
		matched = []kubeContext{}
	}

	h.mu.Lock()
	h.allowedContexts = matched
	_, hadErr := h.filterErrs["context"]
	h.mu.Unlock()
	if hadErr {
		h.storeError("context_filter", h.filterErrs["context"])
	} else {
		globalCache.set(h.contextsCacheKey, matched)
	}
	return matched
}

func (h *kubeHelper) allowedContextsSet() map[string]struct{} {
	h.mu.Lock()
	if h.allowedCtxSet != nil {
		defer h.mu.Unlock()
		return h.allowedCtxSet
	}
	h.mu.Unlock()
	set := map[string]struct{}{}
	for _, c := range h.getAllowedContexts() {
		set[c.Name] = struct{}{}
	}
	h.mu.Lock()
	h.allowedCtxSet = set
	h.mu.Unlock()
	return set
}

func (h *kubeHelper) scopedContexts() map[string]struct{} {
	allowed := h.allowedContextsSet()
	if len(h.scopePaths) == 0 {
		return allowed
	}
	out := make(map[string]struct{}, len(h.scopePaths))
	for _, path := range h.scopePaths {
		if path.Context == scopeAny {
			return allowed
		}
		if _, ok := allowed[path.Context]; ok {
			out[path.Context] = struct{}{}
		}
	}
	return out
}

func (h *kubeHelper) validate() error {
	if len(h.allowedContextsSet()) == 0 {
		return errors.New("No contexts available for this connection")
	}
	h.validationCalled = true
	return nil
}

func (h *kubeHelper) getNamespaces(ctx context.Context) map[string][]string {
	ctxSet := h.scopedContexts()

	if h.cacheUsable() {
		return h.namespacesFromCache(ctx, h.readyContexts(ctx, ctxSet))
	}

	result := map[string][]string{}
	liveSet := ctxSet

	if cached, ok := globalCache.get(h.namespacesCacheKey); ok {
		return cached.(map[string][]string)
	}

	var mu sync.Mutex
	hadFetchErr := false

	h.forEachContext(liveSet, 50, func(name string, cs *kubernetes.Clientset) {
		nss, err := h.listNamespacesForContext(ctx, cs)
		mu.Lock()
		defer mu.Unlock()
		if err != nil {
			hadFetchErr = true
			h.storeError("get_namespaces", fmt.Sprintf("%s: %v", name, err))
			return
		}
		result[name] = nss
	})

	if hadFetchErr {
		return result
	}
	if _, ok := h.filterErrs["namespace"]; ok {
		h.storeError("namespace_filter", h.filterErrs["namespace"])
		return result
	}
	globalCache.set(h.namespacesCacheKey, result)
	return result
}

func (h *kubeHelper) listNamespacesForContext(ctx context.Context, cs *kubernetes.Clientset) ([]string, error) {
	list, err := cs.CoreV1().Namespaces().List(ctx, metav1.ListOptions{
		FieldSelector: h.params.namespaceFieldSelector,
		LabelSelector: h.params.namespaceLabelSelector,
	})
	if err != nil {
		return nil, err
	}

	ev := flymatcher.NewEvaluator()
	out := make([]string, 0, len(list.Items))
	for i := range list.Items {
		ns := &list.Items[i]
		if h.namespaceAST != nil {
			if !h.safeEvaluate(ev, h.namespaceAST, objToMap(ns), "namespace") {
				continue
			}
		}
		out = append(out, ns.Name)
	}
	return out, nil
}

func (h *kubeHelper) forEachContext(names map[string]struct{}, limit int, fn func(name string, cs *kubernetes.Clientset)) {
	if limit <= 0 {
		limit = 1
	}
	sem := make(chan struct{}, limit)
	var wg sync.WaitGroup
	for name := range names {
		wg.Add(1)
		sem <- struct{}{}
		go func(name string) {
			defer wg.Done()
			defer func() { <-sem }()
			cs, err := h.cfg.clientForContext(name)
			if err != nil {
				h.storeError("client", fmt.Sprintf("%s: %v", name, err))
				return
			}
			fn(name, cs)
		}(name)
	}
	wg.Wait()
}

func (h *kubeHelper) testConnection(ctx context.Context) error {
	allowed := h.getAllowedContexts()
	if len(allowed) == 0 {
		return errNoContexts
	}
	return h.cfg.testContext(ctx, allowed[0].Name)
}

func (k *kubeConfig) testContext(ctx context.Context, name string) error {
	cs, err := k.clientForContext(name)
	if err != nil {
		return err
	}
	_, err = cs.CoreV1().Namespaces().List(ctx, metav1.ListOptions{})
	return err
}

func joinSorted(items []string) string {
	if len(items) == 0 {
		return ""
	}
	cp := append([]string(nil), items...)
	sort.Strings(cp)
	return joinComma(cp)
}

func joinComma(items []string) string {
	out := ""
	for i, s := range items {
		if i > 0 {
			out += ", "
		}
		out += s
	}
	return out
}

func contextToMap(c kubeContext) map[string]any {
	return map[string]any{
		"name":      c.Name,
		"cluster":   c.Cluster,
		"user":      c.User,
		"namespace": c.Namespace,
	}
}

func objToMap(obj any) map[string]any {
	b, err := json.Marshal(obj)
	if err != nil {
		return map[string]any{}
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return map[string]any{}
	}
	return m
}
