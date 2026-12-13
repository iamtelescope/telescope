package main

import (
	"context"
	"errors"

	"github.com/iamtelescope/axon/sdk"

	"github.com/iamtelescope/telescope-e2e/internal/dock"
	"github.com/iamtelescope/telescope-e2e/internal/kube"
	kindcleanuppb "github.com/iamtelescope/telescope-e2e/tasks/kind_cleanup"
)

type kindCleanup struct{}

func (kindCleanup) Execute(ctx context.Context, in *kindcleanuppb.Input) (*kindcleanuppb.Output, error) {
	var errs []error
	if name := in.GetCluster().GetClusterName(); name != "" {
		if _, err := kube.Kind(ctx, "delete", "cluster", "--name", name, "--kubeconfig", in.GetCluster().GetKubeconfig()); err != nil {
			errs = append(errs, err)
		}
	}
	if name := in.GetPostgres().GetContainerName(); name != "" && dock.ContainerExists(ctx, name) {
		if err := dock.ContainerRemove(ctx, name); err != nil {
			errs = append(errs, err)
		}
	}
	if name := in.GetNetwork().GetNetworkName(); name != "" && dock.NetworkExists(ctx, name) {
		if err := dock.NetworkRemove(ctx, name); err != nil {
			errs = append(errs, err)
		}
	}
	sdk.Logger().Info("kind environment removed")
	return &kindcleanuppb.Output{}, errors.Join(errs...)
}

func main() {
	sdk.RunProto[*kindcleanuppb.Input, *kindcleanuppb.Output](kindCleanup{})
}
