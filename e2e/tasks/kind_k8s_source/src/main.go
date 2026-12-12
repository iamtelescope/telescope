package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/iamtelescope/axon/sdk"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/iamtelescope/telescope/api/client"
	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"

	"github.com/iamtelescope/telescope-e2e/internal/tele"
	kindk8ssourcepb "github.com/iamtelescope/telescope-e2e/tasks/kind_k8s_source"
)

type kindK8sSource struct{}

const (
	contextName = "in-cluster"
	connection  = "kind-cluster"
	source      = "kind-log-producer"
)

func (kindK8sSource) Execute(ctx context.Context, in *kindk8ssourcepb.Input) (*kindk8ssourcepb.Output, error) {
	inst, tc, prod := in.GetInstall(), in.GetTelescope(), in.GetProducer()
	if inst.GetNamespace() == "" || tc.GetHost() == "" || prod.GetPod() == "" {
		return nil, fmt.Errorf("a dependency is missing")
	}
	log := sdk.Logger()

	c, err := tele.Dial(tc.GetHost(), tc.GetGrpcPort(), in.GetAuth().GetApiToken())
	if err != nil {
		return nil, err
	}
	defer c.Close()

	if _, err := c.Connections.Create(ctx, &telescopev1.CreateConnectionRequest{Connection: &telescopev1.Connection{
		Slug: connection, Name: "kind cluster (in-cluster)",
		Config: &telescopev1.Connection_Kubernetes{Kubernetes: &telescopev1.KubernetesConnection{
			Auth: &telescopev1.KubernetesConnection_InCluster{InCluster: &telescopev1.KubernetesInCluster{}},
		}},
	}}); err != nil {
		return nil, fmt.Errorf("create connection: %w", err)
	}
	if _, err := c.Sources.Create(ctx, &telescopev1.CreateSourceRequest{Source: &telescopev1.Source{
		Slug: source, Name: "kind log producer", Connection: connection,
		ExecuteQueryOnOpen: proto.Bool(false),
		Config: &telescopev1.Source_Kubernetes{Kubernetes: &telescopev1.KubernetesSource{
			PodLabelSelector: prod.GetLabelSelector(),
		}},
	}}); err != nil {
		return nil, fmt.Errorf("create source: %w", err)
	}
	log.Info("kubernetes connection and source created", "connection", connection, "source", source)

	deadline := time.Now().Add(3 * time.Minute)
	var lastErr error
	for time.Now().Before(deadline) {
		line, err := firstLine(ctx, c, prod.GetMarker())
		switch status.Code(err) {
		case codes.InvalidArgument, codes.PermissionDenied, codes.NotFound, codes.Unauthenticated:
			return nil, fmt.Errorf("the query is refused, waiting will not help: %w", err)
		}
		if err == nil && line != "" {
			log.Info("the source reads the producer", "line", line)
			return &kindk8ssourcepb.Output{Connection: connection, Source: source, Context: contextName, FirstLine: line}, nil
		}
		lastErr = err
		if err != nil {
			log.Info("not yet", "error", err.Error())
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	return nil, fmt.Errorf("no line of the producer came back within 3m (last error: %v)", lastErr)
}

func firstLine(ctx context.Context, c *client.Client, marker string) (string, error) {
	req := &telescopev1.QueryLogsRequest{
		Source: source, Start: "now-15m", End: "now", PageSize: 50,
		Spec: &telescopev1.QueryLogsRequest_Query{Query: &telescopev1.LogQuery{}},
	}
	for row, err := range c.Query.LogsAll(ctx, req) {
		if err != nil {
			return "", err
		}
		body, _ := row.Get("body")
		if text := fmt.Sprint(body); strings.Contains(text, marker) {
			return text, nil
		}
	}
	return "", nil
}

func main() {
	sdk.RunProto[*kindk8ssourcepb.Input, *kindk8ssourcepb.Output](kindK8sSource{})
}
