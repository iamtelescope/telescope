package guardrails

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"time"

	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/conditional"
	"github.com/iamtelescope/telescope/internal/domain/filtering"
	"github.com/iamtelescope/telescope/internal/domain/listing"
	"github.com/iamtelescope/telescope/internal/domain/managed"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
)

type SystemOperation string

const (
	SystemOperationAPI SystemOperation = store.SystemOperationAPI
	SystemOperationMCP SystemOperation = store.SystemOperationMCP
)

func (op SystemOperation) counter() Counter {
	if op == SystemOperationMCP {
		return CounterMCPRatePerUser
	}
	return CounterAPIRatePerUser
}

const (
	FieldAPIRatePerUser = "api_rate_per_user"
	FieldMCPRatePerUser = "mcp_rate_per_user"
)

var SystemFields = []string{FieldAPIRatePerUser, FieldMCPRatePerUser}

type SystemLimits struct {
	APIRatePerUser *Rate
	MCPRatePerUser *Rate
	UpdateTime     time.Time
	ManagedBy      *string
	Etag           string
}

type SystemOverrideLimits struct {
	APIRatePerUser *Rate
	MCPRatePerUser *Rate
	ManagedBy      *string
	Etag           string
}

type SystemOverride struct {
	Subject     string
	SubjectKind string
	Limits      SystemOverrideLimits
	CreateTime  time.Time
	UpdateTime  time.Time
}

type SystemOverridesQuery struct {
	Search  string
	Filter  string
	OrderBy string
	Page    listing.Page
}

type SystemQuotaCounter struct {
	Operation SystemOperation
	Used      int
	Limit     int
	Period    time.Duration
	ResetIn   time.Duration
	Personal  bool
}

type SystemQuota struct {
	Counters []SystemQuotaCounter
}

var SystemOverrideFilter = filtering.NewSet(
	filtering.Field{Name: "subject.kind", Column: "x.subject_kind", Type: "text", Values: subjectKinds},
	filtering.Field{Name: "subject.name", Column: "x.subject", Type: "text"},
	filtering.Field{Name: "api_rate_per_user.requests", Column: "x.api_rate_requests", Type: "integer"},
	filtering.Field{Name: "mcp_rate_per_user.requests", Column: "x.mcp_rate_requests", Type: "integer"},
	filtering.Field{Name: "create_time", Column: "x.created_at", Type: "timestamptz"},
	filtering.Field{Name: "update_time", Column: "x.updated_at", Type: "timestamptz"},
	filtering.Field{Name: "manager", Column: "x.managed_by", Type: "text"},
)

var SystemOverrideNotFilterable = []string{"etag", "api_rate_per_user.period", "mcp_rate_per_user.period"}

var systemTarget = audit.Target{Kind: audit.TargetGlobal}

type systemAudit struct {
	APIRatePerUser *rateAudit `json:"api_rate_per_user"`
	MCPRatePerUser *rateAudit `json:"mcp_rate_per_user"`
	Manager        *string    `json:"manager,omitempty"`
}

func projectSystem(l SystemLimits) systemAudit {
	return systemAudit{APIRatePerUser: rateOf(l.APIRatePerUser), MCPRatePerUser: rateOf(l.MCPRatePerUser), Manager: managed.Audit(managed.Initial(l.ManagedBy))}
}

func projectSystemOverride(o SystemOverrideLimits) systemAudit {
	return systemAudit{APIRatePerUser: rateOf(o.APIRatePerUser), MCPRatePerUser: rateOf(o.MCPRatePerUser), Manager: managed.Audit(managed.Initial(o.ManagedBy))}
}

func ratePair(requests *int, periodMS *int64) *Rate {
	if requests == nil || periodMS == nil {
		return nil
	}
	return &Rate{Requests: *requests, Period: ms(*periodMS)}
}

func ratePairToStore(r *Rate) (*int, *int64) {
	if r == nil {
		return nil, nil
	}
	n, p := r.Requests, toMS(r.Period)
	if n == 0 {
		p = 0
	}
	return &n, &p
}

func systemFromStore(row store.SystemGuardrails) SystemLimits {
	return SystemLimits{
		APIRatePerUser: ratePair(row.APIRateRequests, row.APIRatePeriodMS),
		MCPRatePerUser: ratePair(row.MCPRateRequests, row.MCPRatePeriodMS),
		UpdateTime:     row.UpdatedAt,
		ManagedBy:      label(row.ManagedBy),
		Etag:           row.Etag,
	}
}

