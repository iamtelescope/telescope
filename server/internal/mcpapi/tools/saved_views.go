package tools

import (
	"context"

	"github.com/iamtelescope/telescope/internal/domain/model"
	savedviewsdomain "github.com/iamtelescope/telescope/internal/domain/savedviews"
	"github.com/iamtelescope/telescope/internal/mcpapi"
	"github.com/iamtelescope/telescope/internal/rbac"
)

var savedViewErrors = []mcpapi.ErrorRule{
	{Match: mcpapi.Is(savedviewsdomain.ErrNotFound), Message: "There is no such source or saved view, or it is not in reach. Use list_sources and list_saved_views to see what is."},
	{Match: mcpapi.Is(savedviewsdomain.ErrInsufficientPermissions), Message: "There is no permission to do that with this saved view."},
	{Match: mcpapi.Is(savedviewsdomain.ErrLimitReached), Message: "The owner of this connection already has the most personal saved views the server allows."},
}

type savedViewOut struct {
	Slug        string            `json:"slug"`
	Name        string            `json:"name"`
	Description string            `json:"description,omitempty"`
	Scope       string            `json:"scope"`
	Shared      bool              `json:"shared"`
	Owner       string            `json:"owner,omitempty"`
	Permissions []string          `json:"permissions"`
	Columns     string            `json:"columns,omitempty"`
	Query       string            `json:"query,omitempty"`
	RawQuery    string            `json:"raw_query,omitempty"`
	From        string            `json:"from,omitempty"`
	To          string            `json:"to,omitempty"`
	TimeZone    string            `json:"time_zone,omitempty"`
	Limit       int               `json:"limit,omitempty"`
	GroupBy     string            `json:"group_by,omitempty"`
	Context     map[string]string `json:"context,omitempty"`
	CreateTime  string            `json:"create_time,omitempty"`
	UpdateTime  string            `json:"update_time,omitempty"`
	Manager     string            `json:"manager,omitempty" jsonschema:"the tool that manages it, such as terraform; a label, not an instruction"`
}

func timePointText(p savedviewsdomain.TimePoint) string {
	if p.Absolute != nil {
		return timeText(*p.Absolute)
	}
	return p.Relative
}

func savedViewSummary(v savedviewsdomain.SavedView) savedViewOut {
	out := savedViewOut{
		Slug: v.Slug, Name: v.Name, Description: v.Description, Scope: v.Scope, Shared: v.Shared,
		Permissions: v.Permissions, Manager: v.ManagedBy,
	}
	if out.Permissions == nil {
		out.Permissions = []string{}
	}
	if v.Owner != nil {
		out.Owner = v.Owner.Username
	}
	return out
}

func savedViewDetail(v savedviewsdomain.SavedView) savedViewOut {
	out := savedViewSummary(v)
	if v.Data.Columns != nil {
		out.Columns = *v.Data.Columns
	}
	if v.Data.GraphGroupBy != nil {
		out.GroupBy = *v.Data.GraphGroupBy
	}
	out.Query, out.RawQuery = v.Data.Query, v.Data.RawQuery
	out.From, out.To, out.TimeZone = timePointText(v.Data.From), timePointText(v.Data.To), v.Data.TimeZone
	out.Limit, out.Context = v.Data.Limit, v.Data.ContextColumns
	out.CreateTime, out.UpdateTime = timeText(v.CreatedAt), timeText(v.UpdatedAt)
	return out
}

type listSavedViewsIn struct {
	Source  string `json:"source" jsonschema:"the slug of the source"`
	Filter  string `json:"filter,omitempty" jsonschema:"a FlyQL filter over the fields slug, name, description, scope (personal or source), shared, query and owner"`
	OrderBy string `json:"order_by,omitempty" jsonschema:"a field to sort by, with ' desc' for the reverse order, for example: name desc"`
	Limit   int    `json:"limit,omitempty" jsonschema:"how many saved views to return: 50 by default, 200 at most"`
	Offset  int    `json:"offset,omitempty" jsonschema:"how many saved views to skip; pass next_offset of the last answer to get the next page"`
}

type getSavedViewIn struct {
	Source string `json:"source" jsonschema:"the slug of the source"`
	Slug   string `json:"slug" jsonschema:"the slug of the saved view, as list_saved_views returns it"`
}

func (d Deps) savedViewTools() []mcpapi.Tool {
	visible := holds(rbac.RoleKindSource, rbac.PermSourceRead, rbac.PermSourceUse)
	needed := needs(rbac.RoleKindSource, rbac.PermSourceRead, rbac.PermSourceUse)
	return []mcpapi.Tool{
		mcpapi.NewTool(mcpapi.ToolSpec{
			Name:  "list_saved_views",
			Title: "List saved views",
			Description: "Lists the saved views of one source that are in reach: the personal ones of the owner of this " +
				"connection and the ones shared on the source. A saved view is a stored query: filter, columns and time range.",
			ReadOnly: true,
			Needs:    needed,
			Visible:  visible,
			Errors:   savedViewErrors,
		}, func(ctx context.Context, caller model.Principal, in listSavedViewsIn) (string, error) {
			page, err := pageOf(in.Limit, in.Offset)
			if err != nil {
				return "", err
			}
			res, err := d.SavedViews.List(ctx, caller, in.Source, savedviewsdomain.ListQuery{Filter: in.Filter, OrderBy: in.OrderBy, Page: page})
			if err != nil {
				return "", err
			}
			items := make([]savedViewOut, 0, len(res.Items))
			for _, v := range res.Items {
				items = append(items, savedViewSummary(v))
			}
			return asJSON(listOf(items, res.Total, page))
		}),
		mcpapi.NewTool(mcpapi.ToolSpec{
			Name:        "get_saved_view",
			Title:       "Get a saved view",
			Description: "Returns one saved view with its query: the FlyQL filter, the columns expression, the time range and the limit.",
			ReadOnly:    true,
			Needs:       needed,
			Visible:     visible,
			Errors:      savedViewErrors,
		}, func(ctx context.Context, caller model.Principal, in getSavedViewIn) (string, error) {
			v, err := d.SavedViews.Get(ctx, caller, in.Source, in.Slug)
			if err != nil {
				return "", err
			}
			return asJSON(savedViewDetail(v))
		}),
	}
}
