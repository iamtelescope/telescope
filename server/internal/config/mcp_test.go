package config

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoad_MCPLogsDefaults(t *testing.T) {
	cfg, err := Load(writeYAML(t, minimalDatabase))
	require.NoError(t, err)
	assert.Equal(t, 50, *cfg.MCP.Logs.DefaultRows)
	assert.Equal(t, 500, *cfg.MCP.Logs.MaxRows)
	assert.Equal(t, 32*1024, *cfg.MCP.Logs.DefaultBytes)
	assert.Equal(t, 128*1024, *cfg.MCP.Logs.MaxBytes)
}

func TestLoad_MCPLogsValues(t *testing.T) {
	cfg, err := Load(writeYAML(t, minimalDatabase+"mcp:\n  logs:\n    default_rows: 10\n    max_rows: 10000\n    default_bytes: 1024\n    max_bytes: 1048576\n"))
	require.NoError(t, err)
	assert.Equal(t, 10, *cfg.MCP.Logs.DefaultRows)
	assert.Equal(t, 10000, *cfg.MCP.Logs.MaxRows)
	assert.Equal(t, 1024, *cfg.MCP.Logs.DefaultBytes)
	assert.Equal(t, 1048576, *cfg.MCP.Logs.MaxBytes)
}

func TestLoad_MCPLogsBounds(t *testing.T) {
	for name, tc := range map[string]struct{ yaml, want string }{
		"max_rows zero":             {"max_rows: 0", "mcp.logs.max_rows must be between 1 and 10000, got 0"},
		"max_rows too high":         {"max_rows: 10001", "mcp.logs.max_rows must be between 1 and 10000, got 10001"},
		"default_rows above max":    {"max_rows: 20\n    default_rows: 21", "mcp.logs.default_rows must be between 1 and mcp.logs.max_rows (20), got 21"},
		"default_rows zero":         {"default_rows: 0", "mcp.logs.default_rows must be between 1 and mcp.logs.max_rows (500), got 0"},
		"max_bytes too low":         {"max_bytes: 1023\n    default_bytes: 1023", "mcp.logs.max_bytes must be between 1024 and 1048576, got 1023"},
		"max_bytes too high":        {"max_bytes: 1048577", "mcp.logs.max_bytes must be between 1024 and 1048576, got 1048577"},
		"default_bytes above max":   {"max_bytes: 2048\n    default_bytes: 4096", "mcp.logs.default_bytes must be between 1024 and mcp.logs.max_bytes (2048), got 4096"},
		"default_bytes too low":     {"default_bytes: 512", "mcp.logs.default_bytes must be between 1024 and mcp.logs.max_bytes (131072), got 512"},
		"default above lowered max": {"max_rows: 20", "mcp.logs.default_rows must be between 1 and mcp.logs.max_rows (20), got 50"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Load(writeYAML(t, minimalDatabase+"mcp:\n  logs:\n    "+tc.yaml+"\n"))
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
		})
	}
}

func TestLoad_OAuthDefaults(t *testing.T) {
	cfg, err := Load(writeYAML(t, minimalDatabase))
	require.NoError(t, err)
	assert.Equal(t, time.Hour, cfg.OAuth.AccessTokenTTL)
	assert.Equal(t, 30*24*time.Hour, cfg.OAuth.RefreshTokenTTL)
	assert.Equal(t, 30*24*time.Hour, cfg.OAuth.ManageMaxTTL)
}

func TestLoad_OAuthValues(t *testing.T) {
	cfg, err := Load(writeYAML(t, minimalDatabase+"oauth:\n  access_token_ttl: 10m\n  refresh_token_ttl: 48h\n"))
	require.NoError(t, err)
	assert.Equal(t, 10*time.Minute, cfg.OAuth.AccessTokenTTL)
	assert.Equal(t, 48*time.Hour, cfg.OAuth.RefreshTokenTTL)
}

