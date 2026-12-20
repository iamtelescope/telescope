package config

import (
	"bytes"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/crypto"
)

const DriverPostgres = "postgres"

type Config struct {
	HTTP        HTTPConfig        `yaml:"http"`
	GRPC        GRPCConfig        `yaml:"grpc"`
	Database    DatabaseConfig    `yaml:"database"`
	Auth        AuthConfig        `yaml:"auth"`
	Frontend    FrontendConfig    `yaml:"frontend"`
	Limits      LimitsConfig      `yaml:"limits"`
	Encryption  EncryptionConfig  `yaml:"encryption"`
	Datasources DatasourcesConfig `yaml:"datasources"`
	Audit       AuditConfig       `yaml:"audit"`
	MCP         MCPConfig         `yaml:"mcp"`
	OAuth       *OAuthConfig      `yaml:"oauth"`
	Tail        TailConfig        `yaml:"tail"`
	Privacy     PrivacyConfig     `yaml:"privacy"`
	Log         LogConfig         `yaml:"log"`
	Ops         OpsConfig         `yaml:"ops"`
}

type EncryptionConfig struct {
	Provider string                `yaml:"provider"`
	Local    LocalEncryptionConfig `yaml:"local"`
}

type LocalEncryptionConfig struct {
	Key crypto.Secret `yaml:"key"`
}

type LimitsConfig struct {
	MaxSavedViewsPerUser int `yaml:"max_saved_views_per_user"`
}

type FrontendConfig struct {
	GitHubURL     string `yaml:"github_url"`
	ShowGitHubURL *bool  `yaml:"show_github_url"`
	DocsURL       string `yaml:"docs_url"`
	ShowDocsURL   *bool  `yaml:"show_docs_url"`
	BaseURL       string `yaml:"base_url"`
}

const (
	defaultFrontendGitHubURL = "https://github.com/iamtelescope/telescope"
	defaultFrontendDocsURL   = "https://docs.iamtelescope.net"
)

func (f *FrontendConfig) applyDefaults() {
	if f.GitHubURL == "" {
		f.GitHubURL = defaultFrontendGitHubURL
	}
	if f.DocsURL == "" {
		f.DocsURL = defaultFrontendDocsURL
	}
	if f.ShowGitHubURL == nil {
		v := false
		f.ShowGitHubURL = &v
	}
	if f.ShowDocsURL == nil {
		v := true
		f.ShowDocsURL = &v
	}
}

type AuthConfig struct {
	Providers         AuthProvidersConfig `yaml:"providers"`
	ForceAuthProvider string              `yaml:"force_auth_provider"`
	LocalLoginPath    string              `yaml:"local_login_path"`
	AllowedLocalUsers []string            `yaml:"allowed_local_users"`
}

type AuthProvidersConfig struct {
	GitHub GitHubProviderConfig `yaml:"github"`
	OIDC   []OIDCProviderConfig `yaml:"oidc"`
}

type GitHubProviderConfig struct {
	Enabled       bool     `yaml:"enabled"`
	ClientID      string   `yaml:"client_id"`
	Secret        string   `yaml:"secret"`
	Organizations []string `yaml:"organizations"`
	DefaultGroup  string   `yaml:"default_group"`
}

type OIDCProviderConfig struct {
	Slug                string `yaml:"slug"`
	Name                string `yaml:"name"`
	IssuerURL           string `yaml:"issuer_url"`
	ClientID            string `yaml:"client_id"`
	ClientSecret        string `yaml:"client_secret"`
	Scope               string `yaml:"scope"`
	PKCEEnabled         *bool  `yaml:"pkce_enabled"`
	RedirectURI         string `yaml:"redirect_uri"`
	DefaultGroup        string `yaml:"default_group"`
	Icon                string `yaml:"icon"`
	ButtonText          string `yaml:"button_text"`
	UsernameClaim       string `yaml:"username_claim"`
	AllowInsecureIssuer bool   `yaml:"allow_insecure_issuer"`

	RequiredClaims map[string][]string `yaml:"required_claims"`
	GroupsClaim    string              `yaml:"groups_claim"`
	GroupMapping   map[string]string   `yaml:"group_mapping"`
}

