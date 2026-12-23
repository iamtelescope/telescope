package grpcapi

import (
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/domain/patch"
	svdomain "github.com/iamtelescope/telescope/internal/domain/savedviews"
)

var savedViewScopes = map[string]telescopev1.SavedViewScope{
	svdomain.ScopePersonal: telescopev1.SavedViewScope_SAVED_VIEW_SCOPE_PERSONAL,
	svdomain.ScopeSource:   telescopev1.SavedViewScope_SAVED_VIEW_SCOPE_SOURCE,
}

var savedViewFieldPaths = map[string]string{
	"slug":                "saved_view.slug",
	"name":                "saved_view.name",
	"description":         "saved_view.description",
	"scope":               "saved_view.scope",
	"data":                "saved_view",
	"data.columns":        "saved_view.columns",
	"data.query":          "saved_view.query",
	"data.timeZone":       "saved_view.time_zone",
	"data.from":           "saved_view.start",
	"data.to":             "saved_view.end",
	"data.limit":          "saved_view.limit",
	"data.graph_group_by": "saved_view.graph_group_column",
}

func savedViewFieldPath(key string) string {
	return pathOr(savedViewFieldPaths, key)
}

func savedViewScopeFromProto(s telescopev1.SavedViewScope) string {
	for k, v := range savedViewScopes {
		if v == s {
			return k
		}
	}
	return ""
}

func timePointToProto(p svdomain.TimePoint) string {
	if p.Relative != "" {
		return p.Relative
	}
	if p.Absolute == nil {
		return ""
	}
	return p.Absolute.UTC().Format(time.RFC3339Nano)
}

func timePointFromProto(s string) svdomain.TimePoint {
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return svdomain.At(t)
	}
	return svdomain.TimePoint{Relative: s}
}

func toProtoSavedView(v svdomain.SavedView) *telescopev1.SavedView {
	out := &telescopev1.SavedView{
		Slug:             v.Slug,
		Uid:              v.UID,
		Name:             v.Name,
		Description:      v.Description,
		Scope:            savedViewScopes[v.Scope],
		Permissions:      sortedPermissions(v.Permissions),
		Etag:             v.Etag,
		Manager:          managerOut(v.ManagedBy),
		Shared:           v.Shared,
		Columns:          v.Data.Columns,
		Query:            v.Data.Query,
		RawQuery:         v.Data.RawQuery,
		Start:            timePointToProto(v.Data.From),
		End:              timePointToProto(v.Data.To),
		TimeZone:         v.Data.TimeZone,
		Limit:            int32(v.Data.Limit),
		GraphGroupColumn: v.Data.GraphGroupBy,
		ShowGraph:        v.Data.ShowGraph,
		ContextColumns:   v.Data.ContextColumns,
	}
	if v.Owner != nil {
		out.Owner = v.Owner.Username
	}
	if v.UpdatedBy != nil {
		out.Updater = v.UpdatedBy.Username
	}
	if !v.CreatedAt.IsZero() {
		out.CreateTime = timestamppb.New(v.CreatedAt)
	}
	if !v.UpdatedAt.IsZero() {
		out.UpdateTime = timestamppb.New(v.UpdatedAt)
	}
	return out
}

var savedViewDataPaths = map[string]string{
	"columns": "data.columns", "query": "data.query", "raw_query": "data.raw_query",
	"start": "data.from", "end": "data.to", "time_zone": "data.time_zone", "limit": "data.limit",
	"graph_group_column": "data.graph_group_by", "show_graph": "data.show_graph", "context_columns": "data.context_columns",
}

func savedViewPatchMask(m mask) patch.Mask {
	paths := make([]string, 0, len(m))
	for _, p := range m {
		if d, ok := savedViewDataPaths[p]; ok {
			p = d
		}
		paths = append(paths, p)
	}
	return patch.Of(paths...)
}

func fromProtoSavedView(v *telescopev1.SavedView) svdomain.CreateInput {
	if v == nil {
		v = &telescopev1.SavedView{}
	}
	return svdomain.CreateInput{
		Scope:       savedViewScopeFromProto(v.GetScope()),
		Name:        v.GetName(),
		Description: v.GetDescription(),
		Shared:      v.GetShared(),
		Data: svdomain.Data{
			Columns:        v.Columns,
			Query:          v.GetQuery(),
			RawQuery:       v.GetRawQuery(),
			From:           timePointFromProto(v.GetStart()),
			To:             timePointFromProto(v.GetEnd()),
			TimeZone:       v.GetTimeZone(),
			Limit:          int(v.GetLimit()),
			GraphGroupBy:   v.GraphGroupColumn,
			ShowGraph:      v.ShowGraph,
			ContextColumns: v.GetContextColumns(),
		},
	}
}
