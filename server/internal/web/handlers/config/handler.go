package config

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/iamtelescope/telescope/internal/config"
	"github.com/iamtelescope/telescope/internal/domain/datasources/incluster"
	"github.com/iamtelescope/telescope/internal/response"
)

type Handler struct {
	frontend   config.FrontendConfig
	kubeconfig config.KubeconfigConfig
	basePath   string
	mcpLogs    mcpLogsResponse
	mcp        mcpResponse
}

func NewHandler(cfg config.FrontendConfig, kubeconfig config.KubeconfigConfig) *Handler {
	return &Handler{frontend: cfg, kubeconfig: kubeconfig}
}

func (h *Handler) SetBasePath(basePath string) {
	h.basePath = basePath
}

func (h *Handler) SetMCPLogLimits(maxRows, maxBytes int) {
	h.mcpLogs = mcpLogsResponse{MaxRows: maxRows, MaxBytes: maxBytes}
}

func (h *Handler) SetMCP(enabled bool, oauthResource string) {
	h.mcp = mcpResponse{Enabled: enabled, OAuthResource: oauthResource}
}

func (h *Handler) RegisterRoutes(r gin.IRouter) {
	r.GET("/ui/v1/config", h.getConfig)
}

type frontendResponse struct {
	GitHubURL     string             `json:"github_url"`
	ShowGitHubURL bool               `json:"show_github_url"`
	DocsURL       string             `json:"docs_url"`
	ShowDocsURL   bool               `json:"show_docs_url"`
	BaseURL       string             `json:"base_url"`
	Kubeconfig    kubeconfigResponse `json:"kubeconfig"`
	InCluster     bool               `json:"in_cluster"`
	MCPLogs       mcpLogsResponse    `json:"mcp_logs"`
	MCP           mcpResponse        `json:"mcp"`
}

type mcpResponse struct {
	Enabled       bool   `json:"enabled"`
	OAuthResource string `json:"oauth_resource"`
}

type mcpLogsResponse struct {
	MaxRows  int `json:"max_rows"`
	MaxBytes int `json:"max_bytes"`
}

type kubeconfigResponse struct {
	Enabled      bool     `json:"enabled"`
	AllowedPaths []string `json:"allowed_paths"`
}

func (h *Handler) getConfig(c *gin.Context) {
	body := frontendResponse{
		GitHubURL: h.frontend.GitHubURL,
		DocsURL:   h.frontend.DocsURL,
		BaseURL:   h.basePath,
		Kubeconfig: kubeconfigResponse{
			Enabled:      h.kubeconfig.IsEnabled(),
			AllowedPaths: append([]string{}, h.kubeconfig.AllowedPaths...),
		},
		InCluster: incluster.Available(),
		MCPLogs:   h.mcpLogs,
		MCP:       h.mcp,
	}
	if h.frontend.ShowDocsURL != nil {
		body.ShowDocsURL = *h.frontend.ShowDocsURL
	}
	if h.frontend.ShowGitHubURL != nil {
		body.ShowGitHubURL = *h.frontend.ShowGitHubURL
	}
	c.JSON(http.StatusOK, response.New().WithData(body))
}
