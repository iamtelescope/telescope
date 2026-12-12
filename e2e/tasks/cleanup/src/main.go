package main

import (
	"context"
	"fmt"

	"github.com/iamtelescope/axon/sdk"

	"github.com/iamtelescope/telescope-e2e/internal/dock"
	cleanuppb "github.com/iamtelescope/telescope-e2e/tasks/cleanup"
)

type cleanup struct{}

func (cleanup) Execute(ctx context.Context, in *cleanuppb.Input) (*cleanuppb.Output, error) {
	log := sdk.Logger()
	var errs []error

	for _, name := range append([]string{
		in.GetTelescope().GetContainerName(),
		in.GetClickhouse().GetContainerName(),
		in.GetPostgres().GetContainerName(),
	}, in.GetExtraContainers()...) {
		if name == "" || !dock.ContainerExists(ctx, name) {
			continue
		}
		log.Info("removing container", "container", name)
		if err := dock.ContainerRemove(ctx, name); err != nil {
			errs = append(errs, fmt.Errorf("remove %s: %w", name, err))
		}
	}

	if network := in.GetNetwork().GetNetworkName(); network != "" {
		log.Info("removing network", "network", network)
		if err := dock.NetworkRemove(ctx, network); err != nil {
			errs = append(errs, fmt.Errorf("remove network %s: %w", network, err))
		}
	}

	if len(errs) > 0 {
		return nil, fmt.Errorf("cleanup left resources behind: %v", errs)
	}
	log.Info("environment torn down")
	return &cleanuppb.Output{}, nil
}

func main() {
	sdk.RunProto[*cleanuppb.Input, *cleanuppb.Output](cleanup{})
}
