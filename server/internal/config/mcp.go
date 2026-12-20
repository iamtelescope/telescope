package config

import (
	"fmt"
	"net"
	"net/url"
	"strings"
)

const (
	defaultMCPLogsDefaultRows  = 50
	defaultMCPLogsMaxRows      = 500
	defaultMCPLogsDefaultBytes = 32 * 1024
	defaultMCPLogsMaxBytes     = 128 * 1024

	MCPLogsRowsCeiling  = 10000
	MCPLogsBytesFloor   = 1024
	MCPLogsBytesCeiling = 1024 * 1024

	MCPResourcePath  = "/mcp"
	GRPCResourcePath = "/grpc"
)

type MCPConfig struct {
	Enabled        *bool              `yaml:"enabled"`
	AllowedOrigins []string           `yaml:"allowed_origins"`
	Logs           MCPLogsConfig      `yaml:"logs"`
	OAuth          *LegacyOAuthConfig `yaml:"oauth"`
}

func (m MCPConfig) IsEnabled() bool {
	return m.Enabled == nil || *m.Enabled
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
	return nil
}

type OAuthAddresses struct {
	Issuer       string
	Resource     string
	GRPCResource string
	GRPCURL      string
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
	addrs := OAuthAddresses{Issuer: raw, Resource: raw + MCPResourcePath}
	if c.GRPC.PublicURL != "" && c.GRPC.ListenAddr() != "" {
		addrs.GRPCResource = raw + GRPCResourcePath
		addrs.GRPCURL = strings.TrimRight(c.GRPC.PublicURL, "/")
	}
	return addrs, ""
}

func isLoopbackHost(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
