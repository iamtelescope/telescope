package savedviews

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/managed"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
)

type viewAudit struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Scope       string          `json:"scope"`
	Shared      bool            `json:"shared"`
	Data        json.RawMessage `json:"data"`
	Manager     *string         `json:"manager,omitempty"`
}

func projectView(v store.SavedView) viewAudit {
	return viewAudit{Name: v.Name, Description: v.Description, Scope: v.Scope, Shared: v.Shared, Data: v.Data, Manager: managed.Audit(v.ManagedBy)}
}

type userGetter interface {
	GetUserByID(ctx context.Context, id int64) (store.User, error)
}

type viewEvent struct {
	action audit.Action
	target audit.Target
}

func (svc *service) viewTarget(ctx context.Context, tx userGetter, v store.SavedView, src store.Source, onUser, onSource audit.Action) (viewEvent, error) {
	if v.Scope == ScopePersonal && v.UserID != nil {
		owner, err := tx.GetUserByID(ctx, *v.UserID)
		if err != nil {
			return viewEvent{}, err
		}
		return viewEvent{onUser, audit.TargetOf(audit.TargetUser, owner.ID, owner.Username)}, nil
	}
	return viewEvent{onSource, audit.TargetOf(audit.TargetSource, src.ID, src.Slug)}, nil
}

func viewDetails(v store.SavedView, src store.Source) map[string]any {
	return map[string]any{"saved_view": v.Slug, "saved_view_id": v.ID, "source": src.Slug}
}

func (svc *service) refuseOnSource(ctx context.Context, u model.Principal, src store.Source, action audit.Action, perm string, hidden bool) {
	err := rbac.Deny(ctx, u, perm, hidden, func(c model.Principal) ([]string, error) {
		return rbac.SourcePermissionsFor(ctx, svc.store, c, src.ID)
	})
	svc.opts.Audit.Refuse(ctx, svc.store, err, u, action, audit.TargetOf(audit.TargetSource, src.ID, src.Slug))
}

func (svc *service) requireOwnViews(ctx context.Context, u model.Principal, action audit.Action) error {
	refusal, err := svc.ownViews(ctx, svc.store, u, action)
	if refusal != nil {
		refusal()
	}
	return err
}

func (svc *service) ownViews(ctx context.Context, s rbac.GlobalRBACStore, u model.Principal, action audit.Action) (func(), error) {
	err := rbac.RequireGlobalPermission(ctx, s, u, rbac.PermManageOwnSavedViews)
	if err == nil {
		return nil, nil
	}
	if !errors.Is(err, rbac.ErrForbidden) {
		return nil, err
	}
	target := audit.TargetOf(audit.TargetUser, u.ID, u.Username)
	if u.Kind == store.UserKindServiceAccount {
		target = audit.TargetOf(audit.TargetServiceAccount, u.ID, u.Username)
	}
	return func() { svc.opts.Audit.Refuse(ctx, svc.store, err, u, action, target) }, ErrInsufficientPermissions
}

func (svc *service) refuseOnView(ctx context.Context, u model.Principal, v store.SavedView, src store.Source, onUser, onSource audit.Action) {
	ev, err := svc.viewTarget(ctx, svc.store, v, src, onUser, onSource)
	if err != nil {
		return
	}
	svc.opts.Audit.Deny(ctx, svc.store, audit.Event{
		Action: ev.action, Actor: audit.ActorFrom(u), Target: ev.target, Details: viewDetails(v, src),
	}, rbac.ReasonRole)
}
