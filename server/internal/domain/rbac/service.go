package rbac

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/conditional"
	"github.com/iamtelescope/telescope/internal/domain/listing"
	"github.com/iamtelescope/telescope/internal/domain/managed"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/domain/rolebinding"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
)

var ErrRoleNotFound = errors.New("rbac: role not found")

var ErrUnknownGlobalRole = errors.New("rbac: unknown global role")

var ErrForbidden = errors.New("rbac: forbidden")

var ErrUserNotFound = errors.New("rbac: user not found")

var ErrGroupNotFound = errors.New("rbac: group not found")

var ErrGroupSlugTaken = errors.New("rbac: group slug already taken")

var ErrAlreadyMember = errors.New("rbac: already a member of the group")

var ErrOIDCManagedGroup = errors.New("rbac: the members of the group come from OIDC")

type ForbiddenError struct {
	base       error
	Permission string
}

func Forbidden(base error, perm string) error {
	return &ForbiddenError{base: base, Permission: perm}
}

func (e *ForbiddenError) Error() string { return "permission denied: needs " + e.Permission }

func (e *ForbiddenError) Unwrap() error { return e.base }

type CycleError struct {
	Message string
}

func (e *CycleError) Error() string {
	return e.Message
}

type FieldErrors = map[string]string

const groupNameMax = 64

type Service interface {
	ListSimpleUsers(ctx context.Context, caller model.Principal, q SimpleUserQuery) (listing.Result[SimpleUser], error)
	ListSimpleGroups(ctx context.Context, caller model.Principal, q ListQuery) (listing.Result[SimpleGroup], error)
	ListSubjects(ctx context.Context, caller model.Principal, q SubjectQuery) (listing.Result[SubjectSummary], error)

	ListUsers(ctx context.Context, caller model.Principal, q UserListQuery) (listing.Result[UserAccess], error)
	GetUser(ctx context.Context, caller model.Principal, username string) (UserAccess, error)

	ListGroups(ctx context.Context, caller model.Principal, q GroupListQuery) (listing.Result[Group], error)
	GetGroup(ctx context.Context, caller model.Principal, slug string) (Group, error)
	ListGroupMembers(ctx context.Context, caller model.Principal, slug string, q ListQuery) (listing.Result[GroupMember], error)
	CreateGroup(ctx context.Context, caller model.Principal, in CreateGroupInput) (Group, FieldErrors, error)
	UpdateGroupName(ctx context.Context, caller model.Principal, slug, name, etag string) (Group, FieldErrors, error)
	UpdateGroup(ctx context.Context, caller model.Principal, slug string, in UpdateGroupInput) (Group, FieldErrors, error)
	DeleteGroup(ctx context.Context, caller model.Principal, slug, etag string) error
	AddGroupMembers(ctx context.Context, caller model.Principal, slug string, members []rolebinding.Subject, requireNew bool) ([]GroupMember, FieldErrors, error)
	RemoveGroupMembers(ctx context.Context, caller model.Principal, slug string, members []rolebinding.Subject, uids []string) (FieldErrors, error)
	SetGroupMembers(ctx context.Context, caller model.Principal, slug string, in MemberSetInput) (MemberSetResult, FieldErrors, error)
	GroupMembersRevision(ctx context.Context, caller model.Principal, slug string) (string, error)
	AddUsersToGroup(ctx context.Context, caller model.Principal, slug string, usernames []string) error
	RemoveUsersFromGroup(ctx context.Context, caller model.Principal, slug string, usernames []string) error

	ListRoles(ctx context.Context, caller model.Principal) ([]Role, error)
	ListRolesPage(ctx context.Context, caller model.Principal, q RoleListQuery) (listing.Result[Role], error)
	GrantableGlobalRoles(ctx context.Context, caller model.Principal) ([]rbac.GrantableRole, error)
	GetRole(ctx context.Context, caller model.Principal, kind, slug string) (Role, error)
	ListGlobalRoleBindings(ctx context.Context, caller model.Principal, q rolebinding.Query) (listing.Result[rolebinding.Binding], error)
	ListSubjectRoleBindings(ctx context.Context, caller model.Principal, s rolebinding.Subject, q rolebinding.Query) (listing.Result[rolebinding.Binding], error)
	GrantGlobalRole(ctx context.Context, caller model.Principal, s rolebinding.Subject, role string, opts rolebinding.Options) (rolebinding.Binding, bool, FieldErrors, error)
	RevokeGlobalRole(ctx context.Context, caller model.Principal, s rolebinding.Subject, role string, opts rolebinding.Options) (FieldErrors, error)
	SetGlobalRoleBindings(ctx context.Context, caller model.Principal, in rolebinding.SetInput) (rolebinding.SetResult, FieldErrors, error)
	SetGlobalRoleBindingManager(ctx context.Context, caller model.Principal, uid, manager string) (rolebinding.Binding, error)
	SetGlobalRoleManager(ctx context.Context, caller model.Principal, s rolebinding.Subject, role, manager string) (rolebinding.Binding, error)
	GlobalRoleBindingRevision(ctx context.Context, caller model.Principal) (string, error)
	GrantGlobalRoleToGroup(ctx context.Context, caller model.Principal, slug string, role string) error
	RevokeGlobalRoleFromGroup(ctx context.Context, caller model.Principal, slug string, role string) error
	GrantGlobalRoleToUser(ctx context.Context, caller model.Principal, username string, role string) error
	RevokeGlobalRoleFromUser(ctx context.Context, caller model.Principal, username string, role string) error
}

