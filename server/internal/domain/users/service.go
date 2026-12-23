package users

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/iamtelescope/telescope/internal/auth"
	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/domain/apitokens"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/conditional"
	"github.com/iamtelescope/telescope/internal/domain/managed"
	"github.com/iamtelescope/telescope/internal/domain/model"
	rbacdomain "github.com/iamtelescope/telescope/internal/domain/rbac"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
)

var (
	ErrForbidden = errors.New("users: forbidden")

	ErrCannotActOnSelf = errors.New("users: cannot perform this action on your own account")

	ErrNotLocalUser = errors.New("users: only local users can be issued an invite code")

	ErrNotFound = errors.New("users: not found")

	ErrUsernameTaken = errors.New("users: username already taken")
)

const usernameMaxLen = 64

type FieldErrors = map[string]string

type Service interface {
	GetByID(ctx context.Context, id int64) (model.User, error)

	WhoAmI(ctx context.Context, caller model.Principal) (Identity, error)

	Reach(ctx context.Context, caller model.Principal) (rbac.Reach, error)

	CreateInvited(ctx context.Context, caller model.Principal, in CreateInvitedInput) (CreateInvitedResult, FieldErrors, error)

	SetActive(ctx context.Context, caller model.Principal, username string, isActive bool, etag string) (rbacdomain.UserAccess, error)

	RegenerateInvite(ctx context.Context, caller model.Principal, username string, etag string) (RegenerateInviteResult, error)
	SetManager(ctx context.Context, caller model.Principal, username, manager, etag string) (rbacdomain.UserAccess, FieldErrors, error)
}

type Store interface {
	rbac.ReachStore
	GetAPITokenAuthByID(ctx context.Context, id int64) (store.APITokenAuth, error)
	GetUserByID(ctx context.Context, id int64) (store.User, error)
	GetUserByUsername(ctx context.Context, username string) (store.User, error)
	CreateUser(ctx context.Context, in store.CreateUserParams) (store.User, error)
	SetUserActive(ctx context.Context, id int64, isActive bool) error
	SetUserManagedBy(ctx context.Context, id int64, managedBy string) error
	SetUserInvite(ctx context.Context, id int64, hash string, expiresAt time.Time) error
	GetUserWithGroupsByID(ctx context.Context, id int64) (store.UserWithGroups, error)
	WithTx(ctx context.Context, fn func(tx store.Store) error) error
}

func NewService(s Store, rec *audit.Recorder) Service {
	return &service{store: s, audit: rec}
}

type service struct {
	store Store
	audit *audit.Recorder
}

type Identity struct {
	Username       string
	ServiceAccount bool
	Permissions    []string
	Grant          string
	GrantSet       string
}

func (svc *service) WhoAmI(ctx context.Context, caller model.Principal) (Identity, error) {
	perms, err := rbac.GlobalPermissionsFor(ctx, svc.store, caller)
	if err != nil {
		return Identity{}, err
	}
	id := Identity{Username: caller.Username, ServiceAccount: caller.Kind == store.UserKindServiceAccount, Permissions: perms}
	if caller.Method == common.AuthMethodOAuth && caller.TokenID != 0 {
		t, err := svc.store.GetAPITokenAuthByID(ctx, caller.TokenID)
		if err != nil {
			return Identity{}, err
		}
		id.Grant = t.Token.Slug
		if t.Token.GrantSet != nil {
			id.GrantSet = *t.Token.GrantSet
		}
	}
	return id, nil
}

func (svc *service) Reach(ctx context.Context, caller model.Principal) (rbac.Reach, error) {
	return rbac.ReachOf(rbac.WithRoleBook(ctx), svc.store, caller)
}

func (svc *service) GetByID(ctx context.Context, id int64) (model.User, error) {
	u, err := svc.store.GetUserByID(ctx, id)
	if err != nil {
		return model.User{}, err
	}
	return u.Model(), nil
}

type CreateInvitedInput struct {
	Username  string
	FirstName string
	LastName  string
	ManagedBy *string
	Inactive  bool
}

type CreateInvitedResult struct {
	User rbacdomain.UserAccess
	Code string
}

