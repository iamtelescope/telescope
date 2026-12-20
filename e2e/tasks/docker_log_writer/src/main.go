package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/iamtelescope/axon/sdk"

	"github.com/iamtelescope/telescope-e2e/internal/dock"
	dockerlogwriterpb "github.com/iamtelescope/telescope-e2e/tasks/docker_log_writer"
)

const marker = "tail-e2e line"

type dockerLogWriter struct{}

func (dockerLogWriter) Execute(ctx context.Context, in *dockerlogwriterpb.Input) (*dockerlogwriterpb.Output, error) {
	image := in.GetImage()
	if image == "" {
		image = "busybox:1.36"
	}
	name := in.GetContainerName()
	if name == "" {
		name = "telescope-e2e-log-writer"
	}
	if dock.ContainerExists(ctx, name) {
		if err := dock.ContainerRemove(ctx, name); err != nil {
			return nil, err
		}
	}
	script := fmt.Sprintf(`i=0; while true; do echo "%s $i"; i=$((i+1)); sleep 0.2; done`, marker)
	if _, err := dock.Run(ctx, dock.RunOpts{Image: image, Name: name, Cmd: []string{"sh", "-c", script}}); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		out, _, err := dock.Logs(ctx, name)
		if err == nil && strings.Contains(out, marker+" 0") {
			break
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("container %s printed no line in 30s (%v)", name, err)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
	sdk.Logger().Info("log writer started", "container", name)
	return &dockerlogwriterpb.Output{ContainerName: name, Marker: marker}, nil
}

func (dockerLogWriter) Revert(ctx context.Context, in *dockerlogwriterpb.Input, out *dockerlogwriterpb.Output) error {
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
	sdk.RunProto[*dockerlogwriterpb.Input, *dockerlogwriterpb.Output](dockerLogWriter{})
}
