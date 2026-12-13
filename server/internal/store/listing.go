package store

type Visibility struct {
	All      bool
	UserID   int64
	GroupIDs []int64
	Roles    []string
	Restrict bool
	IDs      []int64
}

type Window struct {
	Limit  int
	Offset int
}

type VisibleKind string

const (
	VisibleSources         VisibleKind = "sources"
	VisibleConnections     VisibleKind = "connections"
	VisibleServiceAccounts VisibleKind = "service_accounts"
)
