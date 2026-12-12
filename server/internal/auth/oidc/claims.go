package oidc

import (
	"fmt"
	"slices"
	"sort"

	"github.com/iamtelescope/telescope/internal/auth"
)

func claimValues(v any) []string {
	switch x := v.(type) {
	case string:
		return []string{x}
	case bool, float64:
		return []string{fmt.Sprint(x)}
	case []any:
		out := make([]string, 0, len(x))
		for _, item := range x {
			switch item.(type) {
			case string, bool, float64:
				out = append(out, fmt.Sprint(item))
			}
		}
		return out
	}
	return nil
}

func unmetRequiredClaim(raw map[string]any, required map[string][]string) (string, bool) {
	names := make([]string, 0, len(required))
	for name := range required {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		met := false
		for _, have := range claimValues(raw[name]) {
			if slices.Contains(required[name], have) {
				met = true
				break
			}
		}
		if !met {
			return name, true
		}
	}
	return "", false
}

func providerGroups(raw map[string]any, claim string, mapping map[string]string) *auth.ProviderGroups {
	out := &auth.ProviderGroups{}
	if claim == "" || len(mapping) == 0 {
		return out
	}
	for _, slug := range mapping {
		if !slices.Contains(out.Managed, slug) {
			out.Managed = append(out.Managed, slug)
		}
	}
	sort.Strings(out.Managed)
	for _, have := range claimValues(raw[claim]) {
		if slug, ok := mapping[have]; ok && !slices.Contains(out.Granted, slug) {
			out.Granted = append(out.Granted, slug)
		}
	}
	sort.Strings(out.Granted)
	return out
}
