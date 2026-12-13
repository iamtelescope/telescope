package common

import (
	"encoding/base64"
	"fmt"
	"slices"
	"strings"
)

const MaxProviderIconBytes = 32 << 10

var providerIconNames = []string{"auth0", "authelia", "authentik", "github", "gitlab", "keycloak", "okta"}

var providerIconTypes = []string{"image/png", "image/svg+xml", "image/webp", "image/jpeg"}

func ProviderIconNames() []string {
	return slices.Clone(providerIconNames)
}

func IsProviderIconName(name string) bool {
	return slices.Contains(providerIconNames, name)
}

func IsProviderIconData(icon string) bool {
	return strings.HasPrefix(icon, "data:")
}

func ValidateProviderIcon(icon string) error {
	if icon == "" || IsProviderIconName(icon) {
		return nil
	}
	if !IsProviderIconData(icon) {
		return fmt.Errorf("must be one of %s, or an image as data:<type>;base64,<data>", strings.Join(providerIconNames, ", "))
	}
	head, data, ok := strings.Cut(strings.TrimPrefix(icon, "data:"), ";base64,")
	if !ok {
		return fmt.Errorf("an image must be data:<type>;base64,<data>")
	}
	if !slices.Contains(providerIconTypes, head) {
		return fmt.Errorf("image type %q is not allowed, use one of %s", head, strings.Join(providerIconTypes, ", "))
	}
	raw, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return fmt.Errorf("the image is not valid base64")
	}
	if len(raw) == 0 {
		return fmt.Errorf("the image is empty")
	}
	if len(raw) > MaxProviderIconBytes {
		return fmt.Errorf("the image is %d bytes, the limit is %d", len(raw), MaxProviderIconBytes)
	}
	return nil
}
