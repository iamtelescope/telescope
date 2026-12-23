package savedviews

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/conditional"
	"github.com/iamtelescope/telescope/internal/domain/listing"
	"github.com/iamtelescope/telescope/internal/domain/managed"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/domain/patch"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
)

const (
	ScopePersonal = "personal"
	ScopeSource   = "source"
)

const (
	KindUser   = "user"
	KindShared = "shared"
	KindSource = "source"
)

// The view count limit says nothing about how large one of them may be, and
// the explorer state a view holds is orders of magnitude under this.
const maxDataBytes = 256 * 1024

const slugAttempts = 5

var (
	ErrNotFound                = errors.New("savedviews: not found")
	ErrInsufficientPermissions = errors.New("savedviews: insufficient permissions")

	ErrLimitReached = errors.New("savedviews: per-user limit reached")
	ErrSlugTaken    = errors.New("savedviews: the source already has a view with this slug")
)

type FieldErrors = map[string]string

type Service interface {
	List(ctx context.Context, u model.Principal, sourceSlug string, q ListQuery) (listing.Result[SavedView], error)
	Get(ctx context.Context, u model.Principal, sourceSlug, viewSlug string) (SavedView, error)
	Create(ctx context.Context, u model.Principal, sourceSlug string, in CreateInput) (SavedView, FieldErrors, error)
	Update(ctx context.Context, u model.Principal, sourceSlug, viewSlug string, in UpdateInput, m patch.Mask) (SavedView, FieldErrors, error)
	Delete(ctx context.Context, u model.Principal, sourceSlug, viewSlug, etag string) error
}

type Store interface {
	rbac.SourceRBACStore

	GetSourceBySlug(ctx context.Context, slug string) (store.Source, error)
	ListVisibleSavedViewsPage(ctx context.Context, in store.SavedViewListParams) ([]store.SavedView, int, error)
	GetVisibleSavedViewBySlug(ctx context.Context, sourceID, userID int64, slug string) (store.SavedView, error)
	GetSavedView(ctx context.Context, id int64) (store.SavedView, error)
	CreateSavedView(ctx context.Context, in store.CreateSavedViewParams) (store.SavedView, error)
	CreateSavedViewWithinLimit(ctx context.Context, in store.CreateSavedViewParams, maxPerUser int) (store.SavedView, error)
	UpdateSavedView(ctx context.Context, in store.UpdateSavedViewParams) error
	DeleteSavedView(ctx context.Context, id int64) error
	GetUserByID(ctx context.Context, id int64) (store.User, error)
	WithTx(ctx context.Context, fn func(tx store.Store) error) error
}

type Options struct {
	MaxPerUser int
	Audit      *audit.Recorder
}

func NewService(s Store, opts Options) Service {
	return &service{store: s, opts: opts}
}

type service struct {
	store Store
	opts  Options
}

type ListQuery struct {
	Search  string
	Filter  string
	OrderBy string
	Sort    listing.Sort
	Page    listing.Page
}

var listSortKeys = []string{"name"}

func (svc *service) List(ctx context.Context, u model.Principal, sourceSlug string, q ListQuery) (listing.Result[SavedView], error) {
	page, err := q.Page.Normalize()
	if err != nil {
		return listing.Result[SavedView]{}, err
	}
	search, err := listing.NormalizeSearch(q.Search)
	if err != nil {
		return listing.Result[SavedView]{}, err
	}
	if _, err := listing.SortKey(q.Sort, listSortKeys, "name"); err != nil {
		return listing.Result[SavedView]{}, err
	}
	src, err := svc.store.GetSourceBySlug(ctx, sourceSlug)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return listing.Result[SavedView]{}, ErrNotFound
		}
		return listing.Result[SavedView]{}, err
	}
	perms, err := rbac.SourcePermissionsFor(ctx, svc.store, u, src.ID)
	if err != nil {
		return listing.Result[SavedView]{}, err
	}
	if !slices.Contains(perms, rbac.PermSourceRead) {
		return listing.Result[SavedView]{}, ErrNotFound
	}
	fq, err := Filter.Compile(q.Filter, q.OrderBy)
	if err != nil {
		return listing.Result[SavedView]{}, err
	}
	rows, total, err := svc.store.ListVisibleSavedViewsPage(ctx, store.SavedViewListParams{
		SourceID:    src.ID,
		UserID:      u.ID,
		Search:      search,
		Where:       fq.Where,
		OrderColumn: fq.OrderColumn,
		Desc:        fq.Desc,
		Window:      store.Window{Limit: page.Limit, Offset: page.Offset},
	})
	if err != nil {
		return listing.Result[SavedView]{}, err
	}
	out := make([]SavedView, 0, len(rows))
	for _, r := range rows {
		// The query already applied this. Kept as the authority on visibility
		// so that a rule which only ever lived in SQL cannot quietly widen.
		if !svc.visibleTo(r, u) {
			continue
		}
		v, err := svc.viewFor(ctx, r, u, perms)
		if err != nil {
			return listing.Result[SavedView]{}, err
		}
		out = append(out, v)
	}
	return listing.Result[SavedView]{Items: out, Total: total}, nil
}

