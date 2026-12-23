package client_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strings"
	"sync"
	"testing"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/emptypb"

	"github.com/iamtelescope/telescope/api/client"
	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
)

type identityServer struct {
	telescopev1.UnimplementedIdentityServiceServer
	mu       sync.Mutex
	calls    int
	failures []error
	md       metadata.MD
}

func (s *identityServer) WhoAmi(ctx context.Context, _ *telescopev1.WhoAmiRequest) (*telescopev1.WhoAmiResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	s.md, _ = metadata.FromIncomingContext(ctx)
	if len(s.failures) > 0 {
		err := s.failures[0]
		s.failures = s.failures[1:]
		return nil, err
	}
	return &telescopev1.WhoAmiResponse{}, nil
}

type sourceServer struct {
	telescopev1.UnimplementedSourceServiceServer
	mu       sync.Mutex
	requests []*telescopev1.ListSourcesRequest
	stuck    bool
	listDown int
	creates  int
	lost     bool
	failures []error
}

var pages = map[string]struct {
	slugs []string
	next  string
}{
	"":   {[]string{"a", "b"}, "p2"},
	"p2": {[]string{"c", "d"}, "p3"},
	"p3": {[]string{"e"}, ""},
}

func (s *sourceServer) ListSources(_ context.Context, req *telescopev1.ListSourcesRequest) (*telescopev1.ListSourcesResponse, error) {
	s.mu.Lock()
	s.requests = append(s.requests, req)
	down := s.listDown > 0
	if down {
		s.listDown--
	}
	s.mu.Unlock()
	if down {
		return nil, status.Error(codes.Unavailable, "connection reset")
	}
	if s.stuck {
		return &telescopev1.ListSourcesResponse{Sources: []*telescopev1.Source{{Slug: "x"}}, NextPageToken: "same"}, nil
	}
	p := pages[req.GetPageToken()]
	out := &telescopev1.ListSourcesResponse{NextPageToken: p.next}
	for _, slug := range p.slugs {
		out.Sources = append(out.Sources, &telescopev1.Source{Slug: slug})
	}
	return out, nil
}

func (s *sourceServer) GetSource(_ context.Context, req *telescopev1.GetSourceRequest) (*telescopev1.Source, error) {
	return nil, status.Error(codes.NotFound, "source not found")
}

func (s *sourceServer) CreateSource(context.Context, *telescopev1.CreateSourceRequest) (*telescopev1.Source, error) {
	s.mu.Lock()
	s.creates++
	lost := s.lost
	var failure error
	if len(s.failures) > 0 {
		failure, s.failures = s.failures[0], s.failures[1:]
	}
	s.mu.Unlock()
	if failure != nil {
		return nil, failure
	}
	if lost {
		return nil, status.Error(codes.Unavailable, "the reply was lost after the commit")
	}
	st, _ := status.New(codes.InvalidArgument, "invalid request").WithDetails(&errdetails.BadRequest{FieldViolations: []*errdetails.BadRequest_FieldViolation{
		{Field: "source.slug", Description: "Enter a valid slug."},
		{Field: "source.name", Description: "This field may not be blank."},
	}})
	return nil, st.Err()
}

func (s *sourceServer) DeleteSource(context.Context, *telescopev1.DeleteSourceRequest) (*emptypb.Empty, error) {
	st, _ := status.New(codes.FailedPrecondition, "in use").WithDetails(&errdetails.ErrorInfo{
		Reason: "CONNECTION_IN_USE", Domain: "telescope", Metadata: map[string]string{"source_count": "2"},
	})
	return nil, st.Err()
}

type harness struct {
	identity *identityServer
	sources  *sourceServer
	query    *queryServer
	lis      *bufconn.Listener
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{identity: &identityServer{}, sources: &sourceServer{}, query: &queryServer{}, lis: bufconn.Listen(1 << 20)}
	srv := grpc.NewServer()
	telescopev1.RegisterIdentityServiceServer(srv, h.identity)
	telescopev1.RegisterSourceServiceServer(srv, h.sources)
	telescopev1.RegisterQueryServiceServer(srv, h.query)
	go func() { _ = srv.Serve(h.lis) }()
	t.Cleanup(srv.Stop)
	return h
}

