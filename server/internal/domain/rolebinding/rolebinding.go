package rolebinding

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/iamtelescope/telescope/internal/domain/listing"
	"github.com/iamtelescope/telescope/internal/store"
)

type Subject struct {
	Kind string
	Name string
}

type Query struct {
	Subject     string
	SubjectName string
	Search      string
	Filter      string
	OrderBy     string
	Sort        listing.Sort
	BySlug      bool
	Page        listing.Page
}

type Resource struct {
	Kind string
	Name string
}

type Binding struct {
	Resource  Resource
	Subject   Subject
	Role      string
	CreatedAt time.Time
	UID       string
	ManagedBy string
}

type Options struct {
	UID        string
	RequireNew bool
	ManagedBy  string
}

var sortKeys = []store.RoleBindingSort{store.RoleBindingSortName, store.RoleBindingSortRole, store.RoleBindingSortCreatedAt}

func Params(object store.RoleBindingObject, objectID int64, q Query) (store.RoleBindingListParams, error) {
	subject := store.RoleBindingSubject(q.Subject)
	switch subject {
	case "", store.RoleBindingSubjectUser, store.RoleBindingSubjectServiceAccount, store.RoleBindingSubjectGroup:
	default:
		return store.RoleBindingListParams{}, listing.Invalid("subject", "must be user, service_account or group")
	}
	if q.SubjectName != "" && subject == "" {
		return store.RoleBindingListParams{}, listing.Invalid("subject", "a subject name needs a subject kind")
	}
	page, err := q.Page.Normalize()
	if err != nil {
		return store.RoleBindingListParams{}, err
	}
	search, err := listing.NormalizeSearch(q.Search)
	if err != nil {
		return store.RoleBindingListParams{}, err
	}
	sortKey, err := listing.SortKey(q.Sort, sortKeys, store.RoleBindingSortName)
	if err != nil {
		return store.RoleBindingListParams{}, err
	}
	fq, err := Filter(object).Compile(q.Filter, q.OrderBy)
	if err != nil {
		return store.RoleBindingListParams{}, err
	}
	return store.RoleBindingListParams{
		ObjectID:    objectID,
		Subject:     subject,
		SubjectName: q.SubjectName,
		Search:      search,
		Where:       fq.Where,
		Sort:        sortKey,
		OrderColumn: fq.OrderColumn,
		Desc:        fq.DescOr(q.Sort.Desc),
		BySlug:      q.BySlug,
		Window:      store.Window{Limit: page.Limit, Offset: page.Offset},
	}, nil
}

func FromRow(r store.RoleBindingRow) Binding {
	return Binding{
		Subject:   Subject{Kind: r.SubjectKind, Name: r.SubjectName},
		Role:      r.Role,
		CreatedAt: r.CreatedAt,
		UID:       r.UID,
		ManagedBy: r.ManagedBy,
	}
}

type SubjectStore interface {
	GetUserByUsername(ctx context.Context, username string) (store.User, error)
	GetServiceAccountByUsername(ctx context.Context, username string) (store.ServiceAccount, error)
	GetGroupBySlug(ctx context.Context, slug string) (store.Group, error)
}

func Resolve(ctx context.Context, st SubjectStore, objectID int64, s Subject, role string) (store.RoleBindingKey, string, error) {
	key := store.RoleBindingKey{ObjectID: objectID, Role: role}
	switch store.RoleBindingSubject(s.Kind) {
	case store.RoleBindingSubjectGroup:
		grp, err := st.GetGroupBySlug(ctx, s.Name)
		if errors.Is(err, store.ErrNotFound) {
			return key, fmt.Sprintf("group %q not found", s.Name), nil
		}
		if err != nil {
			return key, "", err
		}
		key.GroupID = &grp.ID
	case store.RoleBindingSubjectServiceAccount:
		sa, err := st.GetServiceAccountByUsername(ctx, s.Name)
		if errors.Is(err, store.ErrNotFound) {
			return key, fmt.Sprintf("service account %q not found", s.Name), nil
		}
		if err != nil {
			return key, "", err
		}
		key.UserID = &sa.ID
	case store.RoleBindingSubjectUser:
		usr, err := st.GetUserByUsername(ctx, s.Name)
		if errors.Is(err, store.ErrNotFound) {
			return key, fmt.Sprintf("user %q not found", s.Name), nil
		}
		if err != nil {
			return key, "", err
		}
		key.UserID = &usr.ID
	default:
		return key, "invalid subject kind", nil
	}
	return key, "", nil
}