func (svc *service) Get(ctx context.Context, u model.Principal, sourceSlug, viewSlug string) (SavedView, error) {
	src, err := svc.store.GetSourceBySlug(ctx, sourceSlug)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return SavedView{}, ErrNotFound
		}
		return SavedView{}, err
	}
	perms, err := rbac.SourcePermissionsFor(ctx, svc.store, u, src.ID)
	if err != nil {
		return SavedView{}, err
	}
	if !slices.Contains(perms, rbac.PermSourceRead) {
		if a := audit.AttemptFrom(ctx); a != "" {
			svc.refuseOnSource(ctx, u, src, a, rbac.PermSourceRead, true)
		}
		return SavedView{}, ErrNotFound
	}
	row, err := svc.findVisibleViewBySlug(ctx, src.ID, viewSlug, u)
	if err != nil {
		return SavedView{}, err
	}
	return svc.viewFor(ctx, row, u, perms)
}

func (svc *service) Create(ctx context.Context, u model.Principal, sourceSlug string, in CreateInput) (SavedView, FieldErrors, error) {
	src, err := svc.store.GetSourceBySlug(ctx, sourceSlug)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return SavedView{}, nil, ErrNotFound
		}
		return SavedView{}, nil, err
	}
	perms, err := rbac.SourcePermissionsFor(ctx, svc.store, u, src.ID)
	if err != nil {
		return SavedView{}, nil, err
	}
	if !slices.Contains(perms, rbac.PermSourceRead) {
		svc.refuseOnSource(ctx, u, src, audit.SourceSavedViewCreate, rbac.PermSourceRead, true)
		return SavedView{}, nil, ErrNotFound
	}

	slug := strings.TrimSpace(in.Slug)
	data, fieldErrs := validateCreateInput(in)
	if slug != "" {
		if err := common.ValidateSlug(slug); err != nil {
			if fieldErrs == nil {
				fieldErrs = FieldErrors{}
			}
			fieldErrs["slug"] = err.Error()
		}
	}
	if err := managed.Clean(in.ManagedBy); err != nil {
		if fieldErrs == nil {
			fieldErrs = FieldErrors{}
		}
		fieldErrs[managed.Field] = err.Error()
	}
	if len(fieldErrs) > 0 {
		return SavedView{}, fieldErrs, nil
	}
	if fe := checkAgainstSource(src.Kind, src.Columns, in.Data, nil); fe != nil {
		return SavedView{}, fe, nil
	}

	if in.Scope == ScopeSource && !slices.Contains(perms, rbac.PermSourceManageSavedViews) {
		svc.refuseOnSource(ctx, u, src, audit.SourceSavedViewCreate, rbac.PermSourceManageSavedViews, false)
		return SavedView{}, nil, ErrInsufficientPermissions
	}
	if in.Data.RawQuery != "" && !slices.Contains(perms, rbac.PermSourceRawQuery) {
		svc.refuseOnSource(ctx, u, src, audit.SourceSavedViewCreate, rbac.PermSourceRawQuery, false)
		return SavedView{}, nil, ErrInsufficientPermissions
	}
	if in.Scope == ScopePersonal {
		if err := svc.requireOwnViews(ctx, u, audit.UserSavedViewCreate); err != nil {
			return SavedView{}, nil, err
		}
	}

	row := store.CreateSavedViewParams{
		Name:        in.Name,
		Description: in.Description,
		SourceID:    src.ID,
		UserID:      &u.ID,
		Scope:       in.Scope,
		Shared:      in.Shared,
		Data:        data,
		UpdatedByID: &u.ID,
		ManagedBy:   managed.Initial(in.ManagedBy),
	}
	// The allowance is what one user may store, across every source and both
	// scopes -- a guard on a public installation rather than a per-source
	// quota. Checking and inserting under one lock is what makes it hold when
	// the same person saves two views at once.
	var created store.SavedView
	attempts := slugAttempts
	if slug != "" {
		attempts = 1
	}
	for range attempts {
		row.Slug = slug
		if row.Slug == "" {
			row.Slug = viewSlug(in.Name)
		}
		err = audit.InTx(ctx, svc.store, func(tx store.Store) error {
			var err error
			if created, err = tx.CreateSavedViewWithinLimit(ctx, row, svc.opts.MaxPerUser); err != nil {
				return err
			}
			ev, err := svc.viewTarget(ctx, tx, created, src, audit.UserSavedViewCreate, audit.SourceSavedViewCreate)
			if err != nil {
				return err
			}
			return svc.opts.Audit.Change(ctx, tx, audit.Event{
				Action: ev.action, Actor: audit.ActorFrom(u), Target: ev.target, Details: viewDetails(created, src),
			}, nil, projectView(created))
		})
		if !errors.Is(err, store.ErrSavedViewSlugTaken) {
			break
		}
	}
	if err != nil {
		if errors.Is(err, store.ErrSavedViewLimitReached) {
			return SavedView{}, nil, ErrLimitReached
		}
		if errors.Is(err, store.ErrSavedViewSlugTaken) && slug != "" {
			return SavedView{}, nil, ErrSlugTaken
		}
		return SavedView{}, nil, err
	}
	v, err := svc.viewFor(ctx, created, u, perms)
	if err != nil {
		return SavedView{}, nil, err
	}
	return v, nil, nil
}

