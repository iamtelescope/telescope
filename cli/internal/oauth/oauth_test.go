package oauth_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iamtelescope/telescope/cli/internal/fakeserver"
	"github.com/iamtelescope/telescope/cli/internal/oauth"
)

func start(t *testing.T, opts fakeserver.Options) *fakeserver.Server {
	t.Helper()
	srv, err := fakeserver.Start(filepath.Join(t.TempDir(), "calls.log"), opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Stop)
	return srv
}

func TestNormalizeServer(t *testing.T) {
	good := map[string]string{
		"https://t.example.com/":          "https://t.example.com",
		"https://t.example.com/telescope": "https://t.example.com/telescope",
		"http://127.0.0.1:9898":           "http://127.0.0.1:9898",
		"http://localhost:9898/":          "http://localhost:9898",
	}
	for in, want := range good {
		if got, err := oauth.NormalizeServer(in); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for _, bad := range []string{"t.example.com", "http://t.example.com", "https://u@t.example.com", "https://t.example.com?x=1", "ftp://t"} {
		if _, err := oauth.NormalizeServer(bad); err == nil {
			t.Errorf("%q is accepted", bad)
		}
	}
}

func TestDiscover(t *testing.T) {
	srv := start(t, fakeserver.Options{})
	e, err := oauth.New("test").Discover(context.Background(), srv.Issuer)
	if err != nil {
		t.Fatal(err)
	}
	if e.Resource != srv.Issuer+"/grpc" || e.GRPC != "http://"+srv.Addr || e.TokenURL != srv.Issuer+"/oauth/token" || e.DeviceURL == "" || !e.IssInAnswer {
		t.Errorf("got %+v", e)
	}
}

func metadataServer(t *testing.T, resource func(base string) map[string]any) string {
	t.Helper()
	var base string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/oauth-protected-resource/grpc":
			body := resource(base)
			if loc, ok := body["redirect"].(string); ok {
				http.Redirect(w, r, loc, http.StatusFound)
				return
			}
			_ = json.NewEncoder(w).Encode(body)
		case "/.well-known/oauth-authorization-server":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer": base, "authorization_endpoint": base + "/a", "token_endpoint": "https://evil.example.com/token",
				"revocation_endpoint": base + "/r",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	base = srv.URL
	return base
}

func TestDiscoverRefusesWhatIsNotItsOwn(t *testing.T) {
	cases := map[string]func(base string) map[string]any{
		"another resource": func(base string) map[string]any {
			return map[string]any{"resource": "https://prod.example.com/grpc", "authorization_servers": []string{base}, "telescope_grpc_url": "http://127.0.0.1:1"}
		},
		"a foreign authorization server": func(base string) map[string]any {
			return map[string]any{"resource": base + "/grpc", "authorization_servers": []string{"https://evil.example.com"}, "telescope_grpc_url": "http://127.0.0.1:1"}
		},
		"a redirect": func(base string) map[string]any {
			return map[string]any{"redirect": "https://evil.example.com/meta"}
		},
		"no gRPC address": func(base string) map[string]any {
			return map[string]any{"resource": base + "/grpc", "authorization_servers": []string{base}}
		},
		"a foreign token endpoint": func(base string) map[string]any {
			return map[string]any{"resource": base + "/grpc", "authorization_servers": []string{base}, "telescope_grpc_url": "http://127.0.0.1:1"}
		},
	}
	for name, meta := range cases {
		base := metadataServer(t, meta)
		_, err := oauth.New("test").Discover(context.Background(), base)
		var refused *oauth.MetadataError
		if !errors.As(err, &refused) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

func follow(t *testing.T) oauth.Browser {
	return oauth.Browser{
		Open: func(addr string) error {
			resp, err := http.Get(addr)
			if err != nil {
				return err
			}
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			return nil
		},
		Show: func(addr string, err error) {
			if err != nil {
				t.Errorf("the browser failed: %v", err)
			}
		},
	}
}

func TestLoopbackSignIn(t *testing.T) {
	srv := start(t, fakeserver.Options{})
	c := oauth.New("test")
	e, err := c.Discover(context.Background(), srv.Issuer)
	if err != nil {
		t.Fatal(err)
	}
	tokens, err := c.Authorize(context.Background(), e, oauth.Request{Name: "telescopectl @ box", ReadOnly: true}, follow(t))
	if err != nil {
		t.Fatal(err)
	}
	if tokens.AccessToken == "" || tokens.RefreshToken == "" || tokens.GrantSet != oauth.SetExplore || tokens.Grant == "" {
		t.Errorf("got %+v", tokens)
	}
}

func TestLoopbackRefusesAnAnswerFromAnotherIssuer(t *testing.T) {
	srv := start(t, fakeserver.Options{})
	c := oauth.New("test")
	e, err := c.Discover(context.Background(), srv.Issuer)
	if err != nil {
		t.Fatal(err)
	}
	e.Issuer = "http://127.0.0.1:1"
	_, err = c.Authorize(context.Background(), e, oauth.Request{}, follow(t))
	var refused *oauth.MetadataError
	if !errors.As(err, &refused) {
		t.Fatalf("got %v", err)
	}
}

func TestLoopbackIgnoresAForeignState(t *testing.T) {
	srv := start(t, fakeserver.Options{})
	c := oauth.New("test")
	e, err := c.Discover(context.Background(), srv.Issuer)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	b := oauth.Browser{
		Open: func(addr string) error {
			u, _ := url.Parse(addr)
			redirect := u.Query().Get("redirect_uri")
			resp, err := http.Get(redirect + "?code=stolen&state=guess")
			if err != nil {
				return err
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusBadRequest {
				t.Errorf("a foreign state gets %d", resp.StatusCode)
			}
			cancel()
			return nil
		},
		Show: func(string, error) {},
	}
	if _, err := c.Authorize(ctx, e, oauth.Request{}, b); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
}

func TestDeviceSignIn(t *testing.T) {
	srv := start(t, fakeserver.Options{})
	c := oauth.New("test")
	e, err := c.Discover(context.Background(), srv.Issuer)
	if err != nil {
		t.Fatal(err)
	}
	s, err := c.StartDevice(context.Background(), e, oauth.Request{})
	if err != nil {
		t.Fatal(err)
	}
	if s.UserCode != fakeserver.UserCode || !strings.HasPrefix(s.VerificationURI, srv.Issuer) {
		t.Errorf("got %+v", s)
	}
	tokens, err := c.PollDevice(context.Background(), e, s)
	if err != nil || tokens.GrantSet != oauth.SetFull {
		t.Fatalf("got %+v %v", tokens, err)
	}
	if err := c.Revoke(context.Background(), e.RevokeURL, tokens.RefreshToken); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Refresh(context.Background(), e.TokenURL, e.Resource, tokens.RefreshToken); !oauth.IsCode(err, "invalid_grant") {
		t.Fatalf("a revoked refresh token: %v", err)
	}
}

func TestNoDeviceFlow(t *testing.T) {
	srv := start(t, fakeserver.Options{NoDeviceFlow: true})
	c := oauth.New("test")
	e, err := c.Discover(context.Background(), srv.Issuer)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.StartDevice(context.Background(), e, oauth.Request{}); !errors.Is(err, oauth.ErrNoDeviceFlow) {
		t.Fatalf("got %v", err)
	}
}
