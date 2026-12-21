package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamtelescope/telescope/api/client"
	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"

	"github.com/iamtelescope/telescope/cli/internal/config"
	"github.com/iamtelescope/telescope/cli/internal/creds"
	"github.com/iamtelescope/telescope/cli/internal/errs"
	"github.com/iamtelescope/telescope/cli/internal/lock"
	"github.com/iamtelescope/telescope/cli/internal/oauth"
	"github.com/iamtelescope/telescope/cli/internal/output"
	"github.com/iamtelescope/telescope/cli/internal/session"
)

const (
	keyPrefix   = "tlsc_"
	maxKeyBytes = 4096
	callTimeout = 30 * time.Second
)

type signIn struct {
	Context string `json:"context"`
	Server  string `json:"server,omitempty"`
	GRPC    string `json:"grpc"`
	User    string `json:"user"`
	Kind    string `json:"kind"`
	Grant   string `json:"grant,omitempty"`
	Set     string `json:"set,omitempty"`
	Storage string `json:"storage"`
	Current bool   `json:"current"`
}

var signInView = &output.View{
	Columns: []output.Column{
		{Header: "Context", Path: "context"},
		{Header: "User", Path: "user"},
		{Header: "Server", Path: "server"},
		{Header: "gRPC", Path: "grpc"},
		{Header: "Kind", Path: "kind"},
		{Header: "Permissions", Path: "set"},
		{Header: "Storage", Path: "storage"},
		{Header: "Current", Path: "current"},
	},
	Name: "context",
}

type loginFlags struct {
	device          bool
	withToken       bool
	readOnly        bool
	grpcAddr        string
	plaintext       bool
	name            string
	insecureStorage bool
}

func newLogin(s *State) *cobra.Command {
	var f loginFlags
	c := &cobra.Command{
		Use:   "login",
		Short: "Sign in to a Telescope server",
		Long: "Sign in through the browser on this machine (OAuth with PKCE, the answer comes to 127.0.0.1). " +
			"With --device, sign in with a code typed on any device, when the server allows it. " +
			"With --with-token, store an API key read from stdin, for CI and scripts.\n\n" +
			"The sign-in is kept in the system keychain, one entry per context, and is sent only to the address it was made for. " +
			"--read-only asks for read-only access, and the server gives no more.",
		Example: "  telescopectl login --server https://telescope.example.com\n" +
			"  telescopectl login --server https://telescope.example.com --device --read-only\n" +
			"  echo \"$KEY\" | telescopectl login --server https://telescope.example.com --with-token --context ci",
		Args: cobra.NoArgs,
	}
	fl := c.Flags()
	fl.BoolVar(&f.device, "device", false, "Sign in with a code typed on another device (the server must allow it)")
	fl.BoolVar(&f.withToken, "with-token", false, "Read an API key (tlsc_...) from stdin and store it")
	fl.BoolVar(&f.readOnly, "read-only", false, "Ask for read-only access: read sources and search logs, nothing else")
	fl.StringVar(&f.grpcAddr, "grpc-addr", "", "The gRPC address, host:port (TLS) or a URL, instead of the one the server names")
	fl.BoolVar(&f.plaintext, "plaintext", false, "Allow gRPC without TLS on an address that is not loopback; the token goes in clear text")
	fl.StringVar(&f.name, "name", "", "The name of this sign-in on the server (default: telescopectl @ <host name>)")
	fl.BoolVar(&f.insecureStorage, "insecure-storage", false, "Keep the sign-in in a file only you can read, not in the system keychain")
	c.RunE = s.Run(func(cmd *cobra.Command, _ []string) (output.Result, error) {
		return s.login(cmd.Context(), f)
	})
	return RPC(Output(c, signIn{}), "telescope.v1.IdentityService/WhoAmi")
}

func contextNameFor(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "telescope"
	}
	name := u.Hostname()
	if p := u.Port(); p != "" {
		name += "-" + p
	}
	var b strings.Builder
	for _, r := range name {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-_.")
	if config.ValidName(out) != nil {
		return "telescope"
	}
	return out
}