func (svc *service) Update(ctx context.Context, u model.Principal, sourceSlug, viewSlug string, in UpdateInput, m patch.Mask) (SavedView, FieldErrors, error) {
	src, err := svc.store.GetSourceBySlug(ctx, sourceSlug)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return SavedView{}, nil, ErrNotFound
		}
		return SavedView{}, nil, err
	}
	perms, err := rbac.SourcePermissionsFor(ctx, svc.store, u, src.ID)
	if err != nil {
		return SavedView{}, nil, err
	}
	if !slices.Contains(perms, rbac.PermSourceRead) {
		svc.refuseOnSource(ctx, u, src, audit.SourceSavedViewUpdate, rbac.PermSourceRead, true)
		return SavedView{}, nil, ErrNotFound
	}
	row, err := svc.findVisibleViewBySlug(ctx, src.ID, viewSlug, u)
	if err != nil {
		return SavedView{}, nil, err
	}

	if err := managed.Clean(in.ManagedBy); err != nil {
		return SavedView{}, FieldErrors{managed.Field: err.Error()}, nil
	}
	var fresh store.SavedView
	var fieldErrs FieldErrors
	var refusal func()
	etag := in.Etag
	sentLabel := in.ManagedBy
	err = audit.InTx(ctx, svc.store, func(tx store.Store) error {
		current, err := tx.GetSavedViewForUpdate(ctx, row.ID)
		if err != nil {
			return err
		}
		if err := conditional.Check(etag, current.Etag); err != nil {
			return err
		}
		stored, err := decodeData(current.Data)
		if err != nil {
			return err
		}
		in = applyPatch(UpdateInput{Scope: current.Scope, Name: current.Name, Description: current.Description, Shared: current.Shared, Data: stored}, in, m)
		if refusal, err = svc.mayUpdate(ctx, tx, u, src, perms, current, stored, in); err != nil {
			return err
		}
		label, err := managed.Next(ctx, current.ManagedBy, sentLabel)
		if err != nil {
			return err
		}
		in.ManagedBy = &label
		data, errs := validateCreateInput(in)
		if len(errs) > 0 {
			fieldErrs = errs
			return nil
		}
		if fe := checkAgainstSource(src.Kind, src.Columns, in.Data, &stored); fe != nil {
			fieldErrs = fe
			return nil
		}
		fresh = current
		return tx.KeepIf(ctx, func(tx store.Store) (bool, error) {
			changed, err := svc.writeUpdate(ctx, tx, u, src, row.ID, current, in, data)
			if err != nil || changed.Etag == current.Etag {
				return false, err
			}
			fresh = changed
			return true, nil
		})
	})
	if refusal != nil {
		refusal()
	}
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return SavedView{}, nil, ErrNotFound
		}
		return SavedView{}, nil, err
	}
	if len(fieldErrs) > 0 {
		return SavedView{}, fieldErrs, nil
	}
	v, err := svc.viewFor(ctx, fresh, u, perms)
	if err != nil {
		return SavedView{}, nil, err
	}
	return v, nil, nil
}