type Store interface {
	rbac.GlobalRBACStore

	ListUsersPage(ctx context.Context, in store.UserListParams) ([]store.User, int, error)
	ListUsersWithGroupsPage(ctx context.Context, in store.UserListParams) ([]store.UserWithGroups, int, error)
	GetUserWithGroupsByID(ctx context.Context, id int64) (store.UserWithGroups, error)
	GetUserByUsername(ctx context.Context, username string) (store.User, error)
	GetUserRefsByUsernames(ctx context.Context, usernames []string) (map[string]store.UserRef, error)
	GetServiceAccountByUsername(ctx context.Context, username string) (store.ServiceAccount, error)
	ListGroupsPage(ctx context.Context, in store.GroupListParams) ([]store.GroupSummary, int, error)
	GetGroupWithDetailsByID(ctx context.Context, id int64) (store.GroupWithDetails, error)
	GetGroupBySlug(ctx context.Context, slug string) (store.Group, error)
	GroupSlugExists(ctx context.Context, slug string) (bool, error)
	ListGroupMembersPage(ctx context.Context, in store.GroupMemberListParams) ([]store.GroupMember, int, error)
	ListAllGroupMembers(ctx context.Context, groupID int64) ([]store.GroupMember, error)
	GroupMembersRevision(ctx context.Context, groupID int64) (string, error)
	CreateGroup(ctx context.Context, slug, name string) (store.Group, error)
	UpdateGroupName(ctx context.Context, id int64, name string) error
	SetGroupManagedBy(ctx context.Context, id int64, managedBy string) error
	DeleteGroup(ctx context.Context, id int64) error
	AddUsersToGroup(ctx context.Context, groupID int64, userIDs []int64) error
	RemoveUsersFromGroup(ctx context.Context, groupID int64, userIDs []int64) error
	CountGlobalRoleBindings(ctx context.Context) ([]store.GlobalRoleBindingCount, error)
	CountRoleBindingsOfKind(ctx context.Context, kind string) (map[string]int, error)
	GrantGlobalRoleToGroup(ctx context.Context, groupID int64, role string) error
	RevokeGlobalRoleFromGroup(ctx context.Context, groupID int64, role string) error
	GrantGlobalRoleToUser(ctx context.Context, userID int64, role string) error
	RevokeGlobalRoleFromUser(ctx context.Context, userID int64, role string) error
	ListGlobalRoleBindingsPage(ctx context.Context, in store.RoleBindingListParams) ([]store.RoleBindingRow, int, error)
	RoleBindingRevision(ctx context.Context, object store.RoleBindingObject, objectID int64) (string, error)
	GrantRoleBinding(ctx context.Context, object store.RoleBindingObject, key store.RoleBindingKey) (store.RoleBindingRow, bool, error)
	ListSubjectRoleBindingsPage(ctx context.Context, in store.SubjectRoleBindingListParams) ([]store.SubjectRoleBindingRow, int, error)
	AnyVisible(ctx context.Context, kind store.VisibleKind, v store.Visibility) (bool, error)
	WithTx(ctx context.Context, fn func(tx store.Store) error) error
}

type MappedGroup struct {
	Slug     string
	Provider string
}

func NewService(s Store, rec *audit.Recorder, mapped ...MappedGroup) Service {
	providers := make(map[string][]string, len(mapped))
	for _, m := range mapped {
		providers[m.Slug] = append(providers[m.Slug], m.Provider)
	}
	return &service{store: s, audit: rec, oidcGroups: providers}
}

type service struct {
	store      Store
	audit      *audit.Recorder
	oidcGroups map[string][]string
}

func (svc *service) withOIDC(g Group) Group {
	g.OIDCManaged = len(svc.oidcGroups[g.Slug]) > 0
	return g
}

