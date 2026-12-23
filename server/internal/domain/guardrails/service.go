package guardrails

import (
	"context"
	"errors"
	"log/slog"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/conditional"
	"github.com/iamtelescope/telescope/internal/domain/listing"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
)

const releaseTimeout = 5 * time.Second

type Service interface {
	Get(ctx context.Context, u model.Principal, r Resource) (Limits, error)
	SourceLimits(ctx context.Context, u model.Principal, slug string) (Limits, Effective, error)
	Update(ctx context.Context, u model.Principal, r Resource, in Limits, mask []string) (Limits, FieldErrors, error)
	ListUsage(ctx context.Context, u model.Principal, q UsageQuery) (listing.Result[Usage], error)
	ListLimits(ctx context.Context, u model.Principal, q LimitsQuery) (listing.Result[Configured], error)
	Quota(ctx context.Context, u model.Principal, source string) (Quota, error)
	Acquire(ctx context.Context, u model.Principal, src SourceRef, op Operation, window time.Duration) (Grant, error)
	AcquireStream(ctx context.Context, u model.Principal, src SourceRef, window time.Duration) (StreamGrant, error)
	ListOverrides(ctx context.Context, u model.Principal, q OverridesQuery) (listing.Result[Override], error)
	GetOverride(ctx context.Context, u model.Principal, r Resource, subject Subject) (Override, error)
	CreateOverride(ctx context.Context, u model.Principal, r Resource, subject Subject, in OverrideLimits) (Override, FieldErrors, error)
	UpdateOverride(ctx context.Context, u model.Principal, r Resource, subject Subject, in OverrideLimits, mask []string) (Override, FieldErrors, error)
	DeleteOverride(ctx context.Context, u model.Principal, r Resource, subject Subject, etag string) error
	MCPLogLimits(ctx context.Context, u model.Principal, src SourceRef) (MCPLogLimits, error)

	GetSystem(ctx context.Context, u model.Principal) (SystemLimits, error)
	UpdateSystem(ctx context.Context, u model.Principal, in SystemLimits, mask []string) (SystemLimits, FieldErrors, error)
	ListSystemOverrides(ctx context.Context, u model.Principal, q SystemOverridesQuery) (listing.Result[SystemOverride], error)
	GetSystemOverride(ctx context.Context, u model.Principal, subject Subject) (SystemOverride, error)
	CreateSystemOverride(ctx context.Context, u model.Principal, subject Subject, in SystemOverrideLimits) (SystemOverride, FieldErrors, error)
	UpdateSystemOverride(ctx context.Context, u model.Principal, subject Subject, in SystemOverrideLimits, mask []string) (SystemOverride, FieldErrors, error)
	DeleteSystemOverride(ctx context.Context, u model.Principal, subject Subject, etag string) error
	SystemQuota(ctx context.Context, u model.Principal) (SystemQuota, error)
	AcquireSystem(ctx context.Context, u model.Principal, op SystemOperation) error
}

