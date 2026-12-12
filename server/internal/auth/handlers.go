package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/rolebinding"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
)

const (
	minPasswordLen = 8

	maxPasswordLen = 1024

	maxFormBytes = 64 << 10

	usernameMaxLen = 64
)

type Handler struct {
	store             store.Store
	audit             *audit.Recorder
	logger            *slog.Logger
	tmpl              *template.Template
	cookieCfg         CookieConfig
	githubEnabled     bool
	oidcProviders     []LoginProvider
	forceAuthProvider string
	localLoginPath    string
	allowedLocalUsers map[string]struct{}
	basePath          string
	publicBaseURL     string
	csrfTrusted       []string
	csrfOrigins       csrfOrigins
	limiterKey        []byte
}

func NewHandler(s store.Store, rec *audit.Recorder, logger *slog.Logger, cookieCfg CookieConfig) (*Handler, error) {
	tmpl, err := loadTemplates()
	if err != nil {
		return nil, err
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	return &Handler{store: s, audit: rec, logger: logger, tmpl: tmpl, cookieCfg: cookieCfg, limiterKey: key}, nil
}

type LoginProvider struct {
	Slug       string
	Name       string
	Provider   string
	Icon       string
	ButtonText string

	Forced  bool
	IconURL template.URL
}

func providerIconURL(basePath, icon string) template.URL {
	if common.IsProviderIconData(icon) && common.ValidateProviderIcon(icon) == nil {
		return template.URL(icon) //nolint:gosec
	}
	name := "default"
	if common.IsProviderIconName(icon) {
		name = icon
	}
	return template.URL(common.JoinBasePath(basePath, AssetsURLPrefix+"/providers/"+name+".svg")) //nolint:gosec
}

func (h *Handler) SetProviderUX(githubEnabled bool, oidcProviders []LoginProvider, forceAuthProvider string) {
	h.githubEnabled = githubEnabled
	h.oidcProviders = oidcProviders
	h.forceAuthProvider = forceAuthProvider
}

func (h *Handler) SetLocalLoginPath(p string) {
	h.localLoginPath = p
}

func (h *Handler) SetAllowedLocalUsers(names []string) {
	if len(names) == 0 {
		h.allowedLocalUsers = nil
		return
	}
	allowed := make(map[string]struct{}, len(names))
	for _, n := range names {
		if n = strings.TrimSpace(n); n != "" {
			allowed[n] = struct{}{}
		}
	}
	h.allowedLocalUsers = allowed
}

func (h *Handler) localUserAllowed(ctx context.Context, username string) bool {
	if h.allowedLocalUsers == nil {
		return true
	}
	if _, ok := h.allowedLocalUsers[username]; ok {
		return true
	}
	if n, err := h.store.CountUsers(ctx); err == nil && n == 0 {
		return true
	}
	return false
}

func (h *Handler) SetPublicBaseURL(raw string) {
	h.publicBaseURL = raw
	h.csrfOrigins = newCSRFOrigins(h.publicBaseURL, h.csrfTrusted)
}

func (h *Handler) SetCSRFTrustedOrigins(origins []string) {
	h.csrfTrusted = origins
	h.csrfOrigins = newCSRFOrigins(h.publicBaseURL, h.csrfTrusted)
}

func (h *Handler) SetBasePath(basePath string) {
	h.basePath = basePath
	h.cookieCfg.BasePath = basePath
}

func (h *Handler) url(rel string) string {
	return common.JoinBasePath(h.basePath, rel)
}

func (h *Handler) RegisterRoutes(engine *gin.Engine) {
	engine.GET("/login", h.getLogin)
	engine.POST("/login", h.postLogin)
	engine.POST("/set-password", h.postSetPassword)

	engine.GET("/login/:login_path", h.getLocalLogin)
	engine.POST("/login/:login_path", h.postLocalLogin)
	engine.GET("/logout", h.getLogout)
	engine.POST("/logout", h.postLogout)
	engine.GET("/signup", h.getSignup)
	engine.POST("/signup", h.postSignup)

	if assetsFS, err := AssetsFS(); err == nil {
		engine.StaticFS(AssetsURLPrefix, http.FS(assetsFS))
	}
}

type loginPageData struct {
	BasePath     string
	Username     string
	Next         string
	Error        string
	ErrorDetails string
	CSRFToken    string

	GitHubEnabled bool
	GitHubIconURL template.URL

	OIDCProviders []LoginProvider

	ForceAuthProvider string

	suppressForceProvider bool
}

func (h *Handler) getLocalLogin(c *gin.Context) {
	if !h.localLoginAllowed(c) {
		return
	}
	h.renderLogin(c, http.StatusOK, loginPageData{
		Next:                  SafeNextWithBase(c.Query("next"), h.basePath),
		suppressForceProvider: true,
	})
}

func (h *Handler) postLocalLogin(c *gin.Context) {
	if !h.localLoginAllowed(c) {
		return
	}
	h.postLogin(c)
}

func (h *Handler) localLoginAllowed(c *gin.Context) bool {
	if _, ok := common.UserInfoFromContext(c.Request.Context()); ok {
		c.Redirect(http.StatusSeeOther, h.postAuthPath())
		return false
	}
	n, err := h.store.CountUsers(c.Request.Context())
	if err == nil && n == 0 {
		c.Redirect(http.StatusSeeOther, h.url("/signup"))
		return false
	}
	supplied := c.Param("login_path")
	configured := h.localLoginPath

	if configured == "" || subtle.ConstantTimeCompare([]byte(supplied), []byte(configured)) != 1 {
		c.Redirect(http.StatusSeeOther, h.url("/login"))
		return false
	}
	return true
}

func (h *Handler) getLogin(c *gin.Context) {
	if _, ok := common.UserInfoFromContext(c.Request.Context()); ok {
		c.Redirect(http.StatusSeeOther, h.postAuthPath())
		return
	}

	n, err := h.store.CountUsers(c.Request.Context())
	if err == nil && n == 0 {
		c.Redirect(http.StatusSeeOther, h.url("/signup"))
		return
	}
	h.renderLogin(c, http.StatusOK, loginPageData{
		Next: SafeNextWithBase(c.Query("next"), h.basePath),
	})
}

func (h *Handler) postLogin(c *gin.Context) {
	limitFormBody(c)
	if err := c.Request.ParseForm(); err != nil {
		h.renderLogin(c, http.StatusBadRequest, loginPageData{Error: "invalid form submission"})
		return
	}
	username := strings.TrimSpace(c.Request.PostFormValue("username"))
	password := c.Request.PostFormValue("password")
	next := SafeNextWithBase(c.Request.PostFormValue("next"), h.basePath)

	release, ok := h.admitAttempt(c, username)
	if !ok {
		return
	}
	defer release()

	if username == "" || password == "" || len(username) > usernameMaxLen || len(password) > maxPasswordLen {
		h.logAuthFailure(c, username, "", reasonMalformedInput)
		h.renderLogin(c, http.StatusUnauthorized, loginPageData{
			Username: username, Next: next, Error: "invalid credentials",
		})
		return
	}

	ctx := c.Request.Context()

	if !h.localUserAllowed(ctx, username) {
		VerifyDummy(password)
		h.rejectCredential(c, username, reasonNotAllowed)
		h.renderLogin(c, http.StatusUnauthorized, loginPageData{
			Username: username, Next: next, Error: "invalid credentials",
		})
		return
	}

	user, err := h.store.GetUserByUsername(ctx, username)
	switch {
	case errors.Is(err, store.ErrNotFound):

		VerifyDummy(password)
		h.rejectCredential(c, username, reasonUnknownUser)
		h.renderLogin(c, http.StatusUnauthorized, loginPageData{
			Username: username, Next: next, Error: "invalid credentials",
		})
		return
	case err != nil:
		h.logger.LogAttrs(ctx, slog.LevelError, "login: lookup failed",
			slog.String("error", err.Error()))
		h.logAuthFailure(c, username, "", reasonLookupFailed)
		h.renderLogin(c, http.StatusInternalServerError, loginPageData{
			Username: username, Next: next, Error: "internal error, please try again",
		})
		return
	}

	if !user.IsActive {
		VerifyDummy(password)
		h.rejectUser(c, user, reasonInactiveUser)
		h.renderLogin(c, http.StatusUnauthorized, loginPageData{
			Username: username, Next: next, Error: "invalid credentials",
		})
		return
	}

	if user.PasswordHash == nil {
		if user.InviteCodeHash != nil && user.InviteExpiresAt != nil &&
			VerifyInviteCode(*user.InviteCodeHash, *user.InviteExpiresAt, password) {
			h.renderSetPassword(c, http.StatusOK, setPasswordPageData{
				Username: username, Code: password, Next: next,
			})
			return
		}
		VerifyDummy(password)
		h.rejectUser(c, user, reasonBadInviteCode)
		h.renderLogin(c, http.StatusUnauthorized, loginPageData{
			Username: username, Next: next, Error: "invalid credentials",
		})
		return
	}

	ok, verifyErr := Verify(*user.PasswordHash, password)
	if verifyErr != nil {
		h.logger.LogAttrs(ctx, slog.LevelWarn, "login: password verify error",
			slog.Int64("user_id", user.ID), slog.String("error", verifyErr.Error()))
	}
	if !ok {
		h.rejectUser(c, user, reasonBadPassword)
		h.renderLogin(c, http.StatusUnauthorized, loginPageData{
			Username: username, Next: next, Error: "invalid credentials",
		})
		return
	}

	var sess store.Session
	err = audit.InTx(ctx, h.store, func(tx store.Store) error {
		if err := tx.LockUser(ctx, user.ID); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return errCredentialsChanged
			}
			return err
		}
		current, err := tx.GetUserByID(ctx, user.ID)
		if err != nil {
			return err
		}
		if !current.IsActive || current.PasswordHash == nil || *current.PasswordHash != *user.PasswordHash {
			return errCredentialsChanged
		}
		sess, err = SignIn(ctx, h.audit, tx, current, store.ProviderLocal)
		return err
	})
	if errors.Is(err, errCredentialsChanged) {
		h.rejectUser(c, user, reasonCredentialsChanged)
		h.renderLogin(c, http.StatusUnauthorized, loginPageData{
			Username: username, Next: next, Error: "invalid credentials",
		})
		return
	}
	if err != nil {
		h.logger.LogAttrs(ctx, slog.LevelError, "login: create session",
			slog.String("error", err.Error()))
		h.renderLogin(c, http.StatusInternalServerError, loginPageData{
			Username: username, Next: next, Error: "internal error, please try again",
		})
		return
	}

	h.clearUserAttempts(c, username)
	h.logAuthSuccess(c, user.ID, username)

	setSessionCookie(c, h.cookieCfg, sess.ID, sessionLifetime)
	c.Redirect(http.StatusSeeOther, next)
}

