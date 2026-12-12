package app

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/iamtelescope/telescope/internal/domain/connections"
	k8s "github.com/iamtelescope/telescope/internal/domain/datasources/kubernetes"
	"github.com/iamtelescope/telescope/internal/store"
)

type k8sConnResolver struct {
	store   store.Store
	secrets *connections.Secrets
}

func (r k8sConnResolver) ResolveConnectionData(ctx context.Context, connectionID int64) (json.RawMessage, error) {
	conn, err := r.store.GetConnection(ctx, connectionID)
	if err != nil {
		return nil, err
	}
	return r.secrets.ResolveSecrets(ctx, conn)
}

func buildK8sPoller(s store.Store, secrets *connections.Secrets, logger *slog.Logger) *k8s.Manager {
	m := k8s.NewManager(s, k8sConnResolver{store: s, secrets: secrets}, logger)
	m.SubscribeConfigChanges()
	return m
}
