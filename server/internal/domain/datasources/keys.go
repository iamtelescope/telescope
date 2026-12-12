package datasources

import (
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

func ValidKeys(keys []string) map[string]string {
	sorted := slices.Sorted(slices.Values(keys))
	out := make(map[string]string, len(sorted))
	taken := make(map[string]bool, len(sorted))
	for _, k := range sorted {
		if utf8.ValidString(k) {
			out[k], taken[k] = k, true
		}
	}
	next := map[string]int{}
	for _, k := range sorted {
		if utf8.ValidString(k) {
			continue
		}
		base := strings.ToValidUTF8(k, "�")
		name := base
		if taken[name] {
			n := max(next[base], 2)
			for {
				name = base + "#" + strconv.Itoa(n)
				n++
				if !taken[name] {
					break
				}
			}
			next[base] = n
		}
		out[k], taken[name] = name, true
	}
	return out
}

func StringMapValue(in map[string]string) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
