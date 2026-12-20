package oauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/iamtelescope/telescope/cli/internal/config"
)

const (
	ClientID   = "telescopectl"
	Scope      = "mcp"
	SetExplore = "explore"
	SetFull    = "full"

	GrantNameParam = "telescope_grant_name"
	GrantSetParam  = "telescope_grant_set"

	resourcePath    = "/grpc"
	resourceWellKey = "/.well-known/oauth-protected-resource"
	serverWellKey   = "/.well-known/oauth-authorization-server"
	deviceGrant     = "urn:ietf:params:oauth:grant-type:device_code"
	maxBody         = 1 << 20
)

type Endpoints struct {
	Server       string
	Issuer       string
	Resource     string
	GRPC         string
	AuthorizeURL string
	TokenURL     string
	RevokeURL    string
	DeviceURL    string
	IssInAnswer  bool
}

type Tokens struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
	Grant        string `json:"telescope_grant"`
	GrantSet     string `json:"telescope_grant_set"`
}

type Error struct {
	Status      int
	Code        string
	Description string
}

func (e *Error) Error() string {
	if e.Description != "" {
		return e.Code + ": " + e.Description
	}
	return e.Code
}

func IsCode(err error, code string) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == code
}

type MetadataError struct {
	What string
}

func (e *MetadataError) Error() string { return e.What }

type Client struct {
	HTTP      *http.Client
	UserAgent string
	Now       func() time.Time
}

func New(userAgent string) *Client {
	return &Client{
		HTTP: &http.Client{
			Timeout: 30 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		UserAgent: userAgent,
		Now:       time.Now,
	}
}

func NormalizeServer(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("--server %q is not a URL like https://telescope.example.com", raw)
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("--server %q must be scheme://host[:port][/path] and nothing more", raw)
	}
	if err := secureURL(u); err != nil {
		return "", fmt.Errorf("--server %q: %w", raw, err)
	}
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawPath = ""
	return u.String(), nil
}

func secureURL(u *url.URL) error {
	switch {
	case u.Scheme == "https":
		return nil
	case u.Scheme == "http" && config.Loopback(u.Hostname()):
		return nil
	}
	return errors.New("the address must be https, or http on a loopback address")
}

func origin(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("%q is not a URL", raw)
	}
	return strings.ToLower(u.Scheme + "://" + u.Host), nil
}

func sameOrigin(a, b string) bool {
	oa, errA := origin(a)
	ob, errB := origin(b)
	return errA == nil && errB == nil && oa == ob
}

func wellKnown(prefix, id string) (string, error) {
	u, err := url.Parse(id)
	if err != nil {
		return "", err
	}
	path := strings.TrimRight(u.Path, "/")
	return u.Scheme + "://" + u.Host + prefix + path, nil
}

func (c *Client) Discover(ctx context.Context, server string) (Endpoints, error) {
	resource := server + resourcePath
	var meta struct {
		Resource             string   `json:"resource"`
		AuthorizationServers []string `json:"authorization_servers"`
		GRPCURL              string   `json:"telescope_grpc_url"`
	}
	if err := c.metadata(ctx, resourceWellKey, server, resource, &meta); err != nil {
		return Endpoints{}, err
	}
	if meta.Resource != resource {
		return Endpoints{}, &MetadataError{What: fmt.Sprintf("the server names its gRPC API %q, not %q", meta.Resource, resource)}
	}
	if len(meta.AuthorizationServers) != 1 {
		return Endpoints{}, &MetadataError{What: "the server must name exactly one authorization server"}
	}
	issuer := meta.AuthorizationServers[0]
	if !sameOrigin(issuer, server) {
		return Endpoints{}, &MetadataError{What: fmt.Sprintf("the authorization server %q is not on %s", issuer, server)}
	}
	if meta.GRPCURL == "" {
		return Endpoints{}, &MetadataError{What: "the server does not name its gRPC address: grpc.public_url is not set there"}
	}
	var as struct {
		Issuer       string `json:"issuer"`
		Authorize    string `json:"authorization_endpoint"`
		Token        string `json:"token_endpoint"`
		Revoke       string `json:"revocation_endpoint"`
		Device       string `json:"device_authorization_endpoint"`
		IssParameter bool   `json:"authorization_response_iss_parameter_supported"`
	}
	if err := c.metadata(ctx, serverWellKey, issuer, issuer, &as); err != nil {
		return Endpoints{}, err
	}
	if as.Issuer != issuer {
		return Endpoints{}, &MetadataError{What: fmt.Sprintf("the authorization server calls itself %q, not %q", as.Issuer, issuer)}
	}
	for name, endpoint := range map[string]string{"authorization": as.Authorize, "token": as.Token, "revocation": as.Revoke} {
		if endpoint == "" {
			return Endpoints{}, &MetadataError{What: "the authorization server has no " + name + " endpoint"}
		}
	}
	for _, endpoint := range []string{as.Authorize, as.Token, as.Revoke, as.Device} {
		if endpoint != "" && !sameOrigin(endpoint, issuer) {
			return Endpoints{}, &MetadataError{What: fmt.Sprintf("the endpoint %q is not on %s", endpoint, issuer)}
		}
	}
	return Endpoints{
		Server:       server,
		Issuer:       issuer,
		Resource:     resource,
		GRPC:         strings.TrimRight(meta.GRPCURL, "/"),
		AuthorizeURL: as.Authorize,
		TokenURL:     as.Token,
		RevokeURL:    as.Revoke,
		DeviceURL:    as.Device,
		IssInAnswer:  as.IssParameter,
	}, nil
}