const OIDCProviderPrefix = "oidc:"

func (o OIDCProviderConfig) PKCE() bool {
	return o.PKCEEnabled == nil || *o.PKCEEnabled
}

func (o OIDCProviderConfig) ProviderName() string {
	return OIDCProviderPrefix + o.Slug
}

func (o OIDCProviderConfig) DisplayName() string {
	if strings.TrimSpace(o.Name) != "" {
		return o.Name
	}
	return o.Slug
}

const maxButtonTextRunes = 60

func (o OIDCProviderConfig) ButtonLabel() string {
	if o.ButtonText != "" {
		return o.ButtonText
	}
	return "Sign in with " + o.DisplayName()
}

func (o OIDCProviderConfig) IconName() string {
	if o.Icon != "" {
		return o.Icon
	}
	if common.IsProviderIconName(o.Slug) {
		return o.Slug
	}
	return ""
}

type HTTPConfig struct {
	Addr           string        `yaml:"addr"`
	PublicBaseURL  string        `yaml:"public_base_url"`
	TrustedProxies []string      `yaml:"trusted_proxies"`
	ShutdownDelay  time.Duration `yaml:"shutdown_delay"`
	FrameAncestors []string      `yaml:"frame_ancestors"`

	CSRFTrustedOrigins []string `yaml:"csrf_trusted_origins"`
}

const DefaultGRPCAddr = ":9900"

type GRPCConfig struct {
	Addr                   *string       `yaml:"addr"`
	TLS                    GRPCTLSConfig `yaml:"tls"`
	PublicURL              string        `yaml:"public_url"`
	AllowInsecurePublicURL bool          `yaml:"allow_insecure_public_url"`
}

type GRPCTLSConfig struct {
	CertFile string `yaml:"cert_file"`
	KeyFile  string `yaml:"key_file"`
}

func (g GRPCConfig) ListenAddr() string {
	if g.Addr == nil {
		return DefaultGRPCAddr
	}
	return *g.Addr
}

func (g GRPCConfig) TLSEnabled() bool {
	return g.TLS.CertFile != ""
}

func (g GRPCConfig) validate(httpAddr string) error {
	if (g.TLS.CertFile == "") != (g.TLS.KeyFile == "") {
		return errors.New("grpc.tls.cert_file and grpc.tls.key_file must be set together")
	}
	addr := g.ListenAddr()
	if addr != "" && addr == httpAddr {
		return fmt.Errorf("grpc.addr %q is the same as http.addr", addr)
	}
	return g.validatePublicURL()
}

func (g GRPCConfig) validatePublicURL() error {
	if g.PublicURL == "" {
		if g.AllowInsecurePublicURL {
			return errors.New("grpc.allow_insecure_public_url is set, but grpc.public_url is not")
		}
		return nil
	}
	u, err := url.Parse(g.PublicURL)
	if err != nil || u.Host == "" || u.Hostname() == "" {
		return fmt.Errorf("grpc.public_url %q is not a URL; use the form https://host:port", g.PublicURL)
	}
	if u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("grpc.public_url %q must be a scheme, a host and a port only", g.PublicURL)
	}
	switch {
	case u.Scheme == "https":
	case u.Scheme == "http" && (isLoopbackHost(u.Hostname()) || g.AllowInsecurePublicURL):
	case u.Scheme == "http":
		return fmt.Errorf("grpc.public_url %q uses http on a host that is not loopback: set grpc.allow_insecure_public_url=true "+
			"to allow it, which sends every token to the gRPC API in the clear", g.PublicURL)
	default:
		return fmt.Errorf("grpc.public_url %q must be an https:// or http:// URL", g.PublicURL)
	}
	return nil
}