var (
	userSortKeys = []store.UserSort{
		store.UserSortUsername, store.UserSortFirstName,
		store.UserSortLastName, store.UserSortIsActive, store.UserSortLastLogin,
	}
	groupSortKeys = []store.GroupSort{store.GroupSortName, store.GroupSortSlug, store.GroupSortUserCount, store.GroupSortCreatedAt, store.GroupSortUpdatedAt}

	simpleUserSortKeys  = []store.UserSort{store.UserSortUsername, store.UserSortFirstName, store.UserSortLastName}
	simpleGroupSortKeys = []store.GroupSort{store.GroupSortName}
)

func userListParams(q ListQuery, allowed []store.UserSort) (store.UserListParams, error) {
	page, err := q.Page.Normalize()
	if err != nil {
		return store.UserListParams{}, err
	}
	search, err := listing.NormalizeSearch(q.Search)
	if err != nil {
		return store.UserListParams{}, err
	}
	sortKey, err := listing.SortKey(q.Sort, allowed, store.UserSortUsername)
	if err != nil {
		return store.UserListParams{}, err
	}
	return store.UserListParams{
		Search: search,
		Sort:   sortKey,
		Desc:   q.Sort.Desc,
		Window: store.Window{Limit: page.Limit, Offset: page.Offset},
	}, nil
}

func groupListParams(q ListQuery, allowed []store.GroupSort) (store.GroupListParams, error) {
	page, err := q.Page.Normalize()
	if err != nil {
		return store.GroupListParams{}, err
	}
	search, err := listing.NormalizeSearch(q.Search)
	if err != nil {
		return store.GroupListParams{}, err
	}
	sortKey, err := listing.SortKey(q.Sort, allowed, store.GroupSortName)
	if err != nil {
		return store.GroupListParams{}, err
	}
	return store.GroupListParams{
		Search: search,
		Sort:   sortKey,
		Desc:   q.Sort.Desc,
		Window: store.Window{Limit: page.Limit, Offset: page.Offset},
	}, nil
}

func (svc *service) requireSubjectPicker(ctx context.Context, caller model.Principal, global string) error {
	if err := rbac.RequireGlobalPermission(ctx, svc.store, caller, global); err == nil {
		return nil
	} else if !errors.Is(err, rbac.ErrForbidden) {
		return err
	}
	checks := []struct {
		kind store.VisibleKind
		vis  func(context.Context, rbac.GlobalRBACStore, model.Principal, string) (store.Visibility, error)
		perm string
	}{
		{store.VisibleSources, rbac.SourceVisibility, rbac.PermSourceGrant},
		{store.VisibleSources, rbac.SourceVisibility, rbac.PermSourceManageGuardrails},
		{store.VisibleConnections, rbac.ConnectionVisibility, rbac.PermConnectionGrant},
		{store.VisibleConnections, rbac.ConnectionVisibility, rbac.PermConnectionManageGuardrails},
		{store.VisibleServiceAccounts, rbac.ServiceAccountVisibility, rbac.PermServiceAccountGrant},
	}
	for _, c := range checks {
		v, err := c.vis(ctx, svc.store, caller, c.perm)
		if err != nil {
			return err
		}
		ok, err := svc.store.AnyVisible(ctx, c.kind, v)
		if err != nil {
			return err
		}
		if ok {
			return nil
		}
	}
	return ErrForbidden
}

func (svc *service) ListSimpleUsers(ctx context.Context, caller model.Principal, q SimpleUserQuery) (listing.Result[SimpleUser], error) {
	if err := svc.requireSubjectPicker(ctx, caller, rbac.PermGlobalReadUser); err != nil {
		return listing.Result[SimpleUser]{}, err
	}
	params, err := userListParams(q.ListQuery, simpleUserSortKeys)
	if err != nil {
		return listing.Result[SimpleUser]{}, err
	}
	switch q.Kind {
	case "", store.UserKindUser, store.UserKindServiceAccount:
		params.Kind = q.Kind
	default:
		return listing.Result[SimpleUser]{}, listing.Invalid("kind", "must be user or service_account")
	}
	rows, total, err := svc.store.ListUsersPage(ctx, params)
	if err != nil {
		return listing.Result[SimpleUser]{}, err
	}
	out := make([]SimpleUser, 0, len(rows))
	for _, u := range rows {
		out = append(out, simpleUserFromStore(u))
	}
	return listing.Result[SimpleUser]{Items: out, Total: total}, nil
}

func (svc *service) require(ctx context.Context, caller model.Principal, perm string) error {
	err := rbac.RequireGlobalPermission(ctx, svc.store, caller, perm)
	if errors.Is(err, rbac.ErrForbidden) {
		return Forbidden(ErrForbidden, perm)
	}
	return err
}

