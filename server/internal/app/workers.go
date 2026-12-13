package app

import (
	"context"
	"sort"

	"github.com/iamtelescope/telescope/internal/background"
	"github.com/iamtelescope/telescope/internal/config"
	k8s "github.com/iamtelescope/telescope/internal/domain/datasources/kubernetes"
)

const (
	WorkerKubernetesPoller = "kubernetes-poller"
	WorkerAuditCleaner     = "audit-cleaner"
)

func registerWorkers(rt *Runtime) {
	rt.Workers.Register(WorkerKubernetesPoller, func() (background.Worker, error) {
		return newK8sPollerWorker(rt), nil
	})
	rt.Workers.Register(WorkerAuditCleaner, func() (background.Worker, error) {
		return newAuditCleanerWorker(rt), nil
	})
}

func WorkerNames() []string {
	names := make([]string, 0, len(workerConfigs))
	for name := range workerConfigs {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

var workerConfigs = map[string]func(config.Config) config.WorkerConfig{
	WorkerKubernetesPoller: func(c config.Config) config.WorkerConfig {
		return c.Datasources.Kubernetes.Workers.Poller
	},
	WorkerAuditCleaner: func(c config.Config) config.WorkerConfig {
		return c.Audit.Cleaner
	},
}

func WorkerConfigFor(cfg config.Config, name string) (config.WorkerConfig, bool) {
	get, ok := workerConfigs[name]
	if !ok {
		return config.WorkerConfig{}, false
	}
	return get(cfg), true
}

type k8sPollerWorker struct {
	manager *k8s.Manager
}

func newK8sPollerWorker(rt *Runtime) *k8sPollerWorker {
	return &k8sPollerWorker{manager: buildK8sPoller(rt.Store, rt.Secrets, rt.Logger)}
}

func (w *k8sPollerWorker) Name() string { return WorkerKubernetesPoller }

func (w *k8sPollerWorker) Run(ctx context.Context) error {
	w.manager.Run(ctx)
	return nil
}
