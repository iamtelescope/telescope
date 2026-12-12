package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
)

const (
	argonTime    = 2
	argonMemory  = 64 * 1024
	argonThreads = 1
	argonSaltLen = 16
	argonKeyLen  = 32

	maxConcurrentPasswordHashes = 4
)

var passwordWorkSlots = make(chan struct{}, maxConcurrentPasswordHashes)

func acquirePasswordSlot() { passwordWorkSlots <- struct{}{} }

func releasePasswordSlot() { <-passwordWorkSlots }

var dummyHash string

func init() {
	h, err := Hash("not-a-real-password-just-keeping-the-timing-honest")
	if err != nil {
		panic("auth: failed to seed dummy password hash: " + err.Error())
	}
	dummyHash = h
}

func Hash(password string) (string, error) {
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("auth: read salt: %w", err)
	}
	acquirePasswordSlot()
	key := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	releasePasswordSlot()

	return fmt.Sprintf(
		"$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version,
		argonMemory, argonTime, argonThreads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key),
	), nil
}

func Verify(encoded, password string) (bool, error) {
	parts := strings.Split(encoded, "$")

	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, errors.New("auth: malformed argon2id hash")
	}

	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return false, errors.New("auth: unsupported argon2id version")
	}

	var memory uint32
	var time uint32
	var threads uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &time, &threads); err != nil {
		return false, errors.New("auth: malformed argon2id params")
	}

	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false, errors.New("auth: malformed argon2id salt")
	}
	wantKey, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		return false, errors.New("auth: malformed argon2id hash bytes")
	}

	acquirePasswordSlot()
	gotKey := argon2.IDKey([]byte(password), salt, time, memory, threads, uint32(len(wantKey)))
	releasePasswordSlot()

	return subtle.ConstantTimeCompare(gotKey, wantKey) == 1, nil
}

func VerifyDummy(password string) {
	_, _ = Verify(dummyHash, password)
}
