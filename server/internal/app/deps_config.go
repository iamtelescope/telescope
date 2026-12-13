package app

import (
	"github.com/iamtelescope/telescope/internal/config"
	confighandler "github.com/iamtelescope/telescope/internal/web/handlers/config"
)

func buildConfigHandler(cfg config.Config) *confighandler.Handler {
	h := confighandler.NewHandler(cfg.Frontend, cfg.Datasources.Kubernetes.Kubeconfig)
	h.SetMCPLogLimits(*cfg.MCP.Logs.MaxRows, *cfg.MCP.Logs.MaxBytes)
	addrs, _ := cfg.OAuthAddresses()
	h.SetMCP(cfg.MCP.IsEnabled(), addrs.Resource)
	return h
}
