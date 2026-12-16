package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/iamtelescope/axon/sdk"

	"github.com/iamtelescope/telescope-e2e/internal/ch"
	"github.com/iamtelescope/telescope-e2e/internal/dock"
	clickhousecontainerpb "github.com/iamtelescope/telescope-e2e/tasks/clickhouse_container"
)

type clickHouseContainer struct{}

func (clickHouseContainer) Execute(ctx context.Context, in *clickhousecontainerpb.Input) (*clickhousecontainerpb.Output, error) {
	image := in.GetImage()
	if image == "" {
		image = "clickhouse/clickhouse-server:latest"
	}
	containerName := in.GetContainerName()
	if containerName == "" {
		containerName = "telescope-e2e-clickhouse"
	}
	host := in.GetHost()
	if host == "" {
		host = "localhost"
	}
	httpPort := in.GetHttpPort()
	if httpPort == 0 {
		httpPort = 18123
	}
	nativePort := in.GetNativePort()
	if nativePort == 0 {
		nativePort = 19000
	}

	network := in.GetNetwork().GetNetworkName()
	if network == "" {
		return nil, fmt.Errorf("network dependency missing")
	}

	log := sdk.Logger()

	clusterPath, err := writeCluster(containerName)
	if err != nil {
		return nil, err
	}

	if dock.ContainerExists(ctx, containerName) {
		log.Info("removing existing container", "container", containerName)
		if err := dock.ContainerRemove(ctx, containerName); err != nil {
			return nil, err
		}
	}

	log.Info("starting clickhouse container",
		"container", containerName, "image", image, "network", network,
		"httpPort", httpPort, "nativePort", nativePort)
	if _, err := dock.Run(ctx, dock.RunOpts{
		Image:   image,
		Name:    containerName,
		Network: network,
		Ports: map[string]string{
			fmt.Sprintf("%d", httpPort):   "8123",
			fmt.Sprintf("%d", nativePort): "9000",
		},
		Env: map[string]string{
			"CLICKHOUSE_DEFAULT_ACCESS_MANAGEMENT": "1",
			"CLICKHOUSE_PASSWORD":                  "",
		},
		Volumes: map[string]string{clusterPath: "/etc/clickhouse-server/config.d/telescope-e2e-cluster.xml"},
	}); err != nil {
		return nil, err
	}
	log.Info("clickhouse container started", "container", containerName, "host", host, "httpPort", httpPort)

	if err := awaitReady(ctx, host, int(httpPort), in.GetReadyTimeout()); err != nil {
		return nil, err
	}

	return &clickhousecontainerpb.Output{
		ContainerName: containerName,
		Host:          host,
		HttpPort:      httpPort,
	}, nil
}

// Two shards, both this server. The second one has another port, so ClickHouse
// takes it for a remote server and sends it the query over the network; an
// address of this server with its main port is read in the same process.
const clusterConfig = `<clickhouse>
    <protocols>
        <tcp_shard><type>tcp</type><host>127.0.0.1</host><port>9001</port></tcp_shard>
    </protocols>
    <remote_servers>
        <telescope_e2e>
            <shard><replica><host>127.0.0.1</host><port>9000</port></replica></shard>
            <shard><replica><host>127.0.0.1</host><port>9001</port></replica></shard>
        </telescope_e2e>
    </remote_servers>
</clickhouse>
`

func writeCluster(containerName string) (string, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(cwd, "output")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(dir, containerName+"-cluster.xml")
	if err := os.WriteFile(path, []byte(clusterConfig), 0o644); err != nil {
		return "", fmt.Errorf("write the cluster config: %w", err)
	}
	return path, nil
}

func awaitReady(ctx context.Context, host string, httpPort int, timeoutSec int32) error {
	if timeoutSec == 0 {
		timeoutSec = 30
	}
	log := sdk.Logger()
	log.Info("waiting for clickhouse", "host", host, "port", httpPort, "timeoutSec", timeoutSec)

	deadline := time.Now().Add(time.Duration(timeoutSec) * time.Second)
	var lastErr error
	for attempt := 1; ; attempt++ {
		if _, lastErr = ch.Exec(ctx, host, httpPort, "default", "", "SELECT 1"); lastErr == nil {
			log.Info("clickhouse is ready", "attempts", attempt)
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("clickhouse not ready after %ds: %w", timeoutSec, lastErr)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

func (clickHouseContainer) Revert(ctx context.Context, in *clickhousecontainerpb.Input, out *clickhousecontainerpb.Output) error {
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
	sdk.RunProto[*clickhousecontainerpb.Input, *clickhousecontainerpb.Output](clickHouseContainer{})
}
