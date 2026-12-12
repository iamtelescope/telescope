package services

import "github.com/iamtelescope/telescope/internal/domain/filtering"

var DatabaseFilter = filtering.NewSet(
	filtering.Field{Name: "name", Type: "text"},
)

var TableFilter = filtering.NewSet(
	filtering.Field{Name: "name", Type: "text"},
)

var TableNotFilterable = []string{"columns"}
