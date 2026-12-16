package datasources

import (
	"context"
	"encoding/json"
)

type ScopeLevel string

const (
	ScopeLevelContext   ScopeLevel = "context"
	ScopeLevelNamespace ScopeLevel = "namespace"
	ScopeLevelWorkload  ScopeLevel = "workload"
)

type ScopeListQuery struct {
	Level  ScopeLevel
	Filter string
	Limit  int
	Offset int
}

type ScopeEntry struct {
	Path           string
	Context        string
	Namespace      string
	WorkloadKind   string
	Workload       string
	Pods           int
	Containers     int
	ContainerNames []string
}

type ScopeList struct {
	Entries         []ScopeEntry
	Total           int
	MissingContexts []string
}

type ScopeLister interface {
	ListScope(ctx context.Context, src SourceContext, connData json.RawMessage, q ScopeListQuery) (ScopeList, FieldErrors, error)
}
