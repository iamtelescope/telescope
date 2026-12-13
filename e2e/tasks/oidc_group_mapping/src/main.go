package main

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/iamtelescope/axon/sdk"

	"github.com/iamtelescope/telescope-e2e/internal/dock"
	"github.com/iamtelescope/telescope-e2e/internal/tele"
	oidcgroupmappingpb "github.com/iamtelescope/telescope-e2e/tasks/oidc_group_mapping"
)

const (
	// The names of fixtures/keycloak-realm.json and of the config that
	// telescope_container writes with `keycloak: true`.
	keycloakInternalPort  = "8080"
	telescopeInternalPort = "9898"
	providerSlug          = "keycloak"
	provider              = "oidc:" + providerSlug
	aliceName             = "kc-alice"
	alicePassword         = "kc-alice-password"
	idpAdmins             = "telescope-admins"
	idpUsers              = "telescope-users"

	groupAdmins = "admins"
	groupStaff  = "oidc-staff"
	groupCrew   = "oidc-crew"
	groupByHand = "oidc-by-hand"

	// The first key of the part of the config this task owns.
	configMarker = "        groups_claim:"
)

type oidcGroupMapping struct{}

type envelope struct {
	Result bool            `json:"result"`
	Errors []string        `json:"errors"`
	Data   json.RawMessage `json:"data"`
}

type run struct {
	ctx context.Context

	admin *tele.Session
	// hostBase is the server as the host reaches it; networkBase is the
	// address of the config, which only the dialer of signIn resolves.
	hostBase    string
	networkBase string
	dial        map[string]string

	container  string
	configPath string
	configHead string

	started time.Time
	passed  int
}

func (r *run) check(what string, pass bool, detail string, args ...any) error {
	if !pass {
		return fmt.Errorf("%s: %s", what, fmt.Sprintf(detail, args...))
	}
	sdk.Logger().Info("ok", "check", what)
	r.passed++
	return nil
}

func (r *run) adminCall(method, path string, body any) (envelope, error) {
	var code int
	var raw []byte
	var err error
	if method == http.MethodGet {
		code, raw, err = r.admin.GetJSON(r.ctx, path)
	} else {
		code, raw, err = r.admin.SendJSON(r.ctx, method, path, body)
	}
	if err != nil {
		return envelope{}, fmt.Errorf("%s %s: %w", method, path, err)
	}
	if code != http.StatusOK {
		return envelope{}, fmt.Errorf("%s %s: HTTP %d: %.300s", method, path, code, raw)
	}
	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return envelope{}, fmt.Errorf("%s %s: non-JSON body: %.300s", method, path, raw)
	}
	if !env.Result {
		return env, fmt.Errorf("%s %s: refused: %v", method, path, env.Errors)
	}
	return env, nil
}

