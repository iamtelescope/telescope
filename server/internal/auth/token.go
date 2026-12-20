package auth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/store"
)

const tokenLookupTimeout = 2 * time.Second

var ErrInvalidToken = errors.New("auth: invalid api token")

var (
	ErrTokenMalformed     = fmt.Errorf("%w: malformed", ErrInvalidToken)
	ErrTokenUnknown       = fmt.Errorf("%w: unknown", ErrInvalidToken)
	ErrTokenExpired       = fmt.Errorf("%w: expired", ErrInvalidToken)
	ErrTokenOwnerDisabled = fmt.Errorf("%w: owner disabled", ErrInvalidToken)

	ErrTokenAudience = fmt.Errorf("%w: issued for another resource", ErrInvalidToken)
)

func AuthenticateAPIToken(ctx context.Context, s store.Store, logger *slog.Logger, token string) (context.Context, error) {
	if !common.IsAPITokenFormat(token) {
		return ctx, ErrTokenMalformed
	}
	return authenticate(ctx, s, logger, common.AuthMethodAPIToken, "", func(ctx context.Context) (store.APITokenAuth, error) {
		return s.GetAPITokenAuth(ctx, common.HashSecret(token))
	})
}

func AuthenticateOAuthToken(ctx context.Context, s store.Store, logger *slog.Logger, token, resource string) (context.Context, error) {
	if !common.IsOAuthAccessTokenFormat(token) {
		return ctx, ErrTokenMalformed
	}
	return authenticate(ctx, s, logger, common.AuthMethodOAuth, resource, func(ctx context.Context) (store.APITokenAuth, error) {
		return s.GetOAuthTokenAuth(ctx, common.HashSecret(token))
	})
}

func authenticate(ctx context.Context, s store.Store, logger *slog.Logger, method common.AuthMethod, resource string,
	lookup func(context.Context) (store.APITokenAuth, error)) (context.Context, error) {
	lookupCtx, cancel := context.WithTimeout(ctx, tokenLookupTimeout)
	defer cancel()
	found, err := lookup(lookupCtx)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return ctx, ErrTokenUnknown
		}
		logger.LogAttrs(ctx, slog.LevelWarn,
			"api token lookup failed", slog.String("error", err.Error()))
		return ctx, err
	}
	u := found.User
	now := time.Now().UTC()
	if !u.IsActive {
		return ctx, ErrTokenOwnerDisabled
	}
	if found.Token.ExpiresAt != nil && !now.Before(*found.Token.ExpiresAt) {
		return ctx, ErrTokenExpired
	}
	if method == common.AuthMethodOAuth {
		if found.Token.AccessExpiresAt == nil || !now.Before(*found.Token.AccessExpiresAt) {
			return ctx, ErrTokenExpired
		}
		if found.Token.Resource == nil || *found.Token.Resource != resource {
			return ctx, ErrTokenAudience
		}
	}
	if err := s.TouchAPIToken(lookupCtx, found.Token.ID, now); err != nil {
		logger.LogAttrs(ctx, slog.LevelWarn,
			"api token last-used update failed", slog.String("error", err.Error()))
	}

	info := &common.UserInfo{
		ID:          u.ID,
		Username:    u.Username,
		Kind:        u.Kind,
		Method:      method,
		TokenScope:  tokenScope(found),
		TokenID:     found.Token.ID,
		TokenSlug:   found.Token.Slug,
		TokenPrefix: found.Token.Prefix,
	}
	ctx = common.WithUserInfo(ctx, info)
	return store.WithUser(ctx, &u), nil
}

func tokenScope(found store.APITokenAuth) *common.TokenScope {
	if found.Token.Mode != store.APITokenModeScoped {
		return nil
	}
	scope := &common.TokenScope{
		Global:          []string{},
		Sources:         common.ObjectScope{ByID: map[int64][]string{}},
		Connections:     common.ObjectScope{ByID: map[int64][]string{}},
		ServiceAccounts: common.ObjectScope{ByID: map[int64][]string{}},
	}
	for _, row := range found.Scopes {
		switch row.Kind {
		case store.ScopeKindGlobal:
			scope.Global = append(scope.Global, row.Permissions...)
		case store.ScopeKindSource:
			addObjectScope(&scope.Sources, row.SourceID, row.Permissions)
		case store.ScopeKindConnection:
			addObjectScope(&scope.Connections, row.ConnectionID, row.Permissions)
		case store.ScopeKindServiceAccount:
			addObjectScope(&scope.ServiceAccounts, row.ServiceAccountID, row.Permissions)
		}
	}
	return scope
}

func addObjectScope(o *common.ObjectScope, id *int64, perms []string) {
	if id == nil {
		o.All = append(o.All, perms...)
		return
	}
	o.ByID[*id] = append(o.ByID[*id], perms...)
}

func RecheckToken(ctx context.Context, s store.Store, info common.UserInfo, resource string) (*common.UserInfo, error) {
	if info.TokenID == 0 {
		return nil, ErrTokenUnknown
	}
	lookupCtx, cancel := context.WithTimeout(ctx, tokenLookupTimeout)
	defer cancel()
	found, err := s.GetAPITokenAuthByID(lookupCtx, info.TokenID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, ErrTokenUnknown
		}
		return nil, err
	}
	if found.User.ID != info.ID {
		return nil, ErrTokenUnknown
	}
	if !found.User.IsActive {
		return nil, ErrTokenOwnerDisabled
	}
	now := time.Now().UTC()
	if found.Token.ExpiresAt != nil && !now.Before(*found.Token.ExpiresAt) {
		return nil, ErrTokenExpired
	}
	if info.Method == common.AuthMethodOAuth {
		if found.Token.Origin != store.APITokenOriginOAuth {
			return nil, ErrTokenUnknown
		}
		if found.Token.RefreshExpiresAt == nil || !now.Before(*found.Token.RefreshExpiresAt) {
			return nil, ErrTokenExpired
		}
		if found.Token.Resource == nil || *found.Token.Resource != resource {
			return nil, ErrTokenAudience
		}
	} else if found.Token.Origin != store.APITokenOriginKey {
		return nil, ErrTokenUnknown
	}
	out := info
	out.Username = found.User.Username
	out.Kind = found.User.Kind
	out.TokenScope = tokenScope(found)
	return &out, nil
}