type Store interface {
	rbac.ConnectionRBACStore
	rbac.SourceRBACStore

	GetConnection(ctx context.Context, id int64) (store.Connection, error)
	GetConnectionBySlug(ctx context.Context, slug string) (store.Connection, error)
	GetSourceBySlug(ctx context.Context, slug string) (store.Source, error)

	GetGuardrails(ctx context.Context, owner store.GuardrailsOwner) (store.Guardrails, error)
	UpdateGuardrails(ctx context.Context, in store.Guardrails) (store.Guardrails, error)
	AcquireQuery(ctx context.Context, in store.AcquireQueryParams) (store.QueryLease, *store.GuardrailRejection, error)
	ReleaseQuery(ctx context.Context, leaseID int64) error
	AcquireStream(ctx context.Context, in store.AcquireStreamParams) (store.StreamLease, *store.GuardrailRejection, error)
	RenewStreamLease(ctx context.Context, leaseID int64, ttl time.Duration) (bool, error)
	GuardrailQuota(ctx context.Context, connectionID, sourceID, subjectID int64) (store.GuardrailQuotaRow, error)
	ListGuardrailUsagePage(ctx context.Context, in store.GuardrailUsageListParams) ([]store.GuardrailUsageRow, int, error)
	ListGuardrailsPage(ctx context.Context, in store.GuardrailsListParams) ([]store.GuardrailsRow, int, error)
	GetUserByUsername(ctx context.Context, username string) (store.User, error)
	GetServiceAccountByUsername(ctx context.Context, username string) (store.ServiceAccount, error)
	ListGuardrailOverridesPage(ctx context.Context, in store.GuardrailOverrideListParams) ([]store.GuardrailOverrideRow, int, error)
	GetGuardrailOverride(ctx context.Context, owner store.GuardrailsOwner, subjectID int64) (store.GuardrailOverrideRow, error)
	CreateGuardrailOverride(ctx context.Context, in store.GuardrailOverride) (store.GuardrailOverrideRow, error)
	UpdateGuardrailOverride(ctx context.Context, in store.GuardrailOverride) (store.GuardrailOverrideRow, error)
	DeleteGuardrailOverride(ctx context.Context, owner store.GuardrailsOwner, subjectID int64) error
	GetEffectiveGuardrails(ctx context.Context, connectionID, sourceID, subjectID int64) (store.Guardrails, store.Guardrails, error)
	GetSystemGuardrails(ctx context.Context) (store.SystemGuardrails, error)
	ListSystemGuardrailOverridesPage(ctx context.Context, in store.SystemGuardrailOverrideListParams) ([]store.SystemGuardrailOverrideRow, int, error)
	GetSystemGuardrailOverride(ctx context.Context, subjectID int64) (store.SystemGuardrailOverrideRow, error)
	AcquireSystemCall(ctx context.Context, operation string, subjectID int64) (*store.SystemRateRejection, error)
	GetSystemQuota(ctx context.Context, subjectID int64) (store.SystemQuotaRow, error)
	WithTx(ctx context.Context, fn func(tx store.Store) error) error
}

type Option func(*service)

func WithMCPLogConfig(cfg MCPLogConfig) Option {
	return func(svc *service) { svc.mcpLogs = cfg }
}

func NewService(s Store, rec *audit.Recorder, opts ...Option) Service {
	svc := &service{store: s, audit: rec, mcpLogs: DefaultMCPLogConfig}
	for _, opt := range opts {
		opt(svc)
	}
	return svc
}

type service struct {
	store   Store
	audit   *audit.Recorder
	mcpLogs MCPLogConfig
}

func requirePerm(perms []string, read, need string) error {
	if !slices.Contains(perms, read) {
		return ErrNotFound
	}
	if !slices.Contains(perms, need) {
		return ErrInsufficientPermissions
	}
	return nil
}

type attempt struct {
	onConnection audit.Action
	onSource     audit.Action
}

func (svc *service) refuse(ctx context.Context, u model.Principal, a *attempt, perms []string, read, need string, target audit.Target, permsFor func(model.Principal) ([]string, error)) {
	if a == nil {
		return
	}
	action := a.onSource
	if target.Kind == audit.TargetConnection {
		action = a.onConnection
	}
	denied := rbac.Deny(ctx, u, need, !slices.Contains(perms, read), permsFor)
	svc.audit.Refuse(ctx, svc.store, denied, u, action, target)
}

func (svc *service) resolve(ctx context.Context, u model.Principal, r Resource, edit bool, a *attempt) (store.GuardrailsOwner, error) {
	if r.Name == "" {
		return store.GuardrailsOwner{}, ErrNotFound
	}
	switch r.Kind {
	case ResourceConnection:
		row, err := svc.store.GetConnectionBySlug(ctx, r.Name)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return store.GuardrailsOwner{}, ErrNotFound
			}
			return store.GuardrailsOwner{}, err
		}
		perms, err := rbac.ConnectionPermissionsFor(ctx, svc.store, u, row.ID)
		if err != nil {
			return store.GuardrailsOwner{}, err
		}
		need := rbac.PermConnectionRead
		if edit {
			need = rbac.PermConnectionManageGuardrails
		}
		if err := requirePerm(perms, rbac.PermConnectionRead, need); err != nil {
			svc.refuse(ctx, u, a, perms, rbac.PermConnectionRead, need, audit.TargetOf(audit.TargetConnection, row.ID, row.Slug),
				func(c model.Principal) ([]string, error) {
					return rbac.ConnectionPermissionsFor(ctx, svc.store, c, row.ID)
				})
			return store.GuardrailsOwner{}, err
		}
		return store.GuardrailsOwner{ConnectionID: row.ID}, nil
	case ResourceSource:
		row, err := svc.store.GetSourceBySlug(ctx, r.Name)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return store.GuardrailsOwner{}, ErrNotFound
			}
			return store.GuardrailsOwner{}, err
		}
		perms, err := rbac.SourcePermissionsFor(ctx, svc.store, u, row.ID)
		if err != nil {
			return store.GuardrailsOwner{}, err
		}
		need := rbac.PermSourceRead
		if edit {
			need = rbac.PermSourceManageGuardrails
		}
		if err := requirePerm(perms, rbac.PermSourceRead, need); err != nil {
			svc.refuse(ctx, u, a, perms, rbac.PermSourceRead, need, audit.TargetOf(audit.TargetSource, row.ID, row.Slug),
				func(c model.Principal) ([]string, error) { return rbac.SourcePermissionsFor(ctx, svc.store, c, row.ID) })
			return store.GuardrailsOwner{}, err
		}
		return store.GuardrailsOwner{SourceID: row.ID}, nil
	default:
		return store.GuardrailsOwner{}, ErrInvalidResource
	}
}