func (svc *service) mayChange(ctx context.Context, caller model.Principal, perm string, action audit.Action, target func() audit.Target) error {
	err := rbac.RequireGlobalPermission(ctx, svc.store, caller, perm)
	if err != nil {
		svc.audit.Refuse(ctx, svc.store, err, caller, action, target())
	}
	if errors.Is(err, rbac.ErrForbidden) {
		return Forbidden(ErrForbidden, perm)
	}
	return err
}

func (svc *service) groupBySlug(ctx context.Context, slug string) func() audit.Target {
	return func() audit.Target {
		if g, err := svc.store.GetGroupBySlug(ctx, slug); err == nil {
			return groupTarget(g)
		}
		return audit.Requested(audit.TargetGroup, slug)
	}
}

func globalTarget() audit.Target { return audit.Target{Kind: audit.TargetGlobal} }

func validateGroupName(raw string, maxLen int) (string, string) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", "name is required"
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f || common.IsInvisibleRune(r) {
			return "", "name contains invalid characters"
		}
	}
	if utf8.RuneCountInString(name) > maxLen {
		return "", fmt.Sprintf("name must be %d chars or fewer", maxLen)
	}
	return name, ""
}

func (svc *service) ListUsers(ctx context.Context, caller model.Principal, q UserListQuery) (listing.Result[UserAccess], error) {
	if err := svc.require(ctx, caller, rbac.PermGlobalReadUser); err != nil {
		return listing.Result[UserAccess]{}, err
	}
	params, err := userListParams(q.ListQuery, userSortKeys)
	if err != nil {
		return listing.Result[UserAccess]{}, err
	}
	params.SearchGroupNames = true
	fq, err := UserFilter.Compile(q.Filter, q.OrderBy)
	if err != nil {
		return listing.Result[UserAccess]{}, err
	}
	params.Where, params.OrderColumn, params.Desc = fq.Where, fq.OrderColumn, fq.DescOr(params.Desc)
	if q.ExcludeGroup != "" {
		id, err := svc.groupID(ctx, q.ExcludeGroup)
		if errors.Is(err, ErrGroupNotFound) {
			return listing.Result[UserAccess]{}, listing.Invalid("exclude_group", "no group %q", q.ExcludeGroup)
		}
		if err != nil {
			return listing.Result[UserAccess]{}, err
		}
		params.ExcludeGroupID = id
	}
	rows, total, err := svc.store.ListUsersWithGroupsPage(ctx, params)
	if err != nil {
		return listing.Result[UserAccess]{}, err
	}
	visible, err := GlobalRolesVisible(ctx, svc.store, caller)
	if err != nil {
		return listing.Result[UserAccess]{}, err
	}
	out := make([]UserAccess, 0, len(rows))
	for _, r := range rows {
		u := UserAccessFromStore(r)
		if !visible {
			u = u.WithoutGlobalRoles()
		}
		out = append(out, u)
	}
	return listing.Result[UserAccess]{Items: out, Total: total}, nil
}

func (svc *service) userID(ctx context.Context, username string) (int64, error) {
	u, err := svc.store.GetUserByUsername(ctx, username)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return 0, ErrUserNotFound
		}
		return 0, err
	}
	return u.ID, nil
}

func (svc *service) GetUser(ctx context.Context, caller model.Principal, username string) (UserAccess, error) {
	if err := svc.require(ctx, caller, rbac.PermGlobalReadUser); err != nil {
		return UserAccess{}, err
	}
	id, err := svc.userID(ctx, username)
	if err != nil {
		return UserAccess{}, err
	}
	return svc.userAccess(ctx, caller, id)
}

func (svc *service) userAccess(ctx context.Context, caller model.Principal, id int64) (UserAccess, error) {
	r, err := svc.store.GetUserWithGroupsByID(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return UserAccess{}, ErrUserNotFound
	}
	if err != nil {
		return UserAccess{}, err
	}
	visible, err := GlobalRolesVisible(ctx, svc.store, caller)
	if err != nil {
		return UserAccess{}, err
	}
	if !visible {
		return UserAccessFromStore(r).WithoutGlobalRoles(), nil
	}
	return UserAccessFromStore(r), nil
}

