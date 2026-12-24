package fakeserver

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
)

const (
	Token    = "tlsc_fake_token"
	Version  = "9.9.9-fake"
	User     = "fake-user"
	UserCode = "BCDF-GHJK"
)

type Options struct {
	FirstExpiresIn int
	NoDeviceFlow   bool
	IgnoreReadOnly bool
}

type Server struct {
	Addr   string
	Issuer string
	grpc   *grpc.Server
	http   *http.Server
	log    string
	opts   Options

	mu       sync.Mutex
	codes    map[string]pending
	devices  map[string]*device
	grants   map[string]*grant
	access   map[string]*grant
	refresh  map[string]*grant
	sequence int
}

type pending struct {
	challenge string
	redirect  string
	set       string
	name      string
}

type device struct {
	polls int
	set   string
	name  string
	used  bool
}

type grant struct {
	slug    string
	name    string
	set     string
	access  string
	refresh string
	revoked bool
}

func Start(callLog string, opts Options) (*Server, error) {
	glis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	hlis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		glis.Close()
		return nil, err
	}
	s := &Server{
		Addr:    glis.Addr().String(),
		Issuer:  "http://" + hlis.Addr().String(),
		log:     callLog,
		opts:    opts,
		codes:   map[string]pending{},
		devices: map[string]*device{},
		grants:  map[string]*grant{},
		access:  map[string]*grant{},
		refresh: map[string]*grant{},
	}
	s.grpc = grpc.NewServer(grpc.ChainUnaryInterceptor(s.authorize), grpc.ChainStreamInterceptor(s.authorizeStream))
	telescopev1.RegisterIdentityServiceServer(s.grpc, &identity{s: s})
	telescopev1.RegisterOAuthGrantServiceServer(s.grpc, &grants{s: s})
	telescopev1.RegisterConnectionServiceServer(s.grpc, &connections{items: map[string]*telescopev1.Connection{}})
	telescopev1.RegisterTokenServiceServer(s.grpc, tokens{})
	telescopev1.RegisterServiceAccountServiceServer(s.grpc, serviceAccounts{})
	telescopev1.RegisterUserServiceServer(s.grpc, users{})
	telescopev1.RegisterGuardrailServiceServer(s.grpc, guardrails{})
	telescopev1.RegisterQueryServiceServer(s.grpc, queries{s: s})
	go func() { _ = s.grpc.Serve(glis) }()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/oauth-protected-resource/grpc", s.resourceMetadata)
	mux.HandleFunc("GET /.well-known/oauth-authorization-server", s.serverMetadata)
	mux.HandleFunc("GET /oauth/authorize", s.authorizeHTTP)
	mux.HandleFunc("POST /oauth/token", s.token)
	mux.HandleFunc("POST /oauth/revoke", s.revoke)
	mux.HandleFunc("POST /oauth/device_authorization", s.deviceAuthorization)
	s.http = &http.Server{Handler: mux}
	go func() { _ = s.http.Serve(hlis) }()
	return s, nil
}

func (s *Server) Stop() {
	s.grpc.Stop()
	_ = s.http.Close()
}

func (s *Server) record(format string, args ...any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.recordLocked(format, args...)
}

func (s *Server) recordLocked(format string, args ...any) {
	if f, err := os.OpenFile(s.log, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
		_, _ = fmt.Fprintf(f, format+"\n", args...)
		_ = f.Close()
	}
}

func secret(prefix string) string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

type principal struct{}

func (s *Server) authorize(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
	md, _ := metadata.FromIncomingContext(ctx)
	ua := strings.Join(md.Get("user-agent"), ",")
	got := md.Get("authorization")
	kind := "none"
	var g *grant
	if len(got) == 1 {
		token := strings.TrimPrefix(got[0], "Bearer ")
		s.mu.Lock()
		switch {
		case token == Token:
			kind = "key"
		case s.access[token] != nil && !s.access[token].revoked:
			kind, g = "oauth", s.access[token]
		default:
			kind = "bad"
		}
		s.mu.Unlock()
	}
	s.record("%s auth=%s ua=%s", info.FullMethod, kind, ua)
	if body := requestLog(req); body != "" && body != "{}" {
		s.record("%s req=%s", info.FullMethod, body)
	}
	if kind != "key" && kind != "oauth" {
		return nil, status.Error(codes.Unauthenticated, "authentication required")
	}
	return handler(context.WithValue(ctx, principal{}, g), req)
}

