package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/iamtelescope/axon/sdk"
	"google.golang.org/protobuf/types/known/timestamppb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"

	"github.com/iamtelescope/telescope-e2e/internal/dock"
	"github.com/iamtelescope/telescope-e2e/internal/tele"
	clipb "github.com/iamtelescope/telescope-e2e/tasks/cli"
)

// The public addresses in the config of telescope_container. Inside the
// network of that container they are the server itself.
const (
	server    = "http://localhost:9898"
	container = "telescope-e2e-cli"
	agentName = "e2e-agent"
	binary    = "telescopectl-linux"
)

type cliTask struct{}

type run struct {
	ctx      context.Context
	sess     *tele.Session
	base     string
	host     string
	grpcPort int32
	username string
	passed   int
}

func (r *run) check(what string, pass bool, detail string, args ...any) error {
	if !pass {
		return fmt.Errorf("%s: %s", what, fmt.Sprintf(detail, args...))
	}
	sdk.Logger().Info("ok", "check", what)
	r.passed++
	return nil
}

type result struct {
	code   int
	stdout string
	stderr string
}

func dockerExec(ctx context.Context, stdin string, env map[string]string, args ...string) *exec.Cmd {
	full := []string{"exec"}
	if stdin != "" {
		full = append(full, "-i")
	}
	full = append(full, "-e", "XDG_CONFIG_HOME=/tmp/cfg")
	for k, v := range env {
		full = append(full, "-e", k+"="+v)
	}
	full = append(full, container, "/opt/cli/"+binary)
	full = append(full, args...)
	cmd := exec.CommandContext(ctx, "docker", full...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	return cmd
}

func (r *run) cli(stdin string, env map[string]string, args ...string) (result, error) {
	cmd := dockerExec(r.ctx, stdin, env, args...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	res := result{stdout: out.String(), stderr: errb.String()}
	var ee *exec.ExitError
	switch {
	case errors.As(err, &ee):
		res.code = ee.ExitCode()
	case err != nil:
		return res, err
	}
	sdk.Logger().Info("telescopectl", "args", strings.Join(args, " "), "exit", res.code)
	return res, nil
}

func (r *run) jq(args ...string) (string, error) {
	res, err := r.cli("", nil, args...)
	if err != nil {
		return "", err
	}
	if res.code != 0 {
		return "", fmt.Errorf("telescopectl %s: exit %d: %s%s", strings.Join(args, " "), res.code, res.stdout, res.stderr)
	}
	return strings.TrimSpace(res.stdout), nil
}

type background struct {
	cmd    *exec.Cmd
	stdout bytes.Buffer
	lines  chan string
	done   chan error
}

func (r *run) start(env map[string]string, args ...string) (*background, error) {
	b := &background{cmd: dockerExec(r.ctx, "", env, args...), lines: make(chan string, 64), done: make(chan error, 1)}
	b.cmd.Stdout = &b.stdout
	stderr, err := b.cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	if err := b.cmd.Start(); err != nil {
		return nil, err
	}
	go func() {
		sc := bufio.NewScanner(stderr)
		sc.Buffer(make([]byte, 64*1024), 1<<20)
		for sc.Scan() {
			b.lines <- sc.Text()
		}
		close(b.lines)
		b.done <- b.cmd.Wait()
	}()
	return b, nil
}

func (b *background) find(re *regexp.Regexp, wait time.Duration) ([]string, error) {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	var seen []string
	for {
		select {
		case line, ok := <-b.lines:
			if !ok {
				return nil, fmt.Errorf("telescopectl ended before %s; it said: %s", re, strings.Join(seen, " | "))
			}
			seen = append(seen, line)
			if m := re.FindStringSubmatch(line); m != nil {
				return m, nil
			}
		case <-timer.C:
			return nil, fmt.Errorf("no %s in %s; telescopectl said: %s", re, wait, strings.Join(seen, " | "))
		}
	}
}

func (b *background) wait(d time.Duration) (int, string, error) {
	go func() {
		for range b.lines {
		}
	}()
	select {
	case err := <-b.done:
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return ee.ExitCode(), b.stdout.String(), nil
		}
		return 0, b.stdout.String(), err
	case <-time.After(d):
		_ = b.cmd.Process.Kill()
		return 0, "", fmt.Errorf("telescopectl did not end in %s", d)
	}
}

type envelope struct {
	Data  json.RawMessage `json:"data"`
	Error *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
	Next [][]string `json:"next"`
}

type signIn struct {
	Context string `json:"context"`
	User    string `json:"user"`
	Kind    string `json:"kind"`
	Set     string `json:"set"`
	Storage string `json:"storage"`
	Grant   string `json:"grant"`
}

func parse(raw string, into any) (envelope, error) {
	var env envelope
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		return env, fmt.Errorf("not an envelope: %.300s", raw)
	}
	if into != nil && env.Data != nil {
		if err := json.Unmarshal(env.Data, into); err != nil {
			return env, err
		}
	}
	return env, nil
}

