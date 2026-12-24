package tools

import (
	"context"
	"encoding/json"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	tokensdomain "github.com/iamtelescope/telescope/internal/domain/apitokens"
	"github.com/iamtelescope/telescope/internal/domain/auditlog"
	connsdomain "github.com/iamtelescope/telescope/internal/domain/connections"
	guardrailsdomain "github.com/iamtelescope/telescope/internal/domain/guardrails"
	"github.com/iamtelescope/telescope/internal/domain/listing"
	"github.com/iamtelescope/telescope/internal/domain/managed"
	"github.com/iamtelescope/telescope/internal/domain/model"
	querydomain "github.com/iamtelescope/telescope/internal/domain/query"
	rbacdomain "github.com/iamtelescope/telescope/internal/domain/rbac"
	rolesdomain "github.com/iamtelescope/telescope/internal/domain/roles"
	savedviewsdomain "github.com/iamtelescope/telescope/internal/domain/savedviews"
	sadomain "github.com/iamtelescope/telescope/internal/domain/serviceaccounts"
	servicesdomain "github.com/iamtelescope/telescope/internal/domain/services"
	settingsdomain "github.com/iamtelescope/telescope/internal/domain/settings"
	sourcesdomain "github.com/iamtelescope/telescope/internal/domain/sources"
	usersdomain "github.com/iamtelescope/telescope/internal/domain/users"
	"github.com/iamtelescope/telescope/internal/mcpapi"
	"github.com/iamtelescope/telescope/internal/rbac"
)

const (
	defaultLimit = 50
	maxLimit     = listing.MaxLimit
)

type Deps struct {
	Users       usersdomain.Service
	Sources     sourcesdomain.Service
	Connections connsdomain.Service
	Services    servicesdomain.Service
	SavedViews  savedviewsdomain.Service
	Guardrails  guardrailsdomain.Service
	Tokens      tokensdomain.Service
	RBAC        rbacdomain.Service
	Roles       rolesdomain.Service
	Accounts    sadomain.Service
	Settings    settingsdomain.Service
	Audit       auditlog.Service
	Query       querydomain.Service
	PublicURL   string
	OAuth       CurrentRevoker
	Version     string
	Commit      string
}

func All(d Deps) []mcpapi.Tool {
	var out []mcpapi.Tool
	out = append(out, d.identityTools()...)
	out = append(out, d.sourceTools()...)
	out = append(out, d.sourceWriteTools()...)
	out = append(out, d.savedViewTools()...)
	out = append(out, d.savedViewWriteTools()...)
	out = append(out, d.connectionTools()...)
	out = append(out, d.connectionWriteTools()...)
	out = append(out, d.connectionBrowseTools()...)
	out = append(out, d.quotaTools()...)
	out = append(out, d.roleTools()...)
	out = append(out, d.groupTools()...)
	out = append(out, d.bindingTools()...)
	out = append(out, d.userTools()...)
	out = append(out, d.accountTools()...)
	out = append(out, d.guardrailTools()...)
	out = append(out, d.systemTools()...)
	out = append(out, d.auditTools()...)
	out = append(out, d.exploreTools()...)
	out = append(out, d.logTools()...)
	out = append(out, d.tokenTools()...)
	return out
}

type CurrentRevoker interface {
	RevokeCurrent(ctx context.Context, caller model.Principal) error
}

type reachKey struct{}

func Prepare(d Deps) func(ctx context.Context, caller model.Principal) (context.Context, error) {
	return func(ctx context.Context, caller model.Principal) (context.Context, error) {
		reach, err := d.Users.Reach(ctx, caller)
		if err != nil {
			return ctx, err
		}
		return context.WithValue(ctx, reachKey{}, reach), nil
	}
}

type visible = func(ctx context.Context, caller model.Principal) (bool, error)

func everyone(context.Context, model.Principal) (bool, error) { return true, nil }