func grantOf(ctx context.Context) *grant {
	g, _ := ctx.Value(principal{}).(*grant)
	return g
}

type identity struct {
	telescopev1.UnimplementedIdentityServiceServer
	s *Server
}

func (identity) GetVersion(context.Context, *telescopev1.GetVersionRequest) (*telescopev1.GetVersionResponse, error) {
	return &telescopev1.GetVersionResponse{Version: Version, Commit: "fake\x1b[31mcommit"}, nil
}

func (identity) WhoAmi(ctx context.Context, _ *telescopev1.WhoAmiRequest) (*telescopev1.WhoAmiResponse, error) {
	out := &telescopev1.WhoAmiResponse{Kind: telescopev1.SubjectKind_SUBJECT_KIND_USER, Name: User, Permissions: []string{"manage_own_tokens", "source_read"}}
	if g := grantOf(ctx); g != nil {
		out.OauthGrant = g.slug
		out.OauthGrantSet = telescopev1.OAuthGrantSet_OAUTH_GRANT_SET_FULL
		if g.set == "explore" {
			out.Permissions = nil
			out.OauthGrantSet = telescopev1.OAuthGrantSet_OAUTH_GRANT_SET_EXPLORE
		}
	}
	return out, nil
}

type grants struct {
	telescopev1.UnimplementedOAuthGrantServiceServer
	s *Server
}

func (g grants) DeleteOAuthGrant(_ context.Context, req *telescopev1.DeleteOAuthGrantRequest) (*emptypb.Empty, error) {
	g.s.mu.Lock()
	defer g.s.mu.Unlock()
	found := g.s.grants[req.GetSlug()]
	if found == nil || found.revoked {
		return nil, status.Error(codes.NotFound, "no such grant")
	}
	found.revoked = true
	return &emptypb.Empty{}, nil
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func oauthError(w http.ResponseWriter, code, description string) {
	writeJSON(w, http.StatusBadRequest, map[string]string{"error": code, "error_description": description})
}

func (s *Server) resourceMetadata(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"resource":              s.Issuer + "/grpc",
		"authorization_servers": []string{s.Issuer},
		"telescope_grpc_url":    "http://" + s.Addr,
	})
}

func (s *Server) serverMetadata(w http.ResponseWriter, _ *http.Request) {
	meta := map[string]any{
		"issuer":                 s.Issuer,
		"authorization_endpoint": s.Issuer + "/oauth/authorize",
		"token_endpoint":         s.Issuer + "/oauth/token",
		"revocation_endpoint":    s.Issuer + "/oauth/revoke",
		"authorization_response_iss_parameter_supported": true,
	}
	if !s.opts.NoDeviceFlow {
		meta["device_authorization_endpoint"] = s.Issuer + "/oauth/device_authorization"
	}
	writeJSON(w, http.StatusOK, meta)
}

func (s *Server) authorizeHTTP(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	redirect, err := url.Parse(q.Get("redirect_uri"))
	if err != nil || redirect.Hostname() != "127.0.0.1" || q.Get("client_id") != "telescopectl" || q.Get("resource") != s.Issuer+"/grpc" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	set := "full"
	if q.Get("telescope_grant_set") == "explore" && !s.opts.IgnoreReadOnly {
		set = "explore"
	}
	code := secret("code_")
	s.mu.Lock()
	s.codes[code] = pending{challenge: q.Get("code_challenge"), redirect: q.Get("redirect_uri"), set: set, name: q.Get("telescope_grant_name")}
	s.recordLocked("oauth authorize set=%s name=%s", set, q.Get("telescope_grant_name"))
	s.mu.Unlock()
	back := redirect.Query()
	back.Set("code", code)
	back.Set("state", q.Get("state"))
	back.Set("iss", s.Issuer)
	redirect.RawQuery = back.Encode()
	http.Redirect(w, r, redirect.String(), http.StatusFound)
}

