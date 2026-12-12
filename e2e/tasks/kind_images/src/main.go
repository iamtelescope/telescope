package main

import (
	"context"
	"fmt"
	"os/exec"
	"slices"

	"github.com/iamtelescope/axon/sdk"

	"github.com/iamtelescope/telescope-e2e/internal/kube"
	kindimagespb "github.com/iamtelescope/telescope-e2e/tasks/kind_images"
)

type kindImages struct{}

func (kindImages) Execute(ctx context.Context, in *kindimagespb.Input) (*kindimagespb.Output, error) {
	cluster := in.GetCluster().GetClusterName()
	if cluster == "" {
		return nil, fmt.Errorf("kind_cluster dependency missing")
	}
	log := sdk.Logger()
	for _, img := range in.GetLocalOnly() {
		if exec.CommandContext(ctx, "docker", "image", "inspect", img).Run() != nil {
			return nil, fmt.Errorf("image %s is not on the host; build it first (make docker-build-server)", img)
		}
		log.Info("loading image into kind", "image", img, "cluster", cluster)
		if _, err := kube.Kind(ctx, "load", "docker-image", img, "--name", cluster); err != nil {
			return nil, err
		}
	}
	node := cluster + "-control-plane"
	for _, img := range in.GetImages() {
		log.Info("pulling image on the node", "image", img, "node", node)
		if out, err := exec.CommandContext(ctx, "docker", "exec", node, "crictl", "pull", img).CombinedOutput(); err != nil {
			return nil, fmt.Errorf("crictl pull %s on %s: %s", img, node, out)
		}
	}
	return &kindimagespb.Output{Images: append(slices.Clone(in.GetLocalOnly()), in.GetImages()...)}, nil
}

func main() {
	sdk.RunProto[*kindimagespb.Input, *kindimagespb.Output](kindImages{})
}
