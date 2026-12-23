package guardrails

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"time"

	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/conditional"
	"github.com/iamtelescope/telescope/internal/domain/listing"
	"github.com/iamtelescope/telescope/internal/domain/managed"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
)

const FieldBypassShared = "bypass_shared"

const FieldSubject = "subject"

var OverrideFields = []string{
	FieldMaxConcurrentPerUser,
	FieldRatePerUser,
	FieldTimeout,
	FieldMaxTimeRange,
	FieldBypassShared,
	FieldMCPLogsMaxRows,
	FieldMCPLogsMaxBytes,
	FieldMaxStreamsPerUser,
	FieldMaxStreamBytesPerMin,
	FieldMaxStreamTargets,
}

type OverrideLimits struct {
	MaxConcurrentPerUser *int
	RatePerUser          *Rate
	Timeout              *time.Duration
	MaxTimeRange         *time.Duration
	BypassShared         bool
	MCPLogsMaxRows       *int
	MCPLogsMaxBytes      *int
	MaxStreamsPerUser    *int
	MaxStreamBytesPerMin *int
	MaxStreamTargets     *int
	ManagedBy            *string
	Etag                 string
}

type Override struct {
	Resource    Resource
	Name        string
	Subject     string
	SubjectKind string
	Limits      OverrideLimits
	CreateTime  time.Time
	UpdateTime  time.Time
}

type OverridesQuery struct {
	Resource *Resource
	Subject  Subject
	Search   string
	Filter   string
	OrderBy  string
	Page     listing.Page
}

func (svc *service) hasViewUsage(ctx context.Context, u model.Principal) (bool, error) {
	err := svc.requireViewUsage(ctx, u)
	if errors.Is(err, ErrInsufficientPermissions) {
		return false, nil
	}
	return err == nil, err
}

func (svc *service) resolveOverridesRead(ctx context.Context, u model.Principal, r Resource) (store.GuardrailsOwner, error) {
	owner, err := svc.resolve(ctx, u, r, true, nil)
	if !errors.Is(err, ErrInsufficientPermissions) {
		return owner, err
	}
	ok, verr := svc.hasViewUsage(ctx, u)
	if verr != nil {
		return store.GuardrailsOwner{}, verr
	}
	if !ok {
		return store.GuardrailsOwner{}, ErrInsufficientPermissions
	}
	return svc.resolve(ctx, u, r, false, nil)
}

type Subject struct {
	Kind string
	Name string
}

func (svc *service) subjectID(ctx context.Context, s Subject) (int64, error) {
	if s.Name == "" {
		return 0, ErrNotFound
	}
	var id int64
	var err error
	switch s.Kind {
	case store.UserKindUser:
		var u store.User
		u, err = svc.store.GetUserByUsername(ctx, s.Name)
		id = u.ID
	case store.UserKindServiceAccount:
		var sa store.ServiceAccount
		sa, err = svc.store.GetServiceAccountByUsername(ctx, s.Name)
		id = sa.ID
	default:
		return 0, ErrNotFound
	}
	if errors.Is(err, store.ErrNotFound) {
		return 0, ErrNotFound
	}
	return id, err
}

func (svc *service) ListOverrides(ctx context.Context, u model.Principal, q OverridesQuery) (listing.Result[Override], error) {
	page, err := q.Page.Normalize()
	if err != nil {
		return listing.Result[Override]{}, err
	}
	search, err := listing.NormalizeSearch(q.Search)
	if err != nil {
		return listing.Result[Override]{}, err
	}
	fq, err := OverrideFilter.Compile(q.Filter, q.OrderBy)
	if err != nil {
		return listing.Result[Override]{}, err
	}
	params := store.GuardrailOverrideListParams{
		ConnectionVisibility: store.Visibility{All: true},
		SourceVisibility:     store.Visibility{All: true},
		Search:               search,
		Where:                fq.Where,
		OrderColumn:          fq.OrderColumn,
		Desc:                 fq.Desc,
		Window:               store.Window{Limit: page.Limit, Offset: page.Offset},
	}
	switch {
	case q.Resource != nil:
		owner, err := svc.resolveOverridesRead(ctx, u, *q.Resource)
		if err != nil {
			return listing.Result[Override]{}, err
		}
		params.Owner = owner
	case q.Subject.Name != "":
		id, err := svc.subjectID(ctx, q.Subject)
		if errors.Is(err, ErrNotFound) {
			return listing.Result[Override]{Items: []Override{}}, nil
		}
		if err != nil {
			return listing.Result[Override]{}, err
		}
		params.SubjectID = id
		all, err := svc.hasViewUsage(ctx, u)
		if err != nil {
			return listing.Result[Override]{}, err
		}
		if !all {
			if params.ConnectionVisibility, err = rbac.ConnectionVisibility(ctx, svc.store, u, rbac.PermConnectionManageGuardrails); err != nil {
				return listing.Result[Override]{}, err
			}
			if params.SourceVisibility, err = rbac.SourceVisibility(ctx, svc.store, u, rbac.PermSourceManageGuardrails); err != nil {
				return listing.Result[Override]{}, err
			}
		}
	default:
		return listing.Result[Override]{}, ErrInvalidResource
	}
	rows, total, err := svc.store.ListGuardrailOverridesPage(ctx, params)
	if err != nil {
		return listing.Result[Override]{}, err
	}
	items := make([]Override, len(rows))
	for i, row := range rows {
		items[i] = overrideFromStore(row)
	}
	return listing.Result[Override]{Items: items, Total: total}, nil
}

