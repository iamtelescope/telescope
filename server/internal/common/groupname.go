package common

import (
	"errors"
	"strings"
	"unicode/utf8"
)

const GroupNameMaxLen = 150

func ValidateGroupName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", errors.New("must not be empty or whitespace")
	}
	if name != raw {
		return "", errors.New("must not have leading or trailing whitespace")
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f || IsInvisibleRune(r) {
			return "", errors.New("must not contain control or invisible characters")
		}
	}
	if utf8.RuneCountInString(name) > GroupNameMaxLen {
		return "", errors.New("must be 150 characters or fewer")
	}
	return name, nil
}

func IsInvisibleRune(r rune) bool {
	switch r {
	case 0x00a0, 0x200b, 0x200c, 0x200d, 0x2060, 0xfeff:
		return true
	}
	return false
}
