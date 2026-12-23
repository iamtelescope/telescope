package apitokens_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/common"
	tokensdomain "github.com/iamtelescope/telescope/internal/domain/apitokens"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/listing"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
)

type fakeStore struct {
	listRows  []store.APIToken
	listErr   error
	createErr error
	deleteErr error
	created   store.APIToken

	listedUser   int64
	listParams   store.APITokenListParams
	createdUser  int64
	createdName  string
	createdToken string
	deletedUser  int64
	deletedSlugs []string

	globalBindings []store.GlobalRoleBinding
	createdParams  store.CreateAPITokenParams
	takenSlugs     map[string]bool
	slugLookups    []int64
	audited        []string
}

func (f *fakeStore) APITokenSlugExists(_ context.Context, userID int64, slug string) (bool, error) {
	f.slugLookups = append(f.slugLookups, userID)
	return f.takenSlugs[slug], nil
}

func (f *fakeStore) ListAPITokensPage(_ context.Context, in store.APITokenListParams) ([]store.APIToken, int, error) {
	f.listedUser = in.UserID
	f.listParams = in
	if f.listErr != nil {
		return nil, 0, f.listErr
	}
	return f.listRows, len(f.listRows), nil
}

func (f *fakeStore) CreateAPIToken(_ context.Context, in store.CreateAPITokenParams) (store.APIToken, error) {
	userID, name, token := in.UserID, in.Name, in.TokenHash
	f.createdParams = in
	f.createdUser = userID
	f.createdName = name
	f.createdToken = token
	if f.createErr != nil {
		return store.APIToken{}, f.createErr
	}
	f.created = store.APIToken{
		ID: 99, UserID: userID, Slug: in.Slug, Name: name, Token: token,
		CreatedAt: time.Date(2026, 5, 15, 12, 0, 0, 0, time.UTC),
	}
	return f.created, nil
}

func (f *fakeStore) ListAPITokenScopes(context.Context, []int64) (map[int64][]store.APITokenScope, error) {
	return map[int64][]store.APITokenScope{}, nil
}

func (f *fakeStore) GetSourceBySlug(context.Context, string) (store.Source, error) {
	return store.Source{}, store.ErrNotFound
}

func (f *fakeStore) GetConnectionBySlug(context.Context, string) (store.Connection, error) {
	return store.Connection{}, store.ErrNotFound
}

func (f *fakeStore) GetServiceAccountByUsername(context.Context, string) (store.ServiceAccount, error) {
	return store.ServiceAccount{}, store.ErrNotFound
}

func (f *fakeStore) ListServiceAccountRoleBindingsByAccount(context.Context, int64) ([]store.ServiceAccountRoleBinding, error) {
	return nil, nil
}

func (f *fakeStore) ListGlobalRoleBindingsForSubject(context.Context, int64, []int64) ([]store.GlobalRoleBinding, error) {
	return f.globalBindings, nil
}

func (f *fakeStore) ListRolesOfKind(context.Context, string) ([]store.Role, error) {
	return nil, nil
}

func (f *fakeStore) ListUserGroupIDs(context.Context, int64) ([]int64, error) {
	return nil, nil
}

func (f *fakeStore) ListSourceRoleBindingsBySource(context.Context, int64) ([]store.SourceRoleBinding, error) {
	return nil, nil
}

func (f *fakeStore) ListConnectionRoleBindingsByConnection(context.Context, int64) ([]store.ConnectionRoleBinding, error) {
	return nil, nil
}

func (f *fakeStore) DeleteAPITokensByUserAndSlugs(_ context.Context, userID int64, slugs []string) (int, error) {
	f.deletedUser = userID
	f.deletedSlugs = slugs
	return len(slugs), f.deleteErr
}

type fakeTx struct {
	store.Store
	f *fakeStore
}

func (f *fakeStore) WithTx(_ context.Context, fn func(tx store.Store) error) error {
	return fn(fakeTx{f: f})
}

func (t fakeTx) InsertAuditEvent(_ context.Context, e store.AuditEvent) (store.AuditEvent, error) {
	t.f.audited = append(t.f.audited, e.Action)
	return e, nil
}

func (t fakeTx) InsertAuditDeletion(context.Context, store.AuditTarget) error { return nil }

func (t fakeTx) AfterCommit(fn func()) { fn() }

