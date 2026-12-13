package auth

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

func request(t *testing.T, host, origin, referer string) *http.Request {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "/ui/v1/anything", nil)
	r.Host = host
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	if referer != "" {
		r.Header.Set("Referer", referer)
	}
	return r
}

func TestOriginAllowed(t *testing.T) {
	none := csrfOrigins{}
	public := newCSRFOrigins("https://telescope.corp.com", nil)
	publicWithPort := newCSRFOrigins("https://telescope.corp.com:8443/base", nil)
	publicHTTPPort := newCSRFOrigins("http://telescope.corp.com:18443/ui", nil)
	dev := newCSRFOrigins("", []string{"http://localhost:5174"})
	publicAndDev := newCSRFOrigins("https://telescope.corp.com", []string{"http://localhost:5174"})
	for name, tc := range map[string]struct {
		host, origin, referer string
		origins               csrfOrigins
		want                  bool
	}{
		"no public address: the own host on http":             {"telescope.corp.com", "http://telescope.corp.com", "", none, true},
		"no public address: the default port written out":     {"telescope.corp.com", "http://telescope.corp.com:80", "", none, true},
		"no public address: another case of the host":         {"Telescope.Corp.com", "http://telescope.corp.COM", "", none, true},
		"no public address: the own host and port":            {"localhost:9898", "http://localhost:9898", "", none, true},
		"no public address: the dev proxy keeps the host":     {"localhost:5174", "http://localhost:5174", "", none, true},
		"no public address: an IPv6 host":                     {"[::1]:9898", "http://[::1]:9898", "", none, true},
		"no public address: https is not what the server has": {"telescope.corp.com", "https://telescope.corp.com", "", none, false},
		"no public address: a sibling subdomain":              {"telescope.corp.com", "http://evil.corp.com", "", none, false},
		"no public address: another port of the host":         {"localhost:9898", "http://localhost:5174", "", none, false},
		"no public address: a port the request does not have": {"telescope.corp.com", "http://telescope.corp.com:8443", "", none, false},
		"the public origin behind a proxy":                    {"127.0.0.1:9898", "https://telescope.corp.com", "", public, true},
		"the public origin with its port":                     {"127.0.0.1:9898", "https://telescope.corp.com:8443", "", publicWithPort, true},
		"another port of the public host":                     {"127.0.0.1:9898", "https://telescope.corp.com:8443", "", public, false},
		"another scheme of the public host":                   {"telescope.corp.com", "http://telescope.corp.com", "", public, false},
		"the public host without its port":                    {"telescope.corp.com", "https://telescope.corp.com", "", publicWithPort, false},
		"the default port, the proxy drops the port of Host":  {"telescope.corp.com", "http://telescope.corp.com", "", publicHTTPPort, false},
		"the public port, the proxy drops the port of Host":   {"telescope.corp.com", "http://telescope.corp.com:18443", "", publicHTTPPort, true},
		"the host of the request is not enough":               {"internal:9898", "http://internal:9898", "", public, false},
		"an origin that is not the public one":                {"127.0.0.1:9898", "https://other.corp.com", "", public, false},
		"a trusted origin":                                    {"localhost:9898", "http://localhost:5174", "", dev, true},
		"a trusted origin next to the public one":             {"127.0.0.1:9898", "http://localhost:5174", "", publicAndDev, true},
		"another port next to a trusted origin":               {"localhost:9898", "http://localhost:5175", "", dev, false},
		"a referer of another origin":                         {"telescope.corp.com", "", "http://evil.corp.com/page", none, false},
		"a referer of another port":                           {"telescope.corp.com", "", "https://telescope.corp.com:8443/page", public, false},
		"a referer of the own origin":                         {"telescope.corp.com", "", "https://telescope.corp.com/logs", public, true},
		"no origin and no referer":                            {"telescope.corp.com", "", "", public, true},
		"an opaque origin":                                    {"telescope.corp.com", "null", "", none, false},
		"not an origin":                                       {"telescope.corp.com", "not a url", "", none, false},
		"a scheme that is not http":                           {"telescope.corp.com", "file://telescope.corp.com", "", none, false},
	} {
		assert.Equal(t, tc.want, originAllowed(request(t, tc.host, tc.origin, tc.referer), tc.origins), name)
	}
}

func TestCSRF_TheSessionAPITakesTheTokenOnlyFromTheHeader(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for name, tc := range map[string]struct {
		path         string
		header, form bool
		want         int
	}{
		"the header on the session API":              {"/ui/v1/rbac/users/bob/regenerate-invite", true, false, http.StatusOK},
		"a form field on the session API":            {"/ui/v1/rbac/users/bob/regenerate-invite", false, true, http.StatusForbidden},
		"a form field on a page of the server":       {"/login", false, true, http.StatusOK},
		"a form field on a page that is not the API": {"/ui/login", false, true, http.StatusOK},
	} {
		engine := gin.New()
		engine.Use(newCSRFMiddleware(CookieConfig{}, csrfOrigins{}))
		engine.POST(tc.path, func(c *gin.Context) { c.Status(http.StatusOK) })
		token := newCSRFToken()
		body := ""
		if tc.form {
			body = CSRFFormField + "=" + token
		}
		r := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.AddCookie(&http.Cookie{Name: CSRFCookieName, Value: token})
		if tc.header {
			r.Header.Set(CSRFHeaderName, token)
		}
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, r)
		assert.Equal(t, tc.want, w.Code, name)
	}
}

func TestCSRF_ABasePathDoesNotOpenTheFormField(t *testing.T) {
	for _, basePath := range []string{"", "/ui", "/u", "/ui/v1", "/telescope"} {
		h := &Handler{}
		h.SetBasePath(basePath)
		h.SetPublicBaseURL("http://telescope.corp.com:18443" + basePath)
		engine := gin.New()
		engine.Use(h.CSRFMiddleware())
		const path = "/ui/v1/rbac/users/bob/regenerate-invite"
		engine.POST(path, func(c *gin.Context) { c.Status(http.StatusOK) })
		token := newCSRFToken()
		send := func(origin string, header bool) int {
			r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(CSRFFormField+"="+token))
			r.Host = "telescope.corp.com"
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			r.Header.Set("Origin", origin)
			r.AddCookie(&http.Cookie{Name: CSRFCookieName, Value: token})
			if header {
				r.Header.Set(CSRFHeaderName, token)
			}
			w := httptest.NewRecorder()
			engine.ServeHTTP(w, r)
			return w.Code
		}
		assert.Equal(t, http.StatusForbidden, send("http://telescope.corp.com", false), "a form from the default port, base path %q", basePath)
		assert.Equal(t, http.StatusForbidden, send("http://telescope.corp.com", true), "the header from the default port, base path %q", basePath)
		assert.Equal(t, http.StatusForbidden, send("http://telescope.corp.com:18443", false), "a form from the own origin, base path %q", basePath)
		assert.Equal(t, http.StatusOK, send("http://telescope.corp.com:18443", true), "the header from the own origin, base path %q", basePath)
	}
}