func (svc *service) userAccess(ctx context.Context, caller model.Principal, id int64) (rbacdomain.UserAccess, error) {
	r, err := svc.store.GetUserWithGroupsByID(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return rbacdomain.UserAccess{}, ErrNotFound
	}
	if err != nil {
		return rbacdomain.UserAccess{}, err
	}
	visible, err := rbacdomain.GlobalRolesVisible(ctx, svc.store, caller)
	if err != nil {
		return rbacdomain.UserAccess{}, err
	}
	if !visible {
		return rbacdomain.UserAccessFromStore(r).WithoutGlobalRoles(), nil
	}
	return rbacdomain.UserAccessFromStore(r), nil
}

func (svc *service) target(ctx context.Context, username string) (store.User, error) {
	u, err := svc.store.GetUserByUsername(ctx, username)
	if errors.Is(err, store.ErrNotFound) {
		return store.User{}, ErrNotFound
	}
	return u, err
}

var actionPermissions = map[audit.Action]string{
	audit.UserCreate:           rbac.PermGlobalCreateUser,
	audit.UserActivate:         rbac.PermGlobalEditUser,
	audit.UserDeactivate:       rbac.PermGlobalEditUser,
	audit.UserInviteRegenerate: rbac.PermGlobalResetUser,
	audit.UserUpdate:           rbac.PermGlobalEditUser,
}

func (svc *service) mayChange(ctx context.Context, caller model.Principal, action audit.Action, username string) error {
	lookup := action != audit.UserCreate
	perm := actionPermissions[action]
	err := rbac.RequireGlobalPermission(ctx, svc.store, caller, perm)
	if err != nil {
		target := audit.Requested(audit.TargetUser, username)
		if u, lookupErr := svc.store.GetUserByUsername(ctx, username); lookup && lookupErr == nil {
			target = userTarget(u)
		}
		svc.audit.Refuse(ctx, svc.store, err, caller, action, target)
	}
	if errors.Is(err, rbac.ErrForbidden) {
		return rbacdomain.Forbidden(ErrForbidden, perm)
	}
	return err
}

func (svc *service) CreateInvited(ctx context.Context, caller model.Principal, in CreateInvitedInput) (CreateInvitedResult, FieldErrors, error) {
	if err := svc.mayChange(ctx, caller, audit.UserCreate, strings.TrimSpace(in.Username)); err != nil {
		return CreateInvitedResult{}, nil, err
	}

	username := strings.TrimSpace(in.Username)
	fieldErrs := FieldErrors{}
	if username == "" {
		fieldErrs["username"] = "username is required"
	} else if len(username) > usernameMaxLen {
		fieldErrs["username"] = fmt.Sprintf("username must be at most %d characters", usernameMaxLen)
	}
	if err := managed.Clean(in.ManagedBy); err != nil {
		fieldErrs[managed.Field] = err.Error()
	}
	if len(fieldErrs) > 0 {
		return CreateInvitedResult{}, fieldErrs, nil
	}

	code, expiresAt, err := auth.NewInviteCode()
	if err != nil {
		return CreateInvitedResult{}, nil, err
	}
	hash := auth.HashInviteCode(code)

	var created store.User
	err = audit.InTx(ctx, svc.store, func(tx store.Store) error {
		var err error
		created, err = tx.CreateUser(ctx, store.CreateUserParams{
			Username:        username,
			FirstName:       strings.TrimSpace(in.FirstName),
			LastName:        strings.TrimSpace(in.LastName),
			Provider:        store.ProviderLocal,
			IsActive:        !in.Inactive,
			InviteCodeHash:  &hash,
			InviteExpiresAt: &expiresAt,
			ManagedBy:       managed.Initial(in.ManagedBy),
		})
		if err != nil {
			return err
		}
		return svc.audit.Change(ctx, tx, audit.Event{
			Action: audit.UserCreate, Actor: audit.ActorFrom(caller), Target: userTarget(created),
			Details: map[string]any{"invite_expires_at": expiresAt},
		}, nil, projectUser(created))
	})
	if err != nil {
		if errors.Is(err, store.ErrUsernameTaken) {
			return CreateInvitedResult{}, nil, ErrUsernameTaken
		}
		return CreateInvitedResult{}, nil, err
	}
	access, err := svc.userAccess(ctx, caller, created.ID)
	if err != nil {
		return CreateInvitedResult{}, nil, err
	}
	return CreateInvitedResult{User: access, Code: code}, nil, nil
}