func (svc *service) load(ctx context.Context, owner store.GuardrailsOwner) (Limits, error) {
	row, err := svc.store.GetGuardrails(ctx, owner)
	if err != nil {
		return Limits{}, err
	}
	return limitsFromStore(row), nil
}

func (svc *service) Get(ctx context.Context, u model.Principal, r Resource) (Limits, error) {
	owner, err := svc.resolve(ctx, u, r, false, nil)
	if err != nil {
		return Limits{}, err
	}
	return svc.load(ctx, owner)
}

func (svc *service) Update(ctx context.Context, u model.Principal, r Resource, in Limits, mask []string) (Limits, FieldErrors, error) {
	owner, err := svc.resolve(ctx, u, r, true, &attempt{audit.ConnectionGuardrailsUpdate, audit.SourceGuardrailsUpdate})
	if err != nil {
		return Limits{}, nil, err
	}
	if fe := cleanLabel(in.ManagedBy); fe != nil {
		return Limits{}, fe, nil
	}
	var row store.Guardrails
	var fieldErrs FieldErrors
	err = audit.InTx(ctx, svc.store, func(tx store.Store) error {
		if err := tx.LockGuardrails(ctx, owner); err != nil {
			return err
		}
		cur, err := tx.GetGuardrails(ctx, owner)
		if err != nil {
			return err
		}
		if err := conditional.Check(in.Etag, cur.Etag); err != nil {
			return err
		}
		manager, err := relabel(ctx, cur.ManagedBy, in.ManagedBy)
		if err != nil {
			return err
		}
		current := limitsFromStore(cur)
		next, fe := applyMask(current, in, mask)
		next.ManagedBy = manager
		if fe == nil {
			fe = validate(next, mask, svc.mcpLogs)
		}
		if fe != nil {
			fieldErrs = fe
			return nil
		}
		if reflect.DeepEqual(next, current) {
			row = cur
			return nil
		}
		if row, err = tx.UpdateGuardrails(ctx, limitsToStore(owner, next)); err != nil {
			return err
		}
		return svc.audit.Change(ctx, tx, audit.Event{
			Action: overrideAction(owner, audit.ConnectionGuardrailsUpdate, audit.SourceGuardrailsUpdate),
			Actor:  audit.ActorFrom(u),
			Target: guardrailTarget(r, owner),
		}, projectLimits(current), projectLimits(limitsFromStore(row)))
	})
	if err != nil {
		return Limits{}, nil, err
	}
	if fieldErrs != nil {
		return Limits{}, fieldErrs, nil
	}
	return limitsFromStore(row), nil, nil
}

func (svc *service) ListUsage(ctx context.Context, u model.Principal, q UsageQuery) (listing.Result[Usage], error) {
	page, err := q.Page.Normalize()
	if err != nil {
		return listing.Result[Usage]{}, err
	}
	switch q.Kind {
	case "", ResourceConnection, ResourceSource:
	default:
		return listing.Result[Usage]{}, ErrInvalidResource
	}
	if err := svc.requireViewUsage(ctx, u); err != nil {
		return listing.Result[Usage]{}, err
	}
	search, err := listing.NormalizeSearch(q.Search)
	if err != nil {
		return listing.Result[Usage]{}, err
	}
	fq, err := UsageFilter.Compile(q.Filter, q.OrderBy)
	if err != nil {
		return listing.Result[Usage]{}, err
	}
	params := store.GuardrailUsageListParams{
		Level:       store.GuardrailLevel(q.Kind),
		Slug:        q.Name,
		Subject:     q.Subject,
		Search:      search,
		Where:       fq.Where,
		OrderColumn: fq.OrderColumn,
		Desc:        fq.Desc,
		Window:      store.Window{Limit: page.Limit, Offset: page.Offset},
	}
	rows, total, err := svc.store.ListGuardrailUsagePage(ctx, params)
	if err != nil {
		return listing.Result[Usage]{}, err
	}
	items := make([]Usage, len(rows))
	for i, row := range rows {
		items[i] = usageFromStore(row)
	}
	return listing.Result[Usage]{Items: items, Total: total}, nil
}

