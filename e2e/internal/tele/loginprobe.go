package tele

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"time"
)

// LoginProbe posts to /login and reports what came back instead of insisting
// on success, which is what Login does. Rate-limit checks need the rejections:
// a 401 and a 429 are both ordinary outcomes here.
//
// One CSRF pair is fetched up front and reused for every attempt. The pair is
// a double-submit token with no server-side binding, so it stays valid across
// requests, and re-fetching it per attempt would only add a GET that the
// limiter does not count anyway.
type LoginProbe struct {
	base   string
	client *http.Client
	csrf   string
}

type AttemptResult struct {
	Status     int
	RetryAfter string
	Body       string
}

func NewLoginProbe(ctx context.Context, base string) (*LoginProbe, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	p := &LoginProbe{
		base: strings.TrimRight(base, "/"),
		client: &http.Client{
			Jar:     jar,
			Timeout: 30 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.base+"/login", nil)
	if err != nil {
		return nil, err
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("login probe GET: %w", err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("login probe GET: expected 200, got %d", resp.StatusCode)
	}

	u, err := url.Parse(p.base)
	if err != nil {
		return nil, err
	}
	for _, ck := range jar.Cookies(u) {
		if ck.Name == csrfCookieName {
			p.csrf = ck.Value
		}
	}
	if p.csrf == "" {
		return nil, fmt.Errorf("login probe GET: no %s cookie issued", csrfCookieName)
	}
	return p, nil
}

func (p *LoginProbe) Attempt(ctx context.Context, username, password string) (AttemptResult, error) {
	form := url.Values{}
	form.Set("username", username)
	form.Set("password", password)
	form.Set("_csrf", p.csrf)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.base+"/login",
		strings.NewReader(form.Encode()))
	if err != nil {
		return AttemptResult{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Referer", p.base+"/login")

	resp, err := p.client.Do(req)
	if err != nil {
		return AttemptResult{}, fmt.Errorf("login probe POST: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)

	// A successful attempt would otherwise leave a sessionid in the jar, and
	// every later GET /login would redirect instead of rendering the form.
	p.clearSession()

	return AttemptResult{
		Status:     resp.StatusCode,
		RetryAfter: resp.Header.Get("Retry-After"),
		Body:       string(body),
	}, nil
}

func (p *LoginProbe) clearSession() {
	u, err := url.Parse(p.base)
	if err != nil {
		return
	}
	kept := []*http.Cookie{}
	for _, ck := range p.client.Jar.Cookies(u) {
		if ck.Name == "sessionid" {
			continue
		}
		kept = append(kept, ck)
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		return
	}
	jar.SetCookies(u, kept)
	p.client.Jar = jar
}