func buildCLI(ctx context.Context, dir string) error {
	arch, err := exec.CommandContext(ctx, "docker", "version", "-f", "{{.Server.Arch}}").Output()
	if err != nil {
		return fmt.Errorf("docker version: %w", err)
	}
	src, err := cliSource()
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "go", "build", "-o", filepath.Join(dir, binary), "./cmd/telescopectl")
	cmd.Dir = src
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH="+strings.TrimSpace(string(arch)))
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("build telescopectl: %v: %s", err, out)
	}
	return nil
}

func cliSource() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	dir := filepath.Dir(exe)
	for range 6 {
		candidate := filepath.Join(dir, "cli", "cmd", "telescopectl")
		if st, err := os.Stat(candidate); err == nil && st.IsDir() {
			return filepath.Join(dir, "cli"), nil
		}
		dir = filepath.Dir(dir)
	}
	return "", errors.New("cannot find the cli/ directory of the repository above " + exe)
}

func (cliTask) Execute(ctx context.Context, in *clipb.Input) (*clipb.Output, error) {
	username, password := in.GetUsername(), in.GetPassword()
	if username == "" {
		username = "telescope"
	}
	if password == "" {
		password = "telescope"
	}
	tc := in.GetTelescope()
	if tc.GetHost() == "" {
		return nil, fmt.Errorf("telescope dependency missing")
	}
	base := fmt.Sprintf("http://%s:%d", tc.GetHost(), tc.GetPort())
	sess, err := tele.Login(ctx, base, username, password)
	if err != nil {
		return nil, err
	}
	r := &run{ctx: ctx, sess: sess, base: base, host: tc.GetHost(), grpcPort: tc.GetGrpcPort(), username: username}

	bin, err := os.MkdirTemp("", "telescopectl-e2e-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(bin)
	if err := buildCLI(ctx, bin); err != nil {
		return nil, err
	}
	_ = dock.ContainerRemove(ctx, container)
	if _, err := dock.Run(ctx, dock.RunOpts{
		Image:   "alpine:3",
		Name:    container,
		Network: "container:" + tc.GetContainerName(),
		Volumes: map[string]string{bin: "/opt/cli"},
		Cmd:     []string{"sleep", "600"},
	}); err != nil {
		return nil, err
	}
	defer func() { _ = dock.ContainerRemove(context.WithoutCancel(ctx), container) }()

	access, err := r.signInWithACode()
	if err != nil {
		return nil, err
	}
	if err := r.agentLabelIsAudited(access); err != nil {
		return nil, err
	}
	if err := r.signInReadOnlyThroughTheBrowser(); err != nil {
		return nil, err
	}
	if err := r.signInWithAKey(access); err != nil {
		return nil, err
	}
	if err := r.manageResources(in.GetSource().GetReadUsername(), in.GetSource().GetReadPassword()); err != nil {
		return nil, err
	}
	if err := r.managedObject(); err != nil {
		return nil, err
	}
	if err := r.readLogs(in); err != nil {
		return nil, err
	}
	if err := r.declare(in.GetSource().GetReadUsername(), in.GetSource().GetReadPassword()); err != nil {
		return nil, err
	}
	if err := r.agentSetup(); err != nil {
		return nil, err
	}
	if err := r.signOut(); err != nil {
		return nil, err
	}
	sdk.Logger().Info("telescopectl checked", "checks", r.passed)
	return &clipb.Output{ChecksPassed: int32(r.passed)}, nil
}

var codeLine = regexp.MustCompile(`Open (\S+) on any device, sign in, and type the code ([A-Z]{4}-[A-Z]{4})`)

func (r *run) signInWithACode() (string, error) {
	b, err := r.start(map[string]string{"AI_AGENT": agentName},
		"login", "--server", server, "--device", "--insecure-storage", "--context", "dev", "--name", "e2e dev")
	if err != nil {
		return "", err
	}
	m, err := b.find(codeLine, 30*time.Second)
	if err != nil {
		return "", err
	}
	if err := r.check("telescopectl shows the page of the server and a code", m[1] == server+"/oauth/device", "got %q", m[1]); err != nil {
		return "", err
	}
	env, err := r.ok(http.MethodPost, "/ui/v1/oauth/device/lookup", map[string]string{"user_code": m[2]})
	if err != nil {
		return "", err
	}
	var consent struct {
		Request struct {
			ID       string `json:"id"`
			NameHint string `json:"name_hint"`
		} `json:"request"`
	}
	_ = json.Unmarshal(env, &consent)
	if err := r.check("the code finds the sign-in with the name telescopectl sent", consent.Request.NameHint == "e2e dev", "got %.300s", env); err != nil {
		return "", err
	}
	if _, err := r.ok(http.MethodPost, "/ui/v1/oauth/device/"+url.PathEscape(consent.Request.ID)+"/approve", map[string]any{"name": "e2e dev", "set": "full"}); err != nil {
		return "", err
	}
	code, stdout, err := b.wait(time.Minute)
	if err != nil {
		return "", err
	}
	var out signIn
	if _, err := parse(stdout, &out); err != nil {
		return "", err
	}
	if err := r.check("the sign-in with a code is stored, with every permission, for the user who approved it",
		code == 0 && out.Context == "dev" && out.Kind == "oauth" && out.Set == "full" && out.User == r.username && out.Storage == "file",
		"exit %d, %+v", code, out); err != nil {
		return "", err
	}
	name, err := r.jq("whoami", "--context", "dev", "--jq", ".data.name")
	if err != nil {
		return "", err
	}
	if err := r.check("whoami goes to the gRPC API with the stored sign-in", name == r.username, "got %q", name); err != nil {
		return "", err
	}
	res, err := r.cli("", nil, "auth", "token", "--context", "dev")
	if err != nil {
		return "", err
	}
	if err := r.check("the token is not printed without --show-secret", res.code == 2 && res.stdout == "", "exit %d %q", res.code, res.stdout); err != nil {
		return "", err
	}
	return r.jq("auth", "token", "--context", "dev", "--show-secret")
}

func (r *run) agentLabelIsAudited(access string) error {
	client, err := tele.Dial(r.host, r.grpcPort, access)
	if err != nil {
		return err
	}
	defer client.Close()
	events, err := client.Audit.List(r.ctx, &telescopev1.ListAuditEventsRequest{
		StartTime: timestamppb.New(time.Now().Add(-time.Hour)),
		EndTime:   timestamppb.New(time.Now().Add(time.Minute)),
		Filter:    fmt.Sprintf("action='user.cli_login.create' and target_slug='%s'", r.username),
	})
	if err != nil {
		return fmt.Errorf("ListAuditEvents: %w", err)
	}
	want := "(agent: " + agentName + ")"
	found := slices.ContainsFunc(events.GetAuditEvents(), func(e *telescopev1.AuditEvent) bool {
		return strings.HasPrefix(e.GetUserAgent(), "telescopectl/") && strings.Contains(e.GetUserAgent(), want)
	})
	agents := []string{}
	for _, e := range events.GetAuditEvents() {
		agents = append(agents, e.GetUserAgent())
	}
	return r.check("the audit log shows the sign-in came through telescopectl and names the agent", found, "got %q", agents)
}

var addressLine = regexp.MustCompile(`^(http://localhost:9898/oauth/authorize\?\S+)$`)

func (r *run) signInReadOnlyThroughTheBrowser() error {
	b, err := r.start(nil, "login", "--server", server, "--read-only", "--insecure-storage", "--context", "ro", "-o", "json")
	if err != nil {
		return err
	}
	m, err := b.find(addressLine, 30*time.Second)
	if err != nil {
		return err
	}
	authorize, _ := url.Parse(m[1])
	code, location, err := r.sess.Location(r.ctx, authorize.RequestURI())
	if err != nil {
		return err
	}
	target, _ := url.Parse(location)
	request := ""
	if target != nil {
		request = target.Query().Get("request")
	}
	if err := r.check("the address telescopectl printed leads to the consent screen", code == http.StatusFound && request != "", "got %d %q", code, location); err != nil {
		return err
	}
	env, err := r.ok(http.MethodGet, "/ui/v1/oauth/requests/"+url.PathEscape(request), nil)
	if err != nil {
		return err
	}
	var consent struct {
		Sets []struct {
			Name string `json:"name"`
		} `json:"sets"`
	}
	_ = json.Unmarshal(env, &consent)
	if err := r.check("a --read-only sign-in is offered read-only access alone", len(consent.Sets) == 1 && consent.Sets[0].Name == "explore", "got %.300s", env); err != nil {
		return err
	}
	status, raw, err := r.sess.SendJSON(r.ctx, http.MethodPost, "/ui/v1/oauth/requests/"+url.PathEscape(request)+"/approve", map[string]any{"name": "e2e ro", "set": "full"})
	if err != nil {
		return err
	}
	if err := r.check("an approval with every permission is refused for it", status == http.StatusOK && strings.Contains(string(raw), "read-only"), "got %d %.300s", status, raw); err != nil {
		return err
	}
	env, err = r.ok(http.MethodPost, "/ui/v1/oauth/requests/"+url.PathEscape(request)+"/approve", map[string]any{"name": "e2e ro", "set": "explore"})
	if err != nil {
		return err
	}
	var approved struct {
		Redirect string `json:"redirect"`
	}
	_ = json.Unmarshal(env, &approved)
	if _, err := dock.Exec(r.ctx, container, nil, "wget", "-q", "-O", "/dev/null", approved.Redirect); err != nil {
		return fmt.Errorf("the browser could not give the answer to telescopectl: %w", err)
	}
	exit, stdout, err := b.wait(time.Minute)
	if err != nil {
		return err
	}
	var out signIn
	if _, err := parse(stdout, &out); err != nil {
		return err
	}
	if err := r.check("the sign-in through the browser is stored read-only", exit == 0 && out.Set == "explore" && out.User == r.username, "exit %d, %+v", exit, out); err != nil {
		return err
	}
	perms, err := r.jq("whoami", "--context", "ro", "--jq", ".data.permissions | join(\",\")")
	if err != nil {
		return err
	}
	return r.check("the read-only sign-in cannot manage tokens", !strings.Contains(perms, "manage_own_tokens"), "got %q", perms)
}

func (r *run) signInWithAKey(access string) error {
	client, err := tele.Dial(r.host, r.grpcPort, access)
	if err != nil {
		return err
	}
	defer client.Close()
	created, err := client.Tokens.Create(r.ctx, &telescopev1.CreateTokenRequest{
		Token: &telescopev1.Token{
			Name:       fmt.Sprintf("e2e cli %d", time.Now().UnixNano()%1_000_000),
			Mode:       telescopev1.TokenMode_TOKEN_MODE_FULL,
			ExpireTime: timestamppb.New(time.Now().Add(time.Hour)),
		},
	})
	if err != nil {
		return fmt.Errorf("CreateToken: %w", err)
	}
	defer func() {
		_ = client.Tokens.Delete(context.WithoutCancel(r.ctx), &telescopev1.DeleteTokenRequest{Slug: created.GetSlug()})
	}()
	res, err := r.cli(created.GetSecret()+"\n", nil, "login", "--grpc-addr", "http://localhost:9900", "--with-token", "--insecure-storage", "--context", "ci", "-o", "json")
	if err != nil {
		return err
	}
	var out signIn
	if _, err := parse(res.stdout, &out); err != nil {
		return err
	}
	if err := r.check("an API key from stdin is checked and stored", res.code == 0 && out.Kind == "key" && out.User == r.username, "exit %d %s %s", res.code, res.stdout, res.stderr); err != nil {
		return err
	}
	res, err = r.cli("", nil, "logout", "--context", "ci", "-o", "json")
	if err != nil {
		return err
	}
	return r.check("logout of a key forgets it here and says the key stays valid",
		res.code == 0 && strings.Contains(res.stdout, `"key_still_valid": true`), "exit %d %s", res.code, res.stdout)
}

func (r *run) signOut() error {
	for _, name := range []string{"dev", "ro"} {
		res, err := r.cli("", nil, "logout", "--context", name, "-o", "json")
		if err != nil {
			return err
		}
		if err := r.check("logout of "+name+" revokes the sign-in on the server", res.code == 0 && strings.Contains(res.stdout, `"revoked": true`),
			"exit %d %s %s", res.code, res.stdout, res.stderr); err != nil {
			return err
		}
		res, err = r.cli("", nil, "whoami", "--context", name, "-o", "json")
		if err != nil {
			return err
		}
		env, _ := parse(res.stdout, nil)
		if err := r.check("after logout "+name+" needs a new sign-in", res.code == 4 && env.Error != nil && env.Error.Code == "login_required",
			"exit %d %s", res.code, res.stdout); err != nil {
			return err
		}
	}
	return nil
}

func (r *run) ok(method, path string, body any) (json.RawMessage, error) {
	var code int
	var raw []byte
	var err error
	if method == http.MethodGet {
		code, raw, err = r.sess.GetJSON(r.ctx, path)
	} else {
		code, raw, err = r.sess.SendJSON(r.ctx, method, path, body)
	}
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", method, path, err)
	}
	var env struct {
		Result     bool            `json:"result"`
		Errors     []string        `json:"errors"`
		Data       json.RawMessage `json:"data"`
		Validation struct {
			Result bool              `json:"result"`
			Fields map[string]string `json:"fields"`
		} `json:"validation"`
	}
	if code != http.StatusOK || json.Unmarshal(raw, &env) != nil {
		return nil, fmt.Errorf("%s %s: HTTP %d: %.300s", method, path, code, raw)
	}
	if !env.Result || !env.Validation.Result {
		return nil, fmt.Errorf("%s %s: refused: errors=%v fields=%v", method, path, env.Errors, env.Validation.Fields)
	}
	return env.Data, nil
}

func main() {
	sdk.RunProto[*clipb.Input, *clipb.Output](cliTask{})
}
