package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/iamtelescope/axon/sdk"

	"github.com/iamtelescope/telescope-e2e/internal/dock"
	"github.com/iamtelescope/telescope-e2e/internal/tele"
	postgrescontainerpb "github.com/iamtelescope/telescope-e2e/tasks/postgres_container"
	telescopecontainerpb "github.com/iamtelescope/telescope-e2e/tasks/telescope_container"
)

type telescopeContainer struct{}

func (telescopeContainer) Execute(ctx context.Context, in *telescopecontainerpb.Input) (*telescopecontainerpb.Output, error) {
	image := in.GetImage()
	if image == "" {
		image = "telescope-server:dev"
	}
	containerName := in.GetContainerName()
	if containerName == "" {
		containerName = "telescope-e2e-telescope"
	}
	host := in.GetHost()
	if host == "" {
		host = "localhost"
	}
	port := in.GetPort()
	if port == 0 {
		port = 19898
	}
	grpcPort := in.GetGrpcPort()
	if grpcPort == 0 {
		grpcPort = 19900
	}
	opsPort := in.GetOpsPort()
	if opsPort == 0 {
		opsPort = 19901
	}

	network := in.GetNetwork().GetNetworkName()
	if network == "" {
		return nil, fmt.Errorf("network dependency missing")
	}
	pg := in.GetPostgres()
	if pg.GetContainerName() == "" {
		return nil, fmt.Errorf("postgres dependency missing")
	}

	log := sdk.Logger()

	encryptionKey, err := generateEncryptionKey()
	if err != nil {
		return nil, err
	}

	cfgPath, err := writeConfig(containerName, host, port, pg, in.GetShutdownDelay(), in.GetKeycloak())
	if err != nil {
		return nil, err
	}
	log.Info("wrote telescope config", "path", cfgPath)

	if dock.ContainerExists(ctx, containerName) {
		log.Info("removing existing container", "container", containerName)
		if err := dock.ContainerRemove(ctx, containerName); err != nil {
			return nil, err
		}
	}

	env := map[string]string{
		"TELESCOPE_CONFIG_FILE":    "/config.yaml",
		"TELESCOPE_DB_PASSWORD":    pg.GetPassword(),
		"TELESCOPE_ENCRYPTION_KEY": encryptionKey,
		// Read by the config only when the keycloak provider is in it.
		"OIDC_KEYCLOAK_CLIENT_SECRET": "telescope-e2e-client-secret",
	}

	// A config with group_mapping makes the server create the mapped groups
	// when it starts, and that needs the schema. So the migrations run first,
	// as they do in a deployment; prepare_telescope then finds nothing to do.
	// The other workflows keep the server starting on an empty database.
	if in.GetKeycloak() {
		log.Info("running migrations before the start", "image", image)
		if out, err := dock.RunOnce(ctx, dock.RunOnceOpts{
			Image:      image,
			Network:    network,
			Env:        env,
			Volumes:    map[string]string{cfgPath: "/config.yaml"},
			Entrypoint: "telescope",
			Cmd:        []string{"migrate", "up"},
		}); err != nil {
			return nil, fmt.Errorf("migrate up: %w\n%s", err, out)
		}
	}

	log.Info("starting telescope container",
		"container", containerName, "image", image, "network", network, "port", port, "grpcPort", grpcPort)
	if _, err := dock.Run(ctx, dock.RunOpts{
		Image:   image,
		Name:    containerName,
		Network: network,
		Ports:   map[string]string{strconv.Itoa(int(port)): "9898", strconv.Itoa(int(grpcPort)): "9900", strconv.Itoa(int(opsPort)): "9901"},
		Env:     env,
		Volumes: map[string]string{cfgPath: "/config.yaml"},
	}); err != nil {
		return nil, err
	}
	log.Info("telescope container started", "container", containerName, "host", host, "port", port)

	if err := awaitReady(ctx, host, int(port), in.GetReadyTimeout()); err != nil {
		return nil, err
	}

	// The load stand can ask for more replicas: `make load-up REPLICAS=2`.
	// A replica is the same server on the same Postgres, with the same config
	// and the same encryption key, so it reads what the first one wrote. The
	// nodes of the workflow know only the first; k6 finds the others by name.
	replicas, err := replicaCount()
	if err != nil {
		return nil, err
	}
	for n := 2; n <= replicas; n++ {
		name := replicaName(containerName, n)
		shift := int32(replicaPortStep * (n - 1))
		if dock.ContainerExists(ctx, name) {
			if err := dock.ContainerRemove(ctx, name); err != nil {
				return nil, err
			}
		}
		log.Info("starting telescope replica", "container", name, "port", port+shift)
		if _, err := dock.Run(ctx, dock.RunOpts{
			Image:   image,
			Name:    name,
			Network: network,
			Ports: map[string]string{
				strconv.Itoa(int(port + shift)):     "9898",
				strconv.Itoa(int(grpcPort + shift)): "9900",
				strconv.Itoa(int(opsPort + shift)):  "9901",
			},
			Env:     env,
			Volumes: map[string]string{cfgPath: "/config.yaml"},
		}); err != nil {
			return nil, err
		}
		if err := awaitReady(ctx, host, int(port+shift), in.GetReadyTimeout()); err != nil {
			return nil, fmt.Errorf("replica %s: %w", name, err)
		}
	}

	return &telescopecontainerpb.Output{
		ContainerName: containerName,
		Host:          host,
		Port:          port,
		GrpcPort:      grpcPort,
		OpsPort:       opsPort,
		ConfigPath:    cfgPath,
	}, nil
}