func (t fakeTx) CreateAPIToken(ctx context.Context, in store.CreateAPITokenParams) (store.APIToken, error) {
	return t.f.CreateAPIToken(ctx, in)
}

func (t fakeTx) ListAPITokenScopes(ctx context.Context, ids []int64) (map[int64][]store.APITokenScope, error) {
	return t.f.ListAPITokenScopes(ctx, ids)
}

func (t fakeTx) GetAPITokensForUpdate(_ context.Context, userID int64, slugs []string) ([]store.APIToken, error) {
	out := make([]store.APIToken, len(slugs))
	for i, slug := range slugs {
		out[i] = store.APIToken{ID: int64(i + 1), UserID: userID, Slug: slug}
	}
	return out, nil
}

func (t fakeTx) DeleteAPITokensByUserAndSlugs(ctx context.Context, userID int64, slugs []string) (int, error) {
	return t.f.DeleteAPITokensByUserAndSlugs(ctx, userID, slugs)
}

func TestService_ListForUser_ScopesByUserID(t *testing.T) {
	fake := &fakeStore{
		listRows: []store.APIToken{
			{ID: 1, UserID: 7, Name: "ci", Token: "abc"},
		},
	}
	svc := tokensdomain.NewService(fake, audit.NewRecorder(audit.Privacy{}, false, nil))

	got, err := svc.ListForUser(context.Background(), model.Principal{ID: 7}, tokensdomain.ListQuery{})
	require.NoError(t, err)
	require.Len(t, got.Items, 1)
	assert.Equal(t, 1, got.Total)
	assert.Equal(t, "ci", got.Items[0].Name)
	assert.Equal(t, int64(7), fake.listedUser,
		"store call must scope by the supplied user id")
	assert.Equal(t, store.APITokenSortCreated, fake.listParams.Sort, "newest tokens are the default order")
}

func TestService_ListForUser_RejectsUnknownSortKey(t *testing.T) {
	svc := tokensdomain.NewService(&fakeStore{}, audit.NewRecorder(audit.Privacy{}, false, nil))
	_, err := svc.ListForUser(context.Background(), model.Principal{ID: 1},
		tokensdomain.ListQuery{Sort: listing.Sort{Key: "token"}})
	var inv *listing.InvalidError
	require.ErrorAs(t, err, &inv)
}

func TestService_ListForUser_EmptyReturnsEmptySlice(t *testing.T) {
	svc := tokensdomain.NewService(&fakeStore{}, audit.NewRecorder(audit.Privacy{}, false, nil))
	got, err := svc.ListForUser(context.Background(), model.Principal{ID: 1}, tokensdomain.ListQuery{})
	require.NoError(t, err)
	require.NotNil(t, got.Items, "empty list must be non-nil so JSON marshals as []")
	assert.Empty(t, got.Items)
}

func TestService_Create_RejectsEmptyName(t *testing.T) {
	svc := tokensdomain.NewService(&fakeStore{}, audit.NewRecorder(audit.Privacy{}, false, nil))
	_, fields, err := svc.Create(context.Background(), model.Principal{ID: 1}, tokensdomain.CreateInput{Name: " "})
	require.NoError(t, err)
	assert.Equal(t, "name is required", fields["name"])
}

func TestService_Create_GeneratesToken(t *testing.T) {
	fake := &fakeStore{}
	svc := tokensdomain.NewService(fake, audit.NewRecorder(audit.Privacy{}, false, nil))

	tok, fields, err := svc.Create(context.Background(), model.Principal{ID: 7}, tokensdomain.CreateInput{Name: "ci"})
	require.NoError(t, err)
	require.Empty(t, fields)
	assert.Equal(t, "ci", tok.Name)
	assert.Equal(t, int64(7), tok.UserID)

	assert.True(t, common.IsAPITokenFormat(tok.Secret), "unexpected token shape %q", tok.Secret)
	assert.Equal(t, common.APITokenDisplayPrefix(tok.Secret), fake.createdParams.Prefix)
	assert.Equal(t, store.APITokenModeFull, fake.createdParams.Mode, "no mode means full access")

	assert.Len(t, fake.createdToken, 64,
		"store must receive the sha256 hash (64 hex chars)")
	assert.NotEqual(t, tok.Secret, fake.createdToken,
		"raw token must never be persisted")
}

