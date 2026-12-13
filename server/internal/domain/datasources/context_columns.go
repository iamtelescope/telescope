package datasources

import (
	"fmt"
	"slices"
	"sort"
	"strings"
)

type ContextColumn struct {
	Name        string
	Description string
}

var contextColumns = map[string][]ContextColumn{
	"docker": {
		{Name: "container", Description: "The containers to read, as names separated by commas. All containers when it is not given."},
	},
	"kubernetes": {
		{Name: "scope", Description: "The log streams to read, as paths separated by commas. A path is context:namespace:workload:container, and * in a place matches any value. For example *:prod:*:* is every container of the namespace prod. Everything the source allows when it is not given; a source has a limit of streams, so give a scope when the answer says the limit is passed."},
		{Name: "containers_flyql_filter", Description: "A FlyQL filter over the containers to read, with the columns context, namespace, workload, workload_kind, pod, container, node, status, labels and annotations. For example: namespace = 'prod' and labels.app = 'api'."},
	},
}

type ContextChecker interface {
	CheckContextColumns(given map[string]any) string
}

func ContextColumnsOf(kind string) []ContextColumn {
	return slices.Clone(contextColumns[kind])
}

func CheckContextColumns(kind string, given map[string]any) string {
	known := contextColumns[kind]
	var unknown []string
	for name := range given {
		if !slices.ContainsFunc(known, func(c ContextColumn) bool { return c.Name == name }) {
			unknown = append(unknown, name)
		}
	}
	if len(unknown) == 0 {
		return ""
	}
	sort.Strings(unknown)
	if len(known) == 0 {
		return fmt.Sprintf("This source has no context columns; unknown: %s.", strings.Join(unknown, ", "))
	}
	names := make([]string, 0, len(known))
	for _, c := range known {
		names = append(names, c.Name)
	}
	return fmt.Sprintf("Unknown context column: %s. This source has: %s.", strings.Join(unknown, ", "), strings.Join(names, ", "))
}