func (s *State) login(ctx context.Context, f loginFlags) (output.Result, error) {
	if f.withToken && (f.device || f.readOnly || f.name != "") {
		return output.Result{}, errs.Usage("--with-token stores an API key; --device, --read-only and --name are for a sign-in through the browser.")
	}
	file, path, err := s.LoadConfig()
	if err != nil {
		return output.Result{}, err
	}
	dir, err := s.ConfigDir()
	if err != nil {
		return output.Result{}, err
	}
	server := ""
	if raw := s.serverName(); raw != "" {
		if server, err = oauth.NormalizeServer(raw); err != nil {
			return output.Result{}, errs.Usage(err.Error())
		}
	}
	grpcURL := ""
	if f.grpcAddr != "" {
		if grpcURL, err = grpcAddrURL(f.grpcAddr); err != nil {
			return output.Result{}, errs.Usage(err.Error())
		}
	}

	name := s.contextName()
	if name == "" && server != "" {
		for _, c := range file.Contexts {
			if c.Server == server {
				name = c.Name
				break
			}
		}
	}
	var existing *config.Context
	if name != "" {
		if err := config.ValidName(name); err != nil {
			return output.Result{}, errs.Usage("--context: " + err.Error())
		}
		if i := file.Find(name); i >= 0 {
			existing = &file.Contexts[i]
		}
	}
	if existing != nil {
		switch {
		case server == "":
			server = existing.Server
		case server != existing.Server:
			return output.Result{}, errs.Usage(fmt.Sprintf("Context %q is for %s; a context never changes its server. Choose another --context.", name, existing.Server))
		}
		if grpcURL == "" && f.withToken && existing.Server == "" {
			grpcURL = existing.GRPC
		}
	}
	if server == "" && !(f.withToken && grpcURL != "") {
		return output.Result{}, errs.Usage("Name the server: telescopectl login --server https://telescope.example.com (or --grpc-addr with --with-token).")
	}
	if name == "" {
		if server != "" {
			name = contextNameFor(server)
		} else {
			name = contextNameFor(grpcURL)
		}
		if i := file.Find(name); i >= 0 && file.Contexts[i].Server != server {
			return output.Result{}, errs.Usage(fmt.Sprintf("Context %q already exists for another server; choose a name with --context.", name))
		}
		if i := file.Find(name); i >= 0 {
			existing = &file.Contexts[i]
		}
	}

	next := config.Context{Name: name, Server: server, Plaintext: f.plaintext}
	if f.insecureStorage {
		next.Storage = config.StorageFile
	}
	store := creds.Open(dir, next)
	if _, err := store.Get(name); err != nil && !errors.Is(err, creds.ErrNotFound) {
		var unavailable *creds.UnavailableError
		if errors.As(err, &unavailable) {
			return output.Result{}, errs.New(errs.CodeKeychain, unavailable.Error(), errs.ExitError).
				WithNext(s.Command("--insecure-storage"))
		}
	}

	var cred creds.Credential
	if f.withToken {
		cred, err = s.loginWithKey(ctx, server, grpcURL, f)
	} else {
		cred, err = s.loginWithBrowser(ctx, server, grpcURL, f)
	}
	if err != nil {
		return output.Result{}, err
	}
	next.GRPC, next.User = cred.GRPC, cred.Account

	var old *creds.Credential
	var before config.Context
	if existing != nil {
		before = *existing
		if prev, err := creds.Open(dir, before).Get(name); err == nil {
			old = &prev
		}
	}
	held, err := lock.Acquire(ctx, session.LockPath(dir, name), 30*time.Second)
	if err != nil {
		s.revoke(ctx, cred)
		return output.Result{}, errs.New(errs.CodeConfig, fmt.Sprintf("Cannot lock the sign-in of %q: %v; the new sign-in was revoked.", name, err), errs.ExitError)
	}
	defer held.Release()
	if err := store.Set(name, cred); err != nil {
		s.revoke(ctx, cred)
		var unavailable *creds.UnavailableError
		if errors.As(err, &unavailable) {
			return output.Result{}, errs.New(errs.CodeKeychain, unavailable.Error()+"; the new sign-in was revoked.", errs.ExitError).
				WithNext(s.Command("--insecure-storage"))
		}
		return output.Result{}, errs.New(errs.CodeConfig, "Cannot store the sign-in: "+err.Error()+"; it was revoked.", errs.ExitError)
	}
	if existing != nil {
		*existing = next
	} else {
		file.Contexts = append(file.Contexts, next)
	}
	current := file.CurrentContext == "" || s.contextName() == ""
	if current {
		file.CurrentContext = name
	}
	if err := s.SaveConfig(path, file); err != nil {
		s.revoke(ctx, cred)
		if old != nil && before.Storage == next.Storage {
			_ = store.Set(name, *old)
		} else {
			_ = store.Delete(name)
		}
		return output.Result{}, err
	}
	if old != nil {
		s.revoke(ctx, *old)
		if before.Storage != next.Storage {
			_ = creds.Open(dir, before).Delete(name)
		}
	}

	storage := "keychain"
	if next.Storage == config.StorageFile {
		storage = "file"
	}
	return output.Result{
		Data: signIn{
			Context: name, Server: server, GRPC: cred.GRPC, User: cred.Account, Kind: cred.Kind,
			Grant: cred.Grant, Set: cred.GrantSet, Storage: storage, Current: file.CurrentContext == name,
		},
		View: signInView,
		Next: [][]string{{"telescopectl", "whoami", "--context", name}},
	}, nil
}

