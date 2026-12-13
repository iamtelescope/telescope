package observability

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus/promhttp"
)

const opsReadHeaderTimeout = 5 * time.Second

type OpsServer struct {
	srv *http.Server
	lis net.Listener
}

func ListenOps(addr string) (*OpsServer, error) {
	if addr == "" {
		return nil, nil
	}
	lis, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("ops.addr %q: %w", addr, err)
	}
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", promhttp.Handler())
	return &OpsServer{srv: &http.Server{Handler: mux, ReadHeaderTimeout: opsReadHeaderTimeout}, lis: lis}, nil
}

func (o *OpsServer) Addr() string {
	return o.lis.Addr().String()
}

func (o *OpsServer) Serve() error {
	if err := o.srv.Serve(o.lis); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func (o *OpsServer) Shutdown(ctx context.Context) error {
	if o == nil {
		return nil
	}
	return o.srv.Shutdown(ctx)
}
