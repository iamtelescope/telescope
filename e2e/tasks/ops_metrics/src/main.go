package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/iamtelescope/axon/sdk"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"

	"github.com/iamtelescope/telescope-e2e/internal/tele"
	opsmetricspb "github.com/iamtelescope/telescope-e2e/tasks/ops_metrics"
)

type opsMetrics struct{}

type checks struct{ passed int }

func (c *checks) check(what string, pass bool, detail string, args ...any) error {
	if !pass {
		return fmt.Errorf("%s: %s", what, fmt.Sprintf(detail, args...))
	}
	sdk.Logger().Info("ok", "check", what)
	c.passed++
	return nil
}

func get(ctx context.Context, url string) (int, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, "", err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, "", fmt.Errorf("GET %s: %w", url, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body), err
}

func hasSeries(body, name string, labels ...string) bool {
	for _, line := range strings.Split(body, "\n") {
		if !strings.HasPrefix(line, name+"{") {
			continue
		}
		all := true
		for _, l := range labels {
			all = all && strings.Contains(line, l)
		}
		if all {
			return true
		}
	}
	return false
}

func (opsMetrics) Execute(ctx context.Context, in *opsmetricspb.Input) (*opsmetricspb.Output, error) {
	tc := in.GetTelescope()
	if tc.GetHost() == "" || tc.GetOpsPort() == 0 {
		return nil, fmt.Errorf("telescope dependency missing (no ops port)")
	}
	main := fmt.Sprintf("http://%s:%d", tc.GetHost(), tc.GetPort())
	ops := fmt.Sprintf("http://%s:%d", tc.GetHost(), tc.GetOpsPort())
	r := &checks{}

	_, body, err := get(ctx, main+"/metrics")
	if err != nil {
		return nil, err
	}
	if err := r.check("the main port serves no metrics", !strings.Contains(body, "go_goroutines"), "got %.200q", body); err != nil {
		return nil, err
	}

	if code, _, err := get(ctx, main+"/healthz"); err != nil || code != http.StatusOK {
		return nil, fmt.Errorf("GET /healthz: %d %v", code, err)
	}
	c, err := tele.Dial(tc.GetHost(), tc.GetGrpcPort(), "tlsc_"+strings.Repeat("0", 40))
	if err != nil {
		return nil, err
	}
	defer c.Close()
	if _, err := c.Identity.WhoAmI(ctx, &telescopev1.WhoAmiRequest{}); status.Code(err) != codes.Unauthenticated {
		return nil, fmt.Errorf("WhoAmi with a made-up token: want Unauthenticated, got %v", err)
	}

	refused, err := tele.MCP(ctx, main, tele.MCPCall{Token: "tlsc_" + strings.Repeat("0", 40)})
	if err != nil {
		return nil, err
	}
	if refused.Status != http.StatusUnauthorized {
		return nil, fmt.Errorf("MCP with a made-up token: want 401, got %d", refused.Status)
	}

	code, body, err := get(ctx, ops+"/metrics")
	if err != nil {
		return nil, err
	}
	if err := r.check("the ops port serves /metrics", code == http.StatusOK && strings.Contains(body, "telescope_build_info{"), "got %d", code); err != nil {
		return nil, err
	}
	if err := r.check("HTTP requests are counted by route template",
		hasSeries(body, "telescope_http_requests_total", `route="/healthz"`, `method="GET"`, `code="200"`), "no /healthz series"); err != nil {
		return nil, err
	}
	if err := r.check("gRPC calls are counted by method and code",
		hasSeries(body, "grpc_server_handled_total", `grpc_method="WhoAmi"`, `grpc_service="telescope.v1.IdentityService"`, `grpc_code="Unauthenticated"`),
		"no WhoAmi series"); err != nil {
		return nil, err
	}
	if err := r.check("MCP requests are counted by outcome",
		hasSeries(body, "telescope_mcp_requests_total", `outcome="unauthenticated"`), "no MCP series"); err != nil {
		return nil, err
	}
	if err := r.check("the Postgres pool is reported", strings.Contains(body, "telescope_db_pool_max_connections "), "no pool metrics"); err != nil {
		return nil, err
	}
	slug := in.GetSource().GetSlug()
	for _, op := range []string{"logs", "histogram"} {
		if err := r.check("reads of the seeded source are counted: "+op,
			hasSeries(body, "telescope_source_queries_total", `source="`+slug+`"`, `kind="clickhouse"`, `operation="`+op+`"`, `outcome="ok"`),
			"no %s series for %s", op, slug); err != nil {
			return nil, err
		}
		if err := r.check("the SQL queries of one read are counted: "+op,
			hasSeries(body, "telescope_source_sql_queries_count", `source="`+slug+`"`, `kind="clickhouse"`, `operation="`+op+`"`),
			"no %s series for %s", op, slug); err != nil {
			return nil, err
		}
	}
	if err := r.check("local sign-ins are counted",
		hasSeries(body, "telescope_logins_total", `provider="local"`, `outcome="ok"`), "no local sign-in series"); err != nil {
		return nil, err
	}

	code, _, err = get(ctx, ops+"/healthz")
	if err != nil {
		return nil, err
	}
	if err := r.check("the ops port serves nothing but /metrics", code == http.StatusNotFound, "GET /healthz on the ops port: %d", code); err != nil {
		return nil, err
	}

	sdk.Logger().Info("ops metrics checked", "checks", r.passed)
	return &opsmetricspb.Output{ChecksPassed: int32(r.passed)}, nil
}

func main() {
	sdk.RunProto[*opsmetricspb.Input, *opsmetricspb.Output](opsMetrics{})
}
