package oauth

import (
	"context"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/iamtelescope/telescope/internal/domain/apitokens"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
)

const (
	SetExplore = "explore"
	SetManage  = "manage"
	SetFull    = "full"

	OnlySetProblem = "telescope_grant_set may only be explore, and only for telescopectl"

	ManageDefaultTTL = 24 * time.Hour

	maxGrantSources = 100

	nameMaxLen = 255
)

var (
	exploreSource = []string{rbac.PermSourceRead, rbac.PermSourceUse}

	manageSource = []string{
		rbac.PermSourceRead, rbac.PermSourceUse, rbac.PermSourceEdit, rbac.PermSourceDelete,
		rbac.PermSourceManageGuardrails, rbac.PermSourceManageSavedViews,
	}
	manageConnection = []string{
		rbac.PermConnectionRead, rbac.PermConnectionUse, rbac.PermConnectionEdit, rbac.PermConnectionDelete,
		rbac.PermConnectionManageGuardrails,
	}
	manageGlobal = []string{
		rbac.PermGlobalCreateSource, rbac.PermGlobalCreateConnection, rbac.PermManageOwnSavedViews,
	}

	dangerousSource = []string{rbac.PermSourceEdit, rbac.PermSourceRawQuery}
)

type Grant struct {
	Name     string
	Set      string
	RawQuery bool
	Sources  []string
	Until    *time.Time
}

type SetInfo struct {
	Name          string
	Source        []string
	Connection    []string
	Global        []string
	GlobalMissing []string
	Dangerous     []string
	Optional      []string
	NeedsUntil    bool
	PicksSources  bool
}

func (svc *service) sets(ctx context.Context, owner model.Principal, cli bool, only string) ([]SetInfo, error) {
	explore := SetInfo{Name: SetExplore, Source: slices.Clone(exploreSource), PicksSources: true}
	if cli {
		if only == SetExplore {
			return []SetInfo{explore}, nil
		}
		return []SetInfo{explore, {Name: SetFull}}, nil
	}
	held, err := rbac.GlobalPermissionsFor(ctx, svc.store, model.Principal{ID: owner.ID, Username: owner.Username, Kind: owner.Kind})
	if err != nil {
		return nil, err
	}
	manage := SetInfo{
		Name:       SetManage,
		Source:     slices.Clone(manageSource),
		Connection: slices.Clone(manageConnection),
		Dangerous:  []string{rbac.PermSourceEdit},
		Optional:   []string{rbac.PermSourceRawQuery},
		NeedsUntil: true,
	}
	for _, p := range manageGlobal {
		if slices.Contains(held, p) {
			manage.Global = append(manage.Global, p)
		} else {
			manage.GlobalMissing = append(manage.GlobalMissing, p)
		}
	}
	return []SetInfo{explore, manage}, nil
}

func (svc *service) scopesOf(ctx context.Context, owner model.Principal, cli bool, only string, g Grant, now time.Time) ([]apitokens.ScopeInput, FieldErrors, error) {
	errs := FieldErrors{}
	sets, err := svc.sets(ctx, owner, cli, only)
	if err != nil {
		return nil, nil, err
	}
	i := slices.IndexFunc(sets, func(s SetInfo) bool { return s.Name == g.Set })
	if i < 0 {
		errs["set"] = "choose what the client may do"
		if only != "" {
			errs["set"] = "this sign-in asked for read-only access; to give more, sign in again without --read-only"
		}
		return nil, errs, nil
	}
	set := sets[i]

	if g.RawQuery && !slices.Contains(set.Optional, rbac.PermSourceRawQuery) {
		errs["raw_query"] = "raw SQL is given only with the manage set"
	}
	sources := slices.Compact(slices.Sorted(slices.Values(g.Sources)))
	switch {
	case len(sources) > 0 && !set.PicksSources:
		errs["sources"] = "the " + set.Name + " set is for every source"
	case len(sources) > maxGrantSources:
		errs["sources"] = "too many sources; choose fewer, or all of them"
	case slices.Contains(sources, ""):
		errs["sources"] = "a source has no name"
	}
	switch {
	case g.Until != nil && !g.Until.After(now):
		errs["until"] = "the end of access must be in the future"
	case set.NeedsUntil && g.Until == nil:
		errs["until"] = "the manage set needs an end of access"
	case set.NeedsUntil && g.Until.After(now.Add(svc.cfg.ManageMaxTTL)):
		errs["until"] = "the manage set is given for at most " + svc.cfg.ManageMaxTTL.String()
	}
	if len(errs) > 0 {
		return nil, errs, nil
	}
	if set.Name == SetFull {
		return nil, nil, nil
	}

	sourcePerms := slices.Clone(set.Source)
	if g.RawQuery {
		sourcePerms = append(sourcePerms, rbac.PermSourceRawQuery)
	}
	var out []apitokens.ScopeInput
	if len(sources) == 0 {
		out = append(out, apitokens.ScopeInput{Kind: rbac.RoleKindSource, Permissions: sourcePerms})
	}
	for _, slug := range sources {
		out = append(out, apitokens.ScopeInput{Kind: rbac.RoleKindSource, Object: slug, Permissions: sourcePerms})
	}
	if len(set.Connection) > 0 {
		out = append(out, apitokens.ScopeInput{Kind: rbac.RoleKindConnection, Permissions: set.Connection})
	}
	if len(set.Global) > 0 {
		out = append(out, apitokens.ScopeInput{Kind: rbac.RoleKindGlobal, Permissions: set.Global})
	}
	return out, nil, nil
}

func modeOf(set string) string {
	if set == SetFull {
		return store.APITokenModeFull
	}
	return store.APITokenModeScoped
}

func cleanName(raw string) (string, string) {
	name := strings.TrimSpace(raw)
	switch {
	case len(name) > nameMaxLen:
		return "", "the name must be at most 255 characters"
	case strings.ContainsFunc(name, unicode.IsControl):
		return "", "the name has a character that cannot be shown"
	}
	return name, ""
}

func IsDangerous(kind, permission string) bool {
	return kind == rbac.RoleKindSource && slices.Contains(dangerousSource, permission)
}

func GrantOf(c Connection) Grant {
	g := Grant{Name: c.Name, Set: c.Set, Until: c.ExpiresAt}
	for _, sc := range c.Scopes {
		if sc.Kind != rbac.RoleKindSource {
			continue
		}
		if sc.SourceSlug != nil {
			g.Sources = append(g.Sources, *sc.SourceSlug)
		}
		if c.Set == SetManage && slices.Contains(sc.Permissions, rbac.PermSourceRawQuery) {
			g.RawQuery = true
		}
	}
	return g
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
