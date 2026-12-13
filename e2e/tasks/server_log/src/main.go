package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/iamtelescope/axon/sdk"
	"google.golang.org/grpc/metadata"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"

	"github.com/iamtelescope/telescope-e2e/internal/dock"
	"github.com/iamtelescope/telescope-e2e/internal/tele"
	serverlogpb "github.com/iamtelescope/telescope-e2e/tasks/server_log"
)

type serverLog struct{}

type checks struct{ passed int }

func (c *checks) check(what string, pass bool, detail string, args ...any) error {
	if !pass {
		return fmt.Errorf("%s: %s", what, fmt.Sprintf(detail, args...))
	}
	sdk.Logger().Info("ok", "check", what)
	c.passed++
	return nil
}

func (serverLog) Execute(ctx context.Context, in *serverlogpb.Input) (*serverlogpb.Output, error) {
	tc := in.GetTelescope()
	if tc.GetHost() == "" || tc.GetContainerName() == "" {
		return nil, fmt.Errorf("telescope dependency missing")
	}
	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%1_000_000_000)
	httpID := "e2e-log-http-" + suffix
	grpcID := "e2e-log-grpc-" + suffix

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://%s:%d/healthz", tc.GetHost(), tc.GetPort()), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Request-ID", httpID)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("GET /healthz: %w", err)
	}
	_ = resp.Body.Close()

	c, err := tele.Dial(tc.GetHost(), tc.GetGrpcPort(), "tlsc_"+strings.Repeat("0", 40))
	if err != nil {
		return nil, err
	}
	defer c.Close()
	_, err = c.Identity.WhoAmI(metadata.AppendToOutgoingContext(ctx, "x-request-id", grpcID), &telescopev1.WhoAmiRequest{})
	if err == nil {
		return nil, fmt.Errorf("WhoAmi with a made-up token was not refused")
	}

	var stdout, stderr string
	deadline := time.Now().Add(10 * time.Second)
	for {
		stdout, stderr, err = dock.Logs(ctx, tc.GetContainerName())
		if err != nil {
			return nil, err
		}
		if strings.Contains(stdout, grpcID) && strings.Contains(stdout, httpID) || time.Now().After(deadline) {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}

	r := &checks{}
	if err := r.check("standard error is empty", strings.TrimSpace(stderr) == "", "got %.500q", stderr); err != nil {
		return nil, err
	}
	byID := map[string][]map[string]any{}
	for i, raw := range strings.Split(strings.TrimSpace(stdout), "\n") {
		var line map[string]any
		if err := json.Unmarshal([]byte(raw), &line); err != nil {
			return nil, r.check("every line of standard output is JSON", false, "line %d: %.300q", i+1, raw)
		}
		if id, ok := line["request_id"].(string); ok {
			byID[id] = append(byID[id], line)
		}
	}
	if err := r.check("every line of standard output is JSON", true, ""); err != nil {
		return nil, err
	}

	httpLines := messages(byID[httpID])
	if err := r.check("the HTTP access line carries the request id", httpLines["http request"] != nil, "lines with %s: %v", httpID, keys(httpLines)); err != nil {
		return nil, err
	}
	if err := r.check("the HTTP access line has duration_ms", hasDuration(httpLines["http request"]), "got %v", httpLines["http request"]); err != nil {
		return nil, err
	}

	grpcLines := messages(byID[grpcID])
	if err := r.check("the gRPC refusal and access lines carry the request id",
		grpcLines["grpc authentication refused"] != nil && grpcLines["grpc request"] != nil, "lines with %s: %v", grpcID, keys(grpcLines)); err != nil {
		return nil, err
	}
	if err := r.check("the gRPC access line has duration_ms", hasDuration(grpcLines["grpc request"]), "got %v", grpcLines["grpc request"]); err != nil {
		return nil, err
	}

	sdk.Logger().Info("server log checked", "checks", r.passed)
	return &serverlogpb.Output{ChecksPassed: int32(r.passed)}, nil
}

func messages(lines []map[string]any) map[string]map[string]any {
	out := map[string]map[string]any{}
	for _, l := range lines {
		if msg, ok := l["msg"].(string); ok {
			out[msg] = l
		}
	}
	return out
}

func keys(m map[string]map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func hasDuration(line map[string]any) bool {
	_, ok := line["duration_ms"].(float64)
	_, old := line["duration"]
	return ok && !old
}

func main() {
	sdk.RunProto[*serverlogpb.Input, *serverlogpb.Output](serverLog{})
}