func (h *harness) client(t *testing.T, opts ...client.Option) *client.Client {
	t.Helper()
	opts = append([]client.Option{
		client.WithInsecure(),
		client.WithDialOptions(grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return h.lis.DialContext(ctx)
		})),
	}, opts...)
	c, err := client.New("passthrough:///bufnet", opts...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func TestTokenAndUserAgent(t *testing.T) {
	h := newHarness(t)
	c := h.client(t, client.WithToken("tlsc_secret"), client.WithUserAgent("my-tool/1.0"))
	if _, err := c.Identity.WhoAmI(context.Background(), &telescopev1.WhoAmiRequest{}); err != nil {
		t.Fatal(err)
	}
	if got := h.identity.md.Get("authorization"); len(got) != 1 || got[0] != "Bearer tlsc_secret" {
		t.Errorf("authorization = %v", got)
	}
	ua := strings.Join(h.identity.md.Get("user-agent"), " ")
	if !strings.HasPrefix(ua, "my-tool/1.0 telescope-go/") {
		t.Errorf("user-agent = %q", ua)
	}
}

func TestListAllWalksEveryPage(t *testing.T) {
	h := newHarness(t)
	c := h.client(t)
	req := &telescopev1.ListSourcesRequest{PageSize: 2, Filter: `name ~ "app"`}

	var got []string
	for src, err := range c.Sources.ListAll(context.Background(), req) {
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, src.GetSlug())
	}
	if strings.Join(got, ",") != "a,b,c,d,e" {
		t.Errorf("got %v", got)
	}
	if len(h.sources.requests) != 3 {
		t.Fatalf("%d requests, want 3", len(h.sources.requests))
	}
	for _, r := range h.sources.requests {
		if r.GetPageSize() != 2 || r.GetFilter() != `name ~ "app"` {
			t.Errorf("request lost its fields: %v", r)
		}
	}
	if req.GetPageToken() != "" {
		t.Error("the caller's request was changed")
	}
}

func TestListAllStopsWhenTheLoopStops(t *testing.T) {
	h := newHarness(t)
	c := h.client(t)
	for range c.Sources.ListAll(context.Background(), nil) {
		break
	}
	if len(h.sources.requests) != 1 {
		t.Errorf("%d requests after break, want 1", len(h.sources.requests))
	}
}

func TestListAllRefusesATokenThatDoesNotMove(t *testing.T) {
	h := newHarness(t)
	h.sources.stuck = true
	c := h.client(t)
	var last error
	n := 0
	for _, err := range c.Sources.ListAll(context.Background(), nil) {
		n++
		last = err
		if n > 10 {
			t.Fatal("the loop did not end")
		}
	}
	if last == nil || !strings.Contains(last.Error(), "same page token") {
		t.Errorf("last error = %v", last)
	}
}

func TestErrors(t *testing.T) {
	h := newHarness(t)
	c := h.client(t)
	ctx := context.Background()

	_, err := c.Sources.Get(ctx, &telescopev1.GetSourceRequest{Slug: "nope"})
	if !errors.Is(err, client.ErrNotFound) || errors.Is(err, client.ErrPermissionDenied) {
		t.Errorf("errors.Is: %v", err)
	}
	if status.Code(err) != codes.NotFound {
		t.Errorf("status.Code = %v, the gRPC status must still be readable", status.Code(err))
	}
	if err.Error() != "telescope: NotFound: source not found" {
		t.Errorf("Error() = %q", err.Error())
	}

	_, err = c.Sources.Create(ctx, &telescopev1.CreateSourceRequest{})
	var e *client.Error
	if !errors.As(err, &e) || !errors.Is(err, client.ErrInvalidArgument) {
		t.Fatalf("errors.As: %v", err)
	}
	if e.Fields["source.slug"] != "Enter a valid slug." || len(e.Fields) != 2 {
		t.Errorf("Fields = %v", e.Fields)
	}
	if !strings.Contains(err.Error(), "source.name: This field may not be blank.; source.slug: Enter a valid slug.") {
		t.Errorf("Error() = %q", err.Error())
	}

	err = c.Sources.Delete(ctx, &telescopev1.DeleteSourceRequest{Slug: "s"})
	if !errors.As(err, &e) || e.Reason != telescopev1.ErrorReason_CONNECTION_IN_USE || e.Metadata["source_count"] != "2" {
		t.Errorf("reason: %+v", e)
	}
	if !client.IsReason(err, telescopev1.ErrorReason_CONNECTION_IN_USE) {
		t.Error("IsReason")
	}
}

func TestErrorsThroughSrv(t *testing.T) {
	h := newHarness(t)
	c := h.client(t)
	_, err := c.Sources.Srv.GetSource(context.Background(), &telescopev1.GetSourceRequest{Slug: "nope"})
	if !errors.Is(err, client.ErrNotFound) {
		t.Errorf("a call through Srv gets the same errors: %v", err)
	}
}