type setPasswordPageData struct {
	BasePath string
	Username string

	Code string

	Next      string
	Error     string
	CSRFToken string
}

func (h *Handler) renderSetPassword(c *gin.Context, status int, data setPasswordPageData) {
	if data.CSRFToken == "" {
		data.CSRFToken = CSRFToken(c)
	}
	data.BasePath = h.basePath
	h.renderTemplate(c, status, "set_password.html", data)
}

func (h *Handler) postSetPassword(c *gin.Context) {
	limitFormBody(c)
	if err := c.Request.ParseForm(); err != nil {
		h.renderSetPassword(c, http.StatusBadRequest, setPasswordPageData{Error: "invalid form submission"})
		return
	}
	username := strings.TrimSpace(c.Request.PostFormValue("username"))
	code := c.Request.PostFormValue("code")
	newPassword := c.Request.PostFormValue("new_password")
	confirmPassword := c.Request.PostFormValue("confirm_password")
	next := SafeNextWithBase(c.Request.PostFormValue("next"), h.basePath)

	release, ok := h.admitAttempt(c, username)
	if !ok {
		return
	}
	defer release()

	invalidInvite := setPasswordPageData{
		Error: "this invite is no longer valid, ask an admin for a new one",
	}

	if username == "" || code == "" {
		h.renderSetPassword(c, http.StatusBadRequest, invalidInvite)
		return
	}

	if newPassword != confirmPassword {
		h.renderSetPassword(c, http.StatusBadRequest, setPasswordPageData{
			Username: username, Code: code, Next: next, Error: "passwords do not match",
		})
		return
	}
	if l := len(newPassword); l < minPasswordLen || l > maxPasswordLen {
		h.renderSetPassword(c, http.StatusBadRequest, setPasswordPageData{
			Username: username, Code: code, Next: next,
			Error: fmt.Sprintf("password must be between %d and %d characters", minPasswordLen, maxPasswordLen),
		})
		return
	}

	ctx := c.Request.Context()

	if !h.localUserAllowed(ctx, username) {
		h.rejectCredential(c, username, reasonNotAllowed)
		h.renderSetPassword(c, http.StatusUnauthorized, invalidInvite)
		return
	}

	user, err := h.store.GetUserByUsername(ctx, username)
	if err != nil {
		h.rejectCredential(c, username, reasonUnknownUser)
		h.renderSetPassword(c, http.StatusUnauthorized, invalidInvite)
		return
	}

	if !user.IsActive || user.PasswordHash != nil || user.InviteCodeHash == nil || user.InviteExpiresAt == nil ||
		!VerifyInviteCode(*user.InviteCodeHash, *user.InviteExpiresAt, code) {
		h.rejectUser(c, user, reasonBadInviteCode)
		h.renderSetPassword(c, http.StatusUnauthorized, invalidInvite)
		return
	}

	hash, err := Hash(newPassword)
	if err != nil {
		h.logger.LogAttrs(ctx, slog.LevelError, "set-password: hash failed", slog.String("error", err.Error()))
		h.renderSetPassword(c, http.StatusInternalServerError, setPasswordPageData{
			Username: username, Code: code, Next: next, Error: "internal error, please try again",
		})
		return
	}

	var sess store.Session
	err = audit.InTx(ctx, h.store, func(tx store.Store) error {
		if err := tx.RedeemUserInvite(ctx, user.ID, *user.InviteCodeHash, hash); err != nil {
			return err
		}
		if _, err := h.audit.Record(ctx, tx, audit.Event{
			Action: audit.UserInviteRedeem, Actor: audit.AnonymousActor(), Target: UserTarget(user),
		}); err != nil {
			return err
		}
		sess, err = SignIn(ctx, h.audit, tx, user, store.ProviderLocal)
		return err
	})
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			h.renderSetPassword(c, http.StatusUnauthorized, invalidInvite)
			return
		}
		h.logger.LogAttrs(ctx, slog.LevelError, "set-password: redeem failed", slog.String("error", err.Error()))
		h.renderSetPassword(c, http.StatusInternalServerError, setPasswordPageData{
			Username: username, Code: code, Next: next, Error: "internal error, please try again",
		})
		return
	}

	setSessionCookie(c, h.cookieCfg, sess.ID, sessionLifetime)
	c.Redirect(http.StatusSeeOther, next)
}

