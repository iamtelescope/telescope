package github

import (
	"crypto/rand"
	"encoding/base64"
	"log/slog"
	"net/http"
	"time"

	"golang.org/x/oauth2"
	githuboauth "golang.org/x/oauth2/github"

	"github.com/iamtelescope/telescope/internal/auth"
	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/store"
)

const ProviderName = "github"

const (
	StateCookieName = "telescope_oauth_state"

	stateCookiePathRel = "/login/github"

	stateLifetime = 10 * time.Minute

	stateRandBytes = 32

	scopeReadUser = "read:user"

	scopeReadOrg = "read:org"
)

type Config struct {
	Audit         *audit.Recorder
	ClientID      string
	ClientSecret  string
	Organizations []string
	DefaultGroup  string

	RedirectURL string

	BasePath string

	Endpoint oauth2.Endpoint

	APIBaseURL string

	RenderError auth.ErrorRenderer
}

type Handler struct {
	store     store.Store
	audit     *audit.Recorder
	logger    *slog.Logger
	oauthCfg  *oauth2.Config
	cookieCfg auth.CookieConfig
	orgs      []string
	defGroup  string
	statePath string
	basePath  string
	apiBase   string
	httpc     *http.Client
	render    auth.ErrorRenderer
}

func NewHandler(cfg Config, s store.Store, logger *slog.Logger, cookieCfg auth.CookieConfig) *Handler {
	endpoint := cfg.Endpoint
	if endpoint.AuthURL == "" {
		endpoint = githuboauth.Endpoint
	}
	apiBase := cfg.APIBaseURL
	if apiBase == "" {
		apiBase = "https://api.github.com"
	}
	scopes := []string{scopeReadUser}
	if len(cfg.Organizations) > 0 {
		scopes = append(scopes, scopeReadOrg)
	}
	return &Handler{
		store:  s,
		audit:  cfg.Audit,
		logger: logger,
		oauthCfg: &oauth2.Config{
			ClientID:     cfg.ClientID,
			ClientSecret: cfg.ClientSecret,
			RedirectURL:  cfg.RedirectURL,
			Endpoint:     endpoint,
			Scopes:       scopes,
		},
		cookieCfg: cookieCfg,
		orgs:      append([]string(nil), cfg.Organizations...),
		defGroup:  cfg.DefaultGroup,
		statePath: common.JoinBasePath(cfg.BasePath, stateCookiePathRel),
		basePath:  cfg.BasePath,
		apiBase:   apiBase,
		render:    cfg.RenderError,
		httpc: &http.Client{
			Timeout: githubAPITimeout,

			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

func (h *Handler) Scopes() []string {
	return append([]string(nil), h.oauthCfg.Scopes...)
}

func newStateValue() (string, error) {
	b := make([]byte, stateRandBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func (h *Handler) setStateCookie(w http.ResponseWriter, value string) {
	http.SetCookie(w, &http.Cookie{
		Name:     h.cookieCfg.Name(StateCookieName),
		Value:    value,
		Path:     h.cookieCfg.Path(h.statePath),
		MaxAge:   int(stateLifetime.Seconds()),
		HttpOnly: true,
		Secure:   h.cookieCfg.Secure,
		SameSite: http.SameSiteLaxMode,
	})
}

func (h *Handler) clearStateCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     h.cookieCfg.Name(StateCookieName),
		Value:    "",
		Path:     h.cookieCfg.Path(h.statePath),
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   h.cookieCfg.Secure,
		SameSite: http.SameSiteLaxMode,
		Expires:  time.Unix(0, 0),
	})
}

func (h *Handler) postAuthPath() string {
	return common.JoinBasePath(h.basePath, auth.DefaultPostAuthPath)
}