func systemToStore(l SystemLimits) store.SystemGuardrails {
	out := store.SystemGuardrails{ManagedBy: managed.Initial(l.ManagedBy)}
	out.APIRateRequests, out.APIRatePeriodMS = ratePairToStore(l.APIRatePerUser)
	out.MCPRateRequests, out.MCPRatePeriodMS = ratePairToStore(l.MCPRatePerUser)
	return out
}

func systemOverrideFromStore(row store.SystemGuardrailOverrideRow) SystemOverride {
	return SystemOverride{
		Subject:     row.Subject,
		SubjectKind: row.SubjectKind,
		CreateTime:  row.CreatedAt,
		UpdateTime:  row.UpdatedAt,
		Limits: SystemOverrideLimits{
			APIRatePerUser: ratePair(row.APIRateRequests, row.APIRatePeriodMS),
			MCPRatePerUser: ratePair(row.MCPRateRequests, row.MCPRatePeriodMS),
			ManagedBy:      label(row.ManagedBy),
			Etag:           row.Etag,
		},
	}
}

func systemOverrideToStore(subjectID int64, o SystemOverrideLimits) store.SystemGuardrailOverride {
	out := store.SystemGuardrailOverride{SubjectID: subjectID, ManagedBy: managed.Initial(o.ManagedBy)}
	out.APIRateRequests, out.APIRatePeriodMS = ratePairToStore(o.APIRatePerUser)
	out.MCPRateRequests, out.MCPRatePeriodMS = ratePairToStore(o.MCPRatePerUser)
	return out
}

func unknownField(f string, fields []string) FieldErrors {
	return FieldErrors{"update_mask": fmt.Sprintf("Unknown field %q; expected one of %v.", f, fields)}
}

func applySystemMask(current, in SystemLimits, mask []string) (SystemLimits, FieldErrors) {
	if len(mask) == 0 {
		mask = SystemFields
	}
	out := current
	for _, f := range mask {
		switch f {
		case FieldAPIRatePerUser:
			out.APIRatePerUser = in.APIRatePerUser
		case FieldMCPRatePerUser:
			out.MCPRatePerUser = in.MCPRatePerUser
		case managed.Field:
		default:
			return SystemLimits{}, unknownField(f, SystemFields)
		}
	}
	return out, nil
}

func applySystemOverrideMask(current, in SystemOverrideLimits, mask []string) (SystemOverrideLimits, FieldErrors) {
	if len(mask) == 0 {
		mask = SystemFields
	}
	out := current
	for _, f := range mask {
		switch f {
		case FieldAPIRatePerUser:
			out.APIRatePerUser = in.APIRatePerUser
		case FieldMCPRatePerUser:
			out.MCPRatePerUser = in.MCPRatePerUser
		case managed.Field:
		default:
			return SystemOverrideLimits{}, unknownField(f, SystemFields)
		}
	}
	return out, nil
}

func validateSystem(l SystemLimits) FieldErrors {
	errs := FieldErrors{}
	checkRate(errs, FieldAPIRatePerUser, l.APIRatePerUser)
	checkRate(errs, FieldMCPRatePerUser, l.MCPRatePerUser)
	if len(errs) == 0 {
		return nil
	}
	return errs
}

func validateSystemOverride(o SystemOverrideLimits) FieldErrors {
	errs := FieldErrors{}
	for field, r := range map[string]*Rate{FieldAPIRatePerUser: o.APIRatePerUser, FieldMCPRatePerUser: o.MCPRatePerUser} {
		if r != nil && r.Requests == 0 {
			if r.Period != 0 {
				errs[field+".period"] = "Leave the period out when there is no limit."
			}
			continue
		}
		checkRate(errs, field, r)
	}
	if len(errs) == 0 {
		return nil
	}
	return errs
}

func (svc *service) hasGlobal(ctx context.Context, u model.Principal, perm string) (bool, error) {
	err := rbac.RequireGlobalPermission(ctx, svc.store, u, perm)
	if errors.Is(err, rbac.ErrForbidden) {
		return false, nil
	}
	return err == nil, err
}

