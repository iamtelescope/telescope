package integration

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/iamtelescope/telescope/internal/testutil"
	"github.com/iamtelescope/telescope/internal/web"
)

func TestFrameAncestors_EveryResponse(t *testing.T) {
	s := requireStore(t)
	engine := testutil.NewRouter(t, s)
	paths := []string{"/", "/sources", "/login", "/ui/v1/auth/whoami", "/ui/v1/sources", "/no/such/page"}

	t.Run("nobody may frame", func(t *testing.T) {
		h := web.FrameAncestors(nil, engine)
		for _, p := range paths {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, p, nil))
			assert.Equal(t, "frame-ancestors 'none'", w.Header().Get("Content-Security-Policy"), p)
			assert.Equal(t, "DENY", w.Header().Get("X-Frame-Options"), p)
		}
	})

	t.Run("listed origins may frame", func(t *testing.T) {
		h := web.FrameAncestors([]string{"'self'", "https://portal.example.com"}, engine)
		for _, p := range paths {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, p, nil))
			assert.Equal(t, "frame-ancestors 'self' https://portal.example.com", w.Header().Get("Content-Security-Policy"), p)
			assert.Empty(t, w.Header().Values("X-Frame-Options"), p)
		}
	})
}

func TestFrameAncestors_LoginPageIsHTML(t *testing.T) {
	s := requireStore(t)
	w := httptest.NewRecorder()
	web.FrameAncestors(nil, testutil.NewRouter(t, s)).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/login", nil))
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Header().Get("Content-Type"), "text/html")
	assert.Equal(t, "DENY", w.Header().Get("X-Frame-Options"))
}
