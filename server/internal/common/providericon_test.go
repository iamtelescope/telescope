package common

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateProviderIcon(t *testing.T) {
	png := base64.StdEncoding.EncodeToString([]byte("not really a png"))
	big := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("x", MaxProviderIconBytes+1)))
	for _, ok := range []string{"", "keycloak", "okta", "github", "data:image/png;base64," + png, "data:image/svg+xml;base64," + png} {
		require.NoError(t, ValidateProviderIcon(ok), ok)
	}
	for icon, want := range map[string]string{
		"google":                              "must be one of",
		"Keycloak":                            "must be one of",
		"https://example.com/a.png":           "must be one of",
		"data:image/png," + png:               "must be data:<type>;base64,<data>",
		"data:text/html;base64," + png:        "is not allowed",
		"data:image/gif;base64," + png:        "is not allowed",
		"data:image/png;base64,***":           "not valid base64",
		"data:image/png;base64,":              "is empty",
		"data:image/png;base64," + big:        "the limit is",
		"javascript:alert(1)":                 "must be one of",
		"data:image/png;base64," + png + "\"": "not valid base64",
	} {
		err := ValidateProviderIcon(icon)
		require.Error(t, err, icon)
		assert.Contains(t, err.Error(), want, icon)
	}
}