func TestRetryPolicy(t *testing.T) {
	ctx := context.Background()
	down := status.Error(codes.Unavailable, "connection reset")
	dataSource, _ := status.New(codes.Unavailable, "memory limit").WithDetails(&errdetails.ErrorInfo{
		Reason: "DATA_SOURCE_ERROR", Domain: "telescope",
	})

	h := newHarness(t)
	h.identity.failures = []error{down, down}
	if _, err := h.client(t, client.WithRetryPolicy()).Identity.WhoAmI(ctx, &telescopev1.WhoAmiRequest{}); err != nil {
		t.Fatalf("two UNAVAILABLE then OK: %v", err)
	}
	if h.identity.calls != 3 {
		t.Errorf("%d calls, want 3", h.identity.calls)
	}

	h = newHarness(t)
	h.identity.failures = []error{dataSource.Err(), nil}
	_, err := h.client(t, client.WithRetryPolicy()).Identity.WhoAmI(ctx, &telescopev1.WhoAmiRequest{})
	if !errors.Is(err, client.ErrDataSource) || !errors.Is(err, client.ErrUnavailable) {
		t.Errorf("err = %v", err)
	}
	if h.identity.calls != 1 {
		t.Errorf("a failed data source was retried: %d calls", h.identity.calls)
	}

	h = newHarness(t)
	h.identity.failures = []error{down}
	if _, err := h.client(t).Identity.WhoAmI(ctx, &telescopev1.WhoAmiRequest{}); !errors.Is(err, client.ErrUnavailable) {
		t.Errorf("without the policy the error comes back: %v", err)
	}
	if h.identity.calls != 1 {
		t.Errorf("retried without the policy: %d calls", h.identity.calls)
	}

	h = newHarness(t)
	h.identity.failures = []error{down, down, down, down, down}
	if _, err := h.client(t, client.WithRetryPolicy()).Identity.WhoAmI(ctx, &telescopev1.WhoAmiRequest{}); !errors.Is(err, client.ErrUnavailable) {
		t.Errorf("err = %v", err)
	}
	if h.identity.calls != 4 {
		t.Errorf("%d calls, want 4 attempts at most", h.identity.calls)
	}
}

func TestRetryPolicy_NeverRepeatsAMutation(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	h.sources.lost = true
	_, err := h.client(t, client.WithRetryPolicy()).Sources.Create(ctx, &telescopev1.CreateSourceRequest{Source: &telescopev1.Source{Name: "x"}})
	if !errors.Is(err, client.ErrUnavailable) {
		t.Errorf("err = %v", err)
	}
	if h.sources.creates != 1 {
		t.Errorf("a create was sent %d times: one UNAVAILABLE may come after the commit", h.sources.creates)
	}

	h = newHarness(t)
	h.sources.listDown = 2
	if _, err := h.client(t, client.WithRetryPolicy()).Sources.List(ctx, &telescopev1.ListSourcesRequest{}); err != nil {
		t.Fatalf("a list is still retried: %v", err)
	}
	if len(h.sources.requests) != 3 {
		t.Errorf("%d list calls, want 3", len(h.sources.requests))
	}
}

func TestLogger(t *testing.T) {
	h := newHarness(t)
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	c := h.client(t, client.WithLogger(logger))
	_, _ = c.Sources.Get(context.Background(), &telescopev1.GetSourceRequest{Slug: "nope"})
	line := buf.String()
	for _, want := range []string{"level=ERROR", "method=/telescope.v1.SourceService/GetSource", "code=NotFound"} {
		if !strings.Contains(line, want) {
			t.Errorf("log %q has no %q", line, want)
		}
	}
}

func TestNewFromConn(t *testing.T) {
	h := newHarness(t)
	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return h.lis.DialContext(ctx) }),
	)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	c := client.NewFromConn(conn)
	if err := c.Close(); err != nil {
		t.Errorf("Close on a borrowed connection: %v", err)
	}
	_, err = c.Sources.Get(context.Background(), &telescopev1.GetSourceRequest{Slug: "nope"})
	if !errors.Is(err, client.ErrNotFound) {
		t.Errorf("err = %v", err)
	}
}

func TestTokenSourceIsAskedOnEveryCall(t *testing.T) {
	h := newHarness(t)
	var asked int
	c := h.client(t, client.WithTokenSource(func(context.Context) (string, error) {
		asked++
		return fmt.Sprintf("tok_%d", asked), nil
	}))
	for want := 1; want <= 2; want++ {
		if _, err := c.Identity.WhoAmI(context.Background(), &telescopev1.WhoAmiRequest{}); err != nil {
			t.Fatal(err)
		}
		if got := h.identity.md.Get("authorization"); len(got) != 1 || got[0] != fmt.Sprintf("Bearer tok_%d", want) {
			t.Errorf("call %d: authorization = %v", want, got)
		}
	}

	failing := h.client(t, client.WithTokenSource(func(context.Context) (string, error) {
		return "", errors.New("no sign-in")
	}))
	_, err := failing.Identity.WhoAmI(context.Background(), &telescopev1.WhoAmiRequest{})
	if err == nil || !strings.Contains(err.Error(), "no sign-in") {
		t.Errorf("err = %v", err)
	}
}

func TestInvokeByName(t *testing.T) {
	h := newHarness(t)
	c := h.client(t)
	ctx := context.Background()
	out := &telescopev1.ListSourcesResponse{}
	if err := c.Invoke(ctx, "/telescope.v1.SourceService/ListSources", &telescopev1.ListSourcesRequest{}, out); err != nil {
		t.Fatal(err)
	}
	if len(out.GetSources()) != 2 || out.GetNextPageToken() != "p2" {
		t.Errorf("out = %v", out)
	}
	err := c.Invoke(ctx, "/telescope.v1.SourceService/GetSource", &telescopev1.GetSourceRequest{Slug: "nope"}, &telescopev1.Source{})
	var e *client.Error
	if !errors.As(err, &e) || !errors.Is(err, client.ErrNotFound) {
		t.Errorf("a call by name gets the same errors: %v", err)
	}
}