func TestService_Create_Validates(t *testing.T) {
	past := time.Now().Add(-time.Hour)
	cases := map[string]struct {
		in    tokensdomain.CreateInput
		field string
		msg   string
	}{
		"unknown mode": {tokensdomain.CreateInput{Name: "t", Mode: "half"}, "mode", "mode must be"},
		"past expiry":  {tokensdomain.CreateInput{Name: "t", ExpiresAt: &past}, "expires_at", "in the future"},
		"full with scopes": {tokensdomain.CreateInput{Name: "t", Mode: tokensdomain.ModeFull,
			Scopes: []tokensdomain.ScopeInput{{Kind: "source", Permissions: []string{"read"}}}}, "scopes", "takes no scopes"},
		"unknown kind": {tokensdomain.CreateInput{Name: "t", Mode: tokensdomain.ModeScoped,
			Scopes: []tokensdomain.ScopeInput{{Kind: "group", Permissions: []string{"read"}}}}, "scopes", "unknown scope kind"},
		"empty permissions": {tokensdomain.CreateInput{Name: "t", Mode: tokensdomain.ModeScoped,
			Scopes: []tokensdomain.ScopeInput{{Kind: "source"}}}, "scopes", "at least one permission"},
		"foreign permission": {tokensdomain.CreateInput{Name: "t", Mode: tokensdomain.ModeScoped,
			Scopes: []tokensdomain.ScopeInput{{Kind: "source", Permissions: []string{"manage_tokens"}}}}, "scopes", "not a source permission"},
		"global perm not held": {tokensdomain.CreateInput{Name: "t", Mode: tokensdomain.ModeScoped,
			Scopes: []tokensdomain.ScopeInput{{Kind: "global", Permissions: []string{"global_create_source"}}}}, "scopes", "does not hold"},
		"unknown source": {tokensdomain.CreateInput{Name: "t", Mode: tokensdomain.ModeScoped,
			Scopes: []tokensdomain.ScopeInput{{Kind: "source", Object: "nope", Permissions: []string{"read"}}}}, "scopes", "not found"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			fake := &fakeStore{}
			_, fields, err := tokensdomain.NewService(fake, audit.NewRecorder(audit.Privacy{}, false, nil)).Create(context.Background(), model.Principal{ID: 7}, tc.in)
			require.NoError(t, err)
			assert.Contains(t, fields[tc.field], tc.msg)
			assert.Zero(t, fake.createdUser, "nothing is written when the input is refused")
		})
	}
}

func TestService_Create_ScopedForEveryObjectNeedsNoHolding(t *testing.T) {
	fake := &fakeStore{globalBindings: []store.GlobalRoleBinding{{UserID: ptr(7), Role: "tlsc-source-manager"}}}
	_, fields, err := tokensdomain.NewService(fake, audit.NewRecorder(audit.Privacy{}, false, nil)).Create(context.Background(), model.Principal{ID: 7}, tokensdomain.CreateInput{
		Name: "t", Mode: tokensdomain.ModeScoped,
		Scopes: []tokensdomain.ScopeInput{
			{Kind: "source", Permissions: []string{"use", "read", "read"}},
			{Kind: "global", Permissions: []string{"global_create_source"}},
		},
	})
	require.NoError(t, err)
	require.Empty(t, fields)
	require.Len(t, fake.createdParams.Scopes, 2)
	assert.Equal(t, []string{"read", "use"}, fake.createdParams.Scopes[0].Permissions, "permissions are sorted and deduplicated")
	assert.Nil(t, fake.createdParams.Scopes[0].SourceID)
}

func ptr(v int64) *int64 { return &v }

func TestService_DeleteForUser_PassesThrough(t *testing.T) {
	fake := &fakeStore{}
	svc := tokensdomain.NewService(fake, audit.NewRecorder(audit.Privacy{}, false, nil))

	require.NoError(t, svc.DeleteForUser(context.Background(), model.Principal{ID: 7}, []string{"ci", "deploy"}))
	assert.Equal(t, int64(7), fake.deletedUser)
	assert.Equal(t, []string{"ci", "deploy"}, fake.deletedSlugs)
}

func TestService_PropagatesInfrastructureError(t *testing.T) {
	boom := errors.New("db is down")
	svc := tokensdomain.NewService(&fakeStore{listErr: boom}, audit.NewRecorder(audit.Privacy{}, false, nil))
	_, err := svc.ListForUser(context.Background(), model.Principal{ID: 1}, tokensdomain.ListQuery{})
	assert.ErrorIs(t, err, boom)
}

