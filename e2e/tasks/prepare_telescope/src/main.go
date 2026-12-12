package main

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

	"github.com/iamtelescope/axon/sdk"

	"github.com/iamtelescope/telescope-e2e/internal/dock"
	preparetelescopepb "github.com/iamtelescope/telescope-e2e/tasks/prepare_telescope"
)

const (
	csrfCookieName = "csrftoken"
	csrfFormField  = "_csrf"
	csrfHeaderName = "X-CSRFToken"
)

type prepareTelescope struct{}

func (prepareTelescope) Execute(ctx context.Context, in *preparetelescopepb.Input) (*preparetelescopepb.Output, error) {
	username := in.GetUsername()
	if username == "" {
		username = "telescope"
	}
	password := in.GetPassword()
	if password == "" {
		password = "telescope"
	}
	tokenName := in.GetTokenName()
	if tokenName == "" {
		tokenName = "e2e-token"
	}
	if in.GetTelescope().GetHost() == "" {
		return nil, fmt.Errorf("telescope dependency missing")
	}
	base := fmt.Sprintf("http://%s:%d", in.GetTelescope().GetHost(), in.GetTelescope().GetPort())

	log := sdk.Logger()

	if !in.GetSkipMigrate() {
		container := in.GetTelescope().GetContainerName()
		if container == "" {
			return nil, fmt.Errorf("telescope dependency missing (no container to migrate)")
		}
		log.Info("running migrations", "container", container)
		if _, err := dock.Exec(ctx, container, nil, "telescope", "migrate", "up"); err != nil {
			return nil, fmt.Errorf("migrate up: %w", err)
		}
	}

	if in.GetSkipSignup() {
		log.Info("skipping signup", "reason", "the browser journey performs the first-user signup itself")
		return &preparetelescopepb.Output{}, nil
	}

	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	client := &http.Client{
		Jar:     jar,
		Timeout: 15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	log.Info("fetching signup form for csrf token")
	csrf, err := fetchCSRF(ctx, client, base+"/signup")
	if err != nil {
		return nil, fmt.Errorf("signup GET: %w", err)
	}

	log.Info("signing up first (admin) user", "username", username)
	form := url.Values{}
	form.Set("username", username)
	form.Set("password", password)
	form.Set(csrfFormField, csrf)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/signup",
		strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("signup POST: %w", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		return nil, fmt.Errorf("signup POST: expected 303, got %d: %s",
			resp.StatusCode, firstChars(string(body), 200))
	}

	log.Info("minting api token", "tokenName", tokenName)
	payload, err := json.Marshal(map[string]string{"name": tokenName})
	if err != nil {
		return nil, err
	}
	req, err = http.NewRequestWithContext(ctx, http.MethodPost, base+"/ui/v1/auth/api-tokens",
		bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(csrfHeaderName, csrfFromJar(jar, base))
	resp, err = client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("token POST: %w", err)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("token POST: HTTP %d: %s", resp.StatusCode, firstChars(string(body), 200))
	}

	var env struct {
		Result bool `json:"result"`
		Data   struct {
			Token string `json:"token"`
		} `json:"data"`
		Errors []string `json:"errors"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		return nil, fmt.Errorf("token POST: parse response: %w", err)
	}
	if !env.Result || env.Data.Token == "" {
		return nil, fmt.Errorf("token POST failed: %s", firstChars(string(body), 200))
	}

	log.Info("telescope prepared", "tokenChars", len(env.Data.Token))
	return &preparetelescopepb.Output{ApiToken: env.Data.Token}, nil
}

func fetchCSRF(ctx context.Context, client *http.Client, pageURL string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pageURL, nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("expected 200, got %d", resp.StatusCode)
	}
	if tok := csrfFromJar(client.Jar, pageURL); tok != "" {
		return tok, nil
	}
	return "", fmt.Errorf("no %s cookie set by %s", csrfCookieName, pageURL)
}

func csrfFromJar(jar http.CookieJar, rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	for _, ck := range jar.Cookies(u) {
		if ck.Name == csrfCookieName {
			return ck.Value
		}
	}
	return ""
}

func firstChars(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

func main() {
	sdk.RunProto[*preparetelescopepb.Input, *preparetelescopepb.Output](prepareTelescope{})
}