func (svc *service) ListSimpleGroups(ctx context.Context, caller model.Principal, q ListQuery) (listing.Result[SimpleGroup], error) {
	if err := svc.requireSubjectPicker(ctx, caller, rbac.PermGlobalReadGroup); err != nil {
		return listing.Result[SimpleGroup]{}, err
	}
	params, err := groupListParams(q, simpleGroupSortKeys)
	if err != nil {
		return listing.Result[SimpleGroup]{}, err
	}
	rows, total, err := svc.store.ListGroupsPage(ctx, params)
	if err != nil {
		return listing.Result[SimpleGroup]{}, err
	}
	out := make([]SimpleGroup, 0, len(rows))
	for _, g := range rows {
		out = append(out, SimpleGroup{Slug: g.Slug, Name: g.Name})
	}
	return listing.Result[SimpleGroup]{Items: out, Total: total}, nil
}

func (svc *service) ListSubjects(ctx context.Context, caller model.Principal, q SubjectQuery) (listing.Result[SubjectSummary], error) {
	switch q.Kind {
	case store.UserKindUser, store.UserKindServiceAccount:
		return svc.listUserSubjects(ctx, caller, q)
	case "group":
		return svc.listGroupSubjects(ctx, caller, q.ListQuery)
	}
	return listing.Result[SubjectSummary]{}, listing.Invalid("kind", "must be user, group or service_account")
}

func (svc *service) listUserSubjects(ctx context.Context, caller model.Principal, q SubjectQuery) (listing.Result[SubjectSummary], error) {
	if err := svc.requireSubjectPicker(ctx, caller, rbac.PermGlobalReadUser); err != nil {
		return listing.Result[SubjectSummary]{}, err
	}
	params, err := userListParams(q.ListQuery, simpleUserSortKeys)
	if err != nil {
		return listing.Result[SubjectSummary]{}, err
	}
	fq, err := SubjectUserFilter.Compile(q.Filter, q.OrderBy)
	if err != nil {
		return listing.Result[SubjectSummary]{}, err
	}
	params.Kind = q.Kind
	params.Where, params.OrderColumn, params.Desc = fq.Where, fq.OrderColumn, fq.DescOr(params.Desc)
	rows, total, err := svc.store.ListUsersPage(ctx, params)
	if err != nil {
		return listing.Result[SubjectSummary]{}, err
	}
	out := make([]SubjectSummary, 0, len(rows))
	for _, u := range rows {
		out = append(out, SubjectSummary{Kind: q.Kind, Name: u.Username, DisplayName: strings.TrimSpace(u.FirstName + " " + u.LastName)})
	}
	return listing.Result[SubjectSummary]{Items: out, Total: total}, nil
}

func (svc *service) listGroupSubjects(ctx context.Context, caller model.Principal, q ListQuery) (listing.Result[SubjectSummary], error) {
	if err := svc.requireSubjectPicker(ctx, caller, rbac.PermGlobalReadGroup); err != nil {
		return listing.Result[SubjectSummary]{}, err
	}
	params, err := groupListParams(q, simpleGroupSortKeys)
	if err != nil {
		return listing.Result[SubjectSummary]{}, err
	}
	fq, err := SubjectGroupFilter.Compile(q.Filter, q.OrderBy)
	if err != nil {
		return listing.Result[SubjectSummary]{}, err
	}
	params.Where, params.OrderColumn, params.Desc = fq.Where, fq.OrderColumn, fq.DescOr(params.Desc)
	rows, total, err := svc.store.ListGroupsPage(ctx, params)
	if err != nil {
		return listing.Result[SubjectSummary]{}, err
	}
	out := make([]SubjectSummary, 0, len(rows))
	for _, g := range rows {
		out = append(out, SubjectSummary{Kind: "group", Name: g.Slug, DisplayName: g.Name})
	}
	return listing.Result[SubjectSummary]{Items: out, Total: total}, nil
}

func (svc *service) ListGroups(ctx context.Context, caller model.Principal, q GroupListQuery) (listing.Result[Group], error) {
	if err := svc.require(ctx, caller, rbac.PermGlobalReadGroup); err != nil {
		return listing.Result[Group]{}, err
	}
	params, err := groupListParams(q.ListQuery, groupSortKeys)
	if err != nil {
		return listing.Result[Group]{}, err
	}
	fq, err := GroupFilter.Compile(q.Filter, q.OrderBy)
	if err != nil {
		return listing.Result[Group]{}, err
	}
	params.Where, params.OrderColumn, params.Desc = fq.Where, fq.OrderColumn, fq.DescOr(params.Desc)
	if q.Member != nil {
		switch store.RoleBindingSubject(q.Member.Kind) {
		case store.RoleBindingSubjectUser, store.RoleBindingSubjectServiceAccount:
		default:
			return listing.Result[Group]{}, listing.Invalid("member", "member kind must be user or service_account")
		}
		if q.Member.Name == "" {
			return listing.Result[Group]{}, listing.Invalid("member", "member name is required")
		}
		params.MemberKind, params.MemberName = q.Member.Kind, q.Member.Name
	}
	rows, total, err := svc.store.ListGroupsPage(ctx, params)
	if err != nil {
		return listing.Result[Group]{}, err
	}
	out := make([]Group, 0, len(rows))
	for _, g := range rows {
		out = append(out, svc.withOIDC(Group{ID: g.ID, UID: g.UID, Slug: g.Slug, Name: g.Name, UserCount: g.UserCount, ManagedBy: g.ManagedBy, Etag: g.Etag, CreatedAt: g.CreatedAt, UpdatedAt: g.UpdatedAt}))
	}
	return listing.Result[Group]{Items: out, Total: total}, nil
}