func (svc *service) SetActive(ctx context.Context, caller model.Principal, username string, isActive bool, etag string) (rbacdomain.UserAccess, error) {
	action := audit.UserDeactivate
	if isActive {
		action = audit.UserActivate
	}
	if err := svc.mayChange(ctx, caller, action, username); err != nil {
		return rbacdomain.UserAccess{}, err
	}
	target, err := svc.target(ctx, username)
	if err != nil {
		return rbacdomain.UserAccess{}, err
	}
	if caller.ID == target.ID {
		return rbacdomain.UserAccess{}, ErrCannotActOnSelf
	}
	err = audit.InTx(ctx, svc.store, func(tx store.Store) error {
		if err := tx.LockUser(ctx, target.ID); err != nil {
			return err
		}
		if err := requireCoversUser(ctx, tx, caller, target.ID); err != nil {
			return err
		}
		current, err := tx.GetUserByID(ctx, target.ID)
		if err != nil {
			return err
		}
		if err := conditional.Check(etag, current.Etag); err != nil {
			return err
		}
		if err := managed.Check(ctx, current.ManagedBy); err != nil {
			return err
		}
		if current.IsActive == isActive {
			return nil
		}
		if err := tx.SetUserActive(ctx, target.ID, isActive); err != nil {
			return err
		}
		action := audit.UserDeactivate
		if isActive {
			action = audit.UserActivate
		}
		_, err = svc.audit.Record(ctx, tx, audit.Event{Action: action, Actor: audit.ActorFrom(caller), Target: userTarget(current)})
		return err
	})
	svc.refuseUncovered(ctx, caller, err, action, target)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return rbacdomain.UserAccess{}, ErrNotFound
		}
		return rbacdomain.UserAccess{}, err
	}
	return svc.userAccess(ctx, caller, target.ID)
}

type RegenerateInviteResult struct {
	User      rbacdomain.UserAccess
	Code      string
	ExpiresAt time.Time
}

func (svc *service) RegenerateInvite(ctx context.Context, caller model.Principal, username string, etag string) (RegenerateInviteResult, error) {
	if err := svc.mayChange(ctx, caller, audit.UserInviteRegenerate, username); err != nil {
		return RegenerateInviteResult{}, err
	}
	target, err := svc.target(ctx, username)
	if err != nil {
		return RegenerateInviteResult{}, err
	}
	if caller.ID == target.ID {
		return RegenerateInviteResult{}, ErrCannotActOnSelf
	}
	if target.ProviderName() != store.ProviderLocal {
		return RegenerateInviteResult{}, ErrNotLocalUser
	}

	code, expiresAt, err := auth.NewInviteCode()
	if err != nil {
		return RegenerateInviteResult{}, err
	}
	hash := auth.HashInviteCode(code)

	err = audit.InTx(ctx, svc.store, func(tx store.Store) error {
		if err := tx.LockUser(ctx, target.ID); err != nil {
			return err
		}
		if err := requireCoversUser(ctx, tx, caller, target.ID); err != nil {
			return err
		}
		current, err := tx.GetUserByID(ctx, target.ID)
		if err != nil {
			return err
		}
		if err := conditional.Check(etag, current.Etag); err != nil {
			return err
		}
		if err := managed.Check(ctx, current.ManagedBy); err != nil {
			return err
		}
		actor, owner := audit.ActorFrom(caller), model.Principal{ID: target.ID, Username: target.Username, Kind: target.Kind}
		reason := "invite regenerated"
		tokens, err := tx.GetAPITokensForUpdate(ctx, target.ID, nil)
		if err != nil {
			return err
		}
		sessions, err := tx.CountUserSessions(ctx, target.ID)
		if err != nil {
			return err
		}
		if err := tx.SetUserInvite(ctx, target.ID, hash, expiresAt); err != nil {
			return err
		}
		if _, err := svc.audit.Record(ctx, tx, audit.Event{
			Action: audit.UserInviteRegenerate, Actor: actor, Target: userTarget(target),
			Details: map[string]any{"invite_expires_at": expiresAt},
		}); err != nil {
			return err
		}
		if sessions > 0 {
			if _, err := svc.audit.Record(ctx, tx, audit.Event{
				Action: audit.UserSessionsRevoke, Reason: reason, Actor: actor, Target: userTarget(target),
				Details: map[string]any{"sessions": sessions},
			}); err != nil {
				return err
			}
		}
		return apitokens.RecordRevoked(ctx, svc.audit, tx, actor, owner, tokens, reason)
	})
	svc.refuseUncovered(ctx, caller, err, audit.UserInviteRegenerate, target)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return RegenerateInviteResult{}, ErrNotFound
		}
		return RegenerateInviteResult{}, err
	}
	access, err := svc.userAccess(ctx, caller, target.ID)
	if err != nil {
		return RegenerateInviteResult{}, err
	}
	return RegenerateInviteResult{User: access, Code: code, ExpiresAt: expiresAt}, nil
}

