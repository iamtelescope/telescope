package apitokens

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/listing"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
)

type FieldErrors = map[string]string

var (
	ErrNotFound  = errors.New("apitokens: token not found")
	ErrSlugTaken = errors.New("apitokens: the owner already has a token with this slug")
	ErrForbidden = errors.New("apitokens: not permitted to manage these tokens")
)

const nameMaxLen = 255

type Service interface {
	ListForUser(ctx context.Context, caller model.Principal, q ListQuery) (listing.Result[Token], error)
	Create(ctx context.Context, caller model.Principal, in CreateInput) (Token, FieldErrors, error)
	DeleteForUser(ctx context.Context, caller model.Principal, slugs []string) error
	DeleteOneForUser(ctx context.Context, caller model.Principal, slug, uid string) error
	RevokeCurrent(ctx context.Context, caller model.Principal) error

	ListFor(ctx context.Context, owner model.Principal, q ListQuery) (listing.Result[Token], error)
	CreateFor(ctx context.Context, actor, owner model.Principal, in CreateInput) (Token, FieldErrors, error)
	DeleteFor(ctx context.Context, actor, owner model.Principal, slugs []string) error
	DeleteOneFor(ctx context.Context, actor, owner model.Principal, slug, uid string) error
}

type Store interface {
	rbac.SourceRBACStore
	rbac.ConnectionRBACStore
	rbac.ServiceAccountRBACStore
	ListAPITokensPage(ctx context.Context, in store.APITokenListParams) ([]store.APIToken, int, error)
	ListAPITokenScopes(ctx context.Context, tokenIDs []int64) (map[int64][]store.APITokenScope, error)
	CreateAPIToken(ctx context.Context, in store.CreateAPITokenParams) (store.APIToken, error)
	APITokenSlugExists(ctx context.Context, userID int64, slug string) (bool, error)
	DeleteAPITokensByUserAndSlugs(ctx context.Context, userID int64, slugs []string) (int, error)
	GetSourceBySlug(ctx context.Context, slug string) (store.Source, error)
	GetConnectionBySlug(ctx context.Context, slug string) (store.Connection, error)
	GetServiceAccountByUsername(ctx context.Context, username string) (store.ServiceAccount, error)
	WithTx(ctx context.Context, fn func(tx store.Store) error) error
}

type ScopeResolver interface {
	Resolve(ctx context.Context, owner model.Principal, in []ScopeInput) ([]store.APITokenScope, string, error)
}

func NewScopeResolver(s Store) ScopeResolver {
	return &service{store: s, now: time.Now}
}

func (svc *service) Resolve(ctx context.Context, owner model.Principal, in []ScopeInput) ([]store.APITokenScope, string, error) {
	owner = model.Principal{ID: owner.ID, Username: owner.Username, Kind: owner.Kind}
	return svc.resolveScopes(ctx, owner, in)
}

func NewService(s Store, rec *audit.Recorder) Service {
	return &service{store: s, audit: rec, gen: defaultGenerator, now: time.Now}
}

type service struct {
	store Store
	audit *audit.Recorder
	gen   func() (string, error)
	now   func() time.Time
}

const tokenByteLen = 20

func defaultGenerator() (string, error) {
	b := make([]byte, tokenByteLen)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return common.APITokenPrefix + hex.EncodeToString(b), nil
}

type ListQuery struct {
	Search  string
	Filter  string
	OrderBy string
	Sort    listing.Sort
	Page    listing.Page
}

var listSortKeys = []store.APITokenSort{store.APITokenSortName, store.APITokenSortSlug, store.APITokenSortCreated}

func (svc *service) requireOwn(ctx context.Context, caller model.Principal, action audit.Action) error {
	err := rbac.RequireGlobalPermission(ctx, svc.store, caller, rbac.PermManageOwnTokens)
	if err == nil {
		return nil
	}
	if !errors.Is(err, rbac.ErrForbidden) {
		return err
	}
	if action != "" {
		_, _, target := tokenAudit(caller)
		svc.audit.Refuse(ctx, svc.store, err, caller, action, target)
	}
	return ErrForbidden
}

func (svc *service) ListForUser(ctx context.Context, caller model.Principal, q ListQuery) (listing.Result[Token], error) {
	if err := svc.requireOwn(ctx, caller, ""); err != nil {
		return listing.Result[Token]{}, err
	}
	return svc.ListFor(ctx, caller, q)
}

