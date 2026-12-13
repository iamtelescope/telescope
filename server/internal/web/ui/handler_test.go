package ui

import (
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIsExcludedPrefix(t *testing.T) {
	cases := []struct {
		path string
		want bool
	}{
		{"/api", true},
		{"/api/", true},
		{"/api/foo", true},
		{"/api/foo/bar", true},
		{"/Api/foo", true},
		{"/API/foo", true},
		{"/apiece", false},
		{"/apiv2", false},
		{"/x/api", false},

		{"/ui", true},
		{"/ui/", true},
		{"/ui/foo", true},
		{"/uix", false},

		{"/sources", false},
		{"/", false},
		{"", false},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			assert.Equal(t, tc.want, isExcludedPrefix(tc.path))
		})
	}
}

func TestLooksLikeAssetPath(t *testing.T) {
	cases := []struct {
		path string
		want bool
	}{
		{"/style.css", true},
		{"/script.js", true},
		{"/path/to/file.svg", true},
		{"/foo.bar.baz", true},
		{"/index.html", true},

		{"/sources", false},
		{"/sources/abc", false},
		{"/sources/abc/edit", false},
		{"/", false},
		{"", false},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			assert.Equal(t, tc.want, looksLikeAssetPath(tc.path))
		})
	}
}

func TestNoRoute_PlaceholderIndexForSPA(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	h, err := NewHandler(silent())
	require.NoError(t, err)
	h.RegisterRoutes(engine)

	req := httptest.NewRequest("GET", "/sources/anything", nil)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code, "SPA route should return 200 with index.html")
	assert.Contains(t, w.Header().Get("Content-Type"), "text/html",
		"SPA fallback should be HTML")

	assert.True(t, strings.Contains(w.Body.String(), "UI bundle is not present") ||
		strings.Contains(w.Body.String(), "<html"),
		"body should look like an HTML page (placeholder or real)")
}

func TestNoRoute_APIPrefixReturns404JSON(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	h, err := NewHandler(silent())
	require.NoError(t, err)
	h.RegisterRoutes(engine)

	req := httptest.NewRequest("GET", "/api/whatever", nil)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	assert.Equal(t, http.StatusNotFound, w.Code)
	assert.Contains(t, w.Header().Get("Content-Type"), "application/json")

	assert.Contains(t, w.Body.String(), `"result":false`)
	assert.Contains(t, w.Body.String(), `"errors":["not found"]`)
}

func TestNoRoute_NonGetReturns404JSON(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	h, err := NewHandler(silent())
	require.NoError(t, err)
	h.RegisterRoutes(engine)

	req := httptest.NewRequest("POST", "/dashboard", nil)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	assert.Equal(t, http.StatusNotFound, w.Code,
		"POST to a non-public path must return 404, not SPA HTML")
	assert.Contains(t, w.Header().Get("Content-Type"), "application/json")
}

func TestNoRoute_AssetShapedReturns404(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	h, err := NewHandler(silent())
	require.NoError(t, err)
	h.RegisterRoutes(engine)

	req := httptest.NewRequest("GET", "/missing.css", nil)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	assert.Equal(t, http.StatusNotFound, w.Code,
		"asset-shaped path that wasn't handled must 404, not return SPA HTML")
}

func TestPlaceholderIsEmbedded(t *testing.T) {
	body, err := fs.ReadFile(Assets(), "dist/"+placeholderFile)
	require.NoError(t, err, "dist/placeholder.html must be committed")
	assert.Contains(t, string(body), "<html")
}

func TestServeIndexHTML_PrefersIndexFallsBackToPlaceholder(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cases := []struct {
		name string
		dist fs.FS
		want string
	}{
		{
			name: "no bundle copied in",
			dist: fstest.MapFS{placeholderFile: &fstest.MapFile{Data: []byte("<html>placeholder</html>")}},
			want: "placeholder",
		},
		{
			name: "after make ui",
			dist: fstest.MapFS{
				placeholderFile: &fstest.MapFile{Data: []byte("<html>placeholder</html>")},
				indexFile:       &fstest.MapFile{Data: []byte("<html>real bundle</html>")},
			},
			want: "real bundle",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := &Handler{logger: silent(), distFS: tc.dist}
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			h.ServeIndexHTML(c)

			assert.Equal(t, http.StatusOK, w.Code)
			assert.Contains(t, w.Body.String(), tc.want)
		})
	}
}

func silent() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelError}))
}

func TestInjectBase_AtRootStillWritesBaseTag(t *testing.T) {
	out := string(injectBase([]byte(`<html><head><title>t</title></head></html>`), ""))

	assert.Contains(t, out, `<base href="/">`,
		"the bundle is built with Vite base './', so a deep-link reload needs <base> even at the root")
	assert.Contains(t, out, `window.__TELESCOPE_BASE__="";`)
}

func TestInjectBase_WritesPrefix(t *testing.T) {
	out := string(injectBase([]byte(`<html><head><title>t</title></head></html>`), "/telescope"))

	assert.Contains(t, out, `<base href="/telescope/">`,
		"<base href> must end in a slash or relative URLs resolve against the prefix's parent")
	assert.Contains(t, out, `window.__TELESCOPE_BASE__="/telescope";`)
}

func TestInjectBase_GoesInsideHeadBeforeExistingTags(t *testing.T) {
	out := string(injectBase([]byte(`<html><head><title>t</title></head></html>`), "/telescope"))

	base := strings.Index(out, "<base")
	title := strings.Index(out, "<title>")
	require.Positive(t, base)
	assert.Less(t, base, title,
		"<base> must precede anything that could resolve a relative URL")
}

func TestInjectBase_NoHeadIsLeftUntouched(t *testing.T) {
	body := []byte(`<html><body>no head here</body></html>`)

	assert.Equal(t, body, injectBase(body, "/telescope"),
		"a document with no <head> must be served as-is rather than corrupted")
}

func TestInjectBase_EscapesThePrefix(t *testing.T) {
	out := string(injectBase([]byte(`<html><head></head></html>`), `/a"><script>x`))

	assert.NotContains(t, out, `"><script>x`,
		"the prefix reaches the page as an attribute value and must be escaped")
}

func TestInjectCSRFCookie(t *testing.T) {
	page := []byte(`<html><head><title>t</title></head></html>`)
	out := string(injectBase(injectCSRFCookie(page, "__Host-csrftoken-0a1b2c3d"), "/telescope"))
	assert.Contains(t, out, `window.__TELESCOPE_CSRF_COOKIE__="__Host-csrftoken-0a1b2c3d";`)
	assert.Less(t, strings.Index(out, "<base"), strings.Index(out, "__TELESCOPE_CSRF_COOKIE__"), "<base> stays first")

	assert.Equal(t, page, injectCSRFCookie(page, ""), "no name, the SPA falls back to csrftoken")
	assert.NotContains(t, string(injectCSRFCookie(page, `x"</script><script>y`)), `</script><script>y`)
}

func TestServeIndexHTML_InjectsBase(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h, err := NewHandler(silent())
	require.NoError(t, err)
	h.SetBasePath("/telescope")

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/sources", nil)
	h.ServeIndexHTML(c)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `<base href="/telescope/">`)
}
