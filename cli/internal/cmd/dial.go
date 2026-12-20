package cmd

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/iamtelescope/telescope/api/client"

	"github.com/iamtelescope/telescope/cli/internal/config"
	"github.com/iamtelescope/telescope/cli/internal/creds"
	"github.com/iamtelescope/telescope/cli/internal/errs"
	"github.com/iamtelescope/telescope/cli/internal/oauth"
	"github.com/iamtelescope/telescope/cli/internal/session"
	"github.com/iamtelescope/telescope/cli/internal/version"
)

func (s *State) contextName() string {
	if s.flags.context != "" {
		return s.flags.context
	}
	return s.Env.Getenv("TELESCOPE_CONTEXT")
}

func (s *State) serverName() string {
	if s.flags.server != "" {
		return s.flags.server
	}
	return s.Env.Getenv("TELESCOPE_SERVER")
}

func (s *State) ConfigPath() (string, error) {
	p, err := config.Path(s.Env.Getenv)
	if err != nil {
		return "", errs.New(errs.CodeConfig, "Cannot find the config directory: "+err.Error(), errs.ExitError)
	}
	return p, nil
}

func (s *State) ConfigDir() (string, error) {
	d, err := config.Dir(s.Env.Getenv)
	if err != nil {
		return "", errs.New(errs.CodeConfig, "Cannot find the config directory: "+err.Error(), errs.ExitError)
	}
	return d, nil
}

func (s *State) LoadConfig() (config.File, string, error) {
	path, err := s.ConfigPath()
	if err != nil {
		return config.File{}, "", err
	}
	f, err := config.Load(path)
	if err != nil {
		return config.File{}, path, errs.New(errs.CodeConfig, err.Error(), errs.ExitError)
	}
	return f, path, nil
}

func (s *State) SaveConfig(path string, f config.File) error {
	if err := config.Save(path, f); err != nil {
		return errs.New(errs.CodeConfig, "Cannot write "+path+": "+err.Error(), errs.ExitError)
	}
	return nil
}

func (s *State) CurrentContext() (config.Context, error) {
	f, path, err := s.LoadConfig()
	if err != nil {
		return config.Context{}, err
	}
	name := s.contextName()
	var server string
	if s.serverName() != "" {
		server, err = oauth.NormalizeServer(s.serverName())
		if err != nil {
			return config.Context{}, errs.Usage(err.Error())
		}
	}
	if name == "" && server != "" {
		var found []config.Context
		for _, c := range f.Contexts {
			if c.Server == server {
				found = append(found, c)
			}
		}
		switch {
		case len(found) == 1:
			return found[0], nil
		case len(found) > 1:
			names := make([]string, len(found))
			for i, c := range found {
				names[i] = c.Name
			}
			return config.Context{}, errs.Usage(fmt.Sprintf("Contexts %s all point to %s; choose one with --context.", strings.Join(names, ", "), server)).
				WithNext([]string{"telescopectl", "--context", names[0], "whoami"})
		case s.Env.Getenv("TELESCOPE_TOKEN") != "":
			return config.Context{Server: server}, nil
		}
		return config.Context{}, errs.New(errs.CodeLoginRequired, fmt.Sprintf("No context is signed in to %s.", server), errs.ExitLogin).
			WithNext([]string{"telescopectl", "login", "--server", server})
	}
	c, err := f.Resolve(name)
	var nf *config.NotFoundError
	switch {
	case errors.Is(err, config.ErrNoContext):
		return config.Context{}, errs.New(errs.CodeLoginRequired, "No context is chosen: there is no server to talk to.", errs.ExitLogin).
			WithNext([]string{"telescopectl", "login", "--server", "https://telescope.example.com"})
	case errors.As(err, &nf):
		return config.Context{}, errs.New(errs.CodeConfig, fmt.Sprintf("Context %q does not exist in %s.", nf.Name, path), errs.ExitError).
			WithNext([]string{"telescopectl", "context", "list"})
	case err != nil:
		return config.Context{}, errs.New(errs.CodeConfig, err.Error(), errs.ExitError)
	}
	if server != "" && c.Server != server {
		return config.Context{}, errs.Usage(fmt.Sprintf("Context %q points to %s, not to %s; give one of --context and --server, or both for the same server.", c.Name, c.Server, server))
	}
	return c, nil
}

func (s *State) userAgent() string {
	ua := "telescopectl/" + version.Version
	if s.Agent.Agent {
		ua += " (agent: " + agentLabel(s.Agent.Name) + ")"
	}
	return ua
}

func agentLabel(name string) string {
	if name == "" || len(name) > 32 {
		return "unknown"
	}
	for _, r := range name {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.') {
			return "unknown"
		}
	}
	return name
}

func (s *State) OAuthClient() *oauth.Client {
	return oauth.New(s.userAgent())
}

func (s *State) Session(c config.Context) (*session.Session, error) {
	dir, err := s.ConfigDir()
	if err != nil {
		return nil, err
	}
	return &session.Session{Dir: dir, Name: c.Name, Store: creds.Open(dir, c), OAuth: s.OAuthClient()}, nil
}

