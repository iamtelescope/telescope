package main

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/iamtelescope/axon/sdk"

	"github.com/iamtelescope/telescope-e2e/internal/dock"
	postgrescontainerpb "github.com/iamtelescope/telescope-e2e/tasks/postgres_container"
)

type postgresContainer struct{}

func (postgresContainer) Execute(ctx context.Context, in *postgrescontainerpb.Input) (*postgrescontainerpb.Output, error) {
	image := in.GetImage()
	if image == "" {
		image = "postgres:16-alpine"
	}
	containerName := in.GetContainerName()
	if containerName == "" {
		containerName = "telescope-e2e-postgres"
	}
	host := in.GetHost()
	if host == "" {
		host = "localhost"
	}
	port := in.GetPort()
	if port == 0 {
		port = 15432
	}
	user := in.GetUser()
	if user == "" {
		user = "telescope"
	}
	password := in.GetPassword()
	if password == "" {
		password = "telescope"
	}
	database := in.GetDatabase()
	if database == "" {
		database = "telescope"
	}

	network := in.GetNetwork().GetNetworkName()
	if network == "" {
		return nil, fmt.Errorf("network dependency missing")
	}

	log := sdk.Logger()

	if dock.ContainerExists(ctx, containerName) {
		log.Info("removing existing container", "container", containerName)
		if err := dock.ContainerRemove(ctx, containerName); err != nil {
			return nil, err
		}
	}

	log.Info("starting postgres container",
		"container", containerName, "image", image, "network", network, "port", port)
	if _, err := dock.Run(ctx, dock.RunOpts{
		Image:   image,
		Name:    containerName,
		Network: network,
		Ports:   map[string]string{strconv.Itoa(int(port)): "5432"},
		Env: map[string]string{
			"POSTGRES_USER":     user,
			"POSTGRES_PASSWORD": password,
			"POSTGRES_DB":       database,
		},
	}); err != nil {
		return nil, err
	}
	log.Info("postgres container started", "container", containerName, "host", host, "port", port)

	if err := awaitReady(ctx, containerName, user, database, in.GetReadyTimeout()); err != nil {
		return nil, err
	}

	return &postgrescontainerpb.Output{
		ContainerName: containerName,
		Host:          host,
		Port:          port,
		User:          user,
		Password:      password,
		Database:      database,
	}, nil
}

func awaitReady(ctx context.Context, container, user, database string, timeoutSec int32) error {
	if timeoutSec == 0 {
		timeoutSec = 30
	}
	log := sdk.Logger()
	log.Info("waiting for postgres", "container", container, "timeoutSec", timeoutSec)

	deadline := time.Now().Add(time.Duration(timeoutSec) * time.Second)
	var lastErr error
	for attempt := 1; ; attempt++ {
		if _, lastErr = dock.Exec(ctx, container, nil, "pg_isready", "-U", user, "-d", database); lastErr == nil {
			log.Info("postgres is ready", "attempts", attempt)
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("postgres not ready after %ds: %w", timeoutSec, lastErr)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

func (postgresContainer) Revert(ctx context.Context, in *postgrescontainerpb.Input, out *postgrescontainerpb.Output) error {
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
	sdk.RunProto[*postgrescontainerpb.Input, *postgrescontainerpb.Output](postgresContainer{})
}
