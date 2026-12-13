package config

import (
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"
)

const (
	defaultMCPLogsDefaultRows  = 50
	defaultMCPLogsMaxRows      = 500
	defaultMCPLogsDefaultBytes = 32 * 1024
	defaultMCPLogsMaxBytes     = 128 * 1024

	MCPLogsRowsCeiling  = 10000
	MCPLogsBytesFloor   = 1024
	MCPLogsBytesCeiling = 1024 * 1024

	defaultOAuthAccessTokenTTL  = time.Hour
	defaultOAuthRefreshTokenTTL = 30 * 24 * time.Hour

	OAuthAccessTokenTTLFloor   = 5 * time.Minute
	OAuthAccessTokenTTLCeiling = 24 * time.Hour
	OAuthRefreshTokenTTLFloor  = time.Hour

	defaultOAuthManageMaxTTL = 30 * 24 * time.Hour
	OAuthManageMaxTTLFloor   = time.Hour
	OAuthManageMaxTTLCeiling = 365 * 24 * time.Hour

	defaultClientDocumentsTimeout       = 5 * time.Second
	defaultClientDocumentsMaxBytes      = 64 * 1024
	defaultClientDocumentsCacheTTL      = 15 * time.Minute
	defaultClientDocumentsCacheEntries  = 1000
	defaultClientDocumentsMaxConcurrent = 4

	ClientDocumentsTimeoutFloor         = time.Second
	ClientDocumentsTimeoutCeiling       = 30 * time.Second
	ClientDocumentsBytesFloor           = 1024
	ClientDocumentsBytesCeiling         = 1024 * 1024
	ClientDocumentsCacheTTLFloor        = time.Minute
	ClientDocumentsCacheTTLCeiling      = 24 * time.Hour
	ClientDocumentsCacheEntriesCeiling  = 100000
	ClientDocumentsMaxConcurrentCeiling = 64

	MCPResourcePath = "/mcp"
)

type MCPConfig struct {
	Enabled        *bool          `yaml:"enabled"`
	AllowedOrigins []string       `yaml:"allowed_origins"`
	Logs           MCPLogsConfig  `yaml:"logs"`
	OAuth          MCPOAuthConfig `yaml:"oauth"`
}

func (m MCPConfig) IsEnabled() bool {
	return m.Enabled == nil || *m.Enabled
}

type MCPOAuthConfig struct {
	AccessTokenTTL  time.Duration `yaml:"access_token_ttl"`
	RefreshTokenTTL time.Duration `yaml:"refresh_token_ttl"`
	ManageMaxTTL    time.Duration `yaml:"manage_max_ttl"`

	ClientDocuments MCPClientDocumentsConfig `yaml:"client_documents"`
}

type MCPClientDocumentsConfig struct {
	Enabled       *bool         `yaml:"enabled"`
	Timeout       time.Duration `yaml:"timeout"`
	MaxBytes      *int          `yaml:"max_bytes"`
	CacheTTL      time.Duration `yaml:"cache_ttl"`
	CacheEntries  *int          `yaml:"cache_entries"`
	MaxConcurrent *int          `yaml:"max_concurrent"`
}

func (c MCPClientDocumentsConfig) IsEnabled() bool {
	return c.Enabled == nil || *c.Enabled
}

type MCPLogsConfig struct {
	DefaultRows  *int `yaml:"default_rows"`
	MaxRows      *int `yaml:"max_rows"`
	DefaultBytes *int `yaml:"default_bytes"`
	MaxBytes     *int `yaml:"max_bytes"`
}

func (m *MCPConfig) applyDefaults() {
	intOr(&m.Logs.DefaultRows, defaultMCPLogsDefaultRows)
	intOr(&m.Logs.MaxRows, defaultMCPLogsMaxRows)
	intOr(&m.Logs.DefaultBytes, defaultMCPLogsDefaultBytes)
	intOr(&m.Logs.MaxBytes, defaultMCPLogsMaxBytes)
	if m.OAuth.AccessTokenTTL == 0 {
		m.OAuth.AccessTokenTTL = defaultOAuthAccessTokenTTL
	}
	if m.OAuth.RefreshTokenTTL == 0 {
		m.OAuth.RefreshTokenTTL = defaultOAuthRefreshTokenTTL
	}
	if m.OAuth.ManageMaxTTL == 0 {
		m.OAuth.ManageMaxTTL = defaultOAuthManageMaxTTL
	}
	d := &m.OAuth.ClientDocuments
	if d.Timeout == 0 {
		d.Timeout = defaultClientDocumentsTimeout
	}
	if d.CacheTTL == 0 {
		d.CacheTTL = defaultClientDocumentsCacheTTL
	}
	intOr(&d.MaxBytes, defaultClientDocumentsMaxBytes)
	intOr(&d.CacheEntries, defaultClientDocumentsCacheEntries)
	intOr(&d.MaxConcurrent, defaultClientDocumentsMaxConcurrent)
}

func validateMCPOrigin(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return fmt.Errorf("mcp.allowed_origins: %q is not an origin; use the form https://host or https://host:port", raw)
	}
	if u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(raw, "*?# ") || strings.HasSuffix(raw, "/") {
		return fmt.Errorf("mcp.allowed_origins: %q must be a scheme and a host only, with no path and no wildcard", raw)
	}
	return nil
}