func (svc *service) requireSystemRead(ctx context.Context, u model.Principal) error {
	for _, perm := range []string{rbac.PermManageSystemGuardrails, rbac.PermViewGuardrailUsage} {
		ok, err := svc.hasGlobal(ctx, u, perm)
		if err != nil {
			return err
		}
		if ok {
			return nil
		}
	}
	return ErrInsufficientPermissions
}

func (svc *service) requireSystemManage(ctx context.Context, u model.Principal, action audit.Action, subject *audit.Subject) error {
	err := rbac.RequireGlobalPermission(ctx, svc.store, u, rbac.PermManageSystemGuardrails)
	if err == nil {
		return nil
	}
	svc.audit.Refused(ctx, svc.store, err, audit.Event{Action: action, Actor: audit.ActorFrom(u), Target: systemTarget, Subject: subject})
	if errors.Is(err, rbac.ErrForbidden) {
		return ErrInsufficientPermissions
	}
	return err
}

func (svc *service) GetSystem(ctx context.Context, u model.Principal) (SystemLimits, error) {
	if err := svc.requireSystemRead(ctx, u); err != nil {
		return SystemLimits{}, err
	}
	row, err := svc.store.GetSystemGuardrails(ctx)
	if err != nil {
		return SystemLimits{}, err
	}
	return systemFromStore(row), nil
}

func (svc *service) UpdateSystem(ctx context.Context, u model.Principal, in SystemLimits, mask []string) (SystemLimits, FieldErrors, error) {
	if err := svc.requireSystemManage(ctx, u, audit.GlobalGuardrailsUpdate, nil); err != nil {
		return SystemLimits{}, nil, err
	}
	if fe := cleanLabel(in.ManagedBy); fe != nil {
		return SystemLimits{}, fe, nil
	}
	var row store.SystemGuardrails
	var fieldErrs FieldErrors
	err := audit.InTx(ctx, svc.store, func(tx store.Store) error {
		if err := tx.LockSystemGuardrails(ctx); err != nil {
			return err
		}
		cur, err := tx.GetSystemGuardrails(ctx)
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
		current := systemFromStore(cur)
		next, fe := applySystemMask(current, in, mask)
		next.ManagedBy = manager
		if fe == nil {
			fe = validateSystem(next)
		}
		if fe != nil {
			fieldErrs = fe
			return nil
		}
		if reflect.DeepEqual(next, current) {
			row = cur
			return nil
		}
		if row, err = tx.UpdateSystemGuardrails(ctx, systemToStore(next)); err != nil {
			return err
		}
		return svc.audit.Change(ctx, tx, audit.Event{
			Action: audit.GlobalGuardrailsUpdate,
			Actor:  audit.ActorFrom(u),
			Target: systemTarget,
		}, projectSystem(current), projectSystem(systemFromStore(row)))
	})
	if err != nil {
		return SystemLimits{}, nil, err
	}
	if fieldErrs != nil {
		return SystemLimits{}, fieldErrs, nil
	}
	return systemFromStore(row), nil, nil
}

func (svc *service) ListSystemOverrides(ctx context.Context, u model.Principal, q SystemOverridesQuery) (listing.Result[SystemOverride], error) {
	page, err := q.Page.Normalize()
	if err != nil {
		return listing.Result[SystemOverride]{}, err
	}
	search, err := listing.NormalizeSearch(q.Search)
	if err != nil {
		return listing.Result[SystemOverride]{}, err
	}
	fq, err := SystemOverrideFilter.Compile(q.Filter, q.OrderBy)
	if err != nil {
		return listing.Result[SystemOverride]{}, err
	}
	if err := svc.requireSystemRead(ctx, u); err != nil {
		return listing.Result[SystemOverride]{}, err
	}
	rows, total, err := svc.store.ListSystemGuardrailOverridesPage(ctx, store.SystemGuardrailOverrideListParams{
		Search:      search,
		Where:       fq.Where,
		OrderColumn: fq.OrderColumn,
		Desc:        fq.Desc,
		Window:      store.Window{Limit: page.Limit, Offset: page.Offset},
	})
	if err != nil {
		return listing.Result[SystemOverride]{}, err
	}
	items := make([]SystemOverride, len(rows))
	for i, row := range rows {
		items[i] = systemOverrideFromStore(row)
	}
	return listing.Result[SystemOverride]{Items: items, Total: total}, nil
}

