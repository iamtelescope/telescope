package savedviews

import "github.com/iamtelescope/telescope/internal/domain/patch"

func applyPatch(cur, in UpdateInput, m patch.Mask) UpdateInput {
	out := cur
	patch.Set(m, "name", &out.Name, in.Name)
	patch.Set(m, "description", &out.Description, in.Description)
	patch.Set(m, "scope", &out.Scope, in.Scope)
	patch.Set(m, "shared", &out.Shared, in.Shared)
	patch.Set(m, "data.columns", &out.Data.Columns, in.Data.Columns)
	patch.Set(m, "data.query", &out.Data.Query, in.Data.Query)
	patch.Set(m, "data.raw_query", &out.Data.RawQuery, in.Data.RawQuery)
	patch.Set(m, "data.from", &out.Data.From, in.Data.From)
	patch.Set(m, "data.to", &out.Data.To, in.Data.To)
	patch.Set(m, "data.time_zone", &out.Data.TimeZone, in.Data.TimeZone)
	patch.Set(m, "data.limit", &out.Data.Limit, in.Data.Limit)
	patch.Set(m, "data.graph_group_by", &out.Data.GraphGroupBy, in.Data.GraphGroupBy)
	patch.Set(m, "data.show_graph", &out.Data.ShowGraph, in.Data.ShowGraph)
	patch.Set(m, "data.context_columns", &out.Data.ContextColumns, in.Data.ContextColumns)
	return out
}