func (svc *service) writeUpdate(ctx context.Context, tx store.Store, u model.Principal, src store.Source, id int64, current store.SavedView, in UpdateInput, data []byte) (store.SavedView, error) {
	if err := tx.UpdateSavedView(ctx, store.UpdateSavedViewParams{
		ID:          id,
		Name:        in.Name,
		Description: in.Description,
		Scope:       in.Scope,
		Shared:      in.Shared,
		Data:        data,
		UpdatedByID: &u.ID,
		ManagedBy:   managed.Initial(in.ManagedBy),
	}); err != nil {
		return store.SavedView{}, err
	}
	fresh, err := tx.GetSavedViewForUpdate(ctx, id)
	if err != nil || fresh.Etag == current.Etag {
		return fresh, err
	}
	actor := audit.ActorFrom(u)
	before, after := any(projectView(current)), any(projectView(fresh))
	var ev viewEvent
	switch {
	case current.Scope == ScopePersonal && fresh.Scope == ScopeSource:
		ev, before = viewEvent{audit.SourceSavedViewShare, audit.TargetOf(audit.TargetSource, src.ID, src.Slug)}, nil
	case current.Scope == ScopeSource && fresh.Scope == ScopePersonal:
		ev = viewEvent{audit.SourceSavedViewUnshare, audit.TargetOf(audit.TargetSource, src.ID, src.Slug)}
	default:
		if ev, err = svc.viewTarget(ctx, tx, fresh, src, audit.UserSavedViewUpdate, audit.SourceSavedViewUpdate); err != nil {
			return store.SavedView{}, err
		}
	}
	return fresh, svc.opts.Audit.Change(ctx, tx, audit.Event{
		Action: ev.action, Actor: actor, Target: ev.target, Details: viewDetails(fresh, src),
	}, before, after)
}

func (svc *service) Delete(ctx context.Context, u model.Principal, sourceSlug, viewSlug, etag string) error {
	src, err := svc.store.GetSourceBySlug(ctx, sourceSlug)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return ErrNotFound
		}
		return err
	}
	perms, err := rbac.SourcePermissionsFor(ctx, svc.store, u, src.ID)
	if err != nil {
		return err
	}
	if !slices.Contains(perms, rbac.PermSourceRead) {
		svc.refuseOnSource(ctx, u, src, audit.SourceSavedViewDelete, rbac.PermSourceRead, true)
		return ErrNotFound
	}
	row, err := svc.findVisibleViewBySlug(ctx, src.ID, viewSlug, u)
	if err != nil {
		return err
	}

	var refusal func()
	err = audit.InTx(ctx, svc.store, func(tx store.Store) error {
		current, err := tx.GetSavedViewForUpdate(ctx, row.ID)
		if err != nil {
			return err
		}
		if err := conditional.Check(etag, current.Etag); err != nil {
			return err
		}
		if refusal, err = svc.mayDelete(ctx, tx, u, src, perms, current); err != nil {
			return err
		}
		if err := managed.Check(ctx, current.ManagedBy); err != nil {
			return err
		}
		ev, err := svc.viewTarget(ctx, tx, current, src, audit.UserSavedViewDelete, audit.SourceSavedViewDelete)
		if err != nil {
			return err
		}
		if err := tx.DeleteSavedView(ctx, row.ID); err != nil {
			return err
		}
		return svc.opts.Audit.Change(ctx, tx, audit.Event{
			Action: ev.action, Actor: audit.ActorFrom(u), Target: ev.target, Details: viewDetails(current, src),
		}, projectView(current), nil)
	})
	if refusal != nil {
		refusal()
	}
	if errors.Is(err, store.ErrNotFound) {
		return ErrNotFound
	}
	return err
}

func (svc *service) mayDelete(ctx context.Context, tx rbac.GlobalRBACStore, u model.Principal, src store.Source, perms []string, row store.SavedView) (func(), error) {
	if !svc.visibleTo(row, u) {
		return nil, ErrNotFound
	}
	if row.Scope == ScopeSource {
		if !slices.Contains(perms, rbac.PermSourceManageSavedViews) {
			return func() {
				svc.refuseOnSource(ctx, u, src, audit.SourceSavedViewDelete, rbac.PermSourceManageSavedViews, false)
			}, ErrInsufficientPermissions
		}
		return nil, nil
	}
	if row.UserID == nil || *row.UserID != u.ID {
		return func() {
			svc.refuseOnView(ctx, u, row, src, audit.UserSavedViewDelete, audit.SourceSavedViewDelete)
		}, ErrInsufficientPermissions
	}
	return svc.ownViews(ctx, tx, u, audit.UserSavedViewDelete)
}

