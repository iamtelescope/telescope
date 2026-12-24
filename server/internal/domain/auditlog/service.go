package auditlog

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/listing"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
)

var (
	ErrForbidden = errors.New("auditlog: forbidden")
	ErrNotFound  = errors.New("auditlog: not found")
)

const (
	DefaultPageSize = 50
	MaxPageSize     = 200
)

type Query struct {
	Filter      string
	From        time.Time
	To          time.Time
	PageSize    int
	PageToken   string
	Settled     bool
	OldestFirst bool
	// Counted pages by Offset and reports Total instead of handing out a
	// cursor: for a reader with a pager over a window fixed when it ran.
	Counted bool
	Offset  int
	OrderBy string
}

type Object struct {
	Kind string
	Name string
}

type Page struct {
	Events        []store.AuditEvent
	NextPageToken string
	Total         int
	Links         []Links
}

type Service interface {
	List(ctx context.Context, caller model.Principal, q Query) (Page, error)
	History(ctx context.Context, caller model.Principal, obj Object, q Query) (Page, error)
	Mine(ctx context.Context, caller model.Principal, q Query) (Page, error)
	FilterSchema(ctx context.Context, caller model.Principal) ([]audit.FilterField, error)
}

func NewService(s store.Store) Service {
	return &service{store: s, now: time.Now}
}

type service struct {
	store store.Store
	now   func() time.Time
}

func (svc *service) readsWholeLog(ctx context.Context, caller model.Principal) (bool, error) {
	perms, err := rbac.GlobalPermissionsFor(ctx, svc.store, caller)
	if err != nil {
		return false, err
	}
	return slices.Contains(perms, rbac.PermViewAuditLog), nil
}

func (svc *service) FilterSchema(ctx context.Context, caller model.Principal) ([]audit.FilterField, error) {
	whole, err := svc.readsWholeLog(ctx, caller)
	if err != nil {
		return nil, err
	}
	fields := audit.FilterSchema()
	if whole {
		return fields, nil
	}
	return slices.DeleteFunc(fields, func(f audit.FilterField) bool {
		return slices.Contains(audit.ClientFields, f.Name)
	}), nil
}

func (svc *service) List(ctx context.Context, caller model.Principal, q Query) (Page, error) {
	ok, err := svc.readsWholeLog(ctx, caller)
	if err != nil {
		return Page{}, err
	}
	if !ok {
		return Page{}, ErrForbidden
	}
	return svc.page(ctx, caller, store.AuditListParams{}, q, true)
}

func (svc *service) Mine(ctx context.Context, caller model.Principal, q Query) (Page, error) {
	if caller.ID == 0 {
		return Page{}, ErrForbidden
	}
	if err := rbac.RequireGlobalPermission(ctx, svc.store, caller, rbac.PermViewOwnHistory); err != nil {
		if errors.Is(err, rbac.ErrForbidden) {
			return Page{}, ErrForbidden
		}
		return Page{}, err
	}
	kind := audit.TargetUser
	if caller.Kind == store.UserKindServiceAccount {
		kind = audit.TargetServiceAccount
	}
	return svc.page(ctx, caller, store.AuditListParams{TargetOrSubject: &store.AuditTarget{Kind: kind, ID: caller.ID}}, q, true)
}

func (svc *service) History(ctx context.Context, caller model.Principal, obj Object, q Query) (Page, error) {
	whole, err := svc.readsWholeLog(ctx, caller)
	if err != nil {
		return Page{}, err
	}
	target, perms, err := svc.resolve(ctx, caller, obj)
	if err != nil {
		return Page{}, err
	}
	if !whole {
		if err := svc.authorize(ctx, caller, obj.Kind, perms); err != nil {
			return Page{}, err
		}
	}
	p := store.AuditListParams{Target: &target}
	switch obj.Kind {
	case audit.TargetUser, audit.TargetGroup, audit.TargetServiceAccount:
		p = store.AuditListParams{TargetOrSubject: &target}
	}
	return svc.page(ctx, caller, p, q, whole)
}

func (svc *service) resolve(ctx context.Context, caller model.Principal, obj Object) (store.AuditTarget, []string, error) {
	notFound := func(err error) error {
		if errors.Is(err, store.ErrNotFound) {
			return ErrNotFound
		}
		return err
	}
	switch obj.Kind {
	case audit.TargetConnection:
		row, err := svc.store.GetConnectionBySlug(ctx, obj.Name)
		if err != nil {
			return store.AuditTarget{}, nil, notFound(err)
		}
		perms, err := rbac.ConnectionPermissionsFor(ctx, svc.store, caller, row.ID)
		return store.AuditTarget{Kind: obj.Kind, ID: row.ID}, perms, err
	case audit.TargetSource:
		row, err := svc.store.GetSourceBySlug(ctx, obj.Name)
		if err != nil {
			return store.AuditTarget{}, nil, notFound(err)
		}
		perms, err := rbac.SourcePermissionsFor(ctx, svc.store, caller, row.ID)
		return store.AuditTarget{Kind: obj.Kind, ID: row.ID}, perms, err
	case audit.TargetServiceAccount:
		row, err := svc.store.GetServiceAccountByUsername(ctx, obj.Name)
		if err != nil {
			return store.AuditTarget{}, nil, notFound(err)
		}
		perms, err := rbac.ServiceAccountPermissionsFor(ctx, svc.store, caller, row.ID)
		return store.AuditTarget{Kind: obj.Kind, ID: row.ID}, perms, err
	case audit.TargetGroup:
		row, err := svc.store.GetGroupBySlug(ctx, obj.Name)
		if err != nil {
			return store.AuditTarget{}, nil, notFound(err)
		}
		return store.AuditTarget{Kind: obj.Kind, ID: row.ID}, nil, nil
	case audit.TargetUser:
		row, err := svc.store.GetUserByUsername(ctx, obj.Name)
		if err != nil {
			return store.AuditTarget{}, nil, notFound(err)
		}
		return store.AuditTarget{Kind: obj.Kind, ID: row.ID}, nil, nil
	default:
		return store.AuditTarget{}, nil, listing.Invalid("kind", "must be connection, source, service_account, group or user")
	}
}