func (svc *service) GetOverride(ctx context.Context, u model.Principal, r Resource, subject Subject) (Override, error) {
	owner, err := svc.resolveOverridesRead(ctx, u, r)
	if err != nil {
		return Override{}, err
	}
	id, err := svc.subjectID(ctx, subject)
	if err != nil {
		return Override{}, err
	}
	row, err := svc.store.GetGuardrailOverride(ctx, owner, id)
	if errors.Is(err, store.ErrNotFound) {
		return Override{}, ErrNotFound
	}
	if err != nil {
		return Override{}, err
	}
	return overrideFromStore(row), nil
}

func (svc *service) CreateOverride(ctx context.Context, u model.Principal, r Resource, subject Subject, in OverrideLimits) (Override, FieldErrors, error) {
	owner, err := svc.resolve(ctx, u, r, true, &attempt{audit.ConnectionOverrideCreate, audit.SourceOverrideCreate})
	if err != nil {
		return Override{}, nil, err
	}
	id, err := svc.subjectID(ctx, subject)
	if errors.Is(err, ErrNotFound) {
		return Override{}, FieldErrors{FieldSubject: "No such user or service account."}, nil
	}
	if err != nil {
		return Override{}, nil, err
	}
	if fe := validateOverride(in, nil, svc.mcpLogs); fe != nil {
		return Override{}, fe, nil
	}
	if fe := cleanLabel(in.ManagedBy); fe != nil {
		return Override{}, fe, nil
	}
	var row store.GuardrailOverrideRow
	err = audit.InTx(ctx, svc.store, func(tx store.Store) error {
		var err error
		if row, err = tx.CreateGuardrailOverride(ctx, overrideToStore(owner, id, in)); err != nil {
			return err
		}
		return svc.audit.Change(ctx, tx, audit.Event{
			Action:  overrideAction(owner, audit.ConnectionOverrideCreate, audit.SourceOverrideCreate),
			Actor:   audit.ActorFrom(u),
			Target:  guardrailTarget(r, owner),
			Subject: audit.SubjectOf(row.SubjectKind, row.SubjectID, row.Subject),
		}, nil, projectOverride(overrideFromStore(row).Limits))
	})
	if errors.Is(err, store.ErrGuardrailOverrideExists) {
		return Override{}, FieldErrors{FieldSubject: OverrideExists}, nil
	}
	if err != nil {
		return Override{}, nil, err
	}
	return overrideFromStore(row), nil, nil
}

