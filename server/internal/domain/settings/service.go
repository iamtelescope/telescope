package settings

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/conditional"
	"github.com/iamtelescope/telescope/internal/domain/managed"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
)

var ErrInsufficientPermissions = errors.New("settings: insufficient permissions")

type FieldErrors = map[string]string

type MCPAccess string

const (
	MCPAccessOff        MCPAccess = store.MCPAccessOff
	MCPAccessPermission MCPAccess = store.MCPAccessPermission
	MCPAccessEveryone   MCPAccess = store.MCPAccessEveryone
)

const FieldMCPAccess = "mcp_access"

var Fields = []string{FieldMCPAccess}

const CacheTTL = 5 * time.Second

type Settings struct {
	MCPAccess  MCPAccess
	UpdateTime time.Time
	ManagedBy  *string
	Etag       string
}

type Service interface {
	Get(ctx context.Context, u model.Principal) (Settings, error)
	Update(ctx context.Context, u model.Principal, in Settings, mask []string) (Settings, FieldErrors, error)
	IsMCPAllowed(ctx context.Context, u model.Principal) (bool, error)
}

type Store interface {
	rbac.GlobalRBACStore
	GetSystemSettings(ctx context.Context) (store.SystemSettings, error)
	WithTx(ctx context.Context, fn func(tx store.Store) error) error
}

type Option func(*service)

func WithClock(now func() time.Time) Option {
	return func(svc *service) { svc.now = now }
}

func NewService(s Store, rec *audit.Recorder, opts ...Option) Service {
	svc := &service{store: s, audit: rec, now: time.Now}
	for _, opt := range opts {
		opt(svc)
	}
	return svc
}

type service struct {
	store Store
	audit *audit.Recorder
	now   func() time.Time

	mu        sync.Mutex
	cached    Settings
	cachedAt  time.Time
	hasCached bool
}

var target = audit.Target{Kind: audit.TargetGlobal}

type settingsAudit struct {
	MCPAccess string  `json:"mcp_access"`
	Manager   *string `json:"manager,omitempty"`
}

func project(s Settings) settingsAudit {
	return settingsAudit{MCPAccess: string(s.MCPAccess), Manager: managed.Audit(managed.Initial(s.ManagedBy))}
}

func fromStore(row store.SystemSettings) Settings {
	label := row.ManagedBy
	return Settings{MCPAccess: MCPAccess(row.MCPAccess), UpdateTime: row.UpdatedAt, ManagedBy: &label, Etag: row.Etag}
}

func (svc *service) require(ctx context.Context, u model.Principal, attempt bool) error {
	err := rbac.RequireGlobalPermission(ctx, svc.store, u, rbac.PermManageSystemSettings)
	if err == nil {
		return nil
	}
	if attempt {
		svc.audit.Refuse(ctx, svc.store, err, u, audit.GlobalSettingsUpdate, target)
	}
	if errors.Is(err, rbac.ErrForbidden) {
		return ErrInsufficientPermissions
	}
	return err
}

func (svc *service) Get(ctx context.Context, u model.Principal) (Settings, error) {
	if err := svc.require(ctx, u, false); err != nil {
		return Settings{}, err
	}
	row, err := svc.store.GetSystemSettings(ctx)
	if err != nil {
		return Settings{}, err
	}
	return fromStore(row), nil
}

func validAccess(a MCPAccess) bool {
	switch a {
	case MCPAccessOff, MCPAccessPermission, MCPAccessEveryone:
		return true
	default:
		return false
	}
}

func (svc *service) Update(ctx context.Context, u model.Principal, in Settings, mask []string) (Settings, FieldErrors, error) {
	if err := svc.require(ctx, u, true); err != nil {
		return Settings{}, nil, err
	}
	if len(mask) == 0 {
		mask = Fields
	}
	setAccess := false
	for _, f := range mask {
		switch f {
		case FieldMCPAccess:
			setAccess = true
		case managed.Field:
		default:
			return Settings{}, FieldErrors{"update_mask": fmt.Sprintf("Unknown field %q; expected one of %v.", f, Fields)}, nil
		}
	}
	if setAccess && !validAccess(in.MCPAccess) {
		return Settings{}, FieldErrors{FieldMCPAccess: "Ensure this value is one of off, permission, everyone."}, nil
	}
	if err := managed.Clean(in.ManagedBy); err != nil {
		return Settings{}, FieldErrors{managed.Field: err.Error()}, nil
	}
	var row store.SystemSettings
	err := audit.InTx(ctx, svc.store, func(tx store.Store) error {
		if err := tx.LockSystemSettings(ctx); err != nil {
			return err
		}
		cur, err := tx.GetSystemSettings(ctx)
		if err != nil {
			return err
		}
		if err := conditional.Check(in.Etag, cur.Etag); err != nil {
			return err
		}
		label, err := managed.Next(ctx, cur.ManagedBy, in.ManagedBy)
		if err != nil {
			return err
		}
		access := cur.MCPAccess
		if setAccess {
			access = string(in.MCPAccess)
		}
		if cur.MCPAccess == access && cur.ManagedBy == label {
			row = cur
			return nil
		}
		if row, err = tx.UpdateSystemSettings(ctx, store.SystemSettings{MCPAccess: access, ManagedBy: label}); err != nil {
			return err
		}
		return svc.audit.Change(ctx, tx, audit.Event{
			Action: audit.GlobalSettingsUpdate,
			Actor:  audit.ActorFrom(u),
			Target: target,
		}, project(fromStore(cur)), project(fromStore(row)))
	})
	if err != nil {
		return Settings{}, nil, err
	}
	out := fromStore(row)
	if !conditional.ValidateOnly(ctx) {
		svc.remember(out)
	}
	return out, nil, nil
}

func (svc *service) remember(s Settings) {
	svc.mu.Lock()
	defer svc.mu.Unlock()
	svc.cached, svc.cachedAt, svc.hasCached = s, svc.now(), true
}

func (svc *service) current(ctx context.Context) (Settings, error) {
	svc.mu.Lock()
	if svc.hasCached && svc.now().Sub(svc.cachedAt) < CacheTTL {
		s := svc.cached
		svc.mu.Unlock()
		return s, nil
	}
	svc.mu.Unlock()
	row, err := svc.store.GetSystemSettings(ctx)
	if err != nil {
		return Settings{}, err
	}
	s := fromStore(row)
	svc.remember(s)
	return s, nil
}

func (svc *service) IsMCPAllowed(ctx context.Context, u model.Principal) (bool, error) {
	s, err := svc.current(ctx)
	if err != nil {
		return false, err
	}
	switch s.MCPAccess {
	case MCPAccessEveryone:
		return true, nil
	case MCPAccessPermission:
		return rbac.OwnerHasGlobalPermission(ctx, svc.store, u, rbac.PermUseMCP)
	default:
		return false, nil
	}
}