func (h *Handler) getLogout(c *gin.Context) {
	h.renderTemplate(c, http.StatusOK, "logout.html", logoutPageData{
		BasePath:  h.basePath,
		CSRFToken: CSRFToken(c),
	})
}

func (h *Handler) postLogout(c *gin.Context) {
	if ck, err := c.Cookie(h.cookieCfg.SessionCookie()); err == nil && ck != "" {
		if delErr := h.signOut(c.Request.Context(), ck); delErr != nil {
			h.logger.LogAttrs(c.Request.Context(), slog.LevelWarn,
				"logout: delete session", slog.String("error", delErr.Error()))
		}
	}
	clearSessionCookie(c, h.cookieCfg)
	c.Redirect(http.StatusSeeOther, h.url("/login"))
}

func (h *Handler) signOut(ctx context.Context, key string) error {
	id := common.HashSecret(key)
	_, u, err := h.store.GetSessionWithUser(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return audit.InTx(ctx, h.store, func(tx store.Store) error {
		n, err := tx.EndSession(ctx, id)
		if err != nil || n == 0 {
			return err
		}
		_, err = h.audit.Record(ctx, tx, audit.Event{
			Action: audit.UserLogout, Actor: audit.UserActor(u.ID, u.Username), Target: UserTarget(u),
		})
		return err
	})
}

type signupPageData struct {
	BasePath  string
	Username  string
	Error     string
	CSRFToken string
}

type logoutPageData struct {
	BasePath  string
	CSRFToken string
}

func (h *Handler) getSignup(c *gin.Context) {
	if _, ok := common.UserInfoFromContext(c.Request.Context()); ok {
		c.Redirect(http.StatusSeeOther, h.postAuthPath())
		return
	}
	allowed, err := h.signupAllowed(c)
	if err != nil {
		return
	}
	if !allowed {
		h.renderSignupDisabled(c)
		return
	}
	h.renderSignup(c, http.StatusOK, signupPageData{})
}

func (h *Handler) postSignup(c *gin.Context) {
	limitFormBody(c)

	allowed, err := h.signupAllowed(c)
	if err != nil {
		return
	}
	if !allowed {
		h.renderSignupDisabled(c)
		return
	}

	if err := c.Request.ParseForm(); err != nil {
		h.renderSignup(c, http.StatusBadRequest, signupPageData{Error: "invalid form submission"})
		return
	}
	username := strings.TrimSpace(c.Request.PostFormValue("username"))
	password := c.Request.PostFormValue("password")

	release, ok := h.admitAttempt(c, "")
	if !ok {
		return
	}
	defer release()

	if username == "" || password == "" {
		h.renderSignup(c, http.StatusBadRequest, signupPageData{
			Username: username, Error: "username and password are required",
		})
		return
	}
	if len(username) > usernameMaxLen {
		h.renderSignup(c, http.StatusBadRequest, signupPageData{
			Error: fmt.Sprintf("username must be at most %d characters", usernameMaxLen),
		})
		return
	}
	if len(password) < minPasswordLen {
		h.renderSignup(c, http.StatusBadRequest, signupPageData{
			Username: username, Error: fmt.Sprintf("password must be at least %d characters", minPasswordLen),
		})
		return
	}
	if len(password) > maxPasswordLen {
		h.renderSignup(c, http.StatusBadRequest, signupPageData{
			Username: username, Error: fmt.Sprintf("password must be at most %d characters", maxPasswordLen),
		})
		return
	}

	hash, err := Hash(password)
	if err != nil {
		h.logger.LogAttrs(c.Request.Context(), slog.LevelError, "signup: hash",
			slog.String("error", err.Error()))
		h.renderSignup(c, http.StatusInternalServerError, signupPageData{
			Username: username, Error: "internal error, please try again",
		})
		return
	}

	ctx := c.Request.Context()
	var sess store.Session
	err = audit.InTx(ctx, h.store, func(tx store.Store) error {
		user, err := tx.CreateFirstUser(ctx, store.CreateUserParams{
			Username:     username,
			Provider:     store.ProviderLocal,
			PasswordHash: &hash,
			IsActive:     true,
		})
		if err != nil {
			return err
		}
		const reason = "first user sign-up"
		if err := h.audit.Change(ctx, tx, audit.Event{
			Action: audit.UserCreate, Reason: reason, Actor: audit.SystemActor(), Target: UserTarget(user),
		}, nil, map[string]any{"username": user.Username, "provider": store.ProviderLocal, "is_active": true}); err != nil {
			return err
		}
		if err := rolebinding.JoinWithGlobalRole(ctx, h.audit, tx, audit.SystemActor(), UserSubject(user),
			rbac.AdminGroupSlug, rbac.RoleGlobalAdmin, reason); err != nil {
			return err
		}
		sess, err = SignIn(ctx, h.audit, tx, user, store.ProviderLocal)
		return err
	})
	if err != nil {
		if errors.Is(err, store.ErrFirstUserExists) {
			h.renderSignupDisabled(c)
			return
		}

		if errors.Is(err, store.ErrUsernameTaken) {
			h.renderSignup(c, http.StatusBadRequest, signupPageData{
				Username: username, Error: "username is already in use",
			})
			return
		}
		h.logger.LogAttrs(ctx, slog.LevelError, "signup: create user",
			slog.String("error", err.Error()))
		h.renderSignup(c, http.StatusInternalServerError, signupPageData{
			Username: username, Error: "internal error, please try again",
		})
		return
	}
	setSessionCookie(c, h.cookieCfg, sess.ID, sessionLifetime)
	c.Redirect(http.StatusSeeOther, h.postAuthPath())
}

func (h *Handler) signupAllowed(c *gin.Context) (bool, error) {
	n, err := h.store.CountUsers(c.Request.Context())
	if err != nil {
		h.logger.LogAttrs(c.Request.Context(), slog.LevelError, "signup: count users",
			slog.String("error", err.Error()))
		c.String(http.StatusInternalServerError, "internal error")
		return false, err
	}
	return n == 0, nil
}

func limitFormBody(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxFormBytes)
}

