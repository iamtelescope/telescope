package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/iamtelescope/axon/sdk"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"

	"github.com/iamtelescope/telescope-e2e/internal/kube"
	"github.com/iamtelescope/telescope-e2e/internal/tele"
	kindrolloutpb "github.com/iamtelescope/telescope-e2e/tasks/kind_rollout"
)

type kindRollout struct{}

type checks struct{ passed int }

func (c *checks) check(what string, pass bool, detail string, args ...any) error {
	if !pass {
		return fmt.Errorf("%s: %s", what, fmt.Sprintf(detail, args...))
	}
	sdk.Logger().Info("ok", "check", what)
	c.passed++
	return nil
}

type load struct {
	requests atomic.Int64
	mu       sync.Mutex
	failures []string
}

func (l *load) fail(what string, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.failures = append(l.failures, fmt.Sprintf("%s %s: %v", time.Now().Format("15:04:05.000"), what, err))
}

func (l *load) run(ctx context.Context, wg *sync.WaitGroup, call func(context.Context) error, what string) {
	wg.Add(1)
	go func() {
		defer wg.Done()
		for ctx.Err() == nil {
			callCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			err := call(callCtx)
			cancel()
			l.requests.Add(1)
			if err != nil {
				l.fail(what, err)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
}

func pods(ctx context.Context, cluster kube.Cluster, ns, release string) ([]string, error) {
	out, err := cluster.Kubectl(ctx, "get", "pods", "--namespace", ns, "-l", "app.kubernetes.io/instance="+release,
		"-o", "jsonpath={.items[*].metadata.name}")
	if err != nil {
		return nil, err
	}
	return strings.Fields(out), nil
}

func (kindRollout) Execute(ctx context.Context, in *kindrolloutpb.Input) (*kindrolloutpb.Output, error) {
	kc, inst, tc := in.GetCluster(), in.GetInstall(), in.GetTelescope()
	if kc.GetKubeconfig() == "" || inst.GetRelease() == "" || tc.GetHost() == "" {
		return nil, fmt.Errorf("a dependency is missing")
	}
	cluster := kube.Cluster{Name: kc.GetClusterName(), Kubeconfig: kc.GetKubeconfig()}
	ns, release := inst.GetNamespace(), inst.GetRelease()
	log := sdk.Logger()
	r := &checks{}

	before, err := pods(ctx, cluster, ns, release)
	if err != nil {
		return nil, err
	}
	if len(before) != 1 {
		return nil, fmt.Errorf("want one Telescope pod before the rollout, got %v", before)
	}
	oldPod := before[0]

	var oldLog bytes.Buffer
	follow := cluster.KubectlCmd(ctx, "logs", "--follow", oldPod, "--namespace", ns, "--container", "telescope")
	follow.Stdout = &oldLog
	if err := follow.Start(); err != nil {
		return nil, err
	}
	followed := make(chan struct{})
	go func() { _ = follow.Wait(); close(followed) }()

	base := fmt.Sprintf("http://%s:%d", tc.GetHost(), tc.GetPort())
	httpClient := &http.Client{Timeout: 10 * time.Second}
	conn, err := grpc.NewClient(fmt.Sprintf("%s:%d", tc.GetHost(), tc.GetGrpcPort()), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	identity := telescopev1.NewIdentityServiceClient(conn)
	authed := func(ctx context.Context) context.Context {
		return metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+in.GetAuth().GetApiToken())
	}

	loadCtx, stopLoad := context.WithCancel(ctx)
	defer stopLoad()
	l := &load{}
	var wg sync.WaitGroup
	for range 3 {
		l.run(loadCtx, &wg, func(ctx context.Context) error {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/healthz", nil)
			if err != nil {
				return err
			}
			resp, err := httpClient.Do(req)
			if err != nil {
				return err
			}
			defer resp.Body.Close()
			body, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != http.StatusOK {
				return fmt.Errorf("HTTP %d %q", resp.StatusCode, body)
			}
			return nil
		}, "GET /healthz")
		l.run(loadCtx, &wg, func(ctx context.Context) error {
			_, err := identity.WhoAmi(authed(ctx), &telescopev1.WhoAmiRequest{})
			return err
		}, "gRPC WhoAmi")
	}
	time.Sleep(3 * time.Second)
	l.mu.Lock()
	early := len(l.failures)
	l.mu.Unlock()
	if early > 0 {
		stopLoad()
		wg.Wait()
		return nil, fmt.Errorf("calls failed before the rollout began: %v", l.failures)
	}

	tailClient, err := tele.Dial(tc.GetHost(), tc.GetGrpcPort(), in.GetAuth().GetApiToken())
	if err != nil {
		stopLoad()
		wg.Wait()
		return nil, err
	}
	defer tailClient.Close()
	prod := in.GetProducer()
	tail := watchTail(ctx, tailClient, in.GetSource().GetSource(), prod.GetPod(), prod.GetMarker())
	defer tail.cancel()
	if err := tail.waitPast(-1, time.Minute); err != nil {
		stopLoad()
		wg.Wait()
		return nil, fmt.Errorf("the live stream before the rollout: %w", err)
	}

	log.Info("rolling out", "release", release, "oldPod", oldPod)
	if _, err := cluster.Helm(ctx, "upgrade", release, inst.GetChart(), "--namespace", ns, "--reuse-values",
		"--set", "config.frontend.show_github_url=true", "--wait", "--timeout", "5m"); err != nil {
		stopLoad()
		wg.Wait()
		return nil, err
	}

	gone := false
	deadline := time.Now().Add(2 * time.Minute)
	for !gone && time.Now().Before(deadline) {
		if _, err := cluster.Kubectl(ctx, "get", "pod", oldPod, "--namespace", ns); err != nil && strings.Contains(err.Error(), "NotFound") {
			gone = true
			break
		}
		time.Sleep(time.Second)
	}
	time.Sleep(3 * time.Second)
	stopLoad()
	wg.Wait()

	if err := r.check("the old pod is gone", gone, "%s still there 2m after the upgrade", oldPod); err != nil {
		return nil, err
	}
	after, err := pods(ctx, cluster, ns, release)
	if err != nil {
		return nil, err
	}
	if err := r.check("a new pod replaced it", len(after) == 1 && after[0] != oldPod, "pods now %v", after); err != nil {
		return nil, err
	}
	n := l.requests.Load()
	if err := r.check("steady traffic ran through the rollout", n >= 200, "only %d calls", n); err != nil {
		return nil, err
	}
	if err := r.check("no call failed during the rollout", len(l.failures) == 0,
		"%d of %d failed, first: %v", len(l.failures), n, l.failures[:min(len(l.failures), 5)]); err != nil {
		return nil, err
	}

	select {
	case <-followed:
	case <-time.After(10 * time.Second):
	}
	text := oldLog.String()
	if err := r.check("the old pod drained and stopped cleanly",
		strings.Contains(text, "draining: readiness fails") && strings.Contains(text, "server stopped cleanly"),
		"its log does not say so; tail: %.400q", text[max(len(text)-400, 0):]); err != nil {
		return nil, err
	}

	c, err := tele.Dial(tc.GetHost(), tc.GetGrpcPort(), in.GetAuth().GetApiToken())
	if err != nil {
		return nil, err
	}
	defer c.Close()
	rows := 0
	for _, err := range c.Query.LogsAll(ctx, &telescopev1.QueryLogsRequest{
		Source: in.GetSource().GetSource(), Start: "now-5m", End: "now", PageSize: 10,
		Spec: &telescopev1.QueryLogsRequest_Query{Query: &telescopev1.LogQuery{}},
	}) {
		if err != nil {
			return nil, fmt.Errorf("QueryLogs after the rollout: %w", err)
		}
		rows++
		if rows >= 10 {
			break
		}
	}
	if err := r.check("the source still reads through the new pod", rows > 0, "no rows"); err != nil {
		return nil, err
	}

	// The old pod is gone, so a line above this one came through the new pod.
	high, _ := tail.highest()
	err = tail.waitPast(high, time.Minute)
	if err := r.check("the live stream goes on through the new pod", err == nil, "%v", err); err != nil {
		tail.cancel()
		return nil, err
	}
	err = tail.stop()
	if err := r.check("the live stream sent no line twice, and skipped lines only where it reported a gap", err == nil,
		"%v; gaps %v", err, tail.gaps()); err != nil {
		return nil, err
	}
	log.Info("live stream across the rollout", "lines", tail.lines, "gaps", tail.gaps())

	log.Info("rollout checked", "checks", r.passed, "calls", n)
	return &kindrolloutpb.Output{ChecksPassed: int32(r.passed), Requests: int32(n), OldPod: oldPod, NewPod: after[0], TailLines: int32(tail.lines)}, nil
}

func main() {
	sdk.RunProto[*kindrolloutpb.Input, *kindrolloutpb.Output](kindRollout{})
}
