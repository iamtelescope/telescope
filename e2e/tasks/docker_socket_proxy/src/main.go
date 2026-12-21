package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/iamtelescope/axon/sdk"

	"github.com/iamtelescope/telescope-e2e/internal/dock"
	dockersocketproxypb "github.com/iamtelescope/telescope-e2e/tasks/docker_socket_proxy"
)

const socket = "/var/run/docker.sock"

type dockerSocketProxy struct{}

func (dockerSocketProxy) Execute(ctx context.Context, in *dockersocketproxypb.Input) (*dockersocketproxypb.Output, error) {
	image := in.GetImage()
	if image == "" {
		image = "tecnativa/docker-socket-proxy:v0.5.0"
	}
	name := in.GetContainerName()
	if name == "" {
		name = "telescope-e2e-docker-proxy"
	}
	probe := in.GetProbeImage()
	if probe == "" {
		probe = "busybox:1.36"
	}
	network := in.GetNetwork().GetNetworkName()
	if network == "" {
		return nil, fmt.Errorf("network dependency missing")
	}
	log := sdk.Logger()

	if dock.ContainerExists(ctx, name) {
		if err := dock.ContainerRemove(ctx, name); err != nil {
			return nil, err
		}
	}
	// CONTAINERS=1 opens /containers/* (list, inspect, logs); POST=0 keeps
	// every method but GET and HEAD out. The rest of the API stays closed.
	log.Info("starting docker socket proxy", "container", name, "image", image)
	if _, err := dock.Run(ctx, dock.RunOpts{
		Image:   image,
		Name:    name,
		Network: network,
		Env:     map[string]string{"CONTAINERS": "1", "POST": "0"},
		Volumes: map[string]string{socket: socket + ":ro"},
	}); err != nil {
		return nil, err
	}

	base := fmt.Sprintf("http://%s:2375", name)
	wget := func(args ...string) (string, error) {
		return dock.RunOnce(ctx, dock.RunOnceOpts{
			Image: probe, Network: network, Entrypoint: "wget", Cmd: append([]string{"-q", "-O-", "-T", "5"}, args...),
		})
	}
	timeout := in.GetReadyTimeout()
	if timeout == 0 {
		timeout = 30
	}
	deadline := time.Now().Add(time.Duration(timeout) * time.Second)
	for {
		out, err := wget(base + "/containers/json")
		if err == nil && strings.HasPrefix(strings.TrimSpace(out), "[") {
			break
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("the proxy does not list containers after %ds: %v: %.300s", timeout, err, out)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Second):
		}
	}
	out, err := wget("--post-data", "{}", "--header", "Content-Type: application/json", base+"/containers/create")
	if err == nil || !strings.Contains(out, "403") {
		return nil, fmt.Errorf("the proxy lets a POST through: error %v, %.300s", err, out)
	}
	log.Info("docker socket proxy ready: GET on containers, POST refused", "address", "tcp://"+name+":2375")
	return &dockersocketproxypb.Output{ContainerName: name, Address: fmt.Sprintf("tcp://%s:2375", name)}, nil
}

func (dockerSocketProxy) Revert(ctx context.Context, in *dockersocketproxypb.Input, out *dockersocketproxypb.Output) error {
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
	sdk.RunProto[*dockersocketproxypb.Input, *dockersocketproxypb.Output](dockerSocketProxy{})
}