func (svc *service) findVisibleViewBySlug(ctx context.Context, sourceID int64, viewSlug string, u model.Principal) (store.SavedView, error) {
	row, err := svc.store.GetVisibleSavedViewBySlug(ctx, sourceID, u.ID, viewSlug)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return store.SavedView{}, ErrNotFound
		}
		return store.SavedView{}, err
	}
	if !svc.visibleTo(row, u) {
		return store.SavedView{}, ErrNotFound
	}
	return row, nil
}

func (svc *service) visibleTo(v store.SavedView, u model.Principal) bool {
	if v.Scope == ScopeSource {
		return true
	}
	if v.Scope == ScopePersonal {
		if v.UserID != nil && *v.UserID == u.ID {
			return true
		}
		if v.Shared {
			return true
		}
	}
	return false
}

func (svc *service) viewFor(ctx context.Context, r store.SavedView, u model.Principal, sourcePerms []string) (SavedView, error) {
	owner, err := svc.hydrateUser(ctx, r.UserID)
	if err != nil {
		return SavedView{}, err
	}
	updatedBy, err := svc.hydrateUser(ctx, r.UpdatedByID)
	if err != nil {
		return SavedView{}, err
	}
	return savedViewFromStore(r, owner, updatedBy, u, sourcePerms)
}

func (svc *service) hydrateUser(ctx context.Context, id *int64) (*UserRef, error) {
	if id == nil {
		return nil, nil
	}
	usr, err := svc.store.GetUserByID(ctx, *id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return userRefFromStore(usr), nil
}

func (svc *service) mayUpdate(ctx context.Context, tx rbac.GlobalRBACStore, u model.Principal, src store.Source, perms []string, row store.SavedView, stored Data, in UpdateInput) (func(), error) {
	onSource := func(action audit.Action, perm string) (func(), error) {
		return func() { svc.refuseOnSource(ctx, u, src, action, perm, false) }, ErrInsufficientPermissions
	}
	onView := func(onSourceAction audit.Action) (func(), error) {
		return func() { svc.refuseOnView(ctx, u, row, src, audit.UserSavedViewUpdate, onSourceAction) }, ErrInsufficientPermissions
	}
	owner := row.UserID != nil && *row.UserID == u.ID
	switch {
	case row.Scope == ScopeSource && !slices.Contains(perms, rbac.PermSourceManageSavedViews):
		return onSource(audit.SourceSavedViewUpdate, rbac.PermSourceManageSavedViews)
	case row.Scope != ScopeSource && !owner:
		return onView(audit.SourceSavedViewUpdate)
	case in.Scope == ScopeSource && !slices.Contains(perms, rbac.PermSourceManageSavedViews):
		return onSource(audit.SourceSavedViewShare, rbac.PermSourceManageSavedViews)
	case in.Scope == ScopePersonal && !owner:
		return onView(audit.SourceSavedViewUnshare)
	}
	if row.Scope == ScopePersonal || in.Scope == ScopePersonal {
		if refusal, err := svc.ownViews(ctx, tx, u, audit.UserSavedViewUpdate); err != nil {
			return refusal, err
		}
	}
	if !slices.Contains(perms, rbac.PermSourceRawQuery) && in.Data.RawQuery != stored.RawQuery {
		return onSource(audit.SourceSavedViewUpdate, rbac.PermSourceRawQuery)
	}
	return nil, nil
}

func validateCreateInput(in CreateInput) (json.RawMessage, FieldErrors) {
	errs := FieldErrors{}
	if strings.TrimSpace(in.Name) == "" {
		errs["name"] = "This field may not be blank"
	} else if len(in.Name) > 255 {
		errs["name"] = "Ensure this field has no more than 255 characters."
	}
	if len(in.Description) > 4096 {
		errs["description"] = "Ensure this field has no more than 4096 characters."
	}
	if in.Scope != ScopePersonal && in.Scope != ScopeSource {
		errs["scope"] = fmt.Sprintf("\"%s\" is not a valid choice.", in.Scope)
	}
	validateData(in.Data, errs)
	if len(errs) > 0 {
		return nil, errs
	}
	data, err := encodeData(in.Data)
	if err != nil || len(data) > maxDataBytes {
		return nil, FieldErrors{"data": fmt.Sprintf("Ensure this field has no more than %d bytes.", maxDataBytes)}
	}
	return data, nil
}

func viewSlug(name string) string {
	base := common.SlugFromName(name)
	if base == "" {
		base = "view"
	}
	return common.SlugWithSuffix(base, randomSalt())
}

func randomSalt() string {
	var b [3]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