func TestLoad_OAuthBounds(t *testing.T) {
	for name, tc := range map[string]struct{ yaml, want string }{
		"access too short":         {"access_token_ttl: 1m", "oauth.access_token_ttl must be between 5m0s and 24h0m0s, got 1m0s"},
		"access too long":          {"access_token_ttl: 25h", "oauth.access_token_ttl must be between 5m0s and 24h0m0s, got 25h0m0s"},
		"manage too short":         {"manage_max_ttl: 30m", "oauth.manage_max_ttl must be between 1h0m0s and 8760h0m0s, got 30m0s"},
		"manage too long":          {"manage_max_ttl: 8761h", "oauth.manage_max_ttl must be between 1h0m0s and 8760h0m0s, got 8761h0m0s"},
		"refresh too short":        {"refresh_token_ttl: 30m", "oauth.refresh_token_ttl must be at least 1h0m0s, got 30m0s"},
		"refresh not above access": {"access_token_ttl: 2h\n  refresh_token_ttl: 2h", "oauth.refresh_token_ttl (2h0m0s) must be longer than oauth.access_token_ttl (2h0m0s)"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Load(writeYAML(t, minimalDatabase+"oauth:\n  "+tc.yaml+"\n"))
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
		})
	}
}

func TestLoad_OAuthClientDocuments(t *testing.T) {
	cfg, err := Load(writeYAML(t, minimalDatabase))
	require.NoError(t, err)
	d := cfg.OAuth.ClientDocuments
	assert.True(t, d.IsEnabled(), "on unless turned off")
	assert.Equal(t, 5*time.Second, d.Timeout)
	assert.Equal(t, 65536, *d.MaxBytes)
	assert.Equal(t, 15*time.Minute, d.CacheTTL)
	assert.Equal(t, 1000, *d.CacheEntries)
	assert.Equal(t, 4, *d.MaxConcurrent)

	cfg, err = Load(writeYAML(t, minimalDatabase+"oauth:\n  client_documents:\n    enabled: false\n    timeout: 2s\n    max_bytes: 2048\n    cache_ttl: 1h\n    cache_entries: 10\n    max_concurrent: 1\n"))
	require.NoError(t, err)
	d = cfg.OAuth.ClientDocuments
	assert.False(t, d.IsEnabled())
	assert.Equal(t, 2*time.Second, d.Timeout)
	assert.Equal(t, 2048, *d.MaxBytes)
	assert.Equal(t, time.Hour, d.CacheTTL)
	assert.Equal(t, 10, *d.CacheEntries)
	assert.Equal(t, 1, *d.MaxConcurrent)

	for name, tc := range map[string]struct{ yaml, want string }{
		"timeout too short":    {"timeout: 500ms", "oauth.client_documents.timeout must be between 1s and 30s, got 500ms"},
		"timeout too long":     {"timeout: 31s", "oauth.client_documents.timeout must be between 1s and 30s, got 31s"},
		"bytes too low":        {"max_bytes: 512", "oauth.client_documents.max_bytes must be between 1024 and 1048576, got 512"},
		"bytes too high":       {"max_bytes: 1048577", "oauth.client_documents.max_bytes must be between 1024 and 1048576, got 1048577"},
		"cache too short":      {"cache_ttl: 30s", "oauth.client_documents.cache_ttl must be between 1m0s and 24h0m0s, got 30s"},
		"cache too long":       {"cache_ttl: 25h", "oauth.client_documents.cache_ttl must be between 1m0s and 24h0m0s, got 25h0m0s"},
		"no cache entries":     {"cache_entries: 0", "oauth.client_documents.cache_entries must be between 1 and 100000, got 0"},
		"too many entries":     {"cache_entries: 100001", "oauth.client_documents.cache_entries must be between 1 and 100000, got 100001"},
		"no fetches":           {"max_concurrent: 0", "oauth.client_documents.max_concurrent must be between 1 and 64, got 0"},
		"too many fetches":     {"max_concurrent: 65", "oauth.client_documents.max_concurrent must be between 1 and 64, got 65"},
		"bounds hold when off": {"enabled: false\n    max_concurrent: 0", "oauth.client_documents.max_concurrent must be between 1 and 64, got 0"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Load(writeYAML(t, minimalDatabase+"oauth:\n  client_documents:\n    "+tc.yaml+"\n"))
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
		})
	}
}

