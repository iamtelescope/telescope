package config

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	WorkerModeInProcess = "in-process"
	WorkerModeExternal  = "external"
	WorkerModeDisabled  = "disabled"
)

var workerModes = []string{WorkerModeInProcess, WorkerModeExternal, WorkerModeDisabled}

// Mode is the whole of a worker's configuration. A `settings:` block used to
// be accepted here as a raw node for workers to decode as they liked, and
// nothing ever decoded one -- the poller's reconcile interval is a constant,
// so a `reconcile_interval` written into the file was read, kept and ignored.
// Decoding is strict, so dropping the field turns that into the error it
// should always have been. Give it back when a worker actually reads one.
type WorkerConfig struct {
	Mode string `yaml:"mode"`
}

func (w *WorkerConfig) applyDefaults() {
	if w.Mode == "" {
		w.Mode = WorkerModeInProcess
	}
}

func (w WorkerConfig) validate(path string) error {
	if slices.Contains(workerModes, w.Mode) {
		return nil
	}
	return fmt.Errorf("%s.mode must be one of %v, got %q", path, workerModes, w.Mode)
}

func (w WorkerConfig) RunsInProcess() bool { return w.Mode == WorkerModeInProcess }

func (w WorkerConfig) Disabled() bool { return w.Mode == WorkerModeDisabled }

type DatasourcesConfig struct {
	Kubernetes KubernetesConfig `yaml:"kubernetes"`
	ClickHouse ClickHouseConfig `yaml:"clickhouse"`
	StarRocks  SQLSourceConfig  `yaml:"starrocks"`
}

type ClickHouseConfig struct {
	Pool       SourcePoolConfig `yaml:"pool"`
	LogQueries bool             `yaml:"log_queries"`
}

type SQLSourceConfig struct {
	Pool SourcePoolConfig `yaml:"pool"`
}

const (
	defaultSourcePoolMaxOpenConns = 100
	defaultSourcePoolMaxIdleConns = 2
	defaultSourcePoolIdleTimeout  = time.Minute
)

type SourcePoolConfig struct {
	MaxOpenConns int           `yaml:"max_open_conns"`
	MaxIdleConns int           `yaml:"max_idle_conns"`
	IdleTimeout  time.Duration `yaml:"idle_timeout"`
}

func (p *SourcePoolConfig) applyDefaults() {
	if p.MaxOpenConns == 0 {
		p.MaxOpenConns = defaultSourcePoolMaxOpenConns
	}
	if p.MaxIdleConns == 0 {
		p.MaxIdleConns = min(defaultSourcePoolMaxIdleConns, max(p.MaxOpenConns, 1))
	}
	if p.IdleTimeout == 0 {
		p.IdleTimeout = defaultSourcePoolIdleTimeout
	}
}

func (p SourcePoolConfig) validate(path string) error {
	if p.MaxOpenConns < 1 {
		return fmt.Errorf("%s.max_open_conns must be at least 1, got %d", path, p.MaxOpenConns)
	}
	if p.MaxIdleConns < 1 {
		return fmt.Errorf("%s.max_idle_conns must be at least 1, got %d", path, p.MaxIdleConns)
	}
	if p.MaxIdleConns > p.MaxOpenConns {
		return fmt.Errorf("%s.max_idle_conns (%d) must not be more than max_open_conns (%d)", path, p.MaxIdleConns, p.MaxOpenConns)
	}
	if p.IdleTimeout < time.Second {
		return fmt.Errorf("%s.idle_timeout must be at least 1s, got %s", path, p.IdleTimeout)
	}
	return nil
}

type KubernetesConfig struct {
	Workers    KubernetesWorkers `yaml:"workers"`
	Kubeconfig KubeconfigConfig  `yaml:"kubeconfig"`
}

type KubeconfigConfig struct {
	Enabled      *bool    `yaml:"enabled"`
	AllowedPaths []string `yaml:"allowed_paths"`
}

func (k *KubeconfigConfig) applyDefaults() {
	if k.Enabled == nil {
		enabled := true
		k.Enabled = &enabled
	}
	if k.AllowedPaths == nil {
		k.AllowedPaths = []string{"~/.kube/config"}
	}
}

func (k KubeconfigConfig) IsEnabled() bool { return k.Enabled == nil || *k.Enabled }

func (k KubeconfigConfig) validate(path string) error {
	for _, mask := range k.AllowedPaths {
		if mask != "~" && !strings.HasPrefix(mask, "~/") && !filepath.IsAbs(mask) {
			return fmt.Errorf("%s.allowed_paths: %q must be absolute or start with ~/", path, mask)
		}
		if _, err := filepath.Match(mask, ""); err != nil {
			return fmt.Errorf("%s.allowed_paths: %q is not a valid mask: %w", path, mask, err)
		}
	}
	return nil
}

type KubernetesWorkers struct {
	Poller WorkerConfig `yaml:"poller"`
}

func (d *DatasourcesConfig) applyDefaults() {
	d.Kubernetes.Workers.Poller.applyDefaults()
	d.Kubernetes.Kubeconfig.applyDefaults()
	d.ClickHouse.Pool.applyDefaults()
	d.StarRocks.Pool.applyDefaults()
}

func (d DatasourcesConfig) validate() error {
	if err := d.Kubernetes.Workers.Poller.validate("datasources.kubernetes.workers.poller"); err != nil {
		return err
	}
	if err := d.ClickHouse.Pool.validate("datasources.clickhouse.pool"); err != nil {
		return err
	}
	if err := d.StarRocks.Pool.validate("datasources.starrocks.pool"); err != nil {
		return err
	}
	return d.Kubernetes.Kubeconfig.validate("datasources.kubernetes.kubeconfig")
}