func (svc *service) groupID(ctx context.Context, slug string) (int64, error) {
	g, err := svc.store.GetGroupBySlug(ctx, slug)
	if errors.Is(err, store.ErrNotFound) {
		return 0, ErrGroupNotFound
	}
	if err != nil {
		return 0, err
	}
	return g.ID, nil
}

type groupReader interface {
	rbac.GlobalRBACStore
	GetGroupWithDetailsByID(ctx context.Context, id int64) (store.GroupWithDetails, error)
}

func (svc *service) group(ctx context.Context, caller model.Principal, id int64) (Group, error) {
	g, err := loadGroup(ctx, svc.store, caller, id)
	return svc.withOIDC(g), err
}

func loadGroup(ctx context.Context, s groupReader, caller model.Principal, id int64) (Group, error) {
	r, err := s.GetGroupWithDetailsByID(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return Group{}, ErrGroupNotFound
	}
	if err != nil {
		return Group{}, err
	}
	g := groupFromStore(r)
	visible, err := GlobalRolesVisible(ctx, s, caller)
	if err != nil {
		return Group{}, err
	}
	if !visible {
		g.Roles, g.RoleManagers = []string{}, nil
	}
	return g, nil
}

func (svc *service) GetGroup(ctx context.Context, caller model.Principal, slug string) (Group, error) {
	check := svc.require(ctx, caller, rbac.PermGlobalReadGroup)
	if a := audit.AttemptFrom(ctx); a == audit.GroupUpdate {
		check = svc.mayChange(ctx, caller, rbac.PermGlobalEditGroup, a, svc.groupBySlug(ctx, slug))
	}
	if err := check; err != nil {
		return Group{}, err
	}
	id, err := svc.groupID(ctx, slug)
	if err != nil {
		return Group{}, err
	}
	return svc.group(ctx, caller, id)
}

var memberSortKeys = []store.UserSort{
	store.UserSortUsername, store.UserSortFirstName, store.UserSortLastName,
	store.UserSortIsActive, store.UserSortLastLogin, store.UserSortJoinedAt,
}

func (svc *service) ListGroupMembers(ctx context.Context, caller model.Principal, slug string, q ListQuery) (listing.Result[GroupMember], error) {
	if err := svc.require(ctx, caller, rbac.PermGlobalReadGroup); err != nil {
		return listing.Result[GroupMember]{}, err
	}
	params, err := userListParams(q, memberSortKeys)
	if err != nil {
		return listing.Result[GroupMember]{}, err
	}
	fq, err := GroupMemberFilter.Compile(q.Filter, q.OrderBy)
	if err != nil {
		return listing.Result[GroupMember]{}, err
	}
	groupID, err := svc.groupID(ctx, slug)
	if err != nil {
		return listing.Result[GroupMember]{}, err
	}
	rows, total, err := svc.store.ListGroupMembersPage(ctx, store.GroupMemberListParams{
		GroupID:     groupID,
		Search:      params.Search,
		Where:       fq.Where,
		Sort:        params.Sort,
		OrderColumn: fq.OrderColumn,
		Desc:        fq.DescOr(params.Desc),
		Window:      params.Window,
	})
	if err != nil {
		return listing.Result[GroupMember]{}, err
	}
	perms, err := rbac.GlobalPermissionsFor(ctx, svc.store, caller)
	if err != nil {
		return listing.Result[GroupMember]{}, err
	}
	readsUsers := slices.Contains(perms, rbac.PermGlobalReadUser)
	out := make([]GroupMember, 0, len(rows))
	for _, row := range rows {
		m := groupMemberFromStore(row)
		if !readsUsers {
			m.Provider, m.ProviderLogin = "", ""
		}
		out = append(out, m)
	}
	return listing.Result[GroupMember]{Items: out, Total: total}, nil
}

