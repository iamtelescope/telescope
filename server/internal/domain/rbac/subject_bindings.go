package rbac

import (
	"context"
	"slices"

	"github.com/iamtelescope/telescope/internal/domain/listing"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/domain/rolebinding"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
)

func (svc *service) ListSubjectRoleBindings(ctx context.Context, caller model.Principal, s rolebinding.Subject, q rolebinding.Query) (listing.Result[rolebinding.Binding], error) {
	params, err := rolebinding.Params(store.RoleBindingObjectGlobal, 0, rolebinding.Query{Search: q.Search, Sort: q.Sort, Page: q.Page})
	if err != nil {
		return listing.Result[rolebinding.Binding]{}, err
	}
	fq, err := rolebinding.SubjectFilter(s).Compile(q.Filter, q.OrderBy)
	if err != nil {
		return listing.Result[rolebinding.Binding]{}, err
	}
	key, msg, err := rolebinding.Resolve(ctx, svc.store, 0, s, "")
	if err != nil {
		return listing.Result[rolebinding.Binding]{}, err
	}
	if msg != "" {
		return listing.Result[rolebinding.Binding]{Items: []rolebinding.Binding{}}, nil
	}
	in := store.SubjectRoleBindingListParams{
		UserID:      key.UserID,
		GroupID:     key.GroupID,
		Search:      params.Search,
		Where:       fq.Where,
		Sort:        params.Sort,
		OrderColumn: fq.OrderColumn,
		Desc:        fq.DescOr(params.Desc),
		Window:      params.Window,
	}
	global, err := rbac.GlobalPermissionsFor(ctx, svc.store, caller)
	if err != nil {
		return listing.Result[rolebinding.Binding]{}, err
	}
	in.Global = slices.Contains(global, rbac.PermGrantGlobalRole)
	if in.Sources, err = rbac.SourceVisibility(ctx, svc.store, caller, rbac.PermSourceGrant); err != nil {
		return listing.Result[rolebinding.Binding]{}, err
	}
	if in.Connections, err = rbac.ConnectionVisibility(ctx, svc.store, caller, rbac.PermConnectionGrant); err != nil {
		return listing.Result[rolebinding.Binding]{}, err
	}
	if in.ServiceAccounts, err = rbac.ServiceAccountVisibility(ctx, svc.store, caller, rbac.PermServiceAccountGrant); err != nil {
		return listing.Result[rolebinding.Binding]{}, err
	}
	rows, total, err := svc.store.ListSubjectRoleBindingsPage(ctx, in)
	if err != nil {
		return listing.Result[rolebinding.Binding]{}, err
	}
	out := make([]rolebinding.Binding, 0, len(rows))
	for _, r := range rows {
		out = append(out, rolebinding.Binding{
			Resource:  rolebinding.Resource{Kind: r.ResourceKind, Name: r.ResourceName},
			Subject:   s,
			Role:      r.Role,
			CreatedAt: r.CreatedAt,
			UID:       r.UID,
			ManagedBy: r.ManagedBy,
		})
	}
	return listing.Result[rolebinding.Binding]{Items: out, Total: total}, nil
}
