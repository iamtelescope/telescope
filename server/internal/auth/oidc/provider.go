package oidc

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	gooidc "github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/iamtelescope/telescope/internal/auth"
	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/store"
)

const ProviderPrefix = "oidc:"

func ProviderName(slug string) string { return ProviderPrefix + slug }

const (
	startPathPrefix = "/login/oidc/"

	stateLifetime = 10 * time.Minute

	stateRandBytes = 32

	providerHTTPTimeout = 10 * time.Second
)

func StartPath(slug string) string { return startPathPrefix + slug }

func CallbackPath(slug string) string { return startPathPrefix + slug + "/callback" }

var defaultScopes = []string{gooidc.ScopeOpenID, "profile", "email"}

type Config struct {
	Audit *audit.Recorder

	Slug string
	Name string

	ClientID     string
	ClientSecret string

	IssuerURL string

	RedirectURL string

	Scopes []string

	PKCE bool

	DefaultGroup string

	UsernameClaim string

	RequiredClaims map[string][]string

	GroupsClaim  string
	GroupMapping map[string]string

	BasePath string

	RenderError auth.ErrorRenderer
}

type Handler struct {
	store     store.Store
	logger    *slog.Logger
	cfg       Config
	cookieCfg auth.CookieConfig
	httpc     *http.Client

	callbackPath string

	cookiePath string

	stateCookie string
	pkceCookie  string
	nonceCookie string

	mu       sync.Mutex
	oauthCfg *oauth2.Config
	verifier *gooidc.IDTokenVerifier
}

func NewHandler(cfg Config, s store.Store, logger *slog.Logger, cookieCfg auth.CookieConfig) *Handler {
	if cfg.ClientID == "" || cfg.Slug == "" {
		return nil
	}
	if len(cfg.Scopes) == 0 {
		cfg.Scopes = append([]string(nil), defaultScopes...)
	}
	if cfg.Name == "" {
		cfg.Name = cfg.Slug
	}
	callbackPath := CallbackPath(cfg.Slug)
	cookiePath := common.JoinBasePath(cfg.BasePath, StartPath(cfg.Slug))
	if u, err := url.Parse(cfg.RedirectURL); err == nil && u.Path != "" && u.Path != common.JoinBasePath(cfg.BasePath, callbackPath) {
		callbackPath = strings.TrimPrefix(u.Path, cfg.BasePath)
		cookiePath = common.CookiePath(cfg.BasePath)
	}
	return &Handler{
		store:        s,
		logger:       logger.With(slog.String("provider", ProviderName(cfg.Slug))),
		cfg:          cfg,
		cookieCfg:    cookieCfg,
		callbackPath: callbackPath,
		cookiePath:   cookieCfg.Path(cookiePath),
		stateCookie:  cookieCfg.Name("telescope_oidc_" + cfg.Slug + "_state"),
		pkceCookie:   cookieCfg.Name("telescope_oidc_" + cfg.Slug + "_pkce"),
		nonceCookie:  cookieCfg.Name("telescope_oidc_" + cfg.Slug + "_nonce"),
		httpc: &http.Client{
			Timeout: providerHTTPTimeout,

			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

func (h *Handler) Slug() string { return h.cfg.Slug }

func (h *Handler) Name() string { return h.cfg.Name }

func (h *Handler) CallbackRoute() string { return h.callbackPath }

func (h *Handler) StateCookieName() string { return h.stateCookie }

func (h *Handler) PKCECookieName() string { return h.pkceCookie }

func (h *Handler) NonceCookieName() string { return h.nonceCookie }

func (h *Handler) initProvider(ctx context.Context) (*oauth2.Config, *gooidc.IDTokenVerifier, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.oauthCfg != nil && h.verifier != nil {
		return h.oauthCfg, h.verifier, nil
	}

	provider, err := gooidc.NewProvider(gooidc.ClientContext(ctx, h.httpc), h.cfg.IssuerURL)
	if err != nil {
		return nil, nil, fmt.Errorf("oidc discovery (%s): %w", h.cfg.IssuerURL, err)
	}
	if err := requireSecureEndpoints(h.cfg.IssuerURL, provider); err != nil {
		return nil, nil, err
	}

	h.oauthCfg = &oauth2.Config{
		ClientID:     h.cfg.ClientID,
		ClientSecret: h.cfg.ClientSecret,
		RedirectURL:  h.cfg.RedirectURL,
		Endpoint:     provider.Endpoint(),
		Scopes:       append([]string(nil), h.cfg.Scopes...),
	}
	h.verifier = provider.Verifier(&gooidc.Config{ClientID: h.cfg.ClientID})
	return h.oauthCfg, h.verifier, nil
}

type discoveryEndpoints struct {
	Authorization string `json:"authorization_endpoint"`
	Token         string `json:"token_endpoint"`
	JWKS          string `json:"jwks_uri"`
	UserInfo      string `json:"userinfo_endpoint"`
}

func requireSecureEndpoints(issuer string, provider *gooidc.Provider) error {
	iu, err := url.Parse(issuer)
	if err != nil {
		return fmt.Errorf("oidc issuer %q: %w", issuer, err)
	}
	if iu.Scheme != "https" {
		return nil
	}
	var doc discoveryEndpoints
	if err := provider.Claims(&doc); err != nil {
		return fmt.Errorf("oidc discovery (%s): read the endpoints: %w", issuer, err)
	}
	for _, e := range []struct {
		name, value string
		optional    bool
	}{
		{"authorization_endpoint", doc.Authorization, false},
		{"token_endpoint", doc.Token, false},
		{"jwks_uri", doc.JWKS, false},
		{"userinfo_endpoint", doc.UserInfo, true},
	} {
		if e.value == "" && e.optional {
			continue
		}
		u, err := url.Parse(e.value)
		if err != nil || u.Scheme != "https" || u.Host == "" {
			return fmt.Errorf("oidc discovery (%s): %s %q is not an https URL; an https issuer must not send the client secret or take its keys over plain http", issuer, e.name, e.value)
		}
	}
	return nil
}

func (h *Handler) Scopes() []string {
	return append([]string(nil), h.cfg.Scopes...)
}

func newStateValue() (string, error) {
	b := make([]byte, stateRandBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func (h *Handler) setFlowCookie(w http.ResponseWriter, name, value string) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     h.cookiePath,
		MaxAge:   int(stateLifetime.Seconds()),
		HttpOnly: true,
		Secure:   h.cookieCfg.Secure,
		SameSite: http.SameSiteLaxMode,
	})
}

func (h *Handler) clearFlowCookie(w http.ResponseWriter, name string) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    "",
		Path:     h.cookiePath,
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   h.cookieCfg.Secure,
		SameSite: http.SameSiteLaxMode,
		Expires:  time.Unix(0, 0),
	})
}

func (h *Handler) postAuthPath() string {
	return common.JoinBasePath(h.cfg.BasePath, auth.DefaultPostAuthPath)
}