func (s *State) revoke(ctx context.Context, c creds.Credential) {
	if c.Kind != creds.KindOAuth || c.Refresh == "" || c.RevokeURL == "" {
		return
	}
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	_ = s.OAuthClient().Revoke(rctx, c.RevokeURL, c.Refresh)
}

func (s *State) whoAmI(ctx context.Context, grpcURL string, plaintext bool, token string) (*telescopev1.WhoAmiResponse, error) {
	t, err := config.ParseGRPC(grpcURL, plaintext)
	if err != nil {
		return nil, errs.Usage(err.Error())
	}
	cl, err := s.connect(t, client.WithToken(token))
	if err != nil {
		return nil, err
	}
	defer cl.Close()
	cctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	return cl.Identity.WhoAmI(cctx, &telescopev1.WhoAmiRequest{})
}

func (s *State) grpcOf(ctx context.Context, server, grpcURL string, plaintext, needEndpoints bool) (string, oauth.Endpoints, error) {
	var e oauth.Endpoints
	if server != "" && (needEndpoints || grpcURL == "") {
		var err error
		e, err = s.OAuthClient().Discover(ctx, server)
		if err != nil {
			return "", e, signInFailed(err)
		}
	}
	if grpcURL == "" {
		grpcURL = e.GRPC
	}
	if _, err := config.ParseGRPC(grpcURL, plaintext); err != nil {
		return "", e, errs.Usage(err.Error())
	}
	return grpcURL, e, nil
}

func signInFailed(err error) error {
	var oe *oauth.Error
	var me *oauth.MetadataError
	switch {
	case errors.Is(err, context.Canceled):
		return err
	case oauth.IsCode(err, "access_denied"):
		return errs.New(errs.CodeSignInFailed, "The sign-in was refused.", errs.ExitLogin)
	case errors.As(err, &oe), errors.As(err, &me):
		return errs.New(errs.CodeSignInFailed, "Sign-in failed: "+err.Error(), errs.ExitLogin)
	}
	return errs.New(errs.CodeSignInFailed, "Sign-in failed: "+err.Error(), errs.ExitLogin).
		WithHint("Check that the server can be reached at the --server address.")
}

func (s *State) loginWithKey(ctx context.Context, server, grpcURL string, f loginFlags) (creds.Credential, error) {
	if s.Env.InTTY {
		return creds.Credential{}, errs.Usage("--with-token reads the key from stdin; pipe it in, for example: echo \"$KEY\" | telescopectl login --with-token ...")
	}
	raw, err := io.ReadAll(io.LimitReader(s.Env.In, maxKeyBytes+1))
	if err != nil {
		return creds.Credential{}, errs.New(errs.CodeInternal, "Cannot read stdin: "+err.Error(), errs.ExitError)
	}
	key := strings.TrimSpace(string(raw))
	if len(raw) > maxKeyBytes || !strings.HasPrefix(key, keyPrefix) || strings.ContainsAny(key, " \t\r\n") {
		return creds.Credential{}, errs.Usage("stdin does not hold an API key: a key starts with " + keyPrefix + " and is one line.")
	}
	grpcURL, _, err = s.grpcOf(ctx, server, grpcURL, f.plaintext, false)
	if err != nil {
		return creds.Credential{}, err
	}
	who, err := s.whoAmI(ctx, grpcURL, f.plaintext, key)
	if err != nil {
		return creds.Credential{}, err
	}
	return creds.Credential{Kind: creds.KindKey, Server: server, GRPC: grpcURL, Plaintext: f.plaintext, Account: who.GetName(), Access: key}, nil
}