func TestLoad_MCPEndpoint(t *testing.T) {
	cfg, err := Load(writeYAML(t, minimalDatabase))
	require.NoError(t, err)
	assert.True(t, cfg.MCP.IsEnabled())
	assert.Empty(t, cfg.MCP.AllowedOrigins)

	cfg, err = Load(writeYAML(t, minimalDatabase+"mcp:\n  enabled: false\n  allowed_origins:\n    - https://inspector.example\n    - http://localhost:6274\n"))
	require.NoError(t, err)
	assert.False(t, cfg.MCP.IsEnabled())
	assert.Equal(t, []string{"https://inspector.example", "http://localhost:6274"}, cfg.MCP.AllowedOrigins)
}

func TestLoad_MCPAllowedOriginsAreOriginsOnly(t *testing.T) {
	for _, origin := range []string{
		"*", "https://*.example.com", "inspector.example", "ftp://inspector.example", "https://inspector.example/",
		"https://inspector.example/path", "https://user@inspector.example", "https://inspector.example?x=1", "null", "",
	} {
		t.Run(origin, func(t *testing.T) {
			_, err := Load(writeYAML(t, minimalDatabase+"mcp:\n  allowed_origins:\n    - \""+origin+"\"\n"))
			require.Error(t, err)
			assert.Contains(t, err.Error(), "mcp.allowed_origins")
		})
	}
}

func TestOAuthAddresses(t *testing.T) {
	for name, tc := range map[string]struct {
		base     string
		issuer   string
		resource string
		off      string
	}{
		"not set":            {base: "", off: "http.public_base_url is not set"},
		"https":              {base: "https://telescope.example.com", issuer: "https://telescope.example.com", resource: "https://telescope.example.com/mcp"},
		"https with subpath": {base: "https://example.com/telescope/", issuer: "https://example.com/telescope", resource: "https://example.com/telescope/mcp"},
		"http localhost":     {base: "http://localhost:9899", issuer: "http://localhost:9899", resource: "http://localhost:9899/mcp"},
		"http 127.0.0.1":     {base: "http://127.0.0.1:9899", issuer: "http://127.0.0.1:9899", resource: "http://127.0.0.1:9899/mcp"},
		"http ipv6 loopback": {base: "http://[::1]:9899", issuer: "http://[::1]:9899", resource: "http://[::1]:9899/mcp"},
		"http elsewhere":     {base: "http://telescope.internal", off: "http.public_base_url must be https, or http on a loopback address"},
		"http lookalike":     {base: "http://localhost.example.com", off: "http.public_base_url must be https, or http on a loopback address"},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := Config{HTTP: HTTPConfig{PublicBaseURL: tc.base}}
			got, off := cfg.OAuthAddresses()
			assert.Equal(t, tc.off, off)
			assert.Equal(t, tc.issuer, got.Issuer)
			assert.Equal(t, tc.resource, got.Resource)
		})
	}
}

func TestLoad_RefreshReuseWindow(t *testing.T) {
	cfg, err := Load(writeYAML(t, minimalDatabase))
	require.NoError(t, err)
	assert.Equal(t, 30*time.Second, *cfg.OAuth.RefreshReuseWindow)

	cfg, err = Load(writeYAML(t, minimalDatabase+"oauth:\n  refresh_reuse_window: 0s\n"))
	require.NoError(t, err)
	assert.Zero(t, *cfg.OAuth.RefreshReuseWindow, "0 turns the window off")

	_, err = Load(writeYAML(t, minimalDatabase+"oauth:\n  refresh_reuse_window: 6m\n"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "oauth.refresh_reuse_window must be between 0 and 5m0s, got 6m0s")
}

func TestLoad_GRPCPublicURL(t *testing.T) {
	for name, tc := range map[string]struct{ yaml, want string }{
		"https":                     {yaml: "public_url: https://grpc.example.com:443"},
		"http on loopback":          {yaml: "public_url: http://127.0.0.1:9900"},
		"http elsewhere, allowed":   {yaml: "public_url: http://grpc.internal:9900\n  allow_insecure_public_url: true"},
		"http elsewhere":            {yaml: "public_url: http://grpc.internal:9900", want: "set grpc.allow_insecure_public_url=true"},
		"no scheme":                 {yaml: "public_url: grpc.example.com:9900", want: "is not a URL"},
		"other scheme":              {yaml: "public_url: grpcs://grpc.example.com", want: "must be an https:// or http:// URL"},
		"a path":                    {yaml: "public_url: https://grpc.example.com/api", want: "a scheme, a host and a port only"},
		"insecure without the URL":  {yaml: "allow_insecure_public_url: true", want: "grpc.public_url is not"},
		"trailing slash is allowed": {yaml: "public_url: https://grpc.example.com/"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Load(writeYAML(t, minimalDatabase+"grpc:\n  "+tc.yaml+"\n"))
			if tc.want == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
		})
	}
}