func (g GRPCConfig) InsecurePublicURL() bool {
	u, err := url.Parse(g.PublicURL)
	return err == nil && u.Scheme == "http" && !isLoopbackHost(u.Hostname())
}

type DatabaseConfig struct {
	Host    string             `yaml:"host"`
	Port    int                `yaml:"port"`
	User    string             `yaml:"user"`
	Name    string             `yaml:"name"`
	SSLMode string             `yaml:"sslmode"`
	Pool    DatabasePoolConfig `yaml:"pool"`
}

type DatabasePoolConfig struct {
	MaxConns int `yaml:"max_conns"`
}

func (c Config) BuildDSN(password string) string {
	return c.Database.buildDSN(password)
}

func (p DatabaseConfig) buildDSN(password string) string {
	u := &url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(p.User, password),
		Host:   fmt.Sprintf("%s:%d", p.Host, p.Port),
		Path:   "/" + p.Name,
	}
	q := u.Query()
	if p.SSLMode != "" {
		q.Set("sslmode", p.SSLMode)
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func expandEnvTags(data []byte) ([]byte, error) {
	if !bytes.Contains(data, []byte("!env")) {
		return data, nil
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	if err := resolveEnvNodes(&doc); err != nil {
		return nil, err
	}
	return yaml.Marshal(&doc)
}

func resolveEnvNodes(n *yaml.Node) error {
	if n.Tag == "!env" {
		if n.Kind != yaml.ScalarNode {
			return fmt.Errorf("!env tag on a non-scalar node (line %d)", n.Line)
		}
		name := strings.TrimSpace(n.Value)
		if name == "" {
			return fmt.Errorf("!env tag with an empty variable name (line %d)", n.Line)
		}
		n.Value = os.Getenv(name)
		n.Tag = "!!str"
	}
	for _, c := range n.Content {
		if err := resolveEnvNodes(c); err != nil {
			return err
		}
	}
	return nil
}

func Load(path string) (Config, error) {
	if path == "" {
		path = os.Getenv("TELESCOPE_CONFIG_FILE")
	}
	if path == "" {
		return Config{}, errors.New("config path is empty and TELESCOPE_CONFIG_FILE is unset")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read config %s: %w", path, err)
	}

	data, err = expandEnvTags(data)
	if err != nil {
		return Config{}, fmt.Errorf("parse config %s: %w", path, err)
	}

	if err := rejectRemovedKeys(data); err != nil {
		return Config{}, fmt.Errorf("parse config %s: %w", path, err)
	}
	schemaErr := validateAgainstSchema(data)
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var cfg Config
	if err := dec.Decode(&cfg); err != nil {
		if schemaErr != nil {
			err = schemaErr
		}
		return Config{}, fmt.Errorf("parse config %s: %w", path, err)
	}
	if err := cfg.resolveOAuth(); err != nil {
		return Config{}, fmt.Errorf("validate config %s: %w", path, err)
	}
	cfg.OAuth.applyDefaults()
	cfg.Tail.applyDefaults()
	cfg.Frontend.applyDefaults()
	cfg.Datasources.applyDefaults()
	cfg.Audit.applyDefaults()
	cfg.MCP.applyDefaults()
	cfg.Privacy.applyDefaults()
	cfg.Log.applyDefaults()
	if err := cfg.validate(); err != nil {
		return Config{}, fmt.Errorf("validate config %s: %w", path, err)
	}
	if schemaErr != nil {
		return Config{}, fmt.Errorf("validate config %s: %w", path, schemaErr)
	}
	return cfg, nil
}

func (c Config) validate() error {
	if c.HTTP.Addr == "" {
		return errors.New("http.addr is required")
	}
	if c.HTTP.ShutdownDelay < 0 {
		return fmt.Errorf("http.shutdown_delay must not be negative, got %s", c.HTTP.ShutdownDelay)
	}
	if err := c.HTTP.validatePublicBaseURL(); err != nil {
		return err
	}
	if err := c.HTTP.validateTrustedProxies(); err != nil {
		return err
	}
	if err := c.HTTP.validateFrameAncestors(); err != nil {
		return err
	}
	if err := c.HTTP.validateCSRFTrustedOrigins(); err != nil {
		return err
	}
	if err := c.GRPC.validate(c.HTTP.Addr); err != nil {
		return err
	}
	if err := c.Datasources.validate(); err != nil {
		return err
	}
	if err := c.Audit.validate(); err != nil {
		return err
	}
	if err := c.MCP.validate(); err != nil {
		return err
	}
	if err := c.Tail.validate(); err != nil {
		return err
	}
	if err := c.OAuth.validate(); err != nil {
		return err
	}
	if err := c.Privacy.validate(); err != nil {
		return err
	}
	if err := c.Log.validate(); err != nil {
		return err
	}
	if err := c.Ops.validate(c.HTTP.Addr, c.GRPC.ListenAddr()); err != nil {
		return err
	}
	if err := c.validateBasePath(); err != nil {
		return err
	}
	if err := c.Database.validate(); err != nil {
		return err
	}
	if err := c.Encryption.validate(); err != nil {
		return err
	}
	return c.Auth.validate()
}

const generateKeyHint = "generate one with `telescope secrets generate-key` and inject it as `key: !env TELESCOPE_ENCRYPTION_KEY`"

func (e EncryptionConfig) validate() error {
	switch e.Provider {
	case "":
		return fmt.Errorf("encryption.provider is required (the `encryption` section is missing or empty; "+
			"supported providers: %s). Add:\n"+
			"encryption:\n  provider: local\n  local:\n    key: !env TELESCOPE_ENCRYPTION_KEY\n"+
			"and generate the key with `telescope secrets generate-key`", strings.Join(crypto.Providers(), ", "))
	case crypto.ProviderLocal:
		if strings.TrimSpace(e.Local.Key.RevealString()) == "" {
			return fmt.Errorf("encryption.local.key is required when encryption.provider=%q (%s)", crypto.ProviderLocal, generateKeyHint)
		}
		if _, err := crypto.DecodeKey(e.Local.Key.RevealString()); err != nil {
			return fmt.Errorf("encryption.local.key must be a base64-encoded %d-byte key: %w (%s)", crypto.KeyLen, err, generateKeyHint)
		}
		return nil
	default:
		return fmt.Errorf("encryption.provider %q is not supported (supported providers: %s)", e.Provider, strings.Join(crypto.Providers(), ", "))
	}
}

func (a AuthConfig) validate() error {
	if err := a.Providers.GitHub.validate(); err != nil {
		return err
	}
	seen := map[string]struct{}{}
	for i, p := range a.Providers.OIDC {
		if err := p.validate(i); err != nil {
			return err
		}
		if _, dup := seen[p.Slug]; dup {
			return fmt.Errorf("auth.providers.oidc[%d].slug %q is a duplicate", i, p.Slug)
		}
		seen[p.Slug] = struct{}{}
	}
	if a.ForceAuthProvider != "" {
		slug, isOIDC := strings.CutPrefix(a.ForceAuthProvider, OIDCProviderPrefix)
		_, known := seen[slug]
		switch {
		case a.ForceAuthProvider == "github":
			if !a.Providers.GitHub.Enabled {
				return errors.New("auth.force_auth_provider=\"github\" requires auth.providers.github.enabled=true")
			}
		case isOIDC && known:
		case isOIDC:
			return fmt.Errorf("auth.force_auth_provider %q names no entry of auth.providers.oidc", a.ForceAuthProvider)
		default:
			return fmt.Errorf("auth.force_auth_provider %q is not a known provider: use \"github\" or \"oidc:<slug>\"", a.ForceAuthProvider)
		}
		if len(a.AllowedLocalUsers) == 0 {
			return errors.New(`auth.allowed_local_users is required when auth.force_auth_provider is set ` +
				`(POST /login keeps accepting local passwords regardless of the forced provider, so the ` +
				`allowlist is what actually narrows which accounts may use it; set it to e.g. ["telescope"])`)
		}
		for _, name := range a.AllowedLocalUsers {
			if strings.TrimSpace(name) == "" {
				return errors.New("auth.allowed_local_users must not contain an empty username")
			}
		}
	}
	return nil
}

func (g GitHubProviderConfig) validate() error {
	if g.DefaultGroup != "" {
		if err := common.ValidateSlug(g.DefaultGroup); err != nil {
			return fmt.Errorf("auth.providers.github.default_group is a group slug and %w", err)
		}
	}
	if !g.Enabled {
		return nil
	}
	if g.ClientID == "" {
		return errors.New("auth.providers.github.client_id is required when auth.providers.github.enabled=true")
	}
	if g.Secret == "" {
		return errors.New("auth.providers.github.secret is required when auth.providers.github.enabled=true")
	}

	seen := make(map[string]struct{}, len(g.Organizations))
	for i, org := range g.Organizations {
		trimmed := strings.TrimSpace(org)
		if trimmed == "" {
			return fmt.Errorf("auth.providers.github.organizations[%d] is empty or whitespace", i)
		}
		if trimmed != org {
			return fmt.Errorf("auth.providers.github.organizations[%d] has leading/trailing whitespace", i)
		}
		if strings.ContainsAny(org, "/?# \t\r\n") {
			return fmt.Errorf("auth.providers.github.organizations[%d]=%q contains an invalid character (path/query/space)", i, org)
		}
		if _, dup := seen[org]; dup {
			return fmt.Errorf("auth.providers.github.organizations[%d]=%q is a duplicate", i, org)
		}
		seen[org] = struct{}{}
	}
	return nil
}

func (o OIDCProviderConfig) validate(i int) error {
	at := fmt.Sprintf("auth.providers.oidc[%d]", i)
	if o.Slug == "" {
		return fmt.Errorf("%s.slug is required", at)
	}
	if err := common.ValidateSlug(o.Slug); err != nil {
		return fmt.Errorf("%s.slug %w", at, err)
	}
	if o.DefaultGroup != "" {
		if err := common.ValidateSlug(o.DefaultGroup); err != nil {
			return fmt.Errorf("%s.default_group is a group slug and %w", at, err)
		}
	}
	if len(o.Name) > 64 {
		return fmt.Errorf("%s.name is longer than 64 characters", at)
	}
	if o.ClientID == "" {
		return fmt.Errorf("%s.client_id is required", at)
	}
	if o.ClientSecret == "" {
		return fmt.Errorf("%s.client_secret is required", at)
	}
	if o.IssuerURL == "" {
		return fmt.Errorf("%s.issuer_url is required (the issuer of the provider, as its discovery document names it)", at)
	}
	if err := o.checkIssuer(at); err != nil {
		return err
	}
	if o.Scope != "" && !slices.Contains(strings.Fields(o.Scope), "openid") {
		return fmt.Errorf(`%s.scope %q must include "openid" (a provider returns no ID token without it)`, at, o.Scope)
	}
	if o.UsernameClaim != strings.TrimSpace(o.UsernameClaim) {
		return fmt.Errorf("%s.username_claim has leading or trailing whitespace", at)
	}
	if o.RedirectURI != "" {
		u, err := url.Parse(o.RedirectURI)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			return fmt.Errorf("%s.redirect_uri %q must be an absolute http(s) URL", at, o.RedirectURI)
		}
	}
	if err := common.ValidateProviderIcon(o.Icon); err != nil {
		return fmt.Errorf("%s.icon: %w", at, err)
	}
	if o.ButtonText != strings.TrimSpace(o.ButtonText) {
		return fmt.Errorf("%s.button_text has leading or trailing whitespace", at)
	}
	if utf8.RuneCountInString(o.ButtonText) > maxButtonTextRunes {
		return fmt.Errorf("%s.button_text is longer than %d characters", at, maxButtonTextRunes)
	}
	if strings.ContainsFunc(o.ButtonText, unicode.IsControl) {
		return fmt.Errorf("%s.button_text has a control character", at)
	}
	for claim, values := range o.RequiredClaims {
		if strings.TrimSpace(claim) == "" {
			return fmt.Errorf("%s.required_claims has an empty claim name", at)
		}
		if len(values) == 0 {
			return fmt.Errorf("%s.required_claims.%s has no values: with no allowed value nobody can sign in", at, claim)
		}
	}
	if o.GroupsClaim != strings.TrimSpace(o.GroupsClaim) {
		return fmt.Errorf("%s.groups_claim has leading or trailing whitespace", at)
	}
	if (o.GroupsClaim == "") != (len(o.GroupMapping) == 0) {
		return fmt.Errorf("%s: groups_claim and group_mapping work only together", at)
	}
	for group, slug := range o.GroupMapping {
		if group == "" {
			return fmt.Errorf("%s.group_mapping has an empty group name", at)
		}
		if err := common.ValidateSlug(slug); err != nil {
			return fmt.Errorf("%s.group_mapping.%s is a group slug and %w", at, group, err)
		}
		if slug == o.DefaultGroup {
			return fmt.Errorf("%s.group_mapping.%s is %q, the default_group of this provider: "+
				"a group is given to every user or by the claim, not the two", at, group, slug)
		}
	}
	return nil
}

func (o OIDCProviderConfig) checkIssuer(at string) error {
	u, err := url.Parse(o.IssuerURL)
	if err != nil {
		return fmt.Errorf("%s.issuer_url %q is not a valid URL: %w", at, o.IssuerURL, err)
	}
	switch {
	case u.Scheme == "https":
	case u.Scheme == "http" && o.AllowInsecureIssuer:
	case u.Scheme == "http":
		return fmt.Errorf("%s.issuer_url %q uses http: set allow_insecure_issuer=true on this entry to allow it, "+
			"which sends the client secret and every ID token in the clear", at, o.IssuerURL)
	default:
		return fmt.Errorf("%s.issuer_url %q must be an https URL", at, o.IssuerURL)
	}
	if u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("%s.issuer_url %q must be an issuer URL without query or fragment", at, o.IssuerURL)
	}
	return nil
}

