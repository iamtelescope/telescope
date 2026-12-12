package common

import "context"

type AuthMethod string

const (
	AuthMethodSession  AuthMethod = "session"
	AuthMethodAPIToken AuthMethod = "api_token"
	AuthMethodOAuth    AuthMethod = "oauth"
)

type UserInfo struct {
	ID          int64
	Username    string
	Kind        string
	Method      AuthMethod
	TokenScope  *TokenScope
	TokenID     int64
	TokenSlug   string
	TokenPrefix string
}

type userInfoCtxKey struct{}

func WithUserInfo(ctx context.Context, info *UserInfo) context.Context {
	return context.WithValue(ctx, userInfoCtxKey{}, info)
}

func UserInfoFromContext(ctx context.Context) (*UserInfo, bool) {
	info, ok := ctx.Value(userInfoCtxKey{}).(*UserInfo)
	return info, ok && info != nil
}