func (svc *service) UpdateOverride(ctx context.Context, u model.Principal, r Resource, subject Subject, in OverrideLimits, mask []string) (Override, FieldErrors, error) {
	owner, err := svc.resolve(ctx, u, r, true, &attempt{audit.ConnectionOverrideUpdate, audit.SourceOverrideUpdate})
	if err != nil {
		return Override{}, nil, err
	}
	id, err := svc.subjectID(ctx, subject)
	if err != nil {
		return Override{}, nil, err
	}
	if fe := cleanLabel(in.ManagedBy); fe != nil {
		return Override{}, fe, nil
	}
	var row store.GuardrailOverrideRow
	var fieldErrs FieldErrors
	err = audit.InTx(ctx, svc.store, func(tx store.Store) error {
		if err := tx.LockGuardrailOverride(ctx, owner, id); err != nil {
			return err
		}
		current, err := tx.GetGuardrailOverride(ctx, owner, id)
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
		before := overrideFromStore(current).Limits
		next, fe := applyOverrideMask(before, in, mask)
		next.ManagedBy = manager
		if fe == nil {
			fe = validateOverride(next, mask, svc.mcpLogs)
		}
		if fe != nil {
			fieldErrs = fe
			return nil
		}
		if reflect.DeepEqual(next, before) {
			row = current
			return nil
		}
		if row, err = tx.UpdateGuardrailOverride(ctx, overrideToStore(owner, id, next)); err != nil {
			return err
		}
		return svc.audit.Change(ctx, tx, audit.Event{
			Action:  overrideAction(owner, audit.ConnectionOverrideUpdate, audit.SourceOverrideUpdate),
			Actor:   audit.ActorFrom(u),
			Target:  guardrailTarget(r, owner),
			Subject: audit.SubjectOf(row.SubjectKind, row.SubjectID, row.Subject),
		}, projectOverride(before), projectOverride(overrideFromStore(row).Limits))
	})
	if errors.Is(err, store.ErrNotFound) {
		return Override{}, nil, ErrNotFound
	}
	if err != nil {
		return Override{}, nil, err
	}
	if fieldErrs != nil {
		return Override{}, fieldErrs, nil
	}
	return overrideFromStore(row), nil, nil
}

func (svc *service) DeleteOverride(ctx context.Context, u model.Principal, r Resource, subject Subject, etag string) error {
	owner, err := svc.resolve(ctx, u, r, true, &attempt{audit.ConnectionOverrideDelete, audit.SourceOverrideDelete})
	if err != nil {
		return err
	}
	id, err := svc.subjectID(ctx, subject)
	if err != nil {
		return err
	}
	err = audit.InTx(ctx, svc.store, func(tx store.Store) error {
		if err := tx.LockGuardrailOverride(ctx, owner, id); err != nil {
			return err
		}
		current, err := tx.GetGuardrailOverride(ctx, owner, id)
		if err != nil {
			return err
		}
		if err := conditional.Check(etag, current.Etag); err != nil {
			return err
		}
		if err := managed.Check(ctx, current.ManagedBy); err != nil {
			return err
		}
		if err := tx.DeleteGuardrailOverride(ctx, owner, id); err != nil {
			return err
		}
		return svc.audit.Change(ctx, tx, audit.Event{
			Action:  overrideAction(owner, audit.ConnectionOverrideDelete, audit.SourceOverrideDelete),
			Actor:   audit.ActorFrom(u),
			Target:  guardrailTarget(r, owner),
			Subject: audit.SubjectOf(current.SubjectKind, current.SubjectID, current.Subject),
		}, projectOverride(overrideFromStore(current).Limits), nil)
	})
	if errors.Is(err, store.ErrNotFound) {
		return ErrNotFound
	}
	return err
}

func applyOverrideMask(current, in OverrideLimits, mask []string) (OverrideLimits, FieldErrors) {
	if len(mask) == 0 {
		mask = OverrideFields
	}
	out := current
	for _, f := range mask {
		switch f {
		case FieldMaxConcurrentPerUser:
			out.MaxConcurrentPerUser = in.MaxConcurrentPerUser
		case FieldRatePerUser:
			out.RatePerUser = in.RatePerUser
		case FieldTimeout:
			out.Timeout = in.Timeout
		case FieldMaxTimeRange:
			out.MaxTimeRange = in.MaxTimeRange
		case FieldBypassShared:
			out.BypassShared = in.BypassShared
		case FieldMCPLogsMaxRows:
			out.MCPLogsMaxRows = in.MCPLogsMaxRows
		case FieldMCPLogsMaxBytes:
			out.MCPLogsMaxBytes = in.MCPLogsMaxBytes
		case FieldMaxStreamsPerUser:
			out.MaxStreamsPerUser = in.MaxStreamsPerUser
		case FieldMaxStreamBytesPerMin:
			out.MaxStreamBytesPerMin = in.MaxStreamBytesPerMin
		case FieldMaxStreamTargets:
			out.MaxStreamTargets = in.MaxStreamTargets
		case managed.Field:
		default:
			return OverrideLimits{}, FieldErrors{"update_mask": fmt.Sprintf("Unknown field %q; expected one of %v.", f, OverrideFields)}
		}
	}
	return out, nil
}