func TestService_Create_SlugIsCheckedAndKept(t *testing.T) {
	for _, bad := range []string{"Nginx", "my_source", "1abc", "abc-", "-", "a234567890123456789012345678901234567890123456789012345678901234"} {
		fake := &fakeStore{}
		_, fieldErrs, err := tokensdomain.NewService(fake, audit.NewRecorder(audit.Privacy{}, false, nil)).Create(context.Background(), model.Principal{ID: 7},
			tokensdomain.CreateInput{Slug: bad, Name: "CI"})
		require.NoError(t, err)
		assert.Contains(t, fieldErrs["slug"], "must be 1 to 63", bad)
		assert.Zero(t, fake.createdUser, bad)
	}

	fake := &fakeStore{}
	tok, fieldErrs, err := tokensdomain.NewService(fake, audit.NewRecorder(audit.Privacy{}, false, nil)).Create(context.Background(), model.Principal{ID: 7},
		tokensdomain.CreateInput{Slug: "ci", Name: "CI deploys"})
	require.NoError(t, err)
	require.Empty(t, fieldErrs)
	assert.Equal(t, "ci", tok.Slug)
	assert.Equal(t, "ci", fake.createdParams.Slug)
	assert.Equal(t, "CI deploys", tok.Name)
}

func TestService_Create_GeneratesTheSlugPerOwner(t *testing.T) {
	fake := &fakeStore{takenSlugs: map[string]bool{"ci-deploys": true}}
	tok, _, err := tokensdomain.NewService(fake, audit.NewRecorder(audit.Privacy{}, false, nil)).Create(context.Background(), model.Principal{ID: 7},
		tokensdomain.CreateInput{Name: "CI deploys"})
	require.NoError(t, err)
	assert.Equal(t, "ci-deploys-2", tok.Slug)
	assert.NotEmpty(t, fake.slugLookups)
	for _, owner := range fake.slugLookups {
		assert.Equal(t, int64(7), owner, "collisions are looked up among the owner's tokens only")
	}

	fake = &fakeStore{}
	tok, _, err = tokensdomain.NewService(fake, audit.NewRecorder(audit.Privacy{}, false, nil)).Create(context.Background(), model.Principal{ID: 7},
		tokensdomain.CreateInput{Name: "Токен"})
	require.NoError(t, err)
	assert.Regexp(t, `^tok-[a-z0-9]{5}$`, tok.Slug)
}

func TestService_Create_SlugTaken(t *testing.T) {
	fake := &fakeStore{createErr: store.ErrAPITokenSlugTaken}
	_, _, err := tokensdomain.NewService(fake, audit.NewRecorder(audit.Privacy{}, false, nil)).Create(context.Background(), model.Principal{ID: 7},
		tokensdomain.CreateInput{Slug: "ci", Name: "CI"})
	assert.ErrorIs(t, err, tokensdomain.ErrSlugTaken)
}

func TestService_OwnTokensNeedManageOwnTokens(t *testing.T) {
	ctx := context.Background()
	svc := tokensdomain.NewService(&fakeStore{}, audit.NewRecorder(audit.Privacy{}, false, nil))
	for name, caller := range map[string]model.Principal{
		"a scoped token without it": {ID: 7, TokenScope: &common.TokenScope{}},
		"a service account":         {ID: 7, Kind: store.UserKindServiceAccount},
	} {
		_, _, err := svc.Create(ctx, caller, tokensdomain.CreateInput{Name: "CI", Mode: tokensdomain.ModeFull})
		assert.ErrorIs(t, err, tokensdomain.ErrForbidden, name)
		_, err = svc.ListForUser(ctx, caller, tokensdomain.ListQuery{})
		assert.ErrorIs(t, err, tokensdomain.ErrForbidden, name)
		assert.ErrorIs(t, svc.DeleteOneForUser(ctx, caller, "ci", ""), tokensdomain.ErrForbidden, name)
		assert.ErrorIs(t, svc.DeleteForUser(ctx, caller, []string{"ci"}), tokensdomain.ErrForbidden, name)
	}
	given := model.Principal{ID: 7, TokenScope: &common.TokenScope{Global: []string{rbac.PermManageOwnTokens}}}
	_, err := svc.ListForUser(ctx, given, tokensdomain.ListQuery{})
	assert.NoError(t, err, "a scoped token given manage_own_tokens may")
}
