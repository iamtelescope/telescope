package tools

import (
	"context"
	"time"

	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/domain/patch"
	savedviewsdomain "github.com/iamtelescope/telescope/internal/domain/savedviews"
	"github.com/iamtelescope/telescope/internal/mcpapi"
	"github.com/iamtelescope/telescope/internal/rbac"
)

var savedViewFieldNames = map[string]string{
	"data.columns": "columns", "data.query": "query", "data.raw_query": "raw_query", "data.from": "from", "data.to": "to",
	"data.timeZone": "time_zone", "data.limit": "limit", "data.graph_group_by": "group_by", "data": "query",
}

func timePointIn(text string) savedviewsdomain.TimePoint {
	if t, err := time.Parse(time.RFC3339, text); err == nil {
		return savedviewsdomain.At(t)
	}
	return savedviewsdomain.TimePoint{Relative: text}
}

type createSavedViewIn struct {
	Source      string `json:"source" jsonschema:"the slug of the source"`
	Name        string `json:"name" jsonschema:"the name people see"`
	Description string `json:"description,omitempty"`
	Scope       string `json:"scope,omitempty" jsonschema:"personal (default): the view of the owner of this connection. source: a view of the source, for everyone who reads it."`
	Shared      bool   `json:"shared,omitempty" jsonschema:"a personal view that other readers of the source may open"`
	Query       string `json:"query,omitempty" jsonschema:"a FlyQL filter over the columns of the source"`
	RawQuery    string `json:"raw_query,omitempty" jsonschema:"a raw SQL condition; it needs the permission raw_query on the source"`
	Columns     string `json:"columns,omitempty" jsonschema:"the columns to show, separated by commas"`
	From        string `json:"from,omitempty" jsonschema:"the start of the time range: now-15m, now-1h, now-7d, or an RFC 3339 time"`
	To          string `json:"to,omitempty" jsonschema:"the end of the time range: now, or an RFC 3339 time"`
	TimeZone    string `json:"time_zone,omitempty" jsonschema:"an IANA time zone name, for example Europe/Berlin"`
	Limit       int    `json:"limit,omitempty" jsonschema:"how many rows a run of the view asks for"`
	GroupBy     string `json:"group_by,omitempty" jsonschema:"a column to group the histogram by"`
	managerIn
}

type updateSavedViewIn struct {
	Source      string  `json:"source" jsonschema:"the slug of the source"`
	Slug        string  `json:"slug" jsonschema:"the slug of the saved view to change"`
	Name        *string `json:"name,omitempty"`
	Description *string `json:"description,omitempty"`
	Scope       *string `json:"scope,omitempty" jsonschema:"personal or source"`
	Shared      *bool   `json:"shared,omitempty"`
	Query       *string `json:"query,omitempty"`
	RawQuery    *string `json:"raw_query,omitempty"`
	Columns     *string `json:"columns,omitempty"`
	From        *string `json:"from,omitempty"`
	To          *string `json:"to,omitempty"`
	TimeZone    *string `json:"time_zone,omitempty"`
	Limit       *int    `json:"limit,omitempty"`
	GroupBy     *string `json:"group_by,omitempty"`
	managerChangeIn
}