func (svc *service) requireViewUsage(ctx context.Context, u model.Principal) error {
	if err := rbac.RequireGlobalPermission(ctx, svc.store, u, rbac.PermViewGuardrailUsage); err != nil {
		if errors.Is(err, rbac.ErrForbidden) {
			return ErrInsufficientPermissions
		}
		return err
	}
	return nil
}

func (svc *service) ListLimits(ctx context.Context, u model.Principal, q LimitsQuery) (listing.Result[Configured], error) {
	page, err := q.Page.Normalize()
	if err != nil {
		return listing.Result[Configured]{}, err
	}
	switch q.Kind {
	case "", ResourceConnection, ResourceSource:
	default:
		return listing.Result[Configured]{}, ErrInvalidResource
	}
	search, err := listing.NormalizeSearch(q.Search)
	if err != nil {
		return listing.Result[Configured]{}, err
	}
	if err := svc.requireViewUsage(ctx, u); err != nil {
		return listing.Result[Configured]{}, err
	}
	fq, err := LimitsFilter.Compile(q.Filter, q.OrderBy)
	if err != nil {
		return listing.Result[Configured]{}, err
	}
	rows, total, err := svc.store.ListGuardrailsPage(ctx, store.GuardrailsListParams{
		Level:       store.GuardrailLevel(q.Kind),
		Search:      search,
		Where:       fq.Where,
		OrderColumn: fq.OrderColumn,
		Desc:        fq.Desc,
		Window:      store.Window{Limit: page.Limit, Offset: page.Offset},
	})
	if err != nil {
		return listing.Result[Configured]{}, err
	}
	items := make([]Configured, len(rows))
	for i, row := range rows {
		items[i] = Configured{
			Resource: Resource{Kind: ResourceKind(row.Level), Name: row.Slug},
			Name:     row.Name,
			Limits:   limitsFromStore(row.Guardrails),
		}
	}
	return listing.Result[Configured]{Items: items, Total: total}, nil
}

func (svc *service) Quota(ctx context.Context, u model.Principal, source string) (Quota, error) {
	row, err := svc.store.GetSourceBySlug(ctx, source)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return Quota{}, ErrNotFound
		}
		return Quota{}, err
	}
	perms, err := rbac.SourcePermissionsFor(ctx, svc.store, u, row.ID)
	if err != nil {
		return Quota{}, err
	}
	if err := requirePerm(perms, rbac.PermSourceRead, rbac.PermSourceUse); err != nil {
		return Quota{}, err
	}
	if row.ConnectionID == nil {
		return Quota{}, ErrNotFound
	}
	conn, err := svc.store.GetConnection(ctx, *row.ConnectionID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return Quota{}, ErrNotFound
		}
		return Quota{}, err
	}
	ref := SourceRef{ID: row.ID, Slug: row.Slug, ConnectionID: conn.ID, ConnectionSlug: conn.Slug}
	qrow, err := svc.store.GuardrailQuota(ctx, conn.ID, row.ID, u.ID)
	if err != nil {
		return Quota{}, err
	}
	return quotaFromStore(qrow, ref, svc.mcpLogs), nil
}

func (src SourceRef) resource(level store.GuardrailLevel) Resource {
	if level == store.GuardrailLevelConnection {
		return Resource{Kind: ResourceConnection, Name: src.ConnectionSlug}
	}
	return Resource{Kind: ResourceSource, Name: src.Slug}
}

