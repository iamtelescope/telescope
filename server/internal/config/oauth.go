package config

import (
	"errors"
	"fmt"
	"time"
)

const (
	defaultOAuthAccessTokenTTL  = time.Hour
	defaultOAuthRefreshTokenTTL = 30 * 24 * time.Hour

	OAuthAccessTokenTTLFloor   = 5 * time.Minute
	OAuthAccessTokenTTLCeiling = 24 * time.Hour
	OAuthRefreshTokenTTLFloor  = time.Hour

	defaultOAuthManageMaxTTL = 30 * 24 * time.Hour
	OAuthManageMaxTTLFloor   = time.Hour
	OAuthManageMaxTTLCeiling = 365 * 24 * time.Hour

	defaultOAuthRefreshReuseWindow = 30 * time.Second
	OAuthRefreshReuseWindowCeiling = 5 * time.Minute

	defaultDeviceFlowMaxTTL = 7 * 24 * time.Hour
	DeviceFlowMaxTTLFloor   = time.Hour
	DeviceFlowMaxTTLCeiling = 90 * 24 * time.Hour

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

	LegacyOAuthKey = "mcp.oauth"
)

type OAuthConfig struct {
	AccessTokenTTL     time.Duration              `yaml:"access_token_ttl"`
	RefreshTokenTTL    time.Duration              `yaml:"refresh_token_ttl"`
	ManageMaxTTL       time.Duration              `yaml:"manage_max_ttl"`
	RefreshReuseWindow *time.Duration             `yaml:"refresh_reuse_window"`
	ClientDocuments    OAuthClientDocumentsConfig `yaml:"client_documents"`
	DeviceFlow         OAuthDeviceFlowConfig      `yaml:"device_flow"`
}

type LegacyOAuthConfig struct {
	AccessTokenTTL  time.Duration              `yaml:"access_token_ttl"`
	RefreshTokenTTL time.Duration              `yaml:"refresh_token_ttl"`
	ManageMaxTTL    time.Duration              `yaml:"manage_max_ttl"`
	ClientDocuments OAuthClientDocumentsConfig `yaml:"client_documents"`
}

type OAuthClientDocumentsConfig struct {
	Enabled       *bool         `yaml:"enabled"`
	Timeout       time.Duration `yaml:"timeout"`
	MaxBytes      *int          `yaml:"max_bytes"`
	CacheTTL      time.Duration `yaml:"cache_ttl"`
	CacheEntries  *int          `yaml:"cache_entries"`
	MaxConcurrent *int          `yaml:"max_concurrent"`
}

func (c OAuthClientDocumentsConfig) IsEnabled() bool {
	return c.Enabled == nil || *c.Enabled
}

type OAuthDeviceFlowConfig struct {
	Enabled bool          `yaml:"enabled"`
	MaxTTL  time.Duration `yaml:"max_ttl"`
}

func (c *Config) resolveOAuth() error {
	legacy := c.MCP.OAuth
	if legacy == nil {
		if c.OAuth == nil {
			c.OAuth = &OAuthConfig{}
		}
		return nil
	}
	if c.OAuth != nil {
		return errors.New("oauth and mcp.oauth are both set; move the keys of mcp.oauth to oauth")
	}
	c.OAuth = &OAuthConfig{
		AccessTokenTTL:  legacy.AccessTokenTTL,
		RefreshTokenTTL: legacy.RefreshTokenTTL,
		ManageMaxTTL:    legacy.ManageMaxTTL,
		ClientDocuments: legacy.ClientDocuments,
	}
	return nil
}

func (c Config) DeprecatedKeys() map[string]string {
	out := map[string]string{}
	if c.MCP.OAuth != nil {
		out[LegacyOAuthKey] = "oauth"
	}
	return out
}

func (o *OAuthConfig) applyDefaults() {
	if o.AccessTokenTTL == 0 {
		o.AccessTokenTTL = defaultOAuthAccessTokenTTL
	}
	if o.RefreshTokenTTL == 0 {
		o.RefreshTokenTTL = defaultOAuthRefreshTokenTTL
	}
	if o.ManageMaxTTL == 0 {
		o.ManageMaxTTL = defaultOAuthManageMaxTTL
	}
	if o.RefreshReuseWindow == nil {
		w := defaultOAuthRefreshReuseWindow
		o.RefreshReuseWindow = &w
	}
	if o.DeviceFlow.MaxTTL == 0 {
		o.DeviceFlow.MaxTTL = defaultDeviceFlowMaxTTL
	}
	d := &o.ClientDocuments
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

func (o OAuthConfig) validate() error {
	if o.AccessTokenTTL < OAuthAccessTokenTTLFloor || o.AccessTokenTTL > OAuthAccessTokenTTLCeiling {
		return fmt.Errorf("oauth.access_token_ttl must be between %s and %s, got %s",
			OAuthAccessTokenTTLFloor, OAuthAccessTokenTTLCeiling, o.AccessTokenTTL)
	}
	if o.RefreshTokenTTL < OAuthRefreshTokenTTLFloor {
		return fmt.Errorf("oauth.refresh_token_ttl must be at least %s, got %s", OAuthRefreshTokenTTLFloor, o.RefreshTokenTTL)
	}
	if o.RefreshTokenTTL <= o.AccessTokenTTL {
		return fmt.Errorf("oauth.refresh_token_ttl (%s) must be longer than oauth.access_token_ttl (%s)",
			o.RefreshTokenTTL, o.AccessTokenTTL)
	}
	if o.ManageMaxTTL < OAuthManageMaxTTLFloor || o.ManageMaxTTL > OAuthManageMaxTTLCeiling {
		return fmt.Errorf("oauth.manage_max_ttl must be between %s and %s, got %s",
			OAuthManageMaxTTLFloor, OAuthManageMaxTTLCeiling, o.ManageMaxTTL)
	}
	if w := *o.RefreshReuseWindow; w < 0 || w > OAuthRefreshReuseWindowCeiling {
		return fmt.Errorf("oauth.refresh_reuse_window must be between 0 and %s, got %s", OAuthRefreshReuseWindowCeiling, w)
	}
	if m := o.DeviceFlow.MaxTTL; m < DeviceFlowMaxTTLFloor || m > DeviceFlowMaxTTLCeiling {
		return fmt.Errorf("oauth.device_flow.max_ttl must be between %s and %s, got %s", DeviceFlowMaxTTLFloor, DeviceFlowMaxTTLCeiling, m)
	}
	d := o.ClientDocuments
	const key = "oauth.client_documents."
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