// useMapping writes the provider's group settings into the config and
// restarts the server on it. An empty mapping leaves both keys out.
func (r *run) useMapping(mapping map[string]string) error {
	cfg := r.configHead
	if len(mapping) > 0 {
		names := make([]string, 0, len(mapping))
		for name := range mapping {
			names = append(names, name)
		}
		sort.Strings(names)
		cfg += "        groups_claim: groups\n        group_mapping:\n"
		for _, name := range names {
			cfg += fmt.Sprintf("          %s: %s\n", name, mapping[name])
		}
	}
	// Written in place: the container has this file mounted, and a new file
	// under the same name would not be the one it sees.
	if err := os.WriteFile(r.configPath, []byte(cfg), 0o644); err != nil {
		return fmt.Errorf("write config: %w", err)
	}
	sdk.Logger().Info("restarting telescope with a new group_mapping", "mapping", mapping)
	if err := dock.Restart(r.ctx, r.container); err != nil {
		return err
	}
	deadline := time.Now().Add(60 * time.Second)
	for {
		err := tele.Alive(r.ctx, r.hostBase, "/healthz")
		if err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			stdout, stderr, _ := dock.Logs(r.ctx, r.container)
			return fmt.Errorf("telescope not ready after the restart: %w\nlog tail: %s", err, tail(stdout+stderr))
		}
		select {
		case <-r.ctx.Done():
			return r.ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}

var formAction = regexp.MustCompile(`action="([^"]+)"`)

// signIn goes through the button of the login page as a browser with no
// cookies does: to Keycloak, through its login form, back to the callback.
// It returns the groups whoami names for the new session.
func (r *run) signIn(username, password string) ([]string, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	client := &http.Client{
		Jar:     jar,
		Timeout: 60 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				if published, ok := r.dial[addr]; ok {
					addr = published
				}
				return dialer.DialContext(ctx, network, addr)
			},
		},
	}
	defer client.CloseIdleConnections()

	get := func(target string) (*http.Response, string, error) {
		req, err := http.NewRequestWithContext(r.ctx, http.MethodGet, target, nil)
		if err != nil {
			return nil, "", err
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, "", err
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		return resp, string(body), err
	}

	resp, page, err := get(r.networkBase + "/login/oidc/" + providerSlug)
	if err != nil {
		return nil, fmt.Errorf("start of the sign-in: %w", err)
	}
	at := strings.Index(page, `id="kc-form-login"`)
	if resp.StatusCode != http.StatusOK || at < 0 {
		return nil, fmt.Errorf("the button must lead to the Keycloak login form: %s answered %d: %.300s",
			resp.Request.URL, resp.StatusCode, page)
	}
	open := strings.LastIndex(page[:at], "<form")
	if open < 0 {
		return nil, fmt.Errorf("the Keycloak login form has no <form> tag")
	}
	tag := page[open:]
	if end := strings.Index(tag, ">"); end >= 0 {
		tag = tag[:end]
	}
	action := formAction.FindStringSubmatch(tag)
	if action == nil {
		return nil, fmt.Errorf("the Keycloak login form has no action: %.300s", tag)
	}

	form := url.Values{}
	form.Set("username", username)
	form.Set("password", password)
	form.Set("credentialId", "")
	req, err := http.NewRequestWithContext(r.ctx, http.MethodPost, html.UnescapeString(action[1]), strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err = client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Keycloak login form: %w", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	landed := resp.Request.URL
	if resp.StatusCode != http.StatusOK || landed.Scheme+"://"+landed.Host != r.networkBase || strings.HasPrefix(landed.Path, "/login") {
		return nil, fmt.Errorf("the sign-in must end on a page of Telescope: ended at %s with %d: %.300s",
			landed, resp.StatusCode, body)
	}

	resp, raw, err := get(r.networkBase + "/ui/v1/auth/whoami")
	if err != nil {
		return nil, fmt.Errorf("whoami: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("whoami after the sign-in: HTTP %d: %.300s", resp.StatusCode, raw)
	}
	var me struct {
		Data struct {
			Username string `json:"username"`
			Groups   []struct {
				Slug string `json:"slug"`
			} `json:"groups"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(raw), &me); err != nil {
		return nil, fmt.Errorf("whoami: %w: %.300s", err, raw)
	}
	if me.Data.Username != username {
		return nil, fmt.Errorf("whoami names %q, signed in as %q", me.Data.Username, username)
	}
	groups := make([]string, 0, len(me.Data.Groups))
	for _, g := range me.Data.Groups {
		groups = append(groups, g.Slug)
	}
	sort.Strings(groups)
	return groups, nil
}

// removedByProvider lists the groups the audit log says the provider took
// from the user, by the system at a sign-in.
func (r *run) removedByProvider(username string) ([]string, error) {
	filter := fmt.Sprintf(`action = "group.member.remove" and subject_name = "%s"`, username)
	query := url.Values{}
	query.Set("filter", filter)
	query.Set("start_time", r.started.Format(time.RFC3339Nano))
	query.Set("end_time", time.Now().UTC().Add(time.Minute).Format(time.RFC3339Nano))
	env, err := r.adminCall(http.MethodGet, "/ui/v1/audit?"+query.Encode(), nil)
	if err != nil {
		return nil, err
	}
	var page struct {
		Items []struct {
			Reason     *string `json:"reason"`
			ActorKind  string  `json:"actor_kind"`
			TargetSlug string  `json:"target_slug"`
		} `json:"items"`
	}
	if err := json.Unmarshal(env.Data, &page); err != nil {
		return nil, fmt.Errorf("decode audit page: %w", err)
	}
	var out []string
	for _, item := range page.Items {
		if item.ActorKind == "system" && item.Reason != nil && *item.Reason == "groups of "+provider {
			out = append(out, item.TargetSlug)
		}
	}
	sort.Strings(out)
	return out, nil
}

func (oidcGroupMapping) Execute(ctx context.Context, in *oidcgroupmappingpb.Input) (*oidcgroupmappingpb.Output, error) {
	username := in.GetUsername()
	if username == "" {
		username = "telescope"
	}
	password := in.GetPassword()
	if password == "" {
		password = "telescope"
	}
	tc := in.GetTelescope()
	if tc.GetContainerName() == "" || tc.GetConfigPath() == "" {
		return nil, fmt.Errorf("telescope dependency missing")
	}
	kc := in.GetKeycloak()
	if kc.GetContainerName() == "" || kc.GetPort() == 0 {
		return nil, fmt.Errorf("keycloak dependency missing")
	}

	raw, err := os.ReadFile(tc.GetConfigPath())
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}
	cut := strings.Index(string(raw), configMarker)
	if cut < 0 {
		return nil, fmt.Errorf("the config %s has no groups_claim of the keycloak provider: was the container started with keycloak: true?", tc.GetConfigPath())
	}

	r := &run{
		ctx:         ctx,
		hostBase:    fmt.Sprintf("http://%s:%d", tc.GetHost(), tc.GetPort()),
		networkBase: "http://" + tc.GetContainerName() + ":" + telescopeInternalPort,
		dial: map[string]string{
			tc.GetContainerName() + ":" + telescopeInternalPort: fmt.Sprintf("%s:%d", tc.GetHost(), tc.GetPort()),
			kc.GetContainerName() + ":" + keycloakInternalPort:  fmt.Sprintf("%s:%d", kc.GetHost(), kc.GetPort()),
		},
		container:  tc.GetContainerName(),
		configPath: tc.GetConfigPath(),
		configHead: string(raw)[:cut],
		started:    time.Now().UTC().Add(-time.Minute),
	}

	if err := r.useMapping(map[string]string{idpAdmins: groupAdmins, idpUsers: groupStaff}); err != nil {
		return nil, err
	}
	if r.admin, err = tele.Login(ctx, r.hostBase, username, password); err != nil {
		return nil, err
	}

	groups, err := r.signIn(aliceName, alicePassword)
	if err != nil {
		return nil, err
	}
	if err := r.check("the first sign-in gives the two mapped groups",
		slices.Contains(groups, groupAdmins) && slices.Contains(groups, groupStaff) && !slices.Contains(groups, groupCrew),
		"groups %v", groups); err != nil {
		return nil, err
	}

	if _, err := r.adminCall(http.MethodPost, "/ui/v1/rbac/groups", map[string]any{"slug": groupByHand, "name": "OIDC by hand"}); err != nil {
		return nil, err
	}
	if _, err := r.adminCall(http.MethodPost, "/ui/v1/rbac/groups/"+groupByHand+"/add-users", map[string]any{"usernames": []string{aliceName}}); err != nil {
		return nil, err
	}

	if err := r.useMapping(map[string]string{idpUsers: groupCrew}); err != nil {
		return nil, err
	}
	if groups, err = r.signIn(aliceName, alicePassword); err != nil {
		return nil, err
	}
	if err := r.check("a line taken out of group_mapping takes its group away at the next sign-in",
		!slices.Contains(groups, groupAdmins), "groups %v", groups); err != nil {
		return nil, err
	}
	if err := r.check("a line that names another group moves the user to it",
		!slices.Contains(groups, groupStaff) && slices.Contains(groups, groupCrew), "groups %v", groups); err != nil {
		return nil, err
	}
	if err := r.check("a group given by hand stays", slices.Contains(groups, groupByHand), "groups %v", groups); err != nil {
		return nil, err
	}

	if err := r.useMapping(nil); err != nil {
		return nil, err
	}
	if groups, err = r.signIn(aliceName, alicePassword); err != nil {
		return nil, err
	}
	if err := r.check("no group_mapping at all takes away the last group the provider gave",
		!slices.Contains(groups, groupCrew) && !slices.Contains(groups, groupStaff) && !slices.Contains(groups, groupAdmins),
		"groups %v", groups); err != nil {
		return nil, err
	}
	if err := r.check("and the group given by hand still stays", slices.Contains(groups, groupByHand), "groups %v", groups); err != nil {
		return nil, err
	}

	removed, err := r.removedByProvider(aliceName)
	if err != nil {
		return nil, err
	}
	want := []string{groupAdmins, groupCrew, groupStaff}
	if err := r.check("the audit log has each removal once, made by the system for the provider",
		slices.Equal(removed, want), "removed %v, want %v", removed, want); err != nil {
		return nil, err
	}

	sdk.Logger().Info("group mapping changes checked", "checks", r.passed)
	return &oidcgroupmappingpb.Output{ChecksPassed: int32(r.passed)}, nil
}

func tail(s string) string {
	if len(s) > 1500 {
		return s[len(s)-1500:]
	}
	return s
}

func main() {
	sdk.RunProto[*oidcgroupmappingpb.Input, *oidcgroupmappingpb.Output](oidcGroupMapping{})
}