func (s *Server) issueLocked(name, set string) map[string]any {
	s.sequence++
	g := &grant{slug: fmt.Sprintf("cli-%d", s.sequence), name: name, set: set, access: secret("tlsc_oa_"), refresh: secret("tlsr_")}
	s.grants[g.slug] = g
	s.access[g.access] = g
	s.refresh[g.refresh] = g
	expires := 3600
	if s.opts.FirstExpiresIn > 0 {
		expires = s.opts.FirstExpiresIn
	}
	return map[string]any{
		"access_token": g.access, "refresh_token": g.refresh, "token_type": "Bearer", "expires_in": expires,
		"telescope_grant": g.slug, "telescope_grant_set": g.set,
	}
}

func (s *Server) token(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		oauthError(w, "invalid_request", "bad form")
		return
	}
	f := r.PostForm
	s.mu.Lock()
	defer s.mu.Unlock()
	s.recordLocked("oauth token grant_type=%s", f.Get("grant_type"))
	switch f.Get("grant_type") {
	case "authorization_code":
		p, ok := s.codes[f.Get("code")]
		delete(s.codes, f.Get("code"))
		sum := sha256.Sum256([]byte(f.Get("code_verifier")))
		if !ok || base64.RawURLEncoding.EncodeToString(sum[:]) != p.challenge || f.Get("redirect_uri") != p.redirect {
			oauthError(w, "invalid_grant", "bad code")
			return
		}
		writeJSON(w, http.StatusOK, s.issueLocked(p.name, p.set))
	case "refresh_token":
		g := s.refresh[f.Get("refresh_token")]
		if g == nil || g.revoked {
			oauthError(w, "invalid_grant", "the refresh token is unknown or already used")
			return
		}
		delete(s.refresh, g.refresh)
		delete(s.access, g.access)
		g.access, g.refresh = secret("tlsc_oa_"), secret("tlsr_")
		s.access[g.access] = g
		s.refresh[g.refresh] = g
		writeJSON(w, http.StatusOK, map[string]any{
			"access_token": g.access, "refresh_token": g.refresh, "token_type": "Bearer", "expires_in": 3600,
		})
	case "urn:ietf:params:oauth:grant-type:device_code":
		d := s.devices[f.Get("device_code")]
		switch {
		case d == nil || d.used:
			oauthError(w, "invalid_grant", "unknown device code")
		case d.polls == 0:
			d.polls++
			oauthError(w, "authorization_pending", "waiting")
		default:
			d.used = true
			writeJSON(w, http.StatusOK, s.issueLocked(d.name, d.set))
		}
	default:
		oauthError(w, "unsupported_grant_type", "")
	}
}

func (s *Server) revoke(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	token := r.PostForm.Get("token")
	s.mu.Lock()
	defer s.mu.Unlock()
	kind := "unknown"
	if g := s.refresh[token]; g != nil {
		g.revoked, kind = true, "refresh"
	} else if g := s.access[token]; g != nil {
		g.revoked, kind = true, "access"
	}
	s.recordLocked("oauth revoke %s", kind)
	w.WriteHeader(http.StatusOK)
}

func (s *Server) deviceAuthorization(w http.ResponseWriter, r *http.Request) {
	if s.opts.NoDeviceFlow {
		http.NotFound(w, r)
		return
	}
	_ = r.ParseForm()
	f := r.PostForm
	set := "full"
	if f.Get("telescope_grant_set") == "explore" && !s.opts.IgnoreReadOnly {
		set = "explore"
	}
	code := secret("dev_")
	s.mu.Lock()
	s.devices[code] = &device{set: set, name: f.Get("telescope_grant_name")}
	s.recordLocked("oauth device set=%s name=%s", set, f.Get("telescope_grant_name"))
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"device_code": code, "user_code": UserCode, "verification_uri": s.Issuer + "/oauth/device",
		"expires_in": 600, "interval": 1,
	})
}