func (s *State) hostname() string {
	h := ""
	if s.Env.Hostname != nil {
		h, _ = s.Env.Hostname()
	} else {
		h, _ = os.Hostname()
	}
	if h == "" {
		h = "this machine"
	}
	return h
}

func (s *State) loginWithBrowser(ctx context.Context, server, grpcURL string, f loginFlags) (creds.Credential, error) {
	grpcURL, e, err := s.grpcOf(ctx, server, grpcURL, f.plaintext, true)
	if err != nil {
		return creds.Credential{}, err
	}
	e.GRPC = grpcURL
	if su, gu := hostOf(server), hostOf(grpcURL); su != gu {
		fmt.Fprintf(s.Env.Err, "The gRPC API of %s is at %s; this sign-in is pinned to that address.\n", output.Sanitize(server, false), output.Sanitize(grpcURL, false))
	}
	req := oauth.Request{Name: f.name, ReadOnly: f.readOnly}
	if req.Name == "" {
		req.Name = "telescopectl @ " + s.hostname()
	}
	oc := s.OAuthClient()
	var tokens oauth.Tokens
	if f.device {
		start, err := oc.StartDevice(ctx, e, req)
		if errors.Is(err, oauth.ErrNoDeviceFlow) {
			return creds.Credential{}, errs.New(errs.CodeSignInFailed, "Sign-in with a code is off on this server.", errs.ExitLogin).
				WithHint("Sign in through a browser on this machine, forward a port for the answer, or use an API key with --with-token.")
		}
		if err != nil {
			return creds.Credential{}, signInFailed(err)
		}
		fmt.Fprintf(s.Env.Err, "Open %s on any device, sign in, and type the code %s\nConfirm only a sign-in you started yourself. Waiting for the answer...\n",
			output.Sanitize(start.VerificationURI, false), output.Sanitize(start.UserCode, false))
		tokens, err = oc.PollDevice(ctx, e, start)
		if err != nil {
			return creds.Credential{}, signInFailed(err)
		}
	} else {
		tokens, err = oc.Authorize(ctx, e, req, oauth.Browser{
			Open: func(addr string) error {
				if s.Env.OpenURL == nil {
					return errors.New("no browser")
				}
				return s.Env.OpenURL(addr)
			},
			Show: func(addr string, openErr error) {
				if openErr == nil {
					fmt.Fprintf(s.Env.Err, "The browser is open to sign in. If it is not, open this address on this machine:\n%s\n", addr)
					return
				}
				fmt.Fprintf(s.Env.Err, "Cannot open a browser (%v). Open this address on this machine:\n%s\n"+
					"Without a browser here, use --device, forward the port of the answer, or sign in with an API key (--with-token).\n",
					output.Sanitize(openErr.Error(), false), addr)
			},
		})
		if err != nil {
			return creds.Credential{}, signInFailed(err)
		}
	}
	cred := creds.Credential{
		Kind: creds.KindOAuth, Server: server, Issuer: e.Issuer, Resource: e.Resource, GRPC: grpcURL, Plaintext: f.plaintext,
		ClientID: oauth.ClientID, TokenURL: e.TokenURL, RevokeURL: e.RevokeURL, Grant: tokens.Grant, GrantSet: tokens.GrantSet,
		Access: tokens.AccessToken, Refresh: tokens.RefreshToken,
		AccessExpires: time.Now().Add(time.Duration(tokens.ExpiresIn) * time.Second),
	}
	if f.readOnly && tokens.GrantSet != oauth.SetExplore {
		s.revoke(ctx, cred)
		return creds.Credential{}, errs.New(errs.CodeSignInFailed,
			"The server gave more than read-only access, so the sign-in was revoked.", errs.ExitLogin).
			WithHint("The server may be too old for --read-only. Update it, or use an API key with read-only roles (--with-token).")
	}
	who, err := s.whoAmI(ctx, grpcURL, f.plaintext, tokens.AccessToken)
	if err != nil {
		s.revoke(ctx, cred)
		return creds.Credential{}, err
	}
	cred.Account = who.GetName()
	return cred, nil
}

func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	return strings.ToLower(u.Hostname())
}
