package sources

import (
	"context"

	"github.com/iamtelescope/telescope/internal/domain/patch"
	"github.com/iamtelescope/telescope/internal/store"
)

func inputFromRow(ctx context.Context, tx store.Store, row store.Source) (Input, error) {
	src, err := sourceFromStore(row, nil)
	if err != nil {
		return Input{}, err
	}
	conn := ""
	if row.ConnectionID != nil {
		c, err := tx.GetConnection(ctx, *row.ConnectionID)
		if err != nil {
			return Input{}, err
		}
		conn = c.Slug
	}
	severity, onOpen := src.SeverityColumn, src.ExecuteQueryOnOpen
	return Input{
		Kind:                 src.Kind,
		Type:                 src.Type,
		Slug:                 src.Slug,
		Name:                 src.Name,
		Description:          src.Description,
		TimeColumn:           src.TimeColumn,
		DateColumn:           src.DateColumn,
		SeverityColumn:       &severity,
		SeverityRules:        src.SeverityRules,
		DefaultChosenColumns: src.DefaultChosenColumns,
		ExecuteQueryOnOpen:   &onOpen,
		Columns:              src.Columns,
		Connection:           conn,
		Data:                 src.Data,
		Scope:                src.Scope,
	}, nil
}

func applyPatch(cur, in Input, m patch.Mask) (Input, FieldErrors) {
	if in.Kind != "" && in.Kind != cur.Kind {
		return Input{}, FieldErrors{"kind": "the kind of a source cannot change from " + cur.Kind}
	}
	if in.Type != "" && in.Type != cur.Type {
		return Input{}, FieldErrors{"type": "the type of a source cannot change from " + cur.Type}
	}
	out := cur
	if m.Has("scope") && in.Scope != nil {
		out.Scope = in.Scope
	}
	patch.Set(m, "name", &out.Name, in.Name)
	patch.Set(m, "description", &out.Description, in.Description)
	patch.Set(m, "time_column", &out.TimeColumn, in.TimeColumn)
	patch.Set(m, "date_column", &out.DateColumn, in.DateColumn)
	patch.Set(m, "severity_column", &out.SeverityColumn, in.SeverityColumn)
	switch {
	case m.Has("severity_rules"):
		out.SeverityRules = in.SeverityRules
	case m.Under("severity_rules"):
		var rules, src SeverityRules
		if cur.SeverityRules != nil {
			rules = *cur.SeverityRules
		}
		if in.SeverityRules != nil {
			src = *in.SeverityRules
		}
		patch.Set(m, "severity_rules.extract", &rules.Extract, src.Extract)
		patch.Set(m, "severity_rules.remap", &rules.Remap, src.Remap)
		out.SeverityRules = &rules
	}
	patch.Set(m, "default_chosen_columns", &out.DefaultChosenColumns, in.DefaultChosenColumns)
	patch.Set(m, "execute_query_on_open", &out.ExecuteQueryOnOpen, in.ExecuteQueryOnOpen)
	patch.Set(m, "columns", &out.Columns, in.Columns)
	if m.Has("column_descriptions") && in.ColumnDescriptions != nil {
		out.ColumnDescriptions = in.ColumnDescriptions
	}
	if m.Has("connection") && in.Connection != "" {
		out.Connection = in.Connection
	}
	switch {
	case in.Data == nil:
	case m.Has("data"):
		out.Data = in.Data
	case m.Under("data"):
		out.Data = patchData(cur.Data, in.Data, m)
	}
	return out, nil
}

func patchData(cur, in Data, m patch.Mask) Data {
	switch c := cur.(type) {
	case *ClickhouseData:
		src, ok := in.(*ClickhouseData)
		if !ok {
			return cur
		}
		out := *c
		patch.Set(m, "data.database", &out.Database, src.Database)
		patch.Set(m, "data.table", &out.Table, src.Table)
		patch.Set(m, "data.settings", &out.Settings, src.Settings)
		patch.Set(m, "data.order_by", &out.OrderBy, src.OrderBy)
		patch.Set(m, "data.row_filter", &out.RowFilter, src.RowFilter)
		patch.Set(m, "data.graph_window_seconds", &out.GraphWindowSeconds, src.GraphWindowSeconds)
		patch.Set(m, "data.graph_parallel_queries", &out.GraphParallelQueries, src.GraphParallelQueries)
		return &out
	case *StarrocksData:
		src, ok := in.(*StarrocksData)
		if !ok {
			return cur
		}
		out := *c
		patch.Set(m, "data.catalog", &out.Catalog, src.Catalog)
		patch.Set(m, "data.database", &out.Database, src.Database)
		patch.Set(m, "data.table", &out.Table, src.Table)
		patch.Set(m, "data.settings", &out.Settings, src.Settings)
		patch.Set(m, "data.order_by", &out.OrderBy, src.OrderBy)
		patch.Set(m, "data.row_filter", &out.RowFilter, src.RowFilter)
		patch.Set(m, "data.graph_window_seconds", &out.GraphWindowSeconds, src.GraphWindowSeconds)
		patch.Set(m, "data.graph_parallel_queries", &out.GraphParallelQueries, src.GraphParallelQueries)
		return &out
	case *DockerData:
		src, ok := in.(*DockerData)
		if !ok {
			return cur
		}
		out := *c
		patch.Set(m, "data.row_filter", &out.RowFilter, src.RowFilter)
		return &out
	case *KubernetesData:
		src, ok := in.(*KubernetesData)
		if !ok {
			return cur
		}
		out := *c
		patch.Set(m, "data.namespace", &out.Namespace, src.Namespace)
		patch.Set(m, "data.namespace_label_selector", &out.NamespaceLabelSelector, src.NamespaceLabelSelector)
		patch.Set(m, "data.namespace_field_selector", &out.NamespaceFieldSelector, src.NamespaceFieldSelector)
		patch.Set(m, "data.pod_label_selector", &out.PodLabelSelector, src.PodLabelSelector)
		patch.Set(m, "data.pod_field_selector", &out.PodFieldSelector, src.PodFieldSelector)
		patch.Set(m, "data.max_streams", &out.MaxStreams, src.MaxStreams)
		patch.Set(m, "data.row_filter", &out.RowFilter, src.RowFilter)
		return &out
	}
	return cur
}