func (p DatabaseConfig) validate() error {
	if p.Host == "" {
		return errors.New("database.host is required")
	}
	if p.Port <= 0 {
		return errors.New("database.port must be > 0")
	}
	if p.User == "" {
		return errors.New("database.user is required")
	}
	if p.Name == "" {
		return errors.New("database.name is required")
	}
	if p.SSLMode == "" {
		return errors.New("database.sslmode is required (e.g. require, verify-full, disable)")
	}
	if p.Pool.MaxConns < 0 {
		return fmt.Errorf("database.pool.max_conns must be 0 (automatic) or more, got %d", p.Pool.MaxConns)
	}
	return nil
}

func (h HTTPConfig) validateTrustedProxies() error {
	for _, entry := range h.TrustedProxies {
		e := strings.TrimSpace(entry)
		if e == "" {
			return errors.New("http.trusted_proxies must not contain an empty entry")
		}
		if strings.Contains(e, "/") {
			if _, err := netip.ParsePrefix(e); err != nil {
				return fmt.Errorf("http.trusted_proxies %q is not a valid CIDR: %w", entry, err)
			}
			continue
		}
		if _, err := netip.ParseAddr(e); err != nil {
			return fmt.Errorf("http.trusted_proxies %q is not a valid IP address or CIDR: %w", entry, err)
		}
	}
	return nil
}

