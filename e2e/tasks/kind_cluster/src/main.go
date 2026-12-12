package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/iamtelescope/axon/sdk"

	"github.com/iamtelescope/telescope-e2e/internal/kube"
	kindclusterpb "github.com/iamtelescope/telescope-e2e/tasks/kind_cluster"
)

type kindCluster struct{}

const clusterConfig = `kind: Cluster
apiVersion: kind.x-k8s.io/v1alpha4
nodes:
  - role: control-plane
    extraPortMappings:
      - containerPort: %d
        hostPort: %d
      - containerPort: %d
        hostPort: %d
`

func exists(ctx context.Context, name string) (bool, error) {
	out, err := kube.Kind(ctx, "get", "clusters")
	if err != nil {
		return false, err
	}
	return slices.Contains(strings.Fields(out), name), nil
}

func (kindCluster) Execute(ctx context.Context, in *kindclusterpb.Input) (*kindclusterpb.Output, error) {
	name := in.GetClusterName()
	if name == "" {
		name = "telescope-e2e"
	}
	httpPort, grpcPort := in.GetHttpPort(), in.GetGrpcPort()
	if httpPort == 0 {
		httpPort = 30898
	}
	if grpcPort == 0 {
		grpcPort = 30900
	}
	log := sdk.Logger()

	cwd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(cwd, "output")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	cfgPath := filepath.Join(dir, name+"-kind.yaml")
	if err := os.WriteFile(cfgPath, []byte(fmt.Sprintf(clusterConfig, httpPort, httpPort, grpcPort, grpcPort)), 0o644); err != nil {
		return nil, err
	}
	kubeconfig := filepath.Join(dir, name+".kubeconfig")

	if found, err := exists(ctx, name); err != nil {
		return nil, err
	} else if found {
		log.Info("deleting a cluster left by an earlier run", "cluster", name)
		if _, err := kube.Kind(ctx, "delete", "cluster", "--name", name, "--kubeconfig", kubeconfig); err != nil {
			return nil, err
		}
	}

	log.Info("creating kind cluster", "cluster", name, "httpPort", httpPort, "grpcPort", grpcPort)
	if _, err := kube.Kind(ctx, "create", "cluster", "--name", name, "--config", cfgPath, "--kubeconfig", kubeconfig, "--wait", "180s"); err != nil {
		return nil, err
	}
	log.Info("kind cluster ready", "cluster", name, "kubeconfig", kubeconfig)
	return &kindclusterpb.Output{
		ClusterName:   name,
		Kubeconfig:    kubeconfig,
		HttpPort:      httpPort,
		GrpcPort:      grpcPort,
		DockerNetwork: "kind",
	}, nil
}

func (kindCluster) Revert(ctx context.Context, in *kindclusterpb.Input, out *kindclusterpb.Output) error {
	name := out.GetClusterName()
	if name == "" {
		name = in.GetClusterName()
	}
	if name == "" {
		name = "telescope-e2e"
	}
	if found, err := exists(ctx, name); err != nil || !found {
		return err
	}
	args := []string{"delete", "cluster", "--name", name}
	if out.GetKubeconfig() != "" {
		args = append(args, "--kubeconfig", out.GetKubeconfig())
	}
	_, err := kube.Kind(ctx, args...)
	return err
}

func main() {
	sdk.RunProto[*kindclusterpb.Input, *kindclusterpb.Output](kindCluster{})
}
