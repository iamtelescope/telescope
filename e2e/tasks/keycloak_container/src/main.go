package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/iamtelescope/axon/sdk"

	"github.com/iamtelescope/telescope-e2e/fixtures"
	"github.com/iamtelescope/telescope-e2e/internal/dock"
	keycloakcontainerpb "github.com/iamtelescope/telescope-e2e/tasks/keycloak_container"
)

// The tag is pinned: the admin API and the login form the browser spec uses
// are those of this version.
const defaultImage = "quay.io/keycloak/keycloak:26.2"

const (
	realm        = "telescope"
	internalPort = "8080"
	realmMount   = "/opt/keycloak/data/import/telescope-realm.json"
)

type keycloakContainer struct{}

func (keycloakContainer) Execute(ctx context.Context, in *keycloakcontainerpb.Input) (*keycloakcontainerpb.Output, error) {
	image := in.GetImage()
	if image == "" {
		image = defaultImage
	}
	containerName := in.GetContainerName()
	if containerName == "" {
		containerName = "telescope-e2e-keycloak"
	}
	host := in.GetHost()
	if host == "" {
		host = "localhost"
	}
	port := in.GetPort()
	if port == 0 {
		port = 18080
	}
	network := in.GetNetwork().GetNetworkName()
	if network == "" {
		return nil, fmt.Errorf("network dependency missing")
	}

	log := sdk.Logger()

	realmPath, err := writeRealm(containerName)
	if err != nil {
		return nil, err
	}

	if dock.ContainerExists(ctx, containerName) {
		log.Info("removing existing container", "container", containerName)
		if err := dock.ContainerRemove(ctx, containerName); err != nil {
			return nil, err
		}
	}

	log.Info("starting keycloak container", "container", containerName, "image", image, "network", network, "port", port)
	if _, err := dock.Run(ctx, dock.RunOpts{
		Image:   image,
		Name:    containerName,
		Network: network,
		Ports:   map[string]string{strconv.Itoa(int(port)): internalPort},
		Env: map[string]string{
			// The browser spec changes a user's groups with these, through
			// the admin API.
			"KC_BOOTSTRAP_ADMIN_USERNAME": "admin",
			"KC_BOOTSTRAP_ADMIN_PASSWORD": "admin",
		},
		Volumes: map[string]string{realmPath: realmMount},
		// Development mode: plain HTTP, and the issuer follows the host of
		// each request, so it is the container name for everything on the
		// network.
		Cmd: []string{"start-dev", "--import-realm"},
	}); err != nil {
		return nil, err
	}

	discovery := fmt.Sprintf("http://%s:%d/realms/%s/.well-known/openid-configuration", host, port, realm)
	if err := awaitReady(ctx, discovery, in.GetReadyTimeout()); err != nil {
		return nil, err
	}

	return &keycloakcontainerpb.Output{
		ContainerName: containerName,
		IssuerUrl:     fmt.Sprintf("http://%s:%s/realms/%s", containerName, internalPort, realm),
		Host:          host,
		Port:          port,
	}, nil
}

func writeRealm(containerName string) (string, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(cwd, "output")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(dir, containerName+"-realm.json")
	// Readable by everyone: Keycloak runs as its own user in the container.
	if err := os.WriteFile(path, fixtures.KeycloakRealm, 0o644); err != nil {
		return "", fmt.Errorf("write realm: %w", err)
	}
	return path, nil
}

func awaitReady(ctx context.Context, url string, timeoutSec int32) error {
	if timeoutSec == 0 {
		timeoutSec = 180
	}
	log := sdk.Logger()
	log.Info("waiting for keycloak", "url", url, "timeoutSec", timeoutSec)

	client := &http.Client{Timeout: 5 * time.Second}
	deadline := time.Now().Add(time.Duration(timeoutSec) * time.Second)
	var lastErr error
	for attempt := 1; ; attempt++ {
		if lastErr = probe(ctx, client, url); lastErr == nil {
			log.Info("keycloak is ready", "attempts", attempt)
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("keycloak not ready after %ds: %w", timeoutSec, lastErr)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

func probe(ctx context.Context, client *http.Client, url string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: status %d", url, resp.StatusCode)
	}
	return nil
}

func (keycloakContainer) Revert(ctx context.Context, in *keycloakcontainerpb.Input, out *keycloakcontainerpb.Output) error {
	name := out.GetContainerName()
	if name == "" {
		name = in.GetContainerName()
	}
	if name == "" {
		name = "telescope-e2e-keycloak"
	}
	if !dock.ContainerExists(ctx, name) {
		return nil
	}
	return dock.ContainerRemove(ctx, name)
}

func main() {
	sdk.RunProto[*keycloakcontainerpb.Input, *keycloakcontainerpb.Output](keycloakContainer{})
}
