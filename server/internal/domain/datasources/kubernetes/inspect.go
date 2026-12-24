package kubernetes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"

	flymatcher "github.com/iamtelescope/flyql/golang/v2/matcher"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

func (k *kubernetesDS) ListContexts(_ context.Context, body json.RawMessage) (datasources.ContextList, datasources.FieldErrors, error) {
	empty := datasources.ContextList{Contexts: []datasources.ListedContext{}}
	cd, err := decodeConnData(body)
	if err != nil {
		return empty, datasources.FieldErrors{"kubeconfig": err.Error()}, nil
	}
	cfg, err := newConfigFromConn(cd)
	if err != nil {
		empty.Error = err.Error()
		return empty, nil, nil
	}
	return listContexts(cfg, cd.ContextFilter), nil, nil
}

func listContexts(cfg *kubeConfig, filter string) datasources.ContextList {
	all := cfg.listContexts()
	out := datasources.ContextList{Contexts: make([]datasources.ListedContext, len(all))}
	for i, c := range all {
		out.Contexts[i] = datasources.ListedContext{MatchedContext: datasources.MatchedContext(c)}
	}
	helper, err := newKubeHelper(cfg, helperParams{maxConcurrent: 1, contextFilter: filter})
	if err != nil {
		out.Error = err.Error()
		return out
	}
	ev := flymatcher.NewEvaluator()
	for i, c := range all {
		out.Contexts[i].Matched = helper.contextAST == nil ||
			helper.safeEvaluate(ev, helper.contextAST, contextToMap(c), "context")
	}
	if msg := helper.filterErrs["context"]; msg != "" {
		out.Error = "context_filter: " + msg
	}
	return out
}

func (k *kubernetesDS) TestContext(ctx context.Context, body json.RawMessage, name string) (datasources.ContextTestResult, datasources.FieldErrors, error) {
	cd, err := decodeConnData(body)
	if err != nil {
		return datasources.ContextTestResult{}, datasources.FieldErrors{"kubeconfig": err.Error()}, nil
	}
	cfg, err := newConfigFromConn(cd)
	if err != nil {
		return datasources.ContextTestResult{Error: err.Error()}, nil, nil
	}
	if !slices.ContainsFunc(cfg.listContexts(), func(c kubeContext) bool { return c.Name == name }) {
		return datasources.ContextTestResult{Error: fmt.Sprintf("the kubeconfig has no context %q", name)}, nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	if err := cfg.testContext(ctx, name); err != nil {
		return datasources.ContextTestResult{Error: contextError(ctx, name, err)}, nil, nil
	}
	return datasources.ContextTestResult{Result: true}, nil, nil
}

func (k *kubernetesDS) PreviewNamespaces(ctx context.Context, connRaw, srcRaw json.RawMessage) (datasources.NamespacePreview, datasources.FieldErrors, error) {
	empty := datasources.NamespacePreview{Contexts: []datasources.ContextNamespaces{}}
	if filter := decodeSourceData(srcRaw).Namespace; filter != "" {
		if _, err := parseFilter(filter); err != nil {
			return empty, datasources.FieldErrors{"namespace": err.Error()}, nil
		}
	}
	helper, err := k.buildHelper(0, connRaw, srcRaw, nil)
	if err != nil {
		slog.Default().LogAttrs(ctx, slog.LevelWarn, "kubernetes: namespace preview could not open the connection",
			slog.String("error", err.Error()))
		empty.Error = errConnectionNotOpened.Error()
		return empty, nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	return helper.previewNamespaces(ctx), nil, nil
}

func (h *kubeHelper) previewNamespaces(ctx context.Context) datasources.NamespacePreview {
	allowed := h.getAllowedContexts()
	out := datasources.NamespacePreview{Contexts: make([]datasources.ContextNamespaces, len(allowed))}
	if len(allowed) == 0 {
		out.Error = "No contexts available for this connection"
		return out
	}
	sem := make(chan struct{}, max(h.params.maxConcurrent, 1))
	var wg sync.WaitGroup
	for i, c := range allowed {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			row := datasources.ContextNamespaces{Context: c.Name, Namespaces: []string{}}
			if names, err := h.contextNamespaces(ctx, c.Name); err != nil {
				row.Error = contextError(ctx, c.Name, err)
			} else {
				slices.Sort(names)
				row.Namespaces = names
			}
			out.Contexts[i] = row
		})
	}
	wg.Wait()
	if msg := h.filterErrs["namespace"]; msg != "" {
		out.Error = "namespace filter: " + msg
	}
	return out
}

func (h *kubeHelper) contextNamespaces(ctx context.Context, name string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cs, err := h.cfg.clientForContext(name)
	if err != nil {
		return nil, &clientBuildError{err: err}
	}
	return h.listNamespacesForContext(ctx, cs)
}

var errConnectionNotOpened = errors.New("The connection could not be opened. The server log has the details.")

type clientBuildError struct{ err error }

func (e *clientBuildError) Error() string {
	return "The settings of this context could not be used. The server log has the details."
}

func (e *clientBuildError) Unwrap() error { return e.err }

func contextError(ctx context.Context, name string, err error) string {
	safe, cause := datasources.HideAddress(err), err
	var build *clientBuildError
	if errors.As(err, &build) {
		safe, cause = build, build.err
	}
	slog.Default().LogAttrs(ctx, slog.LevelWarn, "kubernetes: context could not be reached",
		slog.String("context", name), slog.String("error", cause.Error()))
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fmt.Sprintf("no answer within %s", connectTimeout)
	}
	return safe.Error()
}