func holds(kind string, perms ...string) visible {
	return func(ctx context.Context, _ model.Principal) (bool, error) {
		reach, _ := ctx.Value(reachKey{}).(rbac.Reach)
		for _, p := range perms {
			if reach.Has(kind, p) {
				return true, nil
			}
		}
		return false, nil
	}
}

const needsNothing = "nothing"

func needs(kind string, perms ...string) string {
	quoted := make([]string, 0, len(perms))
	for _, p := range perms {
		quoted = append(quoted, "`"+p+"`")
	}
	if kind == rbac.RoleKindGlobal {
		return "the global permission " + strings.Join(quoted, " or ")
	}
	return strings.Join(quoted, " or ") + " on a " + strings.ReplaceAll(kind, "_", " ")
}

func anyOf(checks ...visible) visible {
	return func(ctx context.Context, caller model.Principal) (bool, error) {
		for _, check := range checks {
			ok, err := check(ctx, caller)
			if err != nil || ok {
				return ok, err
			}
		}
		return false, nil
	}
}

func allOf(checks ...visible) visible {
	return func(ctx context.Context, caller model.Principal) (bool, error) {
		for _, check := range checks {
			ok, err := check(ctx, caller)
			if err != nil || !ok {
				return false, err
			}
		}
		return true, nil
	}
}

type managerIn struct {
	Manager *string `json:"manager,omitempty" jsonschema:"who manages the object, for example terraform; an empty text removes the label. Only when the person asks."`
}

func (in managerIn) named(given []string) []string {
	if in.Manager == nil {
		return given
	}
	return append(slices.Clone(given), managed.Field)
}

type managerChangeIn struct {
	managerIn
	mcpapi.ManagerArg
}

const nothingToChange = "Give at least one thing to change."

func refuseFields(errs map[string]string, rename map[string]string) error {
	names := make([]string, 0, len(errs))
	for name := range errs {
		names = append(names, name)
	}
	sort.Strings(names)
	parts := make([]string, 0, len(names))
	for _, name := range names {
		shown := name
		if to, ok := rename[name]; ok {
			shown = to
		}
		parts = append(parts, shown+": "+errs[name])
	}
	return mcpapi.Refuse("The arguments are not valid. %s", strings.Join(parts, "; "))
}

type listArgs struct {
	Filter  string `json:"filter,omitempty" jsonschema:"a FlyQL filter over the fields of an item, for example: name~'prod'"`
	OrderBy string `json:"order_by,omitempty" jsonschema:"a field to sort by, with ' desc' for the reverse order"`
	Limit   int    `json:"limit,omitempty" jsonschema:"how many items to return: 50 by default, 200 at most"`
	Offset  int    `json:"offset,omitempty" jsonschema:"how many items to skip; pass next_offset of the last answer to get the next page"`
}

func itoa(n int) string { return strconv.Itoa(n) }

func timePtrText(t *time.Time) string {
	if t == nil {
		return ""
	}
	return timeText(*t)
}

type deletedOut struct {
	Deleted string `json:"deleted"`
}

func asJSON(v any) (string, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

type listOut[T any] struct {
	Items      []T  `json:"items"`
	Total      int  `json:"total"`
	NextOffset *int `json:"next_offset,omitempty"`
}

func pageOf(limit, offset int) (listing.Page, error) {
	switch {
	case limit < 0:
		return listing.Page{}, mcpapi.Refuse("The argument limit must not be negative.")
	case offset < 0:
		return listing.Page{}, mcpapi.Refuse("The argument offset must not be negative.")
	case limit == 0:
		limit = defaultLimit
	case limit > maxLimit:
		return listing.Page{}, mcpapi.Refuse("The argument limit must be at most %d.", maxLimit)
	}
	return listing.Page{Limit: limit, Offset: offset}, nil
}

func listOf[T any](items []T, total int, page listing.Page) listOut[T] {
	out := listOut[T]{Items: items, Total: total}
	if out.Items == nil {
		out.Items = []T{}
	}
	if next := page.Offset + len(items); len(items) > 0 && next < total {
		out.NextOffset = &next
	}
	return out
}

func timeText(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
