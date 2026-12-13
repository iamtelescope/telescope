package main

import (
	"context"
	"fmt"

	"github.com/iamtelescope/axon/sdk"
	"google.golang.org/protobuf/proto"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"

	"github.com/iamtelescope/telescope-e2e/internal/tele"
	createdemosourcespb "github.com/iamtelescope/telescope-e2e/tasks/create_demo_sources"
)

/*
 * The fleet the sources list is meant to show.
 *
 * Names read like somewhere real -- "API Gateway", "Data Pipeline" -- rather
 * than "src-a". This list is photographed for the website, and `test-1` shows.
 *
 * None of these connect to anything. A Docker connection that cannot reach a
 * daemon and a Kubernetes one whose clusters do not resolve still create, list
 * and render; only pressing Execute would need them to be real, and nothing
 * here does that.
 */
type source struct {
	slug        string
	name        string
	description string
	connection  string
	config      func(*telescopev1.Source)
}

var connections = []*telescopev1.Connection{
	{
		Slug:        "docker-local",
		Name:        "docker-local",
		Description: "Local Docker daemon",
		Config: &telescopev1.Connection_Docker{Docker: &telescopev1.DockerConnection{
			Address: "unix:///var/run/docker.sock",
		}},
	},
	{
		Slug:        "k8s-dev",
		Name:        "k8s-dev",
		Description: "Dev Kubernetes cluster",
		Config: &telescopev1.Connection_Kubernetes{Kubernetes: &telescopev1.KubernetesConnection{
			Auth: &telescopev1.KubernetesConnection_Kubeconfig{Kubeconfig: &telescopev1.KubernetesKubeconfig{
				Content: demoKubeconfig,
			}},
		}},
	},
	{
		Slug:        "starrocks-analytics",
		Name:        "starrocks-analytics",
		Description: "StarRocks analytics cluster",
		Config: &telescopev1.Connection_Starrocks{Starrocks: &telescopev1.StarRocksConnection{
			Host:   "starrocks.internal",
			Port:   9030,
			User:   "telescope",
			Ssl:    proto.Bool(false),
			Verify: proto.Bool(false),
		}},
	},
}

var sources = []source{
	{
		slug:        "docker-gateway",
		name:        "API Gateway",
		description: "Kong API gateway container logs",
		connection:  "docker-local",
		config: func(s *telescopev1.Source) {
			s.Config = &telescopev1.Source_Docker{Docker: &telescopev1.DockerSource{}}
		},
	},
	{
		slug:        kubernetesSourceSlug,
		name:        "Data Pipeline",
		description: "Airflow DAGs and Spark jobs (dev cluster)",
		connection:  "k8s-dev",
		config: func(s *telescopev1.Source) {
			s.Config = &telescopev1.Source_Kubernetes{Kubernetes: &telescopev1.KubernetesSource{}}
		},
	},
	{
		slug:        "sr-audit-logs",
		name:        "Audit Logs",
		description: "User activity audit trail (StarRocks)",
		connection:  "starrocks-analytics",
		config: func(s *telescopev1.Source) {
			s.Config = &telescopev1.Source_Starrocks{Starrocks: &telescopev1.StarRocksSource{
				Catalog:              "default_catalog",
				Database:             "audit",
				Table:                "events",
				Columns:              stubColumns(),
				TimeColumn:           "timestamp",
				SeverityColumn:       "level",
				DefaultChosenColumns: []string{"message"},
			}}
		},
	},
}

func stubColumns() []*telescopev1.Column {
	return []*telescopev1.Column{
		{Name: "level", Type: "String", Autocomplete: true, Suggest: true, GroupBy: true},
		{Name: "message", Type: "String", Suggest: true},
		{Name: "service", Type: "String", Autocomplete: true, Suggest: true, GroupBy: true},
		{Name: "timestamp", Type: "DATETIME", Suggest: true},
	}
}

type createDemoSources struct{}

func (createDemoSources) Execute(ctx context.Context, in *createdemosourcespb.Input) (*createdemosourcespb.Output, error) {
	if in.GetTelescope().GetHost() == "" {
		return nil, fmt.Errorf("telescope dependency missing")
	}
	client, err := tele.Dial(in.GetTelescope().GetHost(), in.GetTelescope().GetGrpcPort(), in.GetAuth().GetApiToken())
	if err != nil {
		return nil, err
	}
	defer client.Close()

	log := sdk.Logger()

	created := make(map[string]bool, len(connections))
	for _, c := range connections {
		conn, err := client.Connections.Create(ctx, &telescopev1.CreateConnectionRequest{Connection: c})
		if err != nil {
			return nil, fmt.Errorf("create connection %s: %w", c.GetSlug(), err)
		}
		created[conn.GetSlug()] = true
		log.Info("demo connection created", "connection", conn.GetSlug(), "kind", conn.GetKind())
	}

	slugs := make([]string, 0, len(sources))
	for _, s := range sources {
		if !created[s.connection] {
			return nil, fmt.Errorf("source %s wants connection %s, which was not created", s.slug, s.connection)
		}
		in := &telescopev1.Source{
			Slug:               s.slug,
			Name:               s.name,
			Description:        s.description,
			Connection:         s.connection,
			ExecuteQueryOnOpen: proto.Bool(false),
		}
		s.config(in)
		src, err := client.Sources.Create(ctx, &telescopev1.CreateSourceRequest{Source: in})
		if err != nil {
			return nil, fmt.Errorf("create source %s: %w", s.slug, err)
		}
		slugs = append(slugs, src.GetSlug())
		log.Info("demo source created", "slug", src.GetSlug(), "kind", src.GetKind())
	}

	if err := seedKubernetesMetadata(ctx, in.GetPostgres(), kubernetesSourceSlug); err != nil {
		return nil, fmt.Errorf("seed kubernetes metadata: %w", err)
	}
	log.Info("kubernetes metadata seeded", "slug", kubernetesSourceSlug)

	return &createdemosourcespb.Output{Slugs: slugs}, nil
}

func main() {
	sdk.RunProto[*createdemosourcespb.Input, *createdemosourcespb.Output](createDemoSources{})
}