func requireCoversUser(ctx context.Context, tx store.Store, caller model.Principal, userID int64) error {
	held, err := rbac.HeldByUser(ctx, tx, userID)
	if err != nil {
		return err
	}
	return rbac.RequireCoversBindings(ctx, tx, caller, held)
}

func (svc *service) refuseUncovered(ctx context.Context, caller model.Principal, err error, action audit.Action, target store.User) {
	var uncovered *rbac.BindingsNotCoveredError
	if errors.As(err, &uncovered) {
		svc.audit.Refused(ctx, svc.store, err, audit.Event{Action: action, Actor: audit.ActorFrom(caller), Target: userTarget(target)})
	}
}

type userSnapshot struct {
	Username  string  `json:"username"`
	FirstName string  `json:"first_name"`
	LastName  string  `json:"last_name"`
	Provider  string  `json:"provider"`
	IsActive  bool    `json:"is_active"`
	Manager   *string `json:"manager,omitempty"`
}

func projectUser(u store.User) userSnapshot {
	return userSnapshot{Username: u.Username, FirstName: u.FirstName, LastName: u.LastName, Provider: u.ProviderName(), IsActive: u.IsActive, Manager: managed.Audit(u.ManagedBy)}
}

func (svc *service) SetManager(ctx context.Context, caller model.Principal, username, manager, etag string) (rbacdomain.UserAccess, FieldErrors, error) {
	if err := svc.mayChange(ctx, caller, audit.UserUpdate, username); err != nil {
		return rbacdomain.UserAccess{}, nil, err
	}
	if err := managed.Clean(&manager); err != nil {
		return rbacdomain.UserAccess{}, FieldErrors{managed.Field: err.Error()}, nil
	}
	target, err := svc.target(ctx, username)
	if err != nil {
		return rbacdomain.UserAccess{}, nil, err
	}
	err = audit.InTx(ctx, svc.store, func(tx store.Store) error {
		if err := tx.LockUser(ctx, target.ID); err != nil {
			return err
		}
		if err := requireCoversUser(ctx, tx, caller, target.ID); err != nil {
			return err
		}
		current, err := tx.GetUserByID(ctx, target.ID)
		if err != nil {
			return err
		}
		if err := conditional.Check(etag, current.Etag); err != nil {
			return err
		}
		label, err := managed.Next(ctx, current.ManagedBy, &manager)
		if err != nil {
			return err
		}
		if label == current.ManagedBy {
			return nil
		}
		if err := tx.SetUserManagedBy(ctx, target.ID, label); err != nil {
			return err
		}
		after := current
		after.ManagedBy = label
		return svc.audit.Change(ctx, tx, audit.Event{Action: audit.UserUpdate, Actor: audit.ActorFrom(caller), Target: userTarget(current)},
			projectUser(current), projectUser(after))
	})
	svc.refuseUncovered(ctx, caller, err, audit.UserUpdate, target)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return rbacdomain.UserAccess{}, nil, ErrNotFound
		}
		return rbacdomain.UserAccess{}, nil, err
	}
	access, err := svc.userAccess(ctx, caller, target.ID)
	return access, nil, err
}

func userTarget(u store.User) audit.Target {
	return audit.TargetOf(audit.TargetUser, u.ID, u.Username)
}