func (svc *service) DeleteGroup(ctx context.Context, caller model.Principal, slug, etag string) error {
	if err := svc.mayChange(ctx, caller, rbac.PermGlobalDeleteGroup, audit.GroupDelete, svc.groupBySlug(ctx, slug)); err != nil {
		return err
	}
	g, err := svc.store.GetGroupBySlug(ctx, slug)
	if errors.Is(err, store.ErrNotFound) {
		return ErrGroupNotFound
	}
	if err != nil {
		return err
	}
	err = audit.InTx(ctx, svc.store, func(tx store.Store) error {
		if err := tx.LockGroup(ctx, g.ID); err != nil {
			return err
		}
		current, err := tx.GetGroupByID(ctx, g.ID)
		if err != nil {
			return err
		}
		if err := conditional.Check(etag, current.Etag); err != nil {
			return err
		}
		if err := managed.Check(ctx, current.ManagedBy); err != nil {
			return err
		}
		if err := requireCoversGroup(ctx, tx, caller, g.ID); err != nil {
			return err
		}
		actor, self := audit.ActorFrom(caller), &audit.Subject{Kind: audit.TargetGroup, ID: g.ID, Name: g.Slug}
		reason := "group " + g.Slug + " deleted"
		if err := rolebinding.HeldGone(ctx, svc.audit, tx, actor, self, reason); err != nil {
			return err
		}
		members, err := tx.ListGroupMemberRefs(ctx, g.ID)
		if err != nil {
			return err
		}
		target := groupTarget(g)
		for _, m := range members {
			if _, err := svc.audit.Record(ctx, tx, audit.Event{
				Action: audit.GroupMemberRemove, Reason: reason, Actor: actor, Target: target,
				Subject: audit.SubjectOf(m.Kind, m.ID, m.Username),
			}); err != nil {
				return err
			}
		}
		if err := tx.DeleteGroup(ctx, g.ID); err != nil {
			return err
		}
		if err := svc.audit.Change(ctx, tx, audit.Event{Action: audit.GroupDelete, Actor: actor, Target: target},
			projectGroup(g), nil); err != nil {
			return err
		}
		return svc.audit.Deleted(ctx, tx, audit.TargetGroup, g.ID)
	})
	svc.refuseUncovered(ctx, caller, err, audit.GroupDelete, groupTarget(g))
	if errors.Is(err, store.ErrNotFound) {
		return ErrGroupNotFound
	}
	return err
}

func (svc *service) visibleRoleKinds(ctx context.Context, caller model.Principal) ([]string, error) {
	global, err := rbac.GlobalPermissionsFor(ctx, svc.store, caller)
	if err != nil {
		return nil, err
	}
	if slices.Contains(global, rbac.PermGlobalReadRole) {
		return rbac.RoleKinds(), nil
	}
	out := []string{}
	for _, kind := range rbac.RoleKinds() {
		if slices.Contains(global, rbac.GlobalGrant(kind)) {
			out = append(out, kind)
		}
	}
	checks := []struct {
		kind    string
		visible store.VisibleKind
		vis     func(context.Context, rbac.GlobalRBACStore, model.Principal, string) (store.Visibility, error)
		perm    string
	}{
		{rbac.RoleKindSource, store.VisibleSources, rbac.SourceVisibility, rbac.PermSourceGrant},
		{rbac.RoleKindConnection, store.VisibleConnections, rbac.ConnectionVisibility, rbac.PermConnectionGrant},
		{rbac.RoleKindServiceAccount, store.VisibleServiceAccounts, rbac.ServiceAccountVisibility, rbac.PermServiceAccountGrant},
	}
	for _, c := range checks {
		if slices.Contains(out, c.kind) {
			continue
		}
		v, err := c.vis(ctx, svc.store, caller, c.perm)
		if err != nil {
			return nil, err
		}
		ok, err := svc.store.AnyVisible(ctx, c.visible, v)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, c.kind)
		}
	}
	return orderedKinds(out), nil
}

func orderedKinds(kinds []string) []string {
	out := []string{}
	for _, k := range rbac.RoleKinds() {
		if slices.Contains(kinds, k) {
			out = append(out, k)
		}
	}
	return out
}

func (svc *service) rolesOfKind(ctx context.Context, kind string) ([]rbac.Role, error) {
	out := rbac.RolesForKind(kind)
	custom, err := rbac.CustomRoles(ctx, svc.store, kind)
	if err != nil {
		return nil, err
	}
	for _, r := range custom {
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b rbac.Role) int { return strings.Compare(a.Slug, b.Slug) })
	return out, nil
}

