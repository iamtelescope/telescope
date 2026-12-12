package app

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/iamtelescope/telescope/internal/config"
)

func TestCookieConfig_SecureFollowsPublicBaseURL(t *testing.T) {
	for raw, want := range map[string]bool{
		"https://app.example.com/telescope": true,
		"http://app.example.com":            false,
		"":                                  false,
	} {
		cfg := config.Config{HTTP: config.HTTPConfig{PublicBaseURL: raw}}
		assert.Equal(t, want, cookieConfig(cfg).Secure, raw)
	}
}
