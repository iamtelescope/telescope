package auth

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/iamtelescope/telescope/internal/config"
	"github.com/iamtelescope/telescope/internal/domain/audit"
)

func TestSignInLogs_FollowThePrivacySetting(t *testing.T) {
	for mode, want := range map[string]string{
		config.ClientIPFull:   "remote_addr=" + attemptTestAddr,
		config.ClientIPMasked: "remote_addr=203.0.113.0",
		config.ClientIPNone:   "",
	} {
		var buf bytes.Buffer
		h := &Handler{
			logger: slog.New(slog.NewTextHandler(&buf, nil)),
			audit:  audit.NewRecorder(audit.Privacy{ClientIP: mode}, false, nil),
		}
		c := attemptContext(t)
		h.logAuthFailure(c, "alice", "", reasonBadPassword)
		h.logAuthSuccess(c, 1, "alice")

		out := buf.String()
		assert.NotContains(t, strings.ReplaceAll(out, want, ""), attemptTestAddr, mode)
		if want == "" {
			assert.NotContains(t, out, "remote_addr", mode)
		} else {
			assert.Equal(t, 2, strings.Count(out, want), mode)
		}
	}
}

func TestAddrAttemptKey_KeepsNoAddressInTheDatabase(t *testing.T) {
	key := AddrAttemptKey([]byte("server key"), attemptTestAddr)
	assert.NotContains(t, key, attemptTestAddr)
	assert.Equal(t, key, AddrAttemptKey([]byte("server key"), attemptTestAddr))
	assert.NotEqual(t, key, AddrAttemptKey([]byte("another key"), attemptTestAddr))
	assert.True(t, strings.HasPrefix(key, "addr:"))
}
