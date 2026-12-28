package testutil

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/iamtelescope/telescope/internal/auth"
	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/config"
	tokensdomain "github.com/iamtelescope/telescope/internal/domain/apitokens"
	connsdomain "github.com/iamtelescope/telescope/internal/domain/connections"
	"github.com/iamtelescope/telescope/internal/domain/guardrails"
	querydomain "github.com/iamtelescope/telescope/internal/domain/query"
	rbacdomain "github.com/iamtelescope/telescope/internal/domain/rbac"
	rolesdomain "github.com/iamtelescope/telescope/internal/domain/roles"
	savedviewsdomain "github.com/iamtelescope/telescope/internal/domain/savedviews"
	sadomain "github.com/iamtelescope/telescope/internal/domain/serviceaccounts"
	servicesdomain "github.com/iamtelescope/telescope/internal/domain/services"
	settingsdomain "github.com/iamtelescope/telescope/internal/domain/settings"
	sourcesdomain "github.com/iamtelescope/telescope/internal/domain/sources"
	usersdomain "github.com/iamtelescope/telescope/internal/domain/users"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/web"
	tokenshandler "github.com/iamtelescope/telescope/internal/web/handlers/apitokens"
	confighandler "github.com/iamtelescope/telescope/internal/web/handlers/config"
	connshandler "github.com/iamtelescope/telescope/internal/web/handlers/connections"
	guardrailshandler "github.com/iamtelescope/telescope/internal/web/handlers/guardrails"
	savedviewshandler "github.com/iamtelescope/telescope/internal/web/handlers/savedviews"
	sahandler "github.com/iamtelescope/telescope/internal/web/handlers/serviceaccounts"
	srvhandler "github.com/iamtelescope/telescope/internal/web/handlers/services"
	settingshandler "github.com/iamtelescope/telescope/internal/web/handlers/settings"
	srchandler "github.com/iamtelescope/telescope/internal/web/handlers/sources"

	"github.com/iamtelescope/telescope/internal/domain/auditlog"
	_ "github.com/iamtelescope/telescope/internal/domain/datasources/clickhouse"
	_ "github.com/iamtelescope/telescope/internal/domain/datasources/docker"
	audithandler "github.com/iamtelescope/telescope/internal/web/handlers/audit"
	rbachandler "github.com/iamtelescope/telescope/internal/web/handlers/rbac"
	usershandler "github.com/iamtelescope/telescope/internal/web/handlers/users"
	"github.com/iamtelescope/telescope/internal/web/ui"
)

func SilentLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelError}))
}

var LimiterKey = []byte("telescope-test-login-limiter-key")

func NewAuthHandler(t testing.TB, s store.Store) *auth.Handler {
	t.Helper()
	h, err := auth.NewHandler(s, AuditRecorder(), SilentLogger(), auth.CookieConfig{Secure: false})
	if err != nil {
		t.Fatalf("testutil: auth.NewHandler: %v", err)
	}
	h.SetLimiterKey(LimiterKey)
	return h
}

func NewUIHandler(t testing.TB) *ui.Handler {
	t.Helper()
	h, err := ui.NewHandler(SilentLogger())
	if err != nil {
		t.Fatalf("testutil: ui.NewHandler: %v", err)
	}
	return h
}

func NewAPITokensHandler(t testing.TB, s store.Store) *tokenshandler.Handler {
	t.Helper()
	return tokenshandler.NewHandler(tokensdomain.NewService(s, AuditRecorder()))
}

func NewConnectionsHandler(t testing.TB, s store.Store) *connshandler.Handler {
	t.Helper()
	secrets := NewSecrets(t)
	return connshandler.NewHandler(connsdomain.NewService(s, secrets, AuditRecorder()), servicesdomain.NewService(s, secrets, AuditRecorder()))
}

func NewSourcesHandler(t testing.TB, s store.Store) *srchandler.Handler {
	t.Helper()
	sources := sourcesdomain.NewService(s, NewSecrets(t), guardrails.NewService(s, AuditRecorder()), AuditRecorder())
	views := savedviewsdomain.NewService(s, savedviewsdomain.Options{Audit: AuditRecorder()})
	return srchandler.NewHandler(sources, querydomain.NewService(sources, views))
}

func NewSavedViewsHandler(t testing.TB, s store.Store) *savedviewshandler.Handler {
	t.Helper()
	svc := savedviewsdomain.NewService(s, savedviewsdomain.Options{MaxPerUser: 0, Audit: AuditRecorder()})
	return savedviewshandler.NewHandler(svc)
}

func NewServicesHandler(t testing.TB, s store.Store) *srvhandler.Handler {
	t.Helper()
	return srvhandler.NewHandler(servicesdomain.NewService(s, NewSecrets(t), AuditRecorder()))
}