func (h *Handler) renderLogin(c *gin.Context, status int, data loginPageData) {
	if data.CSRFToken == "" {
		data.CSRFToken = CSRFToken(c)
	}

	data.BasePath = h.basePath
	data.GitHubEnabled = h.githubEnabled
	if data.suppressForceProvider {
		data.ForceAuthProvider = ""
	} else {
		data.ForceAuthProvider = h.forceAuthProvider
	}
	data.GitHubIconURL = providerIconURL(h.basePath, "github")
	data.OIDCProviders = make([]LoginProvider, len(h.oidcProviders))
	for i, p := range h.oidcProviders {
		p.Forced = data.ForceAuthProvider == p.Provider
		p.IconURL = providerIconURL(h.basePath, p.Icon)
		if p.ButtonText == "" {
			p.ButtonText = "Sign in with " + p.Name
		}
		data.OIDCProviders[i] = p
	}
	h.renderTemplate(c, status, "login.html", data)
}

func (h *Handler) renderSignup(c *gin.Context, status int, data signupPageData) {
	if data.CSRFToken == "" {
		data.CSRFToken = CSRFToken(c)
	}
	data.BasePath = h.basePath
	h.renderTemplate(c, status, "signup.html", data)
}

func (h *Handler) renderSignupDisabled(c *gin.Context) {
	h.renderTemplate(c, http.StatusForbidden, "signup_disabled.html", signupPageData{BasePath: h.basePath})
}

func (h *Handler) renderTemplate(c *gin.Context, status int, name string, data any) {
	c.Status(status)
	c.Header("Content-Type", "text/html; charset=utf-8")
	if err := h.tmpl.ExecuteTemplate(c.Writer, name, data); err != nil {
		h.logger.LogAttrs(c.Request.Context(), slog.LevelError,
			"auth: template exec failed", slog.String("name", name), slog.String("error", err.Error()))
	}
}

func (h *Handler) postAuthPath() string {
	return common.JoinBasePath(h.basePath, DefaultPostAuthPath)
}