func (svc *service) ListFor(ctx context.Context, owner model.Principal, q ListQuery) (listing.Result[Token], error) {
	page, err := q.Page.Normalize()
	if err != nil {
		return listing.Result[Token]{}, err
	}
	search, err := listing.NormalizeSearch(q.Search)
	if err != nil {
		return listing.Result[Token]{}, err
	}
	sortKey, err := listing.SortKey(q.Sort, listSortKeys, store.APITokenSortCreated)
	if err != nil {
		return listing.Result[Token]{}, err
	}
	fq, err := Filter.Compile(q.Filter, q.OrderBy)
	if err != nil {
		return listing.Result[Token]{}, err
	}
	rows, total, err := svc.store.ListAPITokensPage(ctx, store.APITokenListParams{
		UserID:      owner.ID,
		Search:      search,
		Where:       fq.Where,
		Sort:        sortKey,
		OrderColumn: fq.OrderColumn,
		Desc:        fq.DescOr(q.Sort.Desc),
		Window:      store.Window{Limit: page.Limit, Offset: page.Offset},
	})
	if err != nil {
		return listing.Result[Token]{}, err
	}
	ids := make([]int64, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	scopes, err := svc.store.ListAPITokenScopes(ctx, ids)
	if err != nil {
		return listing.Result[Token]{}, err
	}
	out := make([]Token, 0, len(rows))
	for _, r := range rows {
		out = append(out, tokenFromStore(r, scopes[r.ID]))
	}
	return listing.Result[Token]{Items: out, Total: total}, nil
}

func (svc *service) Create(ctx context.Context, caller model.Principal, in CreateInput) (Token, FieldErrors, error) {
	create, _, _ := tokenAudit(caller)
	if err := svc.requireOwn(ctx, caller, create); err != nil {
		return Token{}, nil, err
	}
	return svc.CreateFor(ctx, caller, caller, in)
}

func (svc *service) CreateFor(ctx context.Context, actor, owner model.Principal, in CreateInput) (Token, FieldErrors, error) {
	owner = model.Principal{ID: owner.ID, Username: owner.Username, Kind: owner.Kind}
	name := strings.TrimSpace(in.Name)
	errs := FieldErrors{}
	switch {
	case name == "":
		errs["name"] = "name is required"
	case len(name) > nameMaxLen:
		errs["name"] = fmt.Sprintf("name must be at most %d characters", nameMaxLen)
	}
	slug := strings.TrimSpace(in.Slug)
	if slug != "" {
		if err := common.ValidateSlug(slug); err != nil {
			errs["slug"] = err.Error()
		}
	}
	mode := in.Mode
	if mode == "" {
		mode = ModeFull
	}
	if mode != ModeFull && mode != ModeScoped {
		errs["mode"] = fmt.Sprintf("mode must be %q or %q", ModeFull, ModeScoped)
	}
	if in.ExpiresAt != nil && !in.ExpiresAt.After(svc.now()) {
		errs["expires_at"] = "expiry must be in the future"
	}
	var scopes []store.APITokenScope
	if mode == ModeFull && len(in.Scopes) > 0 {
		errs["scopes"] = "a full-access token takes no scopes"
	}
	if mode == ModeScoped {
		resolved, msg, err := svc.resolveScopes(ctx, owner, in.Scopes)
		if err != nil {
			return Token{}, nil, err
		}
		if msg != "" {
			errs["scopes"] = msg
		}
		scopes = resolved
	}
	if len(errs) > 0 {
		return Token{}, errs, nil
	}

	if slug == "" {
		generated, err := common.GenerateSlug(ctx, name, "tok", func(ctx context.Context, candidate string) (bool, error) {
			return svc.store.APITokenSlugExists(ctx, owner.ID, candidate)
		})
		if err != nil {
			return Token{}, nil, err
		}
		slug = generated
	}

	secret, err := svc.gen()
	if err != nil {
		return Token{}, nil, err
	}
	var out Token
	err = audit.InTx(ctx, svc.store, func(tx store.Store) error {
		var err error
		out, err = insert(ctx, svc.audit, tx, audit.ActorFrom(actor), "", owner, store.CreateAPITokenParams{
			Slug: slug, Name: name, Mode: mode, ExpiresAt: in.ExpiresAt, Scopes: scopes,
		}, secret)
		return err
	})
	if errors.Is(err, store.ErrAPITokenSlugTaken) {
		return Token{}, nil, ErrSlugTaken
	}
	if err != nil {
		return Token{}, nil, err
	}
	return out, nil, nil
}

func CreateFullBySystem(ctx context.Context, rec *audit.Recorder, tx store.Store, owner model.Principal, name, reason string) (Token, error) {
	owner = model.Principal{ID: owner.ID, Username: owner.Username, Kind: owner.Kind}
	slug, err := common.GenerateSlug(ctx, name, "tok", func(ctx context.Context, candidate string) (bool, error) {
		return tx.APITokenSlugExists(ctx, owner.ID, candidate)
	})
	if err != nil {
		return Token{}, err
	}
	secret, err := defaultGenerator()
	if err != nil {
		return Token{}, err
	}
	return insert(ctx, rec, tx, audit.SystemActor(), reason, owner, store.CreateAPITokenParams{
		Slug: slug, Name: name, Mode: ModeFull,
	}, secret)
}

func insert(ctx context.Context, rec *audit.Recorder, tx store.Store, actor audit.Actor, reason string, owner model.Principal, in store.CreateAPITokenParams, secret string) (Token, error) {
	in.UserID = owner.ID
	in.TokenHash = common.HashSecret(secret)
	in.Prefix = common.APITokenDisplayPrefix(secret)
	row, err := tx.CreateAPIToken(ctx, in)
	if err != nil {
		return Token{}, err
	}
	stored, err := tx.ListAPITokenScopes(ctx, []int64{row.ID})
	if err != nil {
		return Token{}, err
	}
	scoped := stored[row.ID]
	action, _, target := tokenAudit(owner)
	if err := rec.Change(ctx, tx, audit.Event{
		Action: action, Reason: reason, Actor: actor, Target: target, Details: tokenDetails(row),
	}, nil, projectToken(row, scoped)); err != nil {
		return Token{}, err
	}
	out := tokenFromStore(row, scoped)
	out.Secret = secret
	return out, nil
}

func (svc *service) resolveScopes(ctx context.Context, owner model.Principal, in []ScopeInput) ([]store.APITokenScope, string, error) {
	globalPerms, err := rbac.GlobalPermissionsFor(ctx, svc.store, owner)
	if err != nil {
		return nil, "", err
	}
	out := make([]store.APITokenScope, 0, len(in))
	for _, sc := range in {
		if !slices.Contains(rbac.TokenScopeKinds, sc.Kind) {
			return nil, fmt.Sprintf("unknown scope kind %q", sc.Kind), nil
		}
		if len(sc.Permissions) == 0 {
			return nil, "every scope needs at least one permission", nil
		}
		for _, p := range sc.Permissions {
			if !rbac.IsTokenScopePermission(sc.Kind, p) {
				return nil, fmt.Sprintf("%q is not a %s permission a token can carry", p, sc.Kind), nil
			}
		}
		row := store.APITokenScope{Kind: sc.Kind, Permissions: slices.Compact(slices.Sorted(slices.Values(sc.Permissions)))}
		held := globalPerms
		switch sc.Kind {
		case rbac.RoleKindGlobal:
			if sc.Object != "" {
				return nil, "a global scope names no object", nil
			}
		case rbac.RoleKindSource:
			if sc.Object != "" {
				src, err := svc.store.GetSourceBySlug(ctx, sc.Object)
				if errors.Is(err, store.ErrNotFound) {
					return nil, fmt.Sprintf("source %q not found", sc.Object), nil
				}
				if err != nil {
					return nil, "", err
				}
				if held, err = rbac.SourcePermissionsFor(ctx, svc.store, owner, src.ID); err != nil {
					return nil, "", err
				}
				if !slices.Contains(held, rbac.PermSourceRead) {
					return nil, fmt.Sprintf("source %q not found", sc.Object), nil
				}
				row.SourceID = &src.ID
			}
		case rbac.RoleKindConnection:
			if sc.Object != "" {
				conn, err := svc.store.GetConnectionBySlug(ctx, sc.Object)
				if errors.Is(err, store.ErrNotFound) {
					return nil, fmt.Sprintf("connection %q not found", sc.Object), nil
				}
				if err != nil {
					return nil, "", err
				}
				if held, err = rbac.ConnectionPermissionsFor(ctx, svc.store, owner, conn.ID); err != nil {
					return nil, "", err
				}
				if !slices.Contains(held, rbac.PermConnectionRead) {
					return nil, fmt.Sprintf("connection %q not found", sc.Object), nil
				}
				row.ConnectionID = &conn.ID
			}
		case rbac.RoleKindServiceAccount:
			if sc.Object != "" {
				sa, err := svc.store.GetServiceAccountByUsername(ctx, sc.Object)
				if errors.Is(err, store.ErrNotFound) {
					return nil, fmt.Sprintf("service account %q not found", sc.Object), nil
				}
				if err != nil {
					return nil, "", err
				}
				if held, err = rbac.ServiceAccountPermissionsFor(ctx, svc.store, owner, sa.ID); err != nil {
					return nil, "", err
				}
				if !slices.Contains(held, rbac.PermServiceAccountRead) {
					return nil, fmt.Sprintf("service account %q not found", sc.Object), nil
				}
				row.ServiceAccountID = &sa.ID
			}
		}
		if sc.Kind == rbac.RoleKindGlobal || sc.Object != "" {
			for _, p := range row.Permissions {
				if !slices.Contains(held, p) {
					return nil, scopeNotHeld(sc, p), nil
				}
			}
		}
		out = append(out, row)
	}
	return out, "", nil
}

func scopeNotHeld(sc ScopeInput, perm string) string {
	if sc.Kind == rbac.RoleKindGlobal {
		return fmt.Sprintf("the owner does not hold %q", perm)
	}
	return fmt.Sprintf("the owner does not hold %q on %s %q", perm, sc.Kind, sc.Object)
}

func (svc *service) DeleteForUser(ctx context.Context, caller model.Principal, slugs []string) error {
	_, revoke, _ := tokenAudit(caller)
	if err := svc.requireOwn(ctx, caller, revoke); err != nil {
		return err
	}
	return svc.DeleteFor(ctx, caller, caller, slugs)
}

func (svc *service) DeleteFor(ctx context.Context, actor, owner model.Principal, slugs []string) error {
	_, err := svc.delete(ctx, actor, owner, slugs, "")
	return err
}

func (svc *service) DeleteOneForUser(ctx context.Context, caller model.Principal, slug, uid string) error {
	_, revoke, _ := tokenAudit(caller)
	if err := svc.requireOwn(ctx, caller, revoke); err != nil {
		return err
	}
	return svc.DeleteOneFor(ctx, caller, caller, slug, uid)
}

func (svc *service) RevokeCurrent(ctx context.Context, caller model.Principal) error {
	if caller.TokenSlug == "" || caller.TokenID == 0 {
		return ErrNotFound
	}
	slugs := []string{caller.TokenSlug}
	return audit.InTx(ctx, svc.store, func(tx store.Store) error {
		locked, err := tx.GetAPITokensForUpdate(ctx, caller.ID, slugs)
		if err != nil {
			return err
		}
		if len(locked) != 1 || locked[0].ID != caller.TokenID {
			return ErrNotFound
		}
		if err := RecordRevoked(ctx, svc.audit, tx, audit.ActorFrom(caller), caller, locked, ""); err != nil {
			return err
		}
		n, err := tx.DeleteAPITokensByUserAndSlugs(ctx, caller.ID, slugs)
		if err != nil {
			return err
		}
		if n != 1 {
			return ErrNotFound
		}
		return nil
	})
}

func (svc *service) DeleteOneFor(ctx context.Context, actor, owner model.Principal, slug, uid string) error {
	n, err := svc.delete(ctx, actor, owner, []string{slug}, uid)
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (svc *service) delete(ctx context.Context, actor, owner model.Principal, slugs []string, uid string) (int, error) {
	var n int
	err := audit.InTx(ctx, svc.store, func(tx store.Store) error {
		doomed, err := tx.GetAPITokensForUpdate(ctx, owner.ID, slugs)
		if err != nil {
			return err
		}
		if uid != "" && (len(doomed) != 1 || !strings.EqualFold(doomed[0].UID, uid)) {
			return nil
		}
		if err := RecordRevoked(ctx, svc.audit, tx, audit.ActorFrom(actor), owner, doomed, ""); err != nil {
			return err
		}
		n, err = tx.DeleteAPITokensByUserAndSlugs(ctx, owner.ID, slugs)
		return err
	})
	return n, err
}