func rejectRemovedKeys(data []byte) error {
	var doc struct {
		HTTP map[string]yaml.Node `yaml:"http"`
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil
	}
	if _, ok := doc.HTTP["cookie_secure"]; ok {
		return errors.New("http.cookie_secure has been removed: the Secure flag on cookies now follows http.public_base_url " +
			"(an https:// URL sets it); delete the key, and set http.public_base_url behind an HTTPS proxy")
	}
	return nil
}

func (h HTTPConfig) SecureCookies() bool {
	u, err := url.Parse(h.PublicBaseURL)
	return err == nil && u.Scheme == "https"
}

func (h HTTPConfig) validateFrameAncestors() error {
	for _, v := range h.FrameAncestors {
		if v == "'self'" {
			continue
		}
		bad := fmt.Errorf(`http.frame_ancestors %q must be 'self' or an origin like "https://app.example.com" (scheme, host and an optional port)`, v)
		if v == "" || strings.ContainsAny(v, " \t\r\n;,'\"") {
			return bad
		}
		u, err := url.Parse(v)
		if err != nil || u.Scheme == "" || u.Host == "" || u.User != nil || u.Opaque != "" ||
			u.Path != "" || u.RawQuery != "" || u.Fragment != "" || strings.HasSuffix(v, "?") || strings.HasSuffix(v, "#") {
			return bad
		}
	}
	return nil
}