func validateOverride(o OverrideLimits, mask []string, cfg MCPLogConfig) FieldErrors {
	l := Limits{Timeout: MinTimeout, MCPLogsMaxRows: o.MCPLogsMaxRows, MCPLogsMaxBytes: o.MCPLogsMaxBytes}
	if o.MaxConcurrentPerUser != nil && *o.MaxConcurrentPerUser != 0 {
		l.MaxConcurrentPerUser = o.MaxConcurrentPerUser
	}
	if o.RatePerUser != nil && o.RatePerUser.Requests != 0 {
		l.RatePerUser = o.RatePerUser
	}
	if o.Timeout != nil {
		l.Timeout = *o.Timeout
	}
	if o.MaxTimeRange != nil && *o.MaxTimeRange != 0 {
		l.MaxTimeRange = o.MaxTimeRange
	}
	l.MaxStreamsPerUser = nonZero(o.MaxStreamsPerUser)
	l.MaxStreamBytesPerMin = nonZero(o.MaxStreamBytesPerMin)
	l.MaxStreamTargets = nonZero(o.MaxStreamTargets)
	errs := validate(l, mask, cfg)
	if o.Timeout != nil && *o.Timeout == 0 {
		if errs == nil {
			errs = FieldErrors{}
		}
		errs[FieldTimeout] = fmt.Sprintf("Ensure this value is between %s and %s.", MinTimeout, MaxTimeout)
	}
	return errs
}

func nonZero(v *int) *int {
	if v == nil || *v == 0 {
		return nil
	}
	return v
}

func overrideToStore(owner store.GuardrailsOwner, subjectID int64, o OverrideLimits) store.GuardrailOverride {
	out := store.GuardrailOverride{
		SubjectID:            subjectID,
		MaxConcurrentPerUser: o.MaxConcurrentPerUser,
		BypassShared:         o.BypassShared,
		MCPLogsMaxRows:       o.MCPLogsMaxRows,
		MCPLogsMaxBytes:      o.MCPLogsMaxBytes,
		MaxStreamsPerUser:    o.MaxStreamsPerUser,
		MaxStreamBytesPerMin: o.MaxStreamBytesPerMin,
		MaxStreamTargets:     o.MaxStreamTargets,
		ManagedBy:            managed.Initial(o.ManagedBy),
	}
	if owner.ConnectionID != 0 {
		out.ConnectionID = &owner.ConnectionID
	} else {
		out.SourceID = &owner.SourceID
	}
	if o.RatePerUser != nil {
		n, p := o.RatePerUser.Requests, toMS(o.RatePerUser.Period)
		if n == 0 {
			p = 0
		}
		out.RatePerUserRequests, out.RatePerUserPeriodMS = &n, &p
	}
	if o.Timeout != nil {
		v := toMS(*o.Timeout)
		out.TimeoutMS = &v
	}
	if o.MaxTimeRange != nil {
		v := toMS(*o.MaxTimeRange)
		out.MaxTimeRangeMS = &v
	}
	return out
}

func overrideFromStore(row store.GuardrailOverrideRow) Override {
	o := Override{
		Resource:    Resource{Kind: ResourceKind(row.Level), Name: row.Slug},
		Name:        row.Name,
		Subject:     row.Subject,
		SubjectKind: row.SubjectKind,
		CreateTime:  row.CreatedAt,
		UpdateTime:  row.UpdatedAt,
		Limits: OverrideLimits{
			MaxConcurrentPerUser: row.MaxConcurrentPerUser,
			BypassShared:         row.BypassShared,
			MCPLogsMaxRows:       row.MCPLogsMaxRows,
			MCPLogsMaxBytes:      row.MCPLogsMaxBytes,
			MaxStreamsPerUser:    row.MaxStreamsPerUser,
			MaxStreamBytesPerMin: row.MaxStreamBytesPerMin,
			MaxStreamTargets:     row.MaxStreamTargets,
			ManagedBy:            label(row.ManagedBy),
			Etag:                 row.Etag,
		},
	}
	if row.RatePerUserRequests != nil && row.RatePerUserPeriodMS != nil {
		o.Limits.RatePerUser = &Rate{Requests: *row.RatePerUserRequests, Period: ms(*row.RatePerUserPeriodMS)}
	}
	if row.TimeoutMS != nil {
		d := ms(*row.TimeoutMS)
		o.Limits.Timeout = &d
	}
	if row.MaxTimeRangeMS != nil {
		d := ms(*row.MaxTimeRangeMS)
		o.Limits.MaxTimeRange = &d
	}
	return o
}