func (m MCPConfig) validate() error {
	for _, origin := range m.AllowedOrigins {
		if err := validateMCPOrigin(origin); err != nil {
			return err
		}
	}
	l := m.Logs
	if *l.MaxRows < 1 || *l.MaxRows > MCPLogsRowsCeiling {
		return fmt.Errorf("mcp.logs.max_rows must be between 1 and %d, got %d", MCPLogsRowsCeiling, *l.MaxRows)
	}
	if *l.DefaultRows < 1 || *l.DefaultRows > *l.MaxRows {
		return fmt.Errorf("mcp.logs.default_rows must be between 1 and mcp.logs.max_rows (%d), got %d", *l.MaxRows, *l.DefaultRows)
	}
	if *l.MaxBytes < MCPLogsBytesFloor || *l.MaxBytes > MCPLogsBytesCeiling {
		return fmt.Errorf("mcp.logs.max_bytes must be between %d and %d, got %d", MCPLogsBytesFloor, MCPLogsBytesCeiling, *l.MaxBytes)
	}
	if *l.DefaultBytes < MCPLogsBytesFloor || *l.DefaultBytes > *l.MaxBytes {
		return fmt.Errorf("mcp.logs.default_bytes must be between %d and mcp.logs.max_bytes (%d), got %d", MCPLogsBytesFloor, *l.MaxBytes, *l.DefaultBytes)
	}
	o := m.OAuth
	if o.AccessTokenTTL < OAuthAccessTokenTTLFloor || o.AccessTokenTTL > OAuthAccessTokenTTLCeiling {
		return fmt.Errorf("mcp.oauth.access_token_ttl must be between %s and %s, got %s",
			OAuthAccessTokenTTLFloor, OAuthAccessTokenTTLCeiling, o.AccessTokenTTL)
	}
	if o.RefreshTokenTTL < OAuthRefreshTokenTTLFloor {
		return fmt.Errorf("mcp.oauth.refresh_token_ttl must be at least %s, got %s", OAuthRefreshTokenTTLFloor, o.RefreshTokenTTL)
	}
	if o.RefreshTokenTTL <= o.AccessTokenTTL {
		return fmt.Errorf("mcp.oauth.refresh_token_ttl (%s) must be longer than mcp.oauth.access_token_ttl (%s)",
			o.RefreshTokenTTL, o.AccessTokenTTL)
	}
	if o.ManageMaxTTL < OAuthManageMaxTTLFloor || o.ManageMaxTTL > OAuthManageMaxTTLCeiling {
		return fmt.Errorf("mcp.oauth.manage_max_ttl must be between %s and %s, got %s",
			OAuthManageMaxTTLFloor, OAuthManageMaxTTLCeiling, o.ManageMaxTTL)
	}
	d := o.ClientDocuments
	const key = "mcp.oauth.client_documents."
	if d.Timeout < ClientDocumentsTimeoutFloor || d.Timeout > ClientDocumentsTimeoutCeiling {
		return fmt.Errorf(key+"timeout must be between %s and %s, got %s",
			ClientDocumentsTimeoutFloor, ClientDocumentsTimeoutCeiling, d.Timeout)
	}
	if *d.MaxBytes < ClientDocumentsBytesFloor || *d.MaxBytes > ClientDocumentsBytesCeiling {
		return fmt.Errorf(key+"max_bytes must be between %d and %d, got %d",
			ClientDocumentsBytesFloor, ClientDocumentsBytesCeiling, *d.MaxBytes)
	}
	if d.CacheTTL < ClientDocumentsCacheTTLFloor || d.CacheTTL > ClientDocumentsCacheTTLCeiling {
		return fmt.Errorf(key+"cache_ttl must be between %s and %s, got %s",
			ClientDocumentsCacheTTLFloor, ClientDocumentsCacheTTLCeiling, d.CacheTTL)
	}
	if *d.CacheEntries < 1 || *d.CacheEntries > ClientDocumentsCacheEntriesCeiling {
		return fmt.Errorf(key+"cache_entries must be between 1 and %d, got %d",
			ClientDocumentsCacheEntriesCeiling, *d.CacheEntries)
	}
	if *d.MaxConcurrent < 1 || *d.MaxConcurrent > ClientDocumentsMaxConcurrentCeiling {
		return fmt.Errorf(key+"max_concurrent must be between 1 and %d, got %d",
			ClientDocumentsMaxConcurrentCeiling, *d.MaxConcurrent)
	}
	return nil
}

type OAuthAddresses struct {
	Issuer   string
	Resource string
}

func (c Config) OAuthAddresses() (OAuthAddresses, string) {
	raw := strings.TrimRight(c.HTTP.PublicBaseURL, "/")
	if raw == "" {
		return OAuthAddresses{}, "http.public_base_url is not set"
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return OAuthAddresses{}, "http.public_base_url is not a valid URL"
	}
	if u.Scheme != "https" && (u.Scheme != "http" || !isLoopbackHost(u.Hostname())) {
		return OAuthAddresses{}, "http.public_base_url must be https, or http on a loopback address"
	}
	return OAuthAddresses{Issuer: raw, Resource: raw + MCPResourcePath}, ""
}

func isLoopbackHost(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