func (svc *service) GetSystemOverride(ctx context.Context, u model.Principal, subject Subject) (SystemOverride, error) {
	if err := svc.requireSystemRead(ctx, u); err != nil {
		return SystemOverride{}, err
	}
	id, err := svc.subjectID(ctx, subject)
	if err != nil {
		return SystemOverride{}, err
	}
	row, err := svc.store.GetSystemGuardrailOverride(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return SystemOverride{}, ErrNotFound
	}
	if err != nil {
		return SystemOverride{}, err
	}
	return systemOverrideFromStore(row), nil
}

func (svc *service) CreateSystemOverride(ctx context.Context, u model.Principal, subject Subject, in SystemOverrideLimits) (SystemOverride, FieldErrors, error) {
	if err := svc.requireSystemManage(ctx, u, audit.GlobalOverrideCreate, nil); err != nil {
		return SystemOverride{}, nil, err
	}
	id, err := svc.subjectID(ctx, subject)
	if errors.Is(err, ErrNotFound) {
		return SystemOverride{}, FieldErrors{FieldSubject: "No such user or service account."}, nil
	}
	if err != nil {
		return SystemOverride{}, nil, err
	}
	if fe := cleanLabel(in.ManagedBy); fe != nil {
		return SystemOverride{}, fe, nil
	}
	if fe := validateSystemOverride(in); fe != nil {
		return SystemOverride{}, fe, nil
	}
	var row store.SystemGuardrailOverrideRow
	err = audit.InTx(ctx, svc.store, func(tx store.Store) error {
		var err error
		if row, err = tx.CreateSystemGuardrailOverride(ctx, systemOverrideToStore(id, in)); err != nil {
			return err
		}
		return svc.audit.Change(ctx, tx, audit.Event{
			Action:  audit.GlobalOverrideCreate,
			Actor:   audit.ActorFrom(u),
			Target:  systemTarget,
			Subject: audit.SubjectOf(row.SubjectKind, row.SubjectID, row.Subject),
		}, nil, projectSystemOverride(systemOverrideFromStore(row).Limits))
	})
	if errors.Is(err, store.ErrGuardrailOverrideExists) {
		return SystemOverride{}, FieldErrors{FieldSubject: SystemOverrideExists}, nil
	}
	if err != nil {
		return SystemOverride{}, nil, err
	}
	return systemOverrideFromStore(row), nil, nil
}

func (svc *service) UpdateSystemOverride(ctx context.Context, u model.Principal, subject Subject, in SystemOverrideLimits, mask []string) (SystemOverride, FieldErrors, error) {
	if fe := cleanLabel(in.ManagedBy); fe != nil {
		return SystemOverride{}, fe, nil
	}
	if err := svc.requireSystemManage(ctx, u, audit.GlobalOverrideUpdate, nil); err != nil {
		return SystemOverride{}, nil, err
	}
	id, err := svc.subjectID(ctx, subject)
	if err != nil {
		return SystemOverride{}, nil, err
	}
	var row store.SystemGuardrailOverrideRow
	var fieldErrs FieldErrors
	err = audit.InTx(ctx, svc.store, func(tx store.Store) error {
		if err := tx.LockSystemGuardrailOverride(ctx, id); err != nil {
			return err
		}
		current, err := tx.GetSystemGuardrailOverride(ctx, id)
		if err != nil {
			return err
		}
		if err := conditional.Check(in.Etag, current.Etag); err != nil {
			return err
		}
		manager, err := relabel(ctx, current.ManagedBy, in.ManagedBy)
		if err != nil {
			return err
		}
		before := systemOverrideFromStore(current).Limits
		next, fe := applySystemOverrideMask(before, in, mask)
		next.ManagedBy = manager
		if fe == nil {
			fe = validateSystemOverride(next)
		}
		if fe != nil {
			fieldErrs = fe
			return nil
		}
		if reflect.DeepEqual(next, before) {
			row = current
			return nil
		}
		if row, err = tx.UpdateSystemGuardrailOverride(ctx, systemOverrideToStore(id, next)); err != nil {
			return err
		}
		return svc.audit.Change(ctx, tx, audit.Event{
			Action:  audit.GlobalOverrideUpdate,
			Actor:   audit.ActorFrom(u),
			Target:  systemTarget,
			Subject: audit.SubjectOf(row.SubjectKind, row.SubjectID, row.Subject),
		}, projectSystemOverride(before), projectSystemOverride(systemOverrideFromStore(row).Limits))
	})
	if errors.Is(err, store.ErrNotFound) {
		return SystemOverride{}, nil, ErrNotFound
	}
	if err != nil {
		return SystemOverride{}, nil, err
	}
	if fieldErrs != nil {
		return SystemOverride{}, fieldErrs, nil
	}
	return systemOverrideFromStore(row), nil, nil
}