func TestOAuthAddresses_GRPC(t *testing.T) {
	addr := ":9900"
	off := ""
	cfg := Config{HTTP: HTTPConfig{PublicBaseURL: "https://telescope.example.com/"}, GRPC: GRPCConfig{Addr: &addr, PublicURL: "https://grpc.example.com:443/"}}
	got, reason := cfg.OAuthAddresses()
	assert.Empty(t, reason)
	assert.Equal(t, "https://telescope.example.com/grpc", got.GRPCResource)
	assert.Equal(t, "https://grpc.example.com:443", got.GRPCURL)

	cfg.GRPC.PublicURL = ""
	got, _ = cfg.OAuthAddresses()
	assert.Empty(t, got.GRPCResource, "no sign-in of telescopectl without a public address of the gRPC API")

	cfg.GRPC.PublicURL = "https://grpc.example.com"
	cfg.GRPC.Addr = &off
	got, _ = cfg.OAuthAddresses()
	assert.Empty(t, got.GRPCResource, "nor with the gRPC API off")

	assert.True(t, GRPCConfig{PublicURL: "http://grpc.internal:9900"}.InsecurePublicURL())
	assert.False(t, GRPCConfig{PublicURL: "http://localhost:9900"}.InsecurePublicURL())
	assert.False(t, GRPCConfig{PublicURL: "https://grpc.internal"}.InsecurePublicURL())
}

func TestLoad_OAuthUnderMCPStillWorks(t *testing.T) {
	cfg, err := Load(writeYAML(t, minimalDatabase+"mcp:\n  oauth:\n    access_token_ttl: 10m\n    client_documents:\n      enabled: false\n"))
	require.NoError(t, err)
	assert.Equal(t, 10*time.Minute, cfg.OAuth.AccessTokenTTL)
	assert.False(t, cfg.OAuth.ClientDocuments.IsEnabled())
	assert.Equal(t, 30*time.Second, *cfg.OAuth.RefreshReuseWindow)
	assert.Equal(t, map[string]string{"mcp.oauth": "oauth"}, cfg.DeprecatedKeys())

	cfg, err = Load(writeYAML(t, minimalDatabase+"oauth:\n  access_token_ttl: 10m\n"))
	require.NoError(t, err)
	assert.Empty(t, cfg.DeprecatedKeys())

	_, err = Load(writeYAML(t, minimalDatabase+"oauth:\n  access_token_ttl: 10m\nmcp:\n  oauth:\n    access_token_ttl: 10m\n"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "oauth and mcp.oauth are both set")

	for _, key := range []string{"refresh_reuse_window: 0s", "device_flow:\n      enabled: true"} {
		_, err = Load(writeYAML(t, minimalDatabase+"mcp:\n  oauth:\n    "+key+"\n"))
		assert.Error(t, err, "a key that came after the move is only under oauth: %s", key)
	}
}

func TestLoad_DeviceFlow(t *testing.T) {
	cfg, err := Load(writeYAML(t, minimalDatabase))
	require.NoError(t, err)
	assert.False(t, cfg.OAuth.DeviceFlow.Enabled, "off unless turned on")
	assert.Equal(t, 168*time.Hour, cfg.OAuth.DeviceFlow.MaxTTL)

	cfg, err = Load(writeYAML(t, minimalDatabase+"oauth:\n  device_flow:\n    enabled: true\n    max_ttl: 24h\n"))
	require.NoError(t, err)
	assert.True(t, cfg.OAuth.DeviceFlow.Enabled)
	assert.Equal(t, 24*time.Hour, cfg.OAuth.DeviceFlow.MaxTTL)

	for _, ttl := range []string{"30m", "2161h"} {
		_, err = Load(writeYAML(t, minimalDatabase+"oauth:\n  device_flow:\n    max_ttl: "+ttl+"\n"))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "oauth.device_flow.max_ttl must be between 1h0m0s and 2160h0m0s")
	}
}