func (h HTTPConfig) validateCSRFTrustedOrigins() error {
	for _, v := range h.CSRFTrustedOrigins {
		bad := fmt.Errorf(`http.csrf_trusted_origins %q must be an origin like "https://app.example.com" (http or https, a host and an optional port)`, v)
		if v == "" || strings.ContainsAny(v, " \t\r\n;,'\"*") {
			return bad
		}
		u, err := url.Parse(v)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.Opaque != "" ||
			u.Path != "" || u.RawQuery != "" || u.Fragment != "" || strings.HasSuffix(v, "?") || strings.HasSuffix(v, "#") {
			return bad
		}
	}
	return nil
}

func (h HTTPConfig) validatePublicBaseURL() error {
	if h.PublicBaseURL == "" {
		return nil
	}
	u, err := url.Parse(h.PublicBaseURL)
	if err != nil {
		return fmt.Errorf("http.public_base_url is not a valid URL: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf(`http.public_base_url scheme must be "http" or "https" (got %q)`, u.Scheme)
	}
	if u.Host == "" {
		return errors.New("http.public_base_url must include a host (e.g. https://app.example.com)")
	}
	if _, err := common.NormalizeBasePath(u.Path); err != nil {
		return fmt.Errorf("http.public_base_url path %v", err)
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return errors.New("http.public_base_url must have no query or fragment")
	}
	return nil
}

func (c Config) BasePath() string {
	if c.HTTP.PublicBaseURL != "" {
		if u, err := url.Parse(c.HTTP.PublicBaseURL); err == nil {
			if p, err := common.NormalizeBasePath(u.Path); err == nil && p != "" {
				return p
			}
		}
	}
	p, err := common.NormalizeBasePath(c.Frontend.BaseURL)
	if err != nil {
		return ""
	}
	return p
}

func (c Config) validateBasePath() error {
	legacy, err := common.NormalizeBasePath(c.Frontend.BaseURL)
	if err != nil {
		return fmt.Errorf("frontend.base_url %v", err)
	}
	if legacy == "" || c.HTTP.PublicBaseURL == "" {
		return nil
	}
	u, err := url.Parse(c.HTTP.PublicBaseURL)
	if err != nil {
		return nil
	}
	fromPublic, err := common.NormalizeBasePath(u.Path)
	if err != nil || fromPublic == "" {
		return nil
	}
	if fromPublic != legacy {
		return fmt.Errorf("frontend.base_url %q disagrees with the path in http.public_base_url %q; "+
			"set the subpath on http.public_base_url only (frontend.base_url is deprecated)", legacy, fromPublic)
	}
	return nil
}
