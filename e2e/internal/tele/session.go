package tele

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"time"
)

const (
	csrfCookieName = "csrftoken"
	csrfHeaderName = "X-CSRFToken"
)

type Session struct {
	base   string
	client *http.Client
}

func Login(ctx context.Context, base, username, password string) (*Session, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	client := &http.Client{
		Jar:     jar,
		Timeout: 30 * time.Second,

		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	s := &Session{base: strings.TrimRight(base, "/"), client: client}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.base+"/login", nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("login GET: %w", err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("login GET: expected 200, got %d", resp.StatusCode)
	}
	csrf := s.csrf()
	if csrf == "" {
		return nil, fmt.Errorf("login GET: no %s cookie issued", csrfCookieName)
	}

	form := url.Values{}
	form.Set("username", username)
	form.Set("password", password)
	form.Set("_csrf", csrf)
	req, err = http.NewRequestWithContext(ctx, http.MethodPost, s.base+"/login",
		strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Referer", s.base+"/login")
	resp, err = client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("login POST: %w", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()

	if resp.StatusCode != http.StatusSeeOther {
		return nil, fmt.Errorf("login POST: expected 303, got %d: %.200s", resp.StatusCode, body)
	}
	if !s.hasCookie("sessionid") {
		return nil, fmt.Errorf("login POST: no sessionid cookie issued (bad credentials?)")
	}
	return s, nil
}

func (s *Session) GetJSON(ctx context.Context, path string) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.base+path, nil)
	if err != nil {
		return 0, nil, err
	}
	return s.do(req)
}

func (s *Session) PostJSON(ctx context.Context, path string, payload any) (int, []byte, error) {
	return s.SendJSON(ctx, http.MethodPost, path, payload)
}

// SendJSON is PostJSON for any state-changing method: PATCH, DELETE, POST.
func (s *Session) SendJSON(ctx context.Context, method, path string, payload any) (int, []byte, error) {
	return s.SendJSONWith(ctx, method, path, payload, nil)
}

// SendJSONWith is SendJSON with more headers, such as a confirmation.
func (s *Session) SendJSONWith(ctx context.Context, method, path string, payload any, headers map[string]string) (int, []byte, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return 0, nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, s.base+path, bytes.NewReader(raw))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(csrfHeaderName, s.csrf())
	req.Header.Set("Referer", s.base+path)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	return s.do(req)
}

// Location sends a GET with the session and returns the status and the
// Location header of the answer, without following it.
func (s *Session) Location(ctx context.Context, path string) (int, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.base+path, nil)
	if err != nil {
		return 0, "", err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode, resp.Header.Get("Location"), nil
}

func (s *Session) do(req *http.Request) (int, []byte, error) {
	resp, err := s.client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, body, nil
}

func (s *Session) csrf() string {
	u, err := url.Parse(s.base)
	if err != nil {
		return ""
	}
	for _, ck := range s.client.Jar.Cookies(u) {
		if ck.Name == csrfCookieName {
			return ck.Value
		}
	}
	return ""
}

func (s *Session) hasCookie(name string) bool {
	u, err := url.Parse(s.base)
	if err != nil {
		return false
	}
	for _, ck := range s.client.Jar.Cookies(u) {
		if ck.Name == name {
			return true
		}
	}
	return false
}

// ForeignPost sends a POST the way a page of another origin would: with the
// cookies of the session and the given Origin header. With asForm the CSRF
// token goes in the _csrf form field, as a plain HTML form sends it;
// otherwise it goes in the header, as a script that read the cookie sends it.
func (s *Session) ForeignPost(ctx context.Context, path, origin string, asForm bool) (int, []byte, error) {
	body, contentType := "{}", "application/json"
	if asForm {
		form := url.Values{}
		form.Set("_csrf", s.csrf())
		body, contentType = form.Encode(), "application/x-www-form-urlencoded"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.base+path, strings.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Origin", origin)
	if !asForm {
		req.Header.Set(csrfHeaderName, s.csrf())
	}
	return s.do(req)
}
