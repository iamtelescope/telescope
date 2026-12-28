package main

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/iamtelescope/axon/sdk"
	"google.golang.org/protobuf/proto"

	"github.com/iamtelescope/telescope/api/client"
	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"

	"github.com/iamtelescope/telescope-e2e/internal/kube"
	"github.com/iamtelescope/telescope-e2e/internal/tele"
	kindpodlifecyclepb "github.com/iamtelescope/telescope-e2e/tasks/kind_pod_lifecycle"
)

type kindPodLifecycle struct{}

const (
	source = "kind-pod-lifecycle"
	label  = "pod-lifecycle"
	wait   = 2 * time.Minute
)

const restarter = `apiVersion: v1
kind: Namespace
metadata:
  name: %[1]s
---
apiVersion: v1
kind: Pod
metadata:
  name: restarter
  namespace: %[1]s
  labels:
    app: %[3]s
spec:
  terminationGracePeriodSeconds: 1
  volumes:
    - name: state
      emptyDir: {}
  initContainers:
    - name: prepare
      image: %[2]s
      imagePullPolicy: IfNotPresent
      command: ["sh", "-c", "echo 'prepare line'"]
    - name: proxy
      image: %[2]s
      imagePullPolicy: IfNotPresent
      restartPolicy: Always
      command: ["sh", "-c", "echo 'proxy line'; sleep 1000000"]
  containers:
    - name: app
      image: %[2]s
      imagePullPolicy: IfNotPresent
      volumeMounts:
        - name: state
          mountPath: /state
      command: ["sh", "-c", "if [ -f /state/crashed ]; then echo 'second run'; sleep 1000000; fi; touch /state/crashed; echo 'first run'; exit 1"]
`

const short = `apiVersion: v1
kind: Pod
metadata:
  name: short
  namespace: %[1]s
  labels:
    app: %[3]s
spec:
  restartPolicy: Never
  containers:
    - name: job
      image: %[2]s
      imagePullPolicy: IfNotPresent
      command: ["sh", "-c", "echo 'short line'"]
`

func read(ctx context.Context, c *client.Client) ([]string, error) {
	req := &telescopev1.QueryLogsRequest{
		Source: source, Start: "now-15m", End: "now", PageSize: 100,
		Spec: &telescopev1.QueryLogsRequest_Query{Query: &telescopev1.LogQuery{Columns: proto.String("container, body")}},
	}
	var out []string
	for row, err := range c.Query.LogsAll(ctx, req) {
		if err != nil {
			return nil, err
		}
		name, _ := row.Get("container")
		body, _ := row.Get("body")
		out = append(out, fmt.Sprintf("%v: %v", name, body))
	}
	slices.Sort(out)
	return out, nil
}

func until(ctx context.Context, c *client.Client, want []string) error {
	deadline := time.Now().Add(wait)
	for {
		got, err := read(ctx, c)
		if err == nil && slices.Equal(got, want) {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("want %q, got %q, error %v", want, got, err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

func (kindPodLifecycle) Execute(ctx context.Context, in *kindpodlifecyclepb.Input) (*kindpodlifecyclepb.Output, error) {
	tc, kc, src := in.GetTelescope(), in.GetCluster(), in.GetSource()
	if tc.GetHost() == "" || kc.GetKubeconfig() == "" || src.GetConnection() == "" {
		return nil, fmt.Errorf("a dependency is missing")
	}
	ns, image := in.GetNamespace(), in.GetImage()
	cluster := kube.Cluster{Name: kc.GetClusterName(), Kubeconfig: kc.GetKubeconfig()}
	c, err := tele.Dial(tc.GetHost(), tc.GetGrpcPort(), in.GetAuth().GetApiToken())
	if err != nil {
		return nil, err
	}
	defer c.Close()

	passed := 0
	ok := func(what string) {
		sdk.Logger().Info("ok", "check", what)
		passed++
	}

	if err := cluster.Apply(ctx, fmt.Sprintf(restarter, ns, image, label)); err != nil {
		return nil, err
	}
	if _, err := c.Sources.Create(ctx, &telescopev1.CreateSourceRequest{Source: &telescopev1.Source{
		Slug: source, Name: "kind pod lifecycle", Connection: src.GetConnection(),
		ExecuteQueryOnOpen: proto.Bool(false),
		Config:             &telescopev1.Source_Kubernetes{Kubernetes: &telescopev1.KubernetesSource{PodLabelSelector: "app=" + label}},
	}}); err != nil {
		return nil, fmt.Errorf("create source: %w", err)
	}

	lines := []string{"app: first run", "app: second run", "prepare: prepare line", "proxy: proxy line"}
	if err := until(ctx, c, lines); err != nil {
		return nil, fmt.Errorf("init, sidecar and both runs of a restarted container: %w", err)
	}
	ok("init, sidecar and both runs of a restarted container are read, each line once")

	if _, err := cluster.Kubectl(ctx, "debug", "restarter", "--namespace", ns, "--image", image, "--container", "debugger",
		"--", "sh", "-c", "echo 'debug line'; sleep 1000000"); err != nil {
		return nil, err
	}
	withDebug := []string{lines[0], lines[1], "debugger: debug line", lines[2], lines[3]}
	if err := until(ctx, c, withDebug); err != nil {
		return nil, fmt.Errorf("an ephemeral container: %w", err)
	}
	ok("an ephemeral container is read")

	t := tele.OpenTail(ctx, c, &telescopev1.TailLogsRequest{
		Source: source, Start: "now",
		Spec: &telescopev1.TailLogsRequest_Query{Query: &telescopev1.LogQuery{Columns: proto.String("pod, container, body")}},
	})
	defer t.Close()
	if _, err := t.Next(wait); err != nil {
		return nil, fmt.Errorf("the live stream did not open: %w", err)
	}
	if err := cluster.Apply(ctx, fmt.Sprintf(short, ns, image, label)); err != nil {
		return nil, err
	}
	rows, err := t.Until(wait, func(rows []tele.TailRow) bool { return len(rows) > 0 })
	if err != nil {
		return nil, fmt.Errorf("a pod that ended at once, live: %w (gaps %v)", err, t.Gaps)
	}
	more, err := t.Quiet(25 * time.Second)
	if err != nil {
		return nil, fmt.Errorf("the live stream after the short pod: %w", err)
	}
	rows = append(rows, more...)
	if len(rows) != 1 || rows[0].Text("pod") != "short" || strings.TrimSpace(rows[0].Text("body")) != "short line" || len(t.Gaps) != 0 {
		return nil, fmt.Errorf("a pod that ended at once, live: got %v, gaps %v", rows, t.Gaps)
	}
	t.Close()
	ok("a pod that ended at once comes to the live stream, one time")

	if _, err := cluster.Kubectl(ctx, "delete", "pod", "restarter", "--namespace", ns, "--timeout=60s"); err != nil {
		return nil, err
	}
	if err := until(ctx, c, []string{"job: short line"}); err != nil {
		return nil, fmt.Errorf("after a pod is deleted: %w", err)
	}
	ok("a finished pod stays readable, a deleted one is gone")

	return &kindpodlifecyclepb.Output{ChecksPassed: int32(passed)}, nil
}

func main() {
	sdk.RunProto[*kindpodlifecyclepb.Input, *kindpodlifecyclepb.Output](kindPodLifecycle{})
}
