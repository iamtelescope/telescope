package oauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

const (
	loopbackWait = 10 * time.Minute
	slowDownStep = 5 * time.Second
)

type Request struct {
	Name     string
	ReadOnly bool
}

func (r Request) params(v url.Values) {
	if r.Name != "" {
		v.Set(GrantNameParam, r.Name)
	}
	if r.ReadOnly {
		v.Set(GrantSetParam, SetExplore)
	}
}

func random() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

type Browser struct {
	Open func(addr string) error
	Show func(addr string, openErr error)
}

const donePage = `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>telescopectl</title></head>
<body style="font-family:system-ui;max-width:30rem;margin:4rem auto;padding:0 1rem">
<h1>%s</h1><p>%s</p></body></html>`

type answer struct {
	code string
	err  error
}

func (c *Client) Authorize(ctx context.Context, e Endpoints, r Request, b Browser) (Tokens, error) {
	lis, err := loopbackListener()
	if err != nil {
		return Tokens{}, fmt.Errorf("cannot listen on 127.0.0.1 for the answer of the browser: %w", err)
	}
	redirect := "http://" + lis.Addr().String() + "/callback"
	state, err := random()
	if err != nil {
		lis.Close()
		return Tokens{}, err
	}
	verifier, err := random()
	if err != nil {
		lis.Close()
		return Tokens{}, err
	}
	sum := sha256.Sum256([]byte(verifier))
	q := url.Values{
		"response_type":         {"code"},
		"client_id":             {ClientID},
		"redirect_uri":          {redirect},
		"state":                 {state},
		"scope":                 {Scope},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(sum[:])},
		"code_challenge_method": {"S256"},
		"resource":              {e.Resource},
	}
	r.params(q)
	addr := e.AuthorizeURL + "?" + q.Encode()

	answers := make(chan answer, 1)
	srv := &http.Server{
		ReadHeaderTimeout: 10 * time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if req.URL.Path != "/callback" {
				http.NotFound(w, req)
				return
			}
			got := req.URL.Query()
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			if subtle.ConstantTimeCompare([]byte(got.Get("state")), []byte(state)) != 1 {
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprintf(w, donePage, "Unknown request", "This answer is not for the sign-in telescopectl is waiting for.")
				return
			}
			var a answer
			switch {
			case e.IssInAnswer && got.Get("iss") != e.Issuer:
				a.err = &MetadataError{What: fmt.Sprintf("the answer comes from %q, not from %q", got.Get("iss"), e.Issuer)}
			case got.Get("error") != "":
				a.err = &Error{Code: got.Get("error"), Description: got.Get("error_description")}
			case got.Get("code") == "":
				a.err = errors.New("the answer of the browser has no code")
			default:
				a.code = got.Get("code")
			}
			if a.err != nil {
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprintf(w, donePage, "Sign-in failed", "Go back to the terminal to see why.")
			} else {
				fmt.Fprintf(w, donePage, "Signed in", "You can close this tab and go back to the terminal.")
			}
			select {
			case answers <- a:
			default:
			}
		}),
	}
	go func() { _ = srv.Serve(lis) }()
	defer func() {
		shut, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = srv.Shutdown(shut)
	}()

	b.Show(addr, b.Open(addr))
	wait, cancel := context.WithTimeout(ctx, loopbackWait)
	defer cancel()
	var a answer
	select {
	case <-wait.Done():
		if ctx.Err() != nil {
			return Tokens{}, ctx.Err()
		}
		return Tokens{}, errors.New("no answer from the browser in 10 minutes")
	case a = <-answers:
	}
	if a.err != nil {
		return Tokens{}, a.err
	}
	return c.Exchange(ctx, e, a.code, verifier, redirect)
}

type DeviceStart struct {
	DeviceCode      string `json:"device_code"`
	UserCode        string `json:"user_code"`
	VerificationURI string `json:"verification_uri"`
	ExpiresIn       int    `json:"expires_in"`
	Interval        int    `json:"interval"`
}

var ErrNoDeviceFlow = errors.New("sign-in with a code is off on this server")

func (c *Client) StartDevice(ctx context.Context, e Endpoints, r Request) (DeviceStart, error) {
	if e.DeviceURL == "" {
		return DeviceStart{}, ErrNoDeviceFlow
	}
	form := url.Values{"client_id": {ClientID}, "scope": {Scope}, "resource": {e.Resource}}
	r.params(form)
	var s DeviceStart
	if err := c.post(ctx, e.DeviceURL, form, &s); err != nil {
		return DeviceStart{}, err
	}
	if s.DeviceCode == "" || s.UserCode == "" {
		return DeviceStart{}, errors.New("the server gave no device code")
	}
	if !sameOrigin(s.VerificationURI, e.Issuer) {
		return DeviceStart{}, &MetadataError{What: fmt.Sprintf("the page for the code %q is not on %s", s.VerificationURI, e.Issuer)}
	}
	if s.Interval <= 0 {
		s.Interval = 5
	}
	return s, nil
}

func (c *Client) PollDevice(ctx context.Context, e Endpoints, s DeviceStart) (Tokens, error) {
	interval := time.Duration(s.Interval) * time.Second
	form := url.Values{"grant_type": {deviceGrant}, "device_code": {s.DeviceCode}, "client_id": {ClientID}, "resource": {e.Resource}}
	for {
		select {
		case <-ctx.Done():
			return Tokens{}, ctx.Err()
		case <-time.After(interval):
		}
		t, err := c.token(ctx, e.TokenURL, form)
		switch {
		case err == nil:
			return t, nil
		case IsCode(err, "authorization_pending"):
		case IsCode(err, "slow_down"):
			interval += slowDownStep
		default:
			return Tokens{}, err
		}
	}
}
