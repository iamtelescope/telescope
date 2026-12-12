package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/iamtelescope/axon/sdk"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"

	"github.com/iamtelescope/telescope-e2e/internal/dock"
	gracefulshutdownpb "github.com/iamtelescope/telescope-e2e/tasks/graceful_shutdown"
)

type gracefulShutdown struct{}

type checks struct{ passed int }

func (c *checks) check(what string, pass bool, detail string, args ...any) error {
	if !pass {
		return fmt.Errorf("%s: %s", what, fmt.Sprintf(detail, args...))
	}
	sdk.Logger().Info("ok", "check", what)
	c.passed++
	return nil
}

var client = &http.Client{Timeout: 2 * time.Second}

func get(ctx context.Context, url string) (int, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body), err
}

func (gracefulShutdown) Execute(ctx context.Context, in *gracefulshutdownpb.Input) (*gracefulshutdownpb.Output, error) {
	tc := in.GetTelescope()
	if tc.GetContainerName() == "" {
		return nil, fmt.Errorf("telescope dependency missing")
	}
	delay := time.Duration(in.GetDelaySeconds()) * time.Second
	if delay < 3*time.Second {
		return nil, fmt.Errorf("delay_seconds must be at least 3 to watch the drain, got %d", in.GetDelaySeconds())
	}
	base := fmt.Sprintf("http://%s:%d", tc.GetHost(), tc.GetPort())
	r := &checks{}

	conn, err := grpc.NewClient(fmt.Sprintf("%s:%d", tc.GetHost(), tc.GetGrpcPort()), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	health := healthpb.NewHealthClient(conn)

	if code, _, err := get(ctx, base+"/readyz"); err != nil || code != http.StatusOK {
		return nil, fmt.Errorf("before the signal /readyz must be 200: %d %v", code, err)
	}

	sent := time.Now()
	if err := dock.Signal(ctx, tc.GetContainerName(), "TERM"); err != nil {
		return nil, err
	}

	code, body := 0, ""
	for time.Since(sent) < delay/2 {
		if code, body, err = get(ctx, base+"/readyz"); err == nil && code == http.StatusServiceUnavailable {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err := r.check("/readyz turns 503 right after SIGTERM", code == http.StatusServiceUnavailable && body == "not ready",
		"got %d %q after %s", code, body, time.Since(sent)); err != nil {
		return nil, err
	}
	resp, err := health.Check(ctx, &healthpb.HealthCheckRequest{})
	if err := r.check("gRPC health is NOT_SERVING", err == nil && resp.GetStatus() == healthpb.HealthCheckResponse_NOT_SERVING,
		"got %v %v", resp.GetStatus(), err); err != nil {
		return nil, err
	}
	code, body, err = get(ctx, base+"/healthz")
	if err := r.check("/healthz still answers ok", err == nil && code == http.StatusOK && body == "ok", "got %d %q %v", code, body, err); err != nil {
		return nil, err
	}
	code, _, err = get(ctx, base+"/login")
	if err := r.check("an ordinary page is still served", err == nil && code == http.StatusOK, "got %d %v", code, err); err != nil {
		return nil, err
	}
	if err := r.check("all of it inside the delay", time.Since(sent) < delay, "the checks took %s of a %s delay", time.Since(sent), delay); err != nil {
		return nil, err
	}

	deadline := sent.Add(delay + 40*time.Second)
	running, exitCode := true, 0
	for running && time.Now().Before(deadline) {
		if running, exitCode, err = dock.State(ctx, tc.GetContainerName()); err != nil {
			return nil, err
		}
		if running {
			time.Sleep(200 * time.Millisecond)
		}
	}
	stoppedAfter := time.Since(sent)
	if err := r.check("the container exits", !running, "still running %s after SIGTERM", stoppedAfter); err != nil {
		return nil, err
	}
	if err := r.check("no sooner than the delay", stoppedAfter >= delay, "stopped after %s, delay %s", stoppedAfter, delay); err != nil {
		return nil, err
	}
	if err := r.check("with exit code 0", exitCode == 0, "exit code %d", exitCode); err != nil {
		return nil, err
	}

	stdout, _, err := dock.Logs(ctx, tc.GetContainerName())
	if err != nil {
		return nil, err
	}
	if err := r.check("the log says it drained and stopped cleanly",
		strings.Contains(stdout, "draining: readiness fails") && strings.Contains(stdout, "server stopped cleanly"),
		"log tail: %.500q", tail(stdout)); err != nil {
		return nil, err
	}

	sdk.Logger().Info("graceful shutdown checked", "checks", r.passed)
	return &gracefulshutdownpb.Output{ChecksPassed: int32(r.passed)}, nil
}

func tail(s string) string {
	if len(s) > 500 {
		return s[len(s)-500:]
	}
	return s
}

func main() {
	sdk.RunProto[*gracefulshutdownpb.Input, *gracefulshutdownpb.Output](gracefulShutdown{})
}
