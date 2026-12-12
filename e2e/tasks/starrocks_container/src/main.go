package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/iamtelescope/axon/sdk"

	"github.com/iamtelescope/telescope-e2e/internal/dock"
	"github.com/iamtelescope/telescope-e2e/internal/sr"
	starrockscontainerpb "github.com/iamtelescope/telescope-e2e/tasks/starrocks_container"
)

const queryPort = 9030

type starRocksContainer struct{}

func (starRocksContainer) Execute(ctx context.Context, in *starrockscontainerpb.Input) (*starrockscontainerpb.Output, error) {
	image := in.GetImage()
	if image == "" {
		image = "starrocks/allin1-ubuntu:3.3-latest"
	}
	name := in.GetContainerName()
	if name == "" {
		name = "telescope-e2e-starrocks"
	}
	network := in.GetNetwork().GetNetworkName()
	if network == "" {
		return nil, fmt.Errorf("network dependency missing")
	}
	timeout := in.GetReadyTimeout()
	if timeout == 0 {
		timeout = 300
	}

	log := sdk.Logger()
	if dock.ContainerExists(ctx, name) {
		log.Info("removing existing container", "container", name)
		if err := dock.ContainerRemove(ctx, name); err != nil {
			return nil, err
		}
	}

	log.Info("starting starrocks container", "container", name, "image", image, "network", network)
	if _, err := dock.Run(ctx, dock.RunOpts{Image: image, Name: name, Network: network}); err != nil {
		return nil, err
	}

	deadline := time.Now().Add(time.Duration(timeout) * time.Second)
	var last string
	for attempt := 1; ; attempt++ {
		// SHOW BACKENDS has one line for the backend; its Alive column is
		// "true" once the backend has registered with the frontend.
		out, err := sr.Exec(ctx, name, "SHOW BACKENDS")
		if err == nil && strings.Contains(out, "\ttrue\t") {
			log.Info("starrocks is ready", "attempts", attempt)
			break
		}
		if err != nil {
			last = err.Error()
		} else {
			last = "no backend is alive yet"
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("starrocks not ready after %ds: %s", timeout, last)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}

	return &starrockscontainerpb.Output{ContainerName: name, Host: name, Port: queryPort}, nil
}

func (starRocksContainer) Revert(ctx context.Context, in *starrockscontainerpb.Input, out *starrockscontainerpb.Output) error {
	name := out.GetContainerName()
	if name == "" {
		name = in.GetContainerName()
	}
	if name == "" || !dock.ContainerExists(ctx, name) {
		return nil
	}
	return dock.ContainerRemove(ctx, name)
}

func main() {
	sdk.RunProto[*starrockscontainerpb.Input, *starrockscontainerpb.Output](starRocksContainer{})
}
