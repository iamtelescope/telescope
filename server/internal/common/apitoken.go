package common

const (
	APITokenPrefix     = "tlsc_"
	APITokenDisplayLen = 12

	apiTokenSecretLen = 40

	OAuthAccessTokenPrefix  = "tlsc_at_"
	OAuthRefreshTokenPrefix = "tlsc_rt_"
	OAuthTokenSecretLen     = 64
)

func IsAPITokenFormat(tok string) bool {
	return hasTokenFormat(tok, APITokenPrefix, apiTokenSecretLen)
}

func IsOAuthAccessTokenFormat(tok string) bool {
	return hasTokenFormat(tok, OAuthAccessTokenPrefix, OAuthTokenSecretLen)
}

func IsOAuthRefreshTokenFormat(tok string) bool {
	return hasTokenFormat(tok, OAuthRefreshTokenPrefix, OAuthTokenSecretLen)
}

func hasTokenFormat(tok, prefix string, secretLen int) bool {
	if len(tok) != len(prefix)+secretLen || tok[:len(prefix)] != prefix {
		return false
	}
	for i := len(prefix); i < len(tok); i++ {
		c := tok[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func APITokenDisplayPrefix(tok string) string {
	if len(tok) < APITokenDisplayLen {
		return tok
	}
	return tok[:APITokenDisplayLen]
}
