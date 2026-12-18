package kubernetes

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/store"
)

var scopeLevels = map[datasources.ScopeLevel]store.K8sScopeLevel{
	datasources.ScopeLevelContext:   store.K8sScopeContext,
	datasources.ScopeLevelNamespace: store.K8sScopeNamespace,
	datasources.ScopeLevelWorkload:  store.K8sScopeWorkload,
}

func (k *kubernetesDS) ListScope(ctx context.Context, src datasources.SourceContext, connData json.RawMessage, q datasources.ScopeListQuery) (datasources.ScopeList, datasources.FieldErrors, error) {
	none := datasources.ScopeList{}
	level, ok := scopeLevels[q.Level]
	if !ok {
		return none, datasources.FieldErrors{"level": "The level must be context, namespace or workload."}, nil
	}
	if _, err := buildContainerFilterSQL(q.Filter); err != nil {
		return none, datasources.FieldErrors{"filter": err.Error()}, nil
	}
	helper, err := k.buildHelper(src.ID, connData, src.Data, map[string]any{"containers_flyql_filter": q.Filter})
	if err != nil {
		return none, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()

	st := helper.cacheStore()
	if st == nil || src.ID == 0 {
		return none, nil, errNoMetadataCache
	}
	if err := helper.validate(); err != nil {
		return none, nil, err
	}
	missing := helper.pendingContexts(ctx, helper.allowedContextsSet())
	params, ok := helper.matchParams(ctx)
	if !ok {
		return none, nil, errMetadataNotReady(missing)
	}
	params.Limit, params.Offset = q.Limit, q.Offset
	rows, total, err := st.K8sScopePage(ctx, params, level)
	if err != nil {
		return none, nil, err
	}
	out := datasources.ScopeList{Entries: make([]datasources.ScopeEntry, 0, len(rows)), Total: total, MissingContexts: missing}
	for _, r := range rows {
		e := datasources.ScopeEntry{
			Context: r.Context, Namespace: r.Namespace,
			WorkloadKind: derefOrEmpty(r.WorkloadKind), Workload: derefOrEmpty(r.WorkloadName),
			Pods: r.Pods, Containers: r.Containers, ContainerNames: r.ContainerNames,
		}
		switch {
		case level == store.K8sScopeContext:
			e.Path = strings.Join([]string{e.Context, scopeAny, scopeAny, scopeAny}, ":")
		case level == store.K8sScopeNamespace:
			e.Path = strings.Join([]string{e.Context, e.Namespace, scopeAny, scopeAny}, ":")
		case e.Workload != "":
			e.Path = strings.Join([]string{e.Context, e.Namespace, e.Workload, scopeAny}, ":")
		}
		out.Entries = append(out.Entries, e)
	}
	return out, nil, nil
}