func NewConfigHandler(t testing.TB) *confighandler.Handler {
	t.Helper()
	showGitHub, showDocs := false, true
	return confighandler.NewHandler(config.FrontendConfig{
		GitHubURL:     "https://github.com/iamtelescope/telescope",
		ShowGitHubURL: &showGitHub,
		DocsURL:       "https://docs.iamtelescope.net",
		ShowDocsURL:   &showDocs,
	}, config.KubeconfigConfig{})
}

func NewRouter(t testing.TB, s store.Store) *gin.Engine {
	t.Helper()
	return NewRouterWithPinger(t, s, s)
}

func NewRouterWithRoutes(t testing.TB, s store.Store, more ...web.Routes) *gin.Engine {
	t.Helper()
	return NewRouterWithPinger(t, s, s, more...)
}

func NewRouterWithPinger(t testing.TB, s store.Store, pinger common.Pinger, more ...web.Routes) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)

	usersSvc := usersdomain.NewService(s, AuditRecorder())
	usersHandler := usershandler.NewHandler(usersSvc, s)
	rbacHandler := rbachandler.NewHandler(rbacdomain.NewService(s, AuditRecorder()), rolesdomain.NewService(s, AuditRecorder()))

	showGitHub, showDocs := false, true
	frontend := config.FrontendConfig{
		GitHubURL:     "https://github.com/iamtelescope/telescope",
		ShowGitHubURL: &showGitHub,
		DocsURL:       "https://docs.iamtelescope.net",
		ShowDocsURL:   &showDocs,
	}
	configHandler := confighandler.NewHandler(frontend, config.KubeconfigConfig{})
	tokensSvc := tokensdomain.NewService(s, AuditRecorder())
	apiTokensHandler := tokenshandler.NewHandler(tokensSvc)
	serviceAccountsHandler := sahandler.NewHandler(sadomain.NewService(s, tokensSvc, AuditRecorder()))
	secrets := NewSecrets(t)
	servicesSvc := servicesdomain.NewService(s, secrets, AuditRecorder())
	connectionsHandler := connshandler.NewHandler(connsdomain.NewService(s, secrets, AuditRecorder()), servicesSvc)
	limitsSvc := guardrails.NewService(s, AuditRecorder())
	sourcesSvc := sourcesdomain.NewService(s, secrets, limitsSvc, AuditRecorder())
	savedViewsSvc := savedviewsdomain.NewService(s, savedviewsdomain.Options{MaxPerUser: 0, Audit: AuditRecorder()})
	sourcesHandler := srchandler.NewHandler(sourcesSvc, querydomain.NewService(sourcesSvc, savedViewsSvc))
	savedViewsHandler := savedviewshandler.NewHandler(savedViewsSvc)
	servicesHandler := srvhandler.NewHandler(servicesSvc)
	routes := append([]web.Routes{
		audithandler.NewHandler(auditlog.NewService(s)),
		settingshandler.NewHandler(settingsdomain.NewService(s, AuditRecorder())),
	}, more...)
	return web.NewRouter(SilentLogger(), "", nil, pinger, NewAuthHandler(t, s), nil, nil, NewUIHandler(t), usersHandler, rbacHandler, configHandler, apiTokensHandler, connectionsHandler, sourcesHandler, savedViewsHandler, servicesHandler, serviceAccountsHandler, guardrailshandler.NewHandler(limitsSvc), routes...)
}

func NewServer(t testing.TB, engine *gin.Engine) (*httptest.Server, *http.Client) {
	t.Helper()
	ts := httptest.NewServer(engine)
	t.Cleanup(ts.Close)

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("testutil: cookiejar: %v", err)
	}
	client := &http.Client{
		Jar: jar,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return ts, client
}

func FindCookie(resp *http.Response, name string) *http.Cookie {
	for _, c := range resp.Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func EnsureCSRFToken(t testing.TB, ts *httptest.Server, client *http.Client) string {
	t.Helper()
	tsURL, _ := url.Parse(ts.URL)
	for _, c := range client.Jar.Cookies(tsURL) {
		if c.Name == auth.CSRFCookieName && c.Value != "" {
			return c.Value
		}
	}
	resp, err := client.Get(ts.URL + "/login")
	if err != nil {
		t.Fatalf("testutil: ensure CSRF token (GET /login): %v", err)
	}
	resp.Body.Close()
	for _, c := range client.Jar.Cookies(tsURL) {
		if c.Name == auth.CSRFCookieName && c.Value != "" {
			return c.Value
		}
	}
	t.Fatalf("testutil: no CSRF cookie set by GET /login")
	return ""
}

func PostForm(t testing.TB, ts *httptest.Server, client *http.Client, path string, form url.Values) (*http.Response, error) {
	t.Helper()
	if form == nil {
		form = url.Values{}
	}
	form.Set(auth.CSRFFormField, EnsureCSRFToken(t, ts, client))
	return client.PostForm(ts.URL+path, form)
}
