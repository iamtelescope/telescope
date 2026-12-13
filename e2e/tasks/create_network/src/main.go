package main

import (
	"context"
	"fmt"

	"github.com/iamtelescope/axon/sdk"

	"github.com/iamtelescope/telescope-e2e/internal/dock"
	createnetworkpb "github.com/iamtelescope/telescope-e2e/tasks/create_network"
)

type createNetwork struct{}

func (createNetwork) Execute(ctx context.Context, in *createnetworkpb.Input) (*createnetworkpb.Output, error) {
	log := sdk.Logger()
	name := in.GetNetworkName()
	if name == "" {
		name = "telescope-e2e"
	}
	if dock.NetworkExists(ctx, name) {
		log.Info("network already exists", "network", name)
	} else {
		log.Info("creating docker network", "network", name)
		if err := dock.NetworkCreate(ctx, name); err != nil {
			return nil, fmt.Errorf("create network %q: %w", name, err)
		}
		log.Info("network created", "network", name)
	}
	return &createnetworkpb.Output{NetworkName: name}, nil
}

func (createNetwork) Revert(ctx context.Context, in *createnetworkpb.Input, out *createnetworkpb.Output) error {
	name := out.GetNetworkName()
	if name == "" {
		name = in.GetNetworkName()
	}
	if name == "" || !dock.NetworkExists(ctx, name) {
		return nil
	}
	return dock.NetworkRemove(ctx, name)
}

func main() { sdk.RunProto[*createnetworkpb.Input, *createnetworkpb.Output](createNetwork{}) }
