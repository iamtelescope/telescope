package integration

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/testutil"
)

func TestApp_RouterSmokeTest(t *testing.T) {
	s := requireStore(t)
	engine := testutil.NewRouter(t, s)

	req := httptest.NewRequest("GET", "/healthz", nil)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "ok", w.Body.String())
}

func TestApp_ReadinessSmokeTest(t *testing.T) {
	s := requireStore(t)
	engine := testutil.NewRouter(t, s)

	req := httptest.NewRequest("GET", "/readyz", nil)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code, "readiness should pass when test store is healthy")
}

func TestApp_DrainingFailsReadinessAndServesEverythingElse(t *testing.T) {
	s := requireStore(t)
	testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	readiness := common.NewReadiness(s)
	engine := testutil.NewRouterWithPinger(t, s, readiness)
	serve := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w
	}

	require.Equal(t, http.StatusOK, serve("/readyz").Code)
	readiness.Drain()

	w := serve("/readyz")
	assert.Equal(t, http.StatusServiceUnavailable, w.Code)
	assert.Equal(t, "not ready", w.Body.String(), "the probe says nothing more than that")
	w = serve("/healthz")
	assert.Equal(t, http.StatusOK, w.Code, "liveness holds while draining: the process is fine")
	assert.Equal(t, "ok", w.Body.String())
	assert.Equal(t, http.StatusOK, serve("/login").Code, "requests are still served while draining")
}