func (svc *service) DeleteSystemOverride(ctx context.Context, u model.Principal, subject Subject, etag string) error {
	if err := svc.requireSystemManage(ctx, u, audit.GlobalOverrideDelete, nil); err != nil {
		return err
	}
	id, err := svc.subjectID(ctx, subject)
	if err != nil {
		return err
	}
	err = audit.InTx(ctx, svc.store, func(tx store.Store) error {
		if err := tx.LockSystemGuardrailOverride(ctx, id); err != nil {
			return err
		}
		current, err := tx.GetSystemGuardrailOverride(ctx, id)
		if err != nil {
			return err
		}
		if err := conditional.Check(etag, current.Etag); err != nil {
			return err
		}
		if err := managed.Check(ctx, current.ManagedBy); err != nil {
			return err
		}
		if err := tx.DeleteSystemGuardrailOverride(ctx, id); err != nil {
			return err
		}
		return svc.audit.Change(ctx, tx, audit.Event{
			Action:  audit.GlobalOverrideDelete,
			Actor:   audit.ActorFrom(u),
			Target:  systemTarget,
			Subject: audit.SubjectOf(current.SubjectKind, current.SubjectID, current.Subject),
		}, projectSystemOverride(systemOverrideFromStore(current).Limits), nil)
	})
	if errors.Is(err, store.ErrNotFound) {
		return ErrNotFound
	}
	return err
}

func (svc *service) SystemQuota(ctx context.Context, u model.Principal) (SystemQuota, error) {
	row, err := svc.store.GetSystemQuota(ctx, u.ID)
	if err != nil {
		return SystemQuota{}, err
	}
	q := SystemQuota{Counters: []SystemQuotaCounter{}}
	add := func(op SystemOperation, rate *Rate, tat *time.Time, personal bool) {
		if rate == nil {
			return
		}
		used, reset := rateUsed(tat, row.Now, *rate)
		q.Counters = append(q.Counters, SystemQuotaCounter{
			Operation: op, Used: used, Limit: rate.Requests, Period: rate.Period, ResetIn: reset, Personal: personal,
		})
	}
	add(SystemOperationAPI, ratePair(row.APIRateRequests, row.APIRatePeriodMS), row.APITat, row.APIPersonal)
	add(SystemOperationMCP, ratePair(row.MCPRateRequests, row.MCPRatePeriodMS), row.MCPTat, row.MCPPersonal)
	return q, nil
}

func (svc *service) AcquireSystem(ctx context.Context, u model.Principal, op SystemOperation) error {
	rej, err := svc.store.AcquireSystemCall(ctx, string(op), u.ID)
	if err != nil {
		return err
	}
	if rej == nil {
		return nil
	}
	qe := &QuotaError{
		Resource:   Resource{Kind: ResourceSystem},
		Counter:    op.counter(),
		Limit:      rej.Limit,
		Period:     rej.Period,
		RetryAfter: rej.RetryAfter,
	}
	countRefusal(qe.Resource, string(qe.Counter))
	slog.Default().LogAttrs(ctx, slog.LevelInfo, "system guardrail refused a call",
		slog.String("subject", u.Username),
		slog.String("token", u.TokenSlug),
		slog.String("operation", string(op)),
		slog.String("counter", string(qe.Counter)),
		slog.Int("limit", qe.Limit),
		slog.Duration("period", qe.Period),
		slog.Duration("retry_after", qe.RetryAfter))
	return qe
}

func (svc *service) MCPLogLimits(ctx context.Context, u model.Principal, src SourceRef) (MCPLogLimits, error) {
	conn, source, err := svc.store.GetEffectiveGuardrails(ctx, src.ConnectionID, src.ID, u.ID)
	if err != nil {
		return MCPLogLimits{}, err
	}
	return mcpLogLimits(svc.mcpLogs,
		limitsFromStore(conn), limitsFromStore(source),
		src.resource(store.GuardrailLevelConnection), src.resource(store.GuardrailLevelSource)), nil
}
