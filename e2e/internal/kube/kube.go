package kube

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("%s %s: %s", name, strings.Join(args, " "), msg)
	}
	return strings.TrimSpace(out.String()), nil
}

func Kind(ctx context.Context, args ...string) (string, error) {
	return run(ctx, "", "kind", args...)
}

type Cluster struct {
	Name       string
	Kubeconfig string
}

func (c Cluster) Kubectl(ctx context.Context, args ...string) (string, error) {
	return run(ctx, "", "kubectl", append([]string{"--kubeconfig", c.Kubeconfig}, args...)...)
}

func (c Cluster) Apply(ctx context.Context, manifest string) error {
	_, err := run(ctx, manifest, "kubectl", "--kubeconfig", c.Kubeconfig, "apply", "-f", "-")
	return err
}

func (c Cluster) Helm(ctx context.Context, args ...string) (string, error) {
	return run(ctx, "", "helm", append([]string{"--kubeconfig", c.Kubeconfig}, args...)...)
}

func (c Cluster) KubectlCmd(ctx context.Context, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, "kubectl", append([]string{"--kubeconfig", c.Kubeconfig}, args...)...)
}

func RepoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "helm", "Chart.yaml")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("no helm/Chart.yaml above the working directory")
		}
		dir = parent
	}
}
