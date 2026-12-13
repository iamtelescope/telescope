package model

import "github.com/iamtelescope/telescope/internal/common"

type Principal struct {
	ID          int64
	Username    string
	Kind        string
	Method      common.AuthMethod
	TokenScope  *common.TokenScope
	TokenID     int64
	TokenSlug   string
	TokenPrefix string
}

func PrincipalFrom(info *common.UserInfo) Principal {
	return Principal{
		ID:          info.ID,
		Username:    info.Username,
		Kind:        info.Kind,
		Method:      info.Method,
		TokenScope:  info.TokenScope,
		TokenID:     info.TokenID,
		TokenSlug:   info.TokenSlug,
		TokenPrefix: info.TokenPrefix,
	}
}
