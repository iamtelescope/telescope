package main

import (
	"context"
	"fmt"

	"github.com/iamtelescope/axon/sdk"

	"github.com/iamtelescope/telescope-e2e/internal/kube"
	kindlogproducerpb "github.com/iamtelescope/telescope-e2e/tasks/kind_log_producer"
)

type kindLogProducer struct{}

const (
	pod    = "log-producer"
	marker = "telescope-e2e line"
)

const manifest = `apiVersion: v1
kind: Namespace
metadata:
  name: %[1]s
---
apiVersion: v1
kind: Pod
metadata:
  name: %[2]s
  namespace: %[1]s
  labels:
    app: %[2]s
spec:
  containers:
    - name: writer
      image: %[3]s
      imagePullPolicy: IfNotPresent
      command: ["sh", "-c", "i=0; while true; do echo \"%[4]s $i\"; i=$((i+1)); sleep 1; done"]
    - name: idle
      image: %[3]s
      imagePullPolicy: IfNotPresent
      command: ["sh", "-c", "sleep 1000000"]
`

func (kindLogProducer) Execute(ctx context.Context, in *kindlogproducerpb.Input) (*kindlogproducerpb.Output, error) {
	kc := in.GetCluster()
	if kc.GetKubeconfig() == "" {
		return nil, fmt.Errorf("kind_cluster dependency missing")
	}
	ns, image := in.GetNamespace(), in.GetImage()
	if ns == "" {
		ns = "e2e-apps"
	}
	if image == "" {
		image = "busybox:1.36"
	}
	cluster := kube.Cluster{Name: kc.GetClusterName(), Kubeconfig: kc.GetKubeconfig()}
	if err := cluster.Apply(ctx, fmt.Sprintf(manifest, ns, pod, image, marker)); err != nil {
		return nil, err
	}
	if _, err := cluster.Kubectl(ctx, "wait", "--for=condition=Ready", "pod/"+pod, "--namespace", ns, "--timeout=120s"); err != nil {
		return nil, err
	}
	sdk.Logger().Info("log producer running", "namespace", ns, "pod", pod)
	return &kindlogproducerpb.Output{Namespace: ns, Pod: pod, LabelSelector: "app=" + pod, Marker: marker}, nil
}

func main() {
	sdk.RunProto[*kindlogproducerpb.Input, *kindlogproducerpb.Output](kindLogProducer{})
}