func awaitReady(ctx context.Context, host string, port int, timeoutSec int32) error {
	if timeoutSec == 0 {
		timeoutSec = 30
	}
	const path = "/healthz"
	base := fmt.Sprintf("http://%s:%d", host, port)

	log := sdk.Logger()
	log.Info("waiting for telescope", "url", base+path, "timeoutSec", timeoutSec)

	deadline := time.Now().Add(time.Duration(timeoutSec) * time.Second)
	var lastErr error
	for attempt := 1; ; attempt++ {
		if lastErr = tele.Alive(ctx, base, path); lastErr == nil {
			log.Info("telescope is ready", "attempts", attempt)
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("telescope not ready after %ds: %w", timeoutSec, lastErr)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

func (telescopeContainer) Revert(ctx context.Context, in *telescopecontainerpb.Input, out *telescopecontainerpb.Output) error {
	name := out.GetContainerName()
	if name == "" {
		name = in.GetContainerName()
	}
	if name == "" {
		return nil
	}
	for n := 2; n <= maxReplicas; n++ {
		if replica := replicaName(name, n); dock.ContainerExists(ctx, replica) {
			if err := dock.ContainerRemove(ctx, replica); err != nil {
				return err
			}
		}
	}
	if !dock.ContainerExists(ctx, name) {
		return nil
	}
	return dock.ContainerRemove(ctx, name)
}

// replicaCount reads E2E_REPLICAS. A workflow file has no variables, so, like
// the pool size, the number comes through the environment; unset means one.
func replicaCount() (int, error) {
	raw := os.Getenv(replicasEnv)
	if raw == "" {
		return 1, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > maxReplicas {
		return 0, fmt.Errorf("%s=%q is not a number from 1 to %d", replicasEnv, raw, maxReplicas)
	}
	return n, nil
}

// replicaName is the container of replica n, n from 2: the first keeps the
// plain name every other task and spec knows. load/load.js builds the same.
func replicaName(first string, n int) string {
	return fmt.Sprintf("%s-%d", first, n)
}

func writeConfig(containerName, host string, port int32, pg *postgrescontainerpb.Output, shutdownDelay string, keycloak bool) (string, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(cwd, "output")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(dir, containerName+".yaml")
	cfg := fmt.Sprintf(telescopeConfigTmpl, host, port, containerName, pg.GetContainerName(), pg.GetUser(), pg.GetDatabase())
	if shutdownDelay != "" {
		cfg = strings.Replace(cfg, "  addr: \":9898\"\n", "  addr: \":9898\"\n  shutdown_delay: "+shutdownDelay+"\n", 1)
	}
	// The load stand turns the size of the Postgres pool from the command
	// line: `make load-up DB_MAX_CONNS=64`. A workflow file has no variables,
	// so the number comes through the environment. Unset in the e2e pipelines.
	if n := os.Getenv(dbMaxConnsEnv); n != "" {
		if _, err := strconv.Atoi(n); err != nil {
			return "", fmt.Errorf("%s=%q is not a number", dbMaxConnsEnv, n)
		}
		cfg = strings.Replace(cfg, "  sslmode: disable\n", "  sslmode: disable\n  pool:\n    max_conns: "+n+"\n", 1)
	}
	if keycloak {
		cfg += logQueriesConfig + fmt.Sprintf(keycloakConfigTmpl, containerName)
	}
	if err := os.WriteFile(path, []byte(cfg), 0o644); err != nil {
		return "", fmt.Errorf("write config: %w", err)
	}
	return path, nil
}

const dbMaxConnsEnv = "E2E_DB_MAX_CONNS"

const (
	replicasEnv = "E2E_REPLICAS"
	maxReplicas = 4
	// The host ports of replica n are those of the first plus this, n-1 times.
	replicaPortStep = 10
)

const encryptionKeyLen = 32

func generateEncryptionKey() (string, error) {
	key := make([]byte, encryptionKeyLen)
	if _, err := rand.Read(key); err != nil {
		return "", fmt.Errorf("generate encryption key: %w", err)
	}
	return base64.StdEncoding.EncodeToString(key), nil
}

const telescopeConfigTmpl = `http:
  addr: ":9898"
  public_base_url: "http://localhost:9898"
  frame_ancestors: ["http://127.0.0.1:53999"]
  # The public address is the one the OAuth specs need. The tasks reach the
  # container through the published port, and the browser container through
  # the Docker network name; each is another origin and must be listed.
  csrf_trusted_origins: ["http://%s:%d", "http://%s:9898"]
grpc:
  public_url: "http://localhost:9900"
oauth:
  device_flow:
    enabled: true
    max_ttl: 24h
ops:
  addr: ":9901"
# The floors of both: the tail tasks wait seconds, not a poll of 2s and a
# heartbeat of 15s.
tail:
  poll_interval: 500ms
  heartbeat: 1s
encryption:
  provider: local
  local:
    key: !env TELESCOPE_ENCRYPTION_KEY
database:
  host: %s
  port: 5432
  user: %s
  name: %s
  sslmode: disable
`

// Off by default in the server. The query_source task looks for its SQL in the
// log, so the full pipeline turns it on; the load stand keeps the default.
const logQueriesConfig = `datasources:
  clickhouse:
    log_queries: true
`

// The provider of the keycloak_container task. The issuer and the redirect
// URI are addresses on the Docker network: the browser container is on it too,
// so it reaches the two servers by the same names as they reach each other.
// The client id and the groups are those of fixtures/keycloak-realm.json.
//
// groups_claim and group_mapping stay the last keys: the oidc_group_mapping
// task cuts the file at groups_claim and writes its own mapping there.
const keycloakConfigTmpl = `auth:
  providers:
    oidc:
      - slug: keycloak
        name: Keycloak
        issuer_url: "http://telescope-e2e-keycloak:8080/realms/telescope"
        allow_insecure_issuer: true
        client_id: telescope
        client_secret: !env OIDC_KEYCLOAK_CLIENT_SECRET
        redirect_uri: "http://%s:9898/login/oidc/keycloak/callback"
        required_claims:
          groups: ["telescope-users"]
        groups_claim: groups
        group_mapping:
          telescope-admins: admins
`

func main() {
	sdk.RunProto[*telescopecontainerpb.Input, *telescopecontainerpb.Output](telescopeContainer{})
}