func (svc *service) authorize(ctx context.Context, caller model.Principal, kind string, perms []string) error {
	switch kind {
	case audit.TargetGroup, audit.TargetUser:
		need := rbac.PermGlobalReadUser
		if kind == audit.TargetGroup {
			need = rbac.PermGlobalReadGroup
		}
		global, err := rbac.GlobalPermissionsFor(ctx, svc.store, caller)
		if err != nil {
			return err
		}
		if !slices.Contains(global, need) {
			return ErrForbidden
		}
		return nil
	}
	if slices.Contains(perms, rbac.PermViewHistory) {
		return nil
	}
	if !slices.Contains(perms, rbac.PermSourceRead) {
		return ErrNotFound
	}
	return ErrForbidden
}

type cursor struct {
	Time time.Time `json:"t"`
	ID   int64     `json:"i"`
}

func encodeCursor(e store.AuditEvent) string {
	raw, _ := json.Marshal(cursor{Time: e.Time, ID: e.ID})
	return base64.RawURLEncoding.EncodeToString(raw)
}

func decodeCursor(token string) (*store.AuditCursor, error) {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return nil, listing.Invalid("page_token", "not a token this server issued")
	}
	var c cursor
	if err := json.Unmarshal(raw, &c); err != nil || c.Time.IsZero() {
		return nil, listing.Invalid("page_token", "not a token this server issued")
	}
	return &store.AuditCursor{Time: c.Time, ID: c.ID}, nil
}

func (svc *service) page(ctx context.Context, caller model.Principal, p store.AuditListParams, q Query, showClient bool) (Page, error) {
	if q.From.IsZero() {
		return Page{}, listing.Invalid("start_time", "is required")
	}
	if q.To.IsZero() {
		return Page{}, listing.Invalid("end_time", "is required")
	}
	if !q.To.After(q.From) {
		return Page{}, listing.Invalid("end_time", "must be after start_time")
	}
	if q.Settled {
		if settled := svc.now().Add(-audit.SettledLag); q.To.After(settled) {
			q.To = settled
		}
	}
	size := q.PageSize
	switch {
	case size < 0:
		return Page{}, listing.Invalid("page_size", "must not be negative")
	case size == 0:
		size = DefaultPageSize
	case size > MaxPageSize:
		size = MaxPageSize
	}
	var hidden []string
	if !showClient {
		hidden = audit.ClientFields
	}
	where, err := audit.Filter.Where(q.Filter, hidden...)
	if err != nil {
		return Page{}, err
	}
	p.Where, p.From, p.To, p.Desc = where, q.From, q.To, !q.OldestFirst
	if !q.To.After(q.From) {
		return Page{}, nil
	}
	if q.Counted {
		order, ordered, err := audit.Filter.OrderBy(q.OrderBy, hidden...)
		if err != nil {
			return Page{}, err
		}
		if ordered {
			p.OrderColumn, p.OrderDesc = order.Column, order.Desc
		}
		return svc.counted(ctx, caller, p, q, size, showClient)
	}
	if q.PageToken != "" {
		if p.Cursor, err = decodeCursor(q.PageToken); err != nil {
			return Page{}, err
		}
	}
	p.Limit = size + 1
	rows, err := svc.store.ListAuditEventsPage(ctx, p)
	if err != nil {
		return Page{}, err
	}
	out := Page{Events: rows}
	if len(rows) > size {
		out.Events = rows[:size]
		out.NextPageToken = encodeCursor(rows[size-1])
	}
	hideClient(out.Events, showClient)
	return out, nil
}

func hideClient(events []store.AuditEvent, show bool) {
	if show {
		return
	}
	for i := range events {
		events[i].IP, events[i].UserAgent = nil, nil
	}
}

func (svc *service) counted(ctx context.Context, caller model.Principal, p store.AuditListParams, q Query, size int, showClient bool) (Page, error) {
	if q.Offset < 0 {
		return Page{}, listing.Invalid("offset", "must not be negative")
	}
	total, err := svc.store.CountAuditEvents(ctx, p)
	if err != nil {
		return Page{}, err
	}
	p.Offset, p.Limit = q.Offset, size
	rows, err := svc.store.ListAuditEventsPage(ctx, p)
	if err != nil {
		return Page{}, err
	}
	hideClient(rows, showClient)
	links, err := svc.links(ctx, caller, rows)
	if err != nil {
		return Page{}, err
	}
	return Page{Events: rows, Total: total, Links: links}, nil
}
