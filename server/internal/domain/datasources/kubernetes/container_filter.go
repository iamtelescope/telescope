package kubernetes

import (
	"strings"

	flyql "github.com/iamtelescope/flyql/golang/v2"
	pggen "github.com/iamtelescope/flyql/golang/v2/generators/postgresql"
)

var containerFilterColumnDefs = []pggen.ColumnDef{
	{Name: "container", Type: "text", RawIdentifier: "c.name"},
	{Name: "pod", Type: "text", RawIdentifier: "p.name"},
	{Name: "node", Type: "text", RawIdentifier: "p.node"},
	{Name: "status", Type: "text", RawIdentifier: "p.phase"},
	{Name: "workload", Type: "text", RawIdentifier: "p.workload_name"},
	{Name: "workload_kind", Type: "text", RawIdentifier: "p.workload_kind"},
	{Name: "labels", Type: "jsonb", RawIdentifier: "p.labels"},
	{Name: "annotations", Type: "jsonb", RawIdentifier: "p.annotations"},
	{Name: "context", Type: "text", RawIdentifier: "p.context"},
	{Name: "namespace", Type: "text", RawIdentifier: "p.namespace"},
}

func containerFilterColumns() map[string]*pggen.Column {
	out := make(map[string]*pggen.Column, len(containerFilterColumnDefs))
	for _, def := range containerFilterColumnDefs {
		out[def.Name] = pggen.NewColumn(def)
	}
	return out
}

func buildContainerFilterSQL(expr string) (string, error) {
	if strings.TrimSpace(expr) == "" {
		return "", nil
	}
	res, err := flyql.Parse(expr)
	if err != nil {
		return "", err
	}
	where, err := pggen.ToSQLWhere(res.Root, containerFilterColumns())
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(where), nil
}

func BuildContainerFilterSQLForTest(expr string) (string, error) {
	return buildContainerFilterSQL(expr)
}
