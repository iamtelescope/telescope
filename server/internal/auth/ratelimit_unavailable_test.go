package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

type brokenAttemptStore struct {
	*fakeAttemptStore
}

func (brokenAttemptStore) CountLoginAttempts(context.Context, string, time.Time) (int, error) {
	return 0, errors.New(`relation "login_attempts" does not exist`)
}

func TestAdmitAttempt_StoreDownIsNotRateLimited(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := attemptHandler(brokenAttemptStore{newFakeAttemptStore()})

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/login", nil)
	c.Request.RemoteAddr = attemptTestAddr + ":1234"

	_, ok := h.admitAttempt(c, "someone")
	assert.False(t, ok)
	assert.Equal(t, http.StatusServiceUnavailable, w.Code, "a broken store is an outage, not too many attempts")
	assert.Empty(t, w.Header().Get("Retry-After"))
	assert.Contains(t, w.Body.String(), "Sign-in is unavailable")
	assert.NotContains(t, w.Body.String(), "Too many")

	w = httptest.NewRecorder()
	c, _ = gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/login", nil)
	c.Request.Header.Set("Accept", "application/json")
	_, _ = h.admitAttempt(c, "someone")
	assert.Equal(t, http.StatusServiceUnavailable, w.Code)
	assert.Contains(t, w.Body.String(), "sign-in is unavailable right now")
}