func (d Deps) savedViewWriteTools() []mcpapi.Tool {
	visible := anyOf(
		holds(rbac.RoleKindSource, rbac.PermSourceManageSavedViews),
		allOf(holds(rbac.RoleKindGlobal, rbac.PermManageOwnSavedViews), holds(rbac.RoleKindSource, rbac.PermSourceRead)),
	)
	needed := needs(rbac.RoleKindSource, rbac.PermSourceManageSavedViews) + ", or " +
		needs(rbac.RoleKindGlobal, rbac.PermManageOwnSavedViews) + " with " + needs(rbac.RoleKindSource, rbac.PermSourceRead)
	return []mcpapi.Tool{
		mcpapi.NewTool(mcpapi.ToolSpec{
			Name:  "create_saved_view",
			Title: "Create a saved view",
			Description: "Stores a query on a source as a saved view: filter, columns and time range. A personal view " +
				"belongs to the owner of this connection. A view of the source needs the permission manage_saved_views on it.",
			Needs:   needed,
			Visible: visible,
			Errors:  savedViewErrors,
		}, func(ctx context.Context, caller model.Principal, in createSavedViewIn) (string, error) {
			scope := in.Scope
			if scope == "" {
				scope = savedviewsdomain.ScopePersonal
			}
			data := savedviewsdomain.Data{
				Query: in.Query, RawQuery: in.RawQuery, TimeZone: in.TimeZone, Limit: in.Limit,
			}
			if in.Columns != "" {
				data.Columns = &in.Columns
			}
			if in.GroupBy != "" {
				data.GraphGroupBy = &in.GroupBy
			}
			if in.From != "" {
				data.From = timePointIn(in.From)
			}
			if in.To != "" {
				data.To = timePointIn(in.To)
			}
			v, fieldErrs, err := d.SavedViews.Create(ctx, caller, in.Source, savedviewsdomain.CreateInput{
				Scope: scope, Name: in.Name, Description: in.Description, Shared: in.Shared, Data: data, ManagedBy: in.Manager,
			})
			if err != nil {
				return "", err
			}
			if len(fieldErrs) > 0 {
				return "", refuseFields(fieldErrs, savedViewFieldNames)
			}
			return asJSON(savedViewDetail(v))
		}),
		mcpapi.NewTool(mcpapi.ToolSpec{
			Name:        "update_saved_view",
			Title:       "Change a saved view",
			Description: "Changes a saved view; what is not given stays. The answer is the view after the change.",
			Idempotent:  true,
			Needs:       needed,
			Visible:     visible,
			Errors:      savedViewErrors,
		}, func(ctx context.Context, caller model.Principal, in updateSavedViewIn) (string, error) {
			change := savedviewsdomain.UpdateInput{ManagedBy: in.Manager}
			var paths []string
			text := func(path string, dst *string, src *string) {
				if src != nil {
					*dst = *src
					paths = append(paths, path)
				}
			}
			text("name", &change.Name, in.Name)
			text("description", &change.Description, in.Description)
			text("scope", &change.Scope, in.Scope)
			text("data.query", &change.Data.Query, in.Query)
			text("data.raw_query", &change.Data.RawQuery, in.RawQuery)
			text("data.time_zone", &change.Data.TimeZone, in.TimeZone)
			if in.Shared != nil {
				change.Shared = *in.Shared
				paths = append(paths, "shared")
			}
			if in.Limit != nil {
				change.Data.Limit = *in.Limit
				paths = append(paths, "data.limit")
			}
			if in.Columns != nil {
				change.Data.Columns = in.Columns
				paths = append(paths, "data.columns")
			}
			if in.GroupBy != nil {
				change.Data.GraphGroupBy = in.GroupBy
				paths = append(paths, "data.graph_group_by")
			}
			if in.From != nil {
				change.Data.From = timePointIn(*in.From)
				paths = append(paths, "data.from")
			}
			if in.To != nil {
				change.Data.To = timePointIn(*in.To)
				paths = append(paths, "data.to")
			}
			if len(paths) == 0 && in.Manager == nil {
				return "", mcpapi.Refuse(nothingToChange)
			}
			v, fieldErrs, err := d.SavedViews.Update(ctx, caller, in.Source, in.Slug, change, patch.Of(paths...))
			if err != nil {
				return "", err
			}
			if len(fieldErrs) > 0 {
				return "", refuseFields(fieldErrs, savedViewFieldNames)
			}
			return asJSON(savedViewDetail(v))
		}),
		mcpapi.NewTool(mcpapi.ToolSpec{
			Name:        "delete_saved_view",
			Title:       "Delete a saved view",
			Description: "Deletes a saved view. It cannot be undone. The logs and the source stay.",
			Destructive: true,
			Needs:       needed,
			Visible:     visible,
			Errors:      savedViewErrors,
		}, func(ctx context.Context, caller model.Principal, in managedGetSavedViewIn) (string, error) {
			if err := d.SavedViews.Delete(ctx, caller, in.Source, in.Slug, ""); err != nil {
				return "", err
			}
			return asJSON(deletedOut{Deleted: in.Slug})
		}),
	}
}

type managedGetSavedViewIn struct {
	getSavedViewIn
	mcpapi.ManagerArg
}
