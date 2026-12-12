package config_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/config"
	"github.com/iamtelescope/telescope/internal/domain/datasources/incluster"
	confighandler "github.com/iamtelescope/telescope/internal/web/handlers/config"
)

type configEnvelope struct {
	Result bool `json:"result"`
	Data   struct {
		GitHubURL     string `json:"github_url"`
		ShowGitHubURL bool   `json:"show_github_url"`
		DocsURL       string `json:"docs_url"`
		ShowDocsURL   bool   `json:"show_docs_url"`
		BaseURL       string `json:"base_url"`
		Kubeconfig    struct {
			Enabled      bool     `json:"enabled"`
			AllowedPaths []string `json:"allowed_paths"`
		} `json:"kubeconfig"`
		InCluster bool `json:"in_cluster"`
		MCPLogs   struct {
			MaxRows  int `json:"max_rows"`
			MaxBytes int `json:"max_bytes"`
		} `json:"mcp_logs"`
		MCP struct {
			Enabled       bool   `json:"enabled"`
			OAuthResource string `json:"oauth_resource"`
		} `json:"mcp"`
	} `json:"data"`
}

func newEngine(cfg config.FrontendConfig, basePath ...string) *gin.Engine {
	return newEngineWithKubeconfig(cfg, config.KubeconfigConfig{}, basePath...)
}

func newEngineWithKubeconfig(cfg config.FrontendConfig, kubeconfig config.KubeconfigConfig, basePath ...string) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	h := confighandler.NewHandler(cfg, kubeconfig)
	if len(basePath) > 0 {
		h.SetBasePath(basePath[0])
	}
	h.RegisterRoutes(r)
	return r
}

func TestGetConfig_HappyPath_PassesYAMLThrough(t *testing.T) {
	showGH, showDocs := true, false
	r := newEngine(config.FrontendConfig{
		GitHubURL:     "https://github.com/example/telescope",
		ShowGitHubURL: &showGH,
		DocsURL:       "https://docs.example.net",
		ShowDocsURL:   &showDocs,
	}, "/telescope")

	req := httptest.NewRequest(http.MethodGet, "/ui/v1/config", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	var env configEnvelope
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &env))
	assert.True(t, env.Result)
	assert.Equal(t, "https://github.com/example/telescope", env.Data.GitHubURL)
	assert.Equal(t, "https://docs.example.net", env.Data.DocsURL)
	assert.False(t, env.Data.ShowDocsURL)
	assert.True(t, env.Data.ShowGitHubURL,
		"show_github_url gates the GitHub footer item in AppShell.tsx; without it on the "+
			"wire the SPA default (false) wins and the config option does nothing")
	assert.Equal(t, "/telescope", env.Data.BaseURL,
		"base_url reports the RESOLVED prefix, which is derived from http.public_base_url")
}

func TestGetConfig_BaseURLEmptyAtRoot(t *testing.T) {
	r := newEngine(config.FrontendConfig{GitHubURL: "x", DocsURL: "y"})
	req := httptest.NewRequest(http.MethodGet, "/ui/v1/config", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	var env configEnvelope
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &env))
	assert.Equal(t, "", env.Data.BaseURL)
}

func TestGetConfig_NilPointers_DegradeToFalse(t *testing.T) {
	r := newEngine(config.FrontendConfig{
		GitHubURL: "x",
		DocsURL:   "y",
	})
	req := httptest.NewRequest(http.MethodGet, "/ui/v1/config", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	var env configEnvelope
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &env))
	assert.False(t, env.Data.ShowDocsURL,
		"nil pointer must degrade to JSON false, not panic")
	assert.False(t, env.Data.ShowGitHubURL,
		"nil pointer must degrade to JSON false, not panic")
}

func TestGetConfig_WireFieldNames_FrontendContract(t *testing.T) {
	showGH, showDocs := true, true
	r := newEngine(config.FrontendConfig{
		GitHubURL:     "g",
		ShowGitHubURL: &showGH,
		DocsURL:       "d",
		ShowDocsURL:   &showDocs,
	})
	req := httptest.NewRequest(http.MethodGet, "/ui/v1/config", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	body := w.Body.String()
	for _, key := range []string{
		`"github_url"`, `"show_github_url"`, `"docs_url"`, `"show_docs_url"`, `"base_url"`,
		`"kubeconfig"`, `"enabled"`, `"allowed_paths"`, `"in_cluster"`,
	} {
		assert.Contains(t, body, key,
			"SPA contract: data.%s must appear under data", key)
	}
}

func TestGetConfig_TellsTheFormAboutTheKubeconfigMode(t *testing.T) {
	off := false
	r := newEngineWithKubeconfig(config.FrontendConfig{}, config.KubeconfigConfig{
		Enabled: &off, AllowedPaths: []string{"/etc/telescope/*.yaml"},
	})
	req := httptest.NewRequest(http.MethodGet, "/ui/v1/config", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	var env configEnvelope
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &env))
	assert.False(t, env.Data.Kubeconfig.Enabled)
	assert.Equal(t, []string{"/etc/telescope/*.yaml"}, env.Data.Kubeconfig.AllowedPaths)

	r = newEngine(config.FrontendConfig{})
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/ui/v1/config", nil))
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &env))
	assert.True(t, env.Data.Kubeconfig.Enabled, "an unset switch is on, as in the config defaults")
	assert.NotNil(t, env.Data.Kubeconfig.AllowedPaths, "an empty list, not null")
}

func TestGetConfig_TellsTheFormWhetherTheServerRunsInAPod(t *testing.T) {
	d := t.TempDir()
	t.Cleanup(incluster.SetServiceAccountDir(d))
	t.Setenv("KUBERNETES_SERVICE_HOST", "10.0.0.1")
	t.Setenv("KUBERNETES_SERVICE_PORT", "443")
	get := func() bool {
		w := httptest.NewRecorder()
		newEngine(config.FrontendConfig{}).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/ui/v1/config", nil))
		var env configEnvelope
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &env))
		return env.Data.InCluster
	}
	assert.False(t, get(), "no token is mounted")

	require.NoError(t, os.WriteFile(filepath.Join(d, "token"), []byte("t"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(d, "ca.crt"), []byte("CA"), 0o600))
	assert.True(t, get())
}

func TestGetConfig_TellsTheFormTheMCPLogMaximum(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	h := confighandler.NewHandler(config.FrontendConfig{}, config.KubeconfigConfig{})
	h.SetMCPLogLimits(200, 65536)
	h.SetMCP(true, "https://telescope.example.com/mcp")
	h.RegisterRoutes(r)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/ui/v1/config", nil))

	var env configEnvelope
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &env))
	assert.Equal(t, 200, env.Data.MCPLogs.MaxRows)
	assert.Equal(t, 65536, env.Data.MCPLogs.MaxBytes)
	assert.True(t, env.Data.MCP.Enabled)
	assert.Equal(t, "https://telescope.example.com/mcp", env.Data.MCP.OAuthResource)
}
