package common

import (
	"context"
	"crypto/rand"
	"errors"
	"math/big"
	"strconv"
	"strings"
)

const SlugMaxLen = 63

const SlugFormatMessage = "must be 1 to 63 characters of lowercase letters, digits and hyphens, " +
	"start with a letter and end with a letter or digit"

const SlugImmutableMessage = "slug cannot be changed"

var (
	ErrSlugRequired = errors.New("slug is required")
	ErrSlugFormat   = errors.New(SlugFormatMessage)
)

const (
	slugNumberedAttempts = 20
	slugRandomAttempts   = 10
	slugRandomLen        = 5
	slugAlphabet         = "abcdefghijklmnopqrstuvwxyz0123456789"
)

func IsSlug(s string) bool {
	n := len(s)
	if n == 0 || n > SlugMaxLen {
		return false
	}
	if s[0] < 'a' || s[0] > 'z' {
		return false
	}
	last := s[n-1]
	if !isSlugLetter(last) && !isSlugDigit(last) {
		return false
	}
	for i := 1; i < n-1; i++ {
		c := s[i]
		if !isSlugLetter(c) && !isSlugDigit(c) && c != '-' {
			return false
		}
	}
	return true
}

func ValidateSlug(s string) error {
	if s == "" {
		return ErrSlugRequired
	}
	if !IsSlug(s) {
		return ErrSlugFormat
	}
	return nil
}

func SlugFromName(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		switch {
		case r < 0x80 && isSlugLetter(byte(r)):
			b.WriteRune(r)
			dash = false
		case r < 0x80 && isSlugDigit(byte(r)):
			if b.Len() == 0 {
				continue
			}
			b.WriteRune(r)
			dash = false
		default:
			if b.Len() > 0 && !dash {
				b.WriteByte('-')
				dash = true
			}
		}
	}
	return trimSlug(b.String(), SlugMaxLen)
}

func SlugWithSuffix(base, suffix string) string {
	return trimSlug(base, SlugMaxLen-len(suffix)-1) + "-" + suffix
}

func RandomSlugTail(n int) string {
	out := make([]byte, n)
	max := big.NewInt(int64(len(slugAlphabet)))
	for i := range out {
		v, err := rand.Int(rand.Reader, max)
		if err != nil {
			panic(err)
		}
		out[i] = slugAlphabet[v.Int64()]
	}
	return string(out)
}

func GenerateSlug(ctx context.Context, name, fallbackPrefix string, taken func(context.Context, string) (bool, error)) (string, error) {
	base := SlugFromName(name)
	if base != "" {
		for i := 1; i <= slugNumberedAttempts; i++ {
			candidate := base
			if i > 1 {
				candidate = SlugWithSuffix(base, strconv.Itoa(i))
			}
			used, err := taken(ctx, candidate)
			if err != nil {
				return "", err
			}
			if !used {
				return candidate, nil
			}
		}
	} else {
		base = fallbackPrefix
	}
	for range slugRandomAttempts {
		candidate := SlugWithSuffix(base, RandomSlugTail(slugRandomLen))
		used, err := taken(ctx, candidate)
		if err != nil {
			return "", err
		}
		if !used {
			return candidate, nil
		}
	}
	return "", errors.New("slug: no free candidate for " + strconv.Quote(base))
}

func trimSlug(s string, max int) string {
	if len(s) > max {
		s = s[:max]
	}
	return strings.TrimRight(s, "-")
}

func isSlugLetter(c byte) bool { return c >= 'a' && c <= 'z' }

func isSlugDigit(c byte) bool { return c >= '0' && c <= '9' }