func (s *State) BoundSession(c config.Context) (*session.Session, creds.Credential, error) {
	sess, err := s.Session(c)
	if err != nil {
		return nil, creds.Credential{}, err
	}
	stored, err := sess.Credential()
	if err != nil {
		return nil, creds.Credential{}, s.credentialError(c, err)
	}
	if stored.GRPC != c.GRPC || stored.Server != c.Server || stored.Plaintext != c.Plaintext {
		return nil, creds.Credential{}, errs.New(errs.CodeConfig, fmt.Sprintf(
			"Context %q now points to %s, but its sign-in was made for %s; the token is not sent to another address.",
			c.Name, c.GRPC, stored.GRPC), errs.ExitError).
			WithHint("Put the address back in the config, or sign in to the new address in a new context.").
			WithNext([]string{"telescopectl", "login", "--context", c.Name})
	}
	pin := session.PinOf(stored)
	sess.Pin = &pin
	return sess, stored, nil
}

func loginAgain(c config.Context, message string) *errs.Error {
	next := []string{"telescopectl", "login"}
	if c.Name != "" {
		next = append(next, "--context", c.Name)
	}
	return errs.New(errs.CodeLoginRequired, message, errs.ExitLogin).WithNext(next)
}

func (s *State) credentialError(c config.Context, err error) error {
	var unavailable *creds.UnavailableError
	var saved *session.SaveError
	var oe *oauth.Error
	switch {
	case errors.Is(err, creds.ErrNotFound):
		return loginAgain(c, fmt.Sprintf("Context %q has no sign-in.", c.Name))
	case errors.Is(err, session.ErrChanged):
		return errs.New(errs.CodeConfig, fmt.Sprintf("The sign-in of context %q changed while the command ran; run the command again.", c.Name), errs.ExitError)
	case errors.Is(err, session.ErrEnded):
		return loginAgain(c, fmt.Sprintf("The sign-in of context %q has ended or was revoked.", c.Name))
	case errors.As(err, &saved):
		return loginAgain(c, saved.Error())
	case errors.As(err, &unavailable):
		return errs.New(errs.CodeKeychain, unavailable.Error(), errs.ExitError)
	case errors.Is(err, context.Canceled):
		return err
	case errors.As(err, &oe):
		return errs.New(errs.CodeSignInFailed, "The server refused to renew the sign-in: "+oe.Error(), errs.ExitError)
	}
	return errs.New(errs.CodeOf(codes.Unavailable), "Cannot renew the sign-in: "+err.Error(), errs.ExitError).
		WithHint("The server could not be reached. Try again.")
}

func (s *State) target(ctx context.Context, c config.Context) (config.Target, error) {
	if c.GRPC == "" && c.Server != "" {
		e, err := s.OAuthClient().Discover(ctx, c.Server)
		if err != nil {
			return config.Target{}, errs.New(errs.CodeConfig, fmt.Sprintf("Cannot find the gRPC address of %s: %v", c.Server, err), errs.ExitError)
		}
		c.GRPC = e.GRPC
	}
	t, err := config.ParseGRPC(c.GRPC, c.Plaintext)
	if err != nil {
		return config.Target{}, errs.New(errs.CodeConfig, err.Error(), errs.ExitError)
	}
	return t, nil
}

func (s *State) Dial(ctx context.Context) (*client.Client, config.Context, error) {
	c, err := s.CurrentContext()
	if err != nil {
		return nil, config.Context{}, err
	}
	if key := s.Env.Getenv("TELESCOPE_TOKEN"); key != "" {
		t, err := s.target(ctx, c)
		if err != nil {
			return nil, c, err
		}
		cl, err := s.connect(t, client.WithToken(key))
		return cl, c, err
	}
	sess, _, err := s.BoundSession(c)
	if err != nil {
		return nil, c, err
	}
	if _, err := sess.Token(ctx); err != nil {
		return nil, c, s.credentialError(c, err)
	}
	t, err := s.target(ctx, c)
	if err != nil {
		return nil, c, err
	}
	renew := renewal{sess: sess}
	cl, err := s.connect(t,
		client.WithTokenSource(sess.Token),
		client.WithInterceptor(renew.unary),
		client.WithStreamInterceptor(renew.stream),
	)
	return cl, c, err
}

func (s *State) connect(t config.Target, opts ...client.Option) (*client.Client, error) {
	opts = append(opts,
		client.WithUserAgent(s.userAgent()),
		client.WithRetryPolicy(),
		client.WithKeepalive(),
	)
	if t.Insecure {
		opts = append(opts, client.WithInsecure())
	}
	cl, err := client.New(t.Addr, opts...)
	if err != nil {
		return nil, errs.New(errs.CodeConfig, err.Error(), errs.ExitError)
	}
	return cl, nil
}

type renewal struct {
	sess *session.Session
}

func (r renewal) again(ctx context.Context, err error) bool {
	if status.Code(err) != codes.Unauthenticated {
		return false
	}
	used := r.sess.Last()
	fresh, rerr := r.sess.Renew(ctx, used)
	return rerr == nil && fresh != used
}

func (r renewal) unary(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
	err := invoker(ctx, method, req, reply, cc, opts...)
	if r.again(ctx, err) {
		return invoker(ctx, method, req, reply, cc, opts...)
	}
	return err
}

func (r renewal) stream(ctx context.Context, desc *grpc.StreamDesc, cc *grpc.ClientConn, method string, streamer grpc.Streamer, opts ...grpc.CallOption) (grpc.ClientStream, error) {
	st, err := streamer(ctx, desc, cc, method, opts...)
	if r.again(ctx, err) {
		return streamer(ctx, desc, cc, method, opts...)
	}
	return st, err
}

func grpcAddrURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("--grpc-addr %q is not host:port or a URL", raw)
	}
	return strings.TrimRight(raw, "/"), nil
}
