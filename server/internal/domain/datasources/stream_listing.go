package datasources

import (
	"context"
	"encoding/json"
)

type StreamListQuery struct {
	ContextColumns map[string]any
	Limit          int
	Offset         int
}

type Stream struct {
	Context     string            `json:"context"`
	Namespace   string            `json:"namespace"`
	Workload    string            `json:"workload"`
	Pod         string            `json:"pod"`
	Container   string            `json:"container"`
	Labels      map[string]string `json:"labels"`
	Annotations map[string]string `json:"annotations"`
}

type StreamList struct {
	Streams []Stream
	Total   int
	Pods    int
}

type StreamLister interface {
	ListStreams(ctx context.Context, src SourceContext, connData json.RawMessage, q StreamListQuery) (StreamList, error)
}

type Container struct {
	Name    string            `json:"name"`
	ShortID string            `json:"short_id"`
	Status  string            `json:"status"`
	Labels  map[string]string `json:"labels"`
}

type ContainerLister interface {
	ListContainers(ctx context.Context, src SourceContext, connData json.RawMessage) ([]Container, error)
}
