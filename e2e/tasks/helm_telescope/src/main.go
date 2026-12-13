package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/http"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/iamtelescope/axon/sdk"

	"github.com/iamtelescope/telescope-e2e/internal/kube"
	helmtelescopepb "github.com/iamtelescope/telescope-e2e/tasks/helm_telescope"
	telescopecontainerpb "github.com/iamtelescope/telescope-e2e/tasks/telescope_container"
)

type helmTelescope struct{}

const secretManifest = `apiVersion: v1
kind: Namespace
metadata:
  name: %[1]s
---
apiVersion: v1
kind: Secret
metadata:
  name: telescope-secrets
  namespace: %[1]s
type: Opaque
stringData:
  TELESCOPE_DB_PASSWORD: %[2]q
  TELESCOPE_ENCRYPTION_KEY: %[3]q
`

func postgresAddress(ctx context.Context, container, network string) (string, error) {
	out, err := exec.CommandContext(ctx, "docker", "network", "connect", network, container).CombinedOutput()
	if err != nil && !strings.Contains(string(out), "already exists") {
		return "", fmt.Errorf("docker network connect %s %s: %s", network, container, out)
	}
	ip, err := exec.CommandContext(ctx, "docker", "inspect", "-f",
		fmt.Sprintf(`{{(index .NetworkSettings.Networks %q).IPAddress}}`, network), container).Output()
	if err != nil {
		return "", fmt.Errorf("docker inspect %s: %w", container, err)
	}
	addr := strings.TrimSpace(string(ip))
	if addr == "" {
		return "", fmt.Errorf("%s has no address on %s", container, network)
	}
	return addr, nil
}

func services(ctx context.Context, cluster kube.Cluster, ns, release string) (string, string, error) {
	out, err := cluster.Kubectl(ctx, "get", "services", "--namespace", ns, "-l", "app.kubernetes.io/instance="+release,
		"-o", `jsonpath={range .items[*]}{.metadata.name} {.metadata.labels.app\.kubernetes\.io/component}{"\n"}{end}`)
	if err != nil {
		return "", "", err
	}
	var main, ops []string
	for _, line := range strings.Split(out, "\n") {
		name, component, _ := strings.Cut(strings.TrimSpace(line), " ")
		switch {
		case name == "":
		case component == "ops":
			ops = append(ops, name)
		default:
			main = append(main, name)
		}
	}
	if len(main) != 1 || len(ops) != 1 {
		return "", "", fmt.Errorf("want one main and one ops Service for release %s, got %v and %v", release, main, ops)
	}
	return main[0], ops[0], nil
}

func awaitReady(ctx context.Context, url string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	client := &http.Client{Timeout: 2 * time.Second}
	for {
		resp, err := client.Get(url)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
			err = fmt.Errorf("HTTP %d", resp.StatusCode)
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%s not ready after %s: %w", url, timeout, err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

func (helmTelescope) Execute(ctx context.Context, in *helmtelescopepb.Input) (*helmtelescopepb.Output, error) {
	kc := in.GetCluster()
	pg := in.GetPostgres()
	if kc.GetKubeconfig() == "" || pg.GetContainerName() == "" {
		return nil, fmt.Errorf("kind_cluster or postgres dependency missing")
	}
	release, ns, image := in.GetRelease(), in.GetNamespace(), in.GetImage()
	if release == "" {
		release = "telescope"
	}
	if ns == "" {
		ns = "telescope"
	}
	if image == "" {
		image = "telescope-server:dev"
	}
	repo, tag, ok := strings.Cut(image, ":")
	if !ok {
		tag = "latest"
	}
	cluster := kube.Cluster{Name: kc.GetClusterName(), Kubeconfig: kc.GetKubeconfig()}
	log := sdk.Logger()

	root, err := kube.RepoRoot()
	if err != nil {
		return nil, err
	}
	chart := filepath.Join(root, "helm")

	dbHost, err := postgresAddress(ctx, pg.GetContainerName(), kc.GetDockerNetwork())
	if err != nil {
		return nil, err
	}
	log.Info("postgres reachable from the cluster", "host", dbHost)

	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	if err := cluster.Apply(ctx, fmt.Sprintf(secretManifest, ns, pg.GetPassword(), base64.StdEncoding.EncodeToString(key))); err != nil {
		return nil, err
	}

	log.Info("installing the chart", "chart", chart, "release", release, "namespace", ns, "image", image)
	if _, err := cluster.Helm(ctx, "upgrade", "--install", release, chart,
		"--namespace", ns, "--wait", "--timeout", "5m",
		"--set", "image.repository="+repo,
		"--set", "image.tag="+tag,
		"--set", "image.pullPolicy=Never",
		"--set", "database.host="+dbHost,
		"--set", "database.port=5432",
		"--set", "database.name="+pg.GetDatabase(),
		"--set", "database.user="+pg.GetUser(),
		"--set", "database.sslmode=disable",
		"--set", "service.type=NodePort",
		"--set", "inCluster.enabled=true",
	); err != nil {
		return nil, err
	}

	service, opsService, err := services(ctx, cluster, ns, release)
	if err != nil {
		return nil, err
	}
	patch := fmt.Sprintf(`[{"op":"replace","path":"/spec/ports/0/nodePort","value":%d},{"op":"replace","path":"/spec/ports/1/nodePort","value":%d}]`,
		kc.GetHttpPort(), kc.GetGrpcPort())
	if _, err := cluster.Kubectl(ctx, "patch", "service", service, "--namespace", ns, "--type", "json", "--patch", patch); err != nil {
		return nil, err
	}

	if err := awaitReady(ctx, "http://localhost:"+strconv.Itoa(int(kc.GetHttpPort()))+"/readyz", 2*time.Minute); err != nil {
		return nil, err
	}
	log.Info("telescope ready through the NodePort", "port", kc.GetHttpPort())

	return &helmtelescopepb.Output{
		Telescope: &telescopecontainerpb.Output{
			Host:     "localhost",
			Port:     kc.GetHttpPort(),
			GrpcPort: kc.GetGrpcPort(),
		},
		Release:    release,
		Namespace:  ns,
		Service:    service,
		OpsService: opsService,
		Chart:      chart,
	}, nil
}

func main() {
	sdk.RunProto[*helmtelescopepb.Input, *helmtelescopepb.Output](helmTelescope{})
}
