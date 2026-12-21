package query

import "github.com/iamtelescope/telescope/internal/domain/filtering"

var DockerContainerFilter = filtering.NewSet(
	filtering.Field{Name: "name", Type: "text"},
	filtering.Field{Name: "short_id", Type: "text"},
	filtering.Field{Name: "state", Type: "text"},
	filtering.Field{Name: "labels", Type: "jsonb"},
)
