package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"time"

	"github.com/iamtelescope/telescope/internal/common"
)

const (
	InviteCodeLifetime = 7 * 24 * time.Hour

	inviteCodeBytes = 32
)

func NewInviteCode() (code string, expiresAt time.Time, err error) {
	b := make([]byte, inviteCodeBytes)
	if _, err := rand.Read(b); err != nil {
		return "", time.Time{}, fmt.Errorf("auth: read invite code: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), time.Now().UTC().Add(InviteCodeLifetime), nil
}

func HashInviteCode(code string) string {
	return common.HashSecret(code)
}

func VerifyInviteCode(hash string, expiresAt time.Time, submitted string) bool {
	if time.Now().UTC().After(expiresAt) {
		return false
	}
	got := HashInviteCode(submitted)
	return subtle.ConstantTimeCompare([]byte(got), []byte(hash)) == 1
}
