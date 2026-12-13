package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/iamtelescope/axon/sdk"

	"github.com/iamtelescope/telescope-e2e/internal/kube"
	kindopscheckpb "github.com/iamtelescope/telescope-e2e/tasks/kind_ops_check"
)

type kindOpsCheck struct{}

type checks struct{ passed int }

func (c *checks) check(what string, pass bool, detail string, args ...any) error {
	if !pass {
		return fmt.Errorf("%s: %s", what, fmt.Sprintf(detail, args...))
	}
	sdk.Logger().Info("ok", "check", what)
	c.passed++
	return nil
}

type service struct {
	Spec struct {
		Type  string `json:"type"`
		Ports []struct {
			Name string `json:"name"`
		} `json:"ports"`
	} `json:"spec"`
}

func getService(ctx context.Context, cluster kube.Cluster, ns, name string) (service, error) {
	var s service
	out, err := cluster.Kubectl(ctx, "get", "service", name, "--namespace", ns, "-o", "json")
	if err != nil {
		return s, err
	}
	return s, json.Unmarshal([]byte(out), &s)
}

func portNames(s service) []string {
	var out []string
	for _, p := range s.Spec.Ports {
		out = append(out, p.Name)
	}
	return out
}

func hasSeries(body, name string, labels ...string) bool {
	for _, l := range strings.Split(body, "\n") {
		if !strings.HasPrefix(l, name+"{") {
			continue
		}
		all := true
		for _, want := range labels {
			all = all && strings.Contains(l, want)
		}
		if all {
			return true
		}
	}
	return false
}

func (kindOpsCheck) Execute(ctx context.Context, in *kindopscheckpb.Input) (*kindopscheckpb.Output, error) {
	kc, inst, src := in.GetCluster(), in.GetInstall(), in.GetSource()
	if kc.GetKubeconfig() == "" || inst.GetNamespace() == "" || src.GetSource() == "" {
		return nil, fmt.Errorf("a dependency is missing")
	}
	cluster := kube.Cluster{Name: kc.GetClusterName(), Kubeconfig: kc.GetKubeconfig()}
	r := &checks{}

	main, err := getService(ctx, cluster, inst.GetNamespace(), inst.GetService())
	if err != nil {
		return nil, err
	}
	if err := r.check("the main Service does not carry the ops port", !slices.Contains(portNames(main), "ops"),
		"%s (%s) has ports %v", inst.GetService(), main.Spec.Type, portNames(main)); err != nil {
		return nil, err
	}
	ops, err := getService(ctx, cluster, inst.GetNamespace(), inst.GetOpsService())
	if err != nil {
		return nil, err
	}
	if err := r.check("the ops Service is ClusterIP", ops.Spec.Type == "ClusterIP" && slices.Equal(portNames(ops), []string{"ops"}),
		"%s: %s %v", inst.GetOpsService(), ops.Spec.Type, portNames(ops)); err != nil {
		return nil, err
	}

	port := in.GetLocalPort()
	if port == 0 {
		port = 19911
	}
	pfCtx, stop := context.WithCancel(ctx)
	defer stop()
	pf := cluster.KubectlCmd(pfCtx, "port-forward", "service/"+inst.GetOpsService(), strconv.Itoa(int(port))+":ops", "--namespace", inst.GetNamespace())
	if err := pf.Start(); err != nil {
		return nil, err
	}
	defer func() { _ = pf.Wait() }()
	defer stop()

	url := fmt.Sprintf("http://localhost:%d/metrics", port)
	var body string
	deadline := time.Now().Add(30 * time.Second)
	for {
		resp, err := http.Get(url)
		if err == nil {
			b, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				body = string(b)
				break
			}
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("the ops Service did not answer through a port-forward: %v", err)
		}
		time.Sleep(500 * time.Millisecond)
	}

	if err := r.check("the Kubernetes reads are counted",
		hasSeries(body, "telescope_source_queries_total", `source="`+src.GetSource()+`"`, `kind="kubernetes"`, `operation="logs"`, `outcome="ok"`),
		"no ok logs series for %s", src.GetSource()); err != nil {
		return nil, err
	}
	readyLine := ""
	for _, l := range strings.Split(body, "\n") {
		if strings.HasPrefix(l, "telescope_k8s_poller_context_state{") && strings.Contains(l, `source="`+src.GetSource()+`"`) && strings.Contains(l, `state="ready"`) {
			readyLine = l
		}
	}
	if err := r.check("the poller has the context ready", strings.HasSuffix(readyLine, " 1"), "got %q", readyLine); err != nil {
		return nil, err
	}

	sdk.Logger().Info("ops checked in the cluster", "checks", r.passed)
	return &kindopscheckpb.Output{ChecksPassed: int32(r.passed)}, nil
}

func main() {
	sdk.RunProto[*kindopscheckpb.Input, *kindopscheckpb.Output](kindOpsCheck{})
}