func (c *Client) metadata(ctx context.Context, prefix, base, id string, out any) error {
	primary, err := wellKnown(prefix, id)
	if err != nil {
		return err
	}
	tries := []string{primary}
	if u, err := url.Parse(base); err == nil && strings.Trim(u.Path, "/") != "" {
		rel := strings.TrimPrefix(id, base)
		tries = append(tries, base+prefix+rel)
	}
	var last error
	for _, addr := range tries {
		status, body, err := c.get(ctx, addr)
		if err != nil {
			return err
		}
		if status == http.StatusNotFound {
			last = &MetadataError{What: fmt.Sprintf("%s answers 404: is it a Telescope server with sign-in for telescopectl?", addr)}
			continue
		}
		if status != http.StatusOK {
			return &MetadataError{What: fmt.Sprintf("%s answers HTTP %d", addr, status)}
		}
		if err := json.Unmarshal(body, out); err != nil {
			return &MetadataError{What: fmt.Sprintf("%s does not answer with JSON metadata", addr)}
		}
		return nil
	}
	return last
}

func (c *Client) get(ctx context.Context, addr string) (int, []byte, error) {
	u, err := url.Parse(addr)
	if err != nil {
		return 0, nil, err
	}
	if err := secureURL(u); err != nil {
		return 0, nil, &MetadataError{What: addr + ": " + err.Error()}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, addr, nil)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Accept", "application/json")
	return c.do(req)
}

func (c *Client) do(req *http.Request) (int, []byte, error) {
	if c.UserAgent != "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return 0, nil, err
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return 0, nil, &MetadataError{What: fmt.Sprintf("%s redirects to %q; telescopectl does not follow redirects", req.URL, resp.Header.Get("Location"))}
	}
	return resp.StatusCode, body, nil
}

func (c *Client) post(ctx context.Context, addr string, form url.Values, out any) error {
	u, err := url.Parse(addr)
	if err != nil {
		return err
	}
	if err := secureURL(u); err != nil {
		return &MetadataError{What: addr + ": " + err.Error()}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, addr, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	status, body, err := c.do(req)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		e := &Error{Status: status}
		var answer struct {
			Error       string `json:"error"`
			Description string `json:"error_description"`
		}
		if json.Unmarshal(body, &answer) == nil && answer.Error != "" {
			e.Code, e.Description = answer.Error, answer.Description
		} else {
			e.Code = fmt.Sprintf("http_%d", status)
		}
		return e
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("%s: the answer is not JSON", addr)
	}
	return nil
}

func (c *Client) token(ctx context.Context, tokenURL string, form url.Values) (Tokens, error) {
	var t Tokens
	if err := c.post(ctx, tokenURL, form, &t); err != nil {
		return Tokens{}, err
	}
	if t.AccessToken == "" || t.RefreshToken == "" {
		return Tokens{}, errors.New("the token endpoint gave no pair of tokens")
	}
	return t, nil
}

func (c *Client) Exchange(ctx context.Context, e Endpoints, code, verifier, redirect string) (Tokens, error) {
	return c.token(ctx, e.TokenURL, url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"code_verifier": {verifier},
		"client_id":     {ClientID},
		"redirect_uri":  {redirect},
		"resource":      {e.Resource},
	})
}

func (c *Client) Refresh(ctx context.Context, tokenURL, resource, refresh string) (Tokens, error) {
	return c.token(ctx, tokenURL, url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {refresh},
		"client_id":     {ClientID},
		"resource":      {resource},
	})
}

func (c *Client) Revoke(ctx context.Context, revokeURL, token string) error {
	return c.post(ctx, revokeURL, url.Values{"token": {token}, "client_id": {ClientID}}, nil)
}

func loopbackListener() (net.Listener, error) {
	return net.Listen("tcp", "127.0.0.1:0")
}