func (svc *service) ListRoles(ctx context.Context, caller model.Principal) ([]Role, error) {
	kinds, err := svc.visibleRoleKinds(ctx, caller)
	if err != nil {
		return nil, err
	}
	if len(kinds) == 0 {
		return nil, Forbidden(ErrForbidden, rbac.PermGlobalReadRole)
	}
	rows, err := svc.store.CountGlobalRoleBindings(ctx)
	if err != nil {
		return nil, err
	}
	counts := countsByRole(rows)
	out := make([]Role, 0)
	for _, kind := range kinds {
		roles, err := svc.rolesOfKind(ctx, kind)
		if err != nil {
			return nil, err
		}
		bindings, err := svc.store.CountRoleBindingsOfKind(ctx, kind)
		if err != nil {
			return nil, err
		}
		for _, r := range roles {
			out = append(out, roleFrom(kind, r, counts, bindings))
		}
	}
	return out, nil
}

func (svc *service) GrantableGlobalRoles(ctx context.Context, caller model.Principal) ([]rbac.GrantableRole, error) {
	if err := svc.require(ctx, caller, rbac.PermGrantGlobalRole); err != nil {
		return nil, err
	}
	held, err := rbac.GlobalPermissionsFor(ctx, svc.store, caller)
	if err != nil {
		return nil, err
	}
	return rbac.GrantableRoles(ctx, svc.store, rbac.RoleKindGlobal, held)
}

type RoleListQuery struct {
	ListQuery
	Kind string
}

var roleSortKeys = []string{"type", "name", "slug", "binding_count"}

func (svc *service) ListRolesPage(ctx context.Context, caller model.Principal, q RoleListQuery) (listing.Result[Role], error) {
	page, err := q.Page.Normalize()
	if err != nil {
		return listing.Result[Role]{}, err
	}
	search, err := listing.NormalizeSearch(q.Search)
	if err != nil {
		return listing.Result[Role]{}, err
	}
	key, err := listing.SortKey(q.Sort, roleSortKeys, "type")
	if err != nil {
		return listing.Result[Role]{}, err
	}
	if q.Kind != "" && !slices.Contains(rbac.RoleKinds(), q.Kind) {
		return listing.Result[Role]{}, listing.Invalid("kind", "must be global, source, connection or service_account")
	}
	all, err := svc.ListRoles(ctx, caller)
	if err != nil {
		return listing.Result[Role]{}, err
	}
	needle := strings.ToLower(search)
	kept := make([]Role, 0, len(all))
	for _, r := range all {
		if q.Kind != "" && r.Kind != q.Kind {
			continue
		}
		if needle != "" && !strings.Contains(strings.ToLower(r.Name), needle) && !strings.Contains(r.Slug, needle) {
			continue
		}
		kept = append(kept, r)
	}
	kindOrder := func(k string) int { return slices.Index(rbac.RoleKinds(), k) }
	slices.SortStableFunc(kept, func(a, b Role) int {
		var c int
		switch key {
		case "name":
			c = strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
		case "slug":
			c = strings.Compare(a.Slug, b.Slug)
		case "binding_count":
			c = a.BindingCount - b.BindingCount
		default:
			c = kindOrder(a.Kind) - kindOrder(b.Kind)
		}
		if q.Sort.Desc {
			c = -c
		}
		if c == 0 {
			c = kindOrder(a.Kind) - kindOrder(b.Kind)
		}
		if c == 0 {
			c = strings.Compare(a.Slug, b.Slug)
		}
		return c
	})
	total := len(kept)
	start := min(page.Offset, total)
	end := min(start+page.Limit, total)
	return listing.Result[Role]{Items: kept[start:end], Total: total}, nil
}

func (svc *service) GetRole(ctx context.Context, caller model.Principal, kind, slug string) (Role, error) {
	kinds, err := svc.visibleRoleKinds(ctx, caller)
	if err != nil {
		return Role{}, err
	}
	if len(kinds) == 0 {
		return Role{}, Forbidden(ErrForbidden, rbac.PermGlobalReadRole)
	}
	if !slices.Contains(kinds, kind) {
		if !slices.Contains(rbac.RoleKinds(), kind) {
			return Role{}, ErrRoleNotFound
		}
		return Role{}, Forbidden(ErrForbidden, rbac.PermGlobalReadRole)
	}
	r, ok, err := rbac.ResolveRole(ctx, svc.store, kind, slug)
	if err != nil {
		return Role{}, err
	}
	if !ok {
		return Role{}, ErrRoleNotFound
	}
	rows, err := svc.store.CountGlobalRoleBindings(ctx)
	if err != nil {
		return Role{}, err
	}
	bindings, err := svc.store.CountRoleBindingsOfKind(ctx, kind)
	if err != nil {
		return Role{}, err
	}
	return roleFrom(kind, r, countsByRole(rows), bindings), nil
}