func (svc *service) Acquire(ctx context.Context, u model.Principal, src SourceRef, op Operation, window time.Duration) (Grant, error) {
	if window < 0 {
		return Grant{}, ErrReversedWindow
	}
	in := store.AcquireQueryParams{
		ConnectionID: src.ConnectionID,
		SourceID:     src.ID,
		SubjectID:    u.ID,
		Operation:    string(op),
		Window:       window,
	}
	if u.TokenSlug != "" {
		slug := u.TokenSlug
		in.TokenSlug = &slug
	}
	lease, rej, err := svc.store.AcquireQuery(ctx, in)
	if err != nil {
		return Grant{}, err
	}
	if rej != nil && rej.Counter == store.GuardrailCounterMaxTimeRange {
		countRefusal(src.resource(rej.Level), string(rej.Counter))
		return Grant{}, &WindowError{Resource: src.resource(rej.Level), Max: rej.Period}
	}
	if rej != nil {
		return Grant{}, svc.refusal(ctx, u, src, op, rej)
	}
	return Grant{Timeout: lease.Timeout, TimeoutFrom: src.resource(lease.TimeoutLevel), Release: svc.releaser(ctx, lease.ID)}, nil
}

func (svc *service) refusal(ctx context.Context, u model.Principal, src SourceRef, op Operation, rej *store.GuardrailRejection) *QuotaError {
	qe := &QuotaError{
		Resource:   src.resource(rej.Level),
		Counter:    Counter(rej.Counter),
		Limit:      rej.Limit,
		Period:     rej.Period,
		RetryAfter: rej.RetryAfter,
	}
	countRefusal(qe.Resource, string(qe.Counter))
	msg := "guardrail refused a query"
	if op == OperationTail {
		msg = "guardrail refused a stream"
	}
	slog.Default().LogAttrs(ctx, slog.LevelInfo, msg,
		slog.String("subject", u.Username),
		slog.String("token", u.TokenSlug),
		slog.String("source", src.Slug),
		slog.String("operation", string(op)),
		slog.String("resource_kind", string(qe.Resource.Kind)),
		slog.String("resource", qe.Resource.Name),
		slog.String("counter", string(qe.Counter)),
		slog.Int("limit", qe.Limit),
		slog.Duration("period", qe.Period),
		slog.Duration("retry_after", qe.RetryAfter))
	return qe
}

func (svc *service) releaser(ctx context.Context, leaseID int64) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), releaseTimeout)
			defer cancel()
			if err := svc.store.ReleaseQuery(rctx, leaseID); err != nil {
				slog.Default().LogAttrs(ctx, slog.LevelWarn, "query lease release failed",
					slog.Int64("lease_id", leaseID),
					slog.String("error", err.Error()))
			}
		})
	}
}

func (svc *service) AcquireStream(ctx context.Context, u model.Principal, src SourceRef, window time.Duration) (StreamGrant, error) {
	if window < 0 {
		return StreamGrant{}, ErrReversedWindow
	}
	in := store.AcquireStreamParams{
		ConnectionID: src.ConnectionID,
		SourceID:     src.ID,
		SubjectID:    u.ID,
		Window:       window,
		TTL:          StreamLeaseTTL,
	}
	if u.TokenSlug != "" {
		slug := u.TokenSlug
		in.TokenSlug = &slug
	}
	lease, rej, err := svc.store.AcquireStream(ctx, in)
	if err != nil {
		return StreamGrant{}, err
	}
	if rej != nil && rej.Counter == store.GuardrailCounterMaxTimeRange {
		countRefusal(src.resource(rej.Level), string(rej.Counter))
		return StreamGrant{}, &WindowError{Resource: src.resource(rej.Level), Max: rej.Period}
	}
	if rej != nil {
		return StreamGrant{}, svc.refusal(ctx, u, src, OperationTail, rej)
	}
	conn, source := src.resource(store.GuardrailLevelConnection), src.resource(store.GuardrailLevelSource)
	grant := StreamGrant{
		Release: svc.releaser(ctx, lease.ID),
		Renew: func(ctx context.Context) error {
			ok, err := svc.store.RenewStreamLease(ctx, lease.ID, StreamLeaseTTL)
			if err != nil {
				return err
			}
			if !ok {
				return ErrStreamLeaseLost
			}
			return nil
		},
	}
	if e := strictCount(lease.Connection.MaxStreamBytesPerMin, lease.Source.MaxStreamBytesPerMin, conn, source); e != nil {
		grant.BytesPerMinute, grant.BytesFrom = e.Value, e.From
	}
	if e := strictCount(lease.Connection.MaxStreamTargets, lease.Source.MaxStreamTargets, conn, source); e != nil {
		grant.MaxTargets, grant.TargetsFrom = e.Value, e.From
	}
	return grant, nil
}
