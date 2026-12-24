package main

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/iamtelescope/axon/sdk"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/iamtelescope/telescope/api/client"
	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"

	"github.com/iamtelescope/telescope-e2e/internal/dock"
	"github.com/iamtelescope/telescope-e2e/internal/tele"
	terraformpb "github.com/iamtelescope/telescope-e2e/tasks/terraform"
)

const (
	server       = "http://localhost:9898"
	label        = "terraform"
	defaultImage = "hashicorp/terraform:1.11.4"
	providerEnv  = "TELESCOPE_E2E_PROVIDER_DIR"
	existing     = "tf-existing"
)

//go:embed config/main.tf
var mainTF string

//go:embed config/import.tf
var importTF string

type terraformTask struct{}

type run struct {
	ctx      context.Context
	image    string
	network  string
	token    string
	work     string
	provider string
	api      *client.Client
	host     string
	grpcPort int32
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

func (r *run) terraform(dir string, args ...string) (int, string, error) {
	volumes := map[string]string{filepath.Join(r.work, dir): "/work"}
	env := map[string]string{
		"TELESCOPE_SERVER": server,
		"TELESCOPE_TOKEN":  r.token,
		"TF_IN_AUTOMATION": "1",
		"TF_INPUT":         "0",
	}
	if r.provider != "" {
		volumes[r.provider] = "/opt/provider"
		env["TF_CLI_CONFIG_FILE"] = "/opt/provider/terraformrc"
	}
	out, err := dock.RunOnce(r.ctx, dock.RunOnceOpts{
		Image:   r.image,
		Network: r.network,
		Env:     env,
		Volumes: volumes,
		WorkDir: "/work",
		Cmd:     append(args, "-no-color"),
	})
	sdk.Logger().Info("terraform", "dir", dir, "args", strings.Join(args, " "))
	var ee *exec.ExitError
	switch {
	case errors.As(err, &ee):
		return ee.ExitCode(), out, nil
	case err != nil:
		return 0, out, fmt.Errorf("terraform %s: %w: %s", strings.Join(args, " "), err, out)
	}
	return 0, out, nil
}

func (r *run) must(dir string, args ...string) (string, error) {
	code, out, err := r.terraform(dir, args...)
	if err != nil {
		return "", err
	}
	if code != 0 {
		return "", fmt.Errorf("terraform %s in %s: exit %d:\n%s", strings.Join(args, " "), dir, code, out)
	}
	return out, nil
}

func (r *run) init(dir string) error {
	if r.provider != "" {
		return nil
	}
	_, err := r.must(dir, "init")
	return err
}

func (r *run) emptyPlan(dir, what string) error {
	code, out, err := r.terraform(dir, "plan", "-detailed-exitcode")
	if err != nil {
		return err
	}
	return r.check(what, code == 0, "plan exit %d, want 0:\n%s", code, out)
}

func (r *run) writeDir(dir, tf string) error {
	path := filepath.Join(r.work, dir)
	if err := os.MkdirAll(path, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(path, "main.tf"), []byte(tf), 0o644)
}

func buildProvider(ctx context.Context, src, out string) error {
	arch, err := exec.CommandContext(ctx, "docker", "version", "-f", "{{.Server.Arch}}").Output()
	if err != nil {
		return fmt.Errorf("docker version: %w", err)
	}
	cmd := exec.CommandContext(ctx, "go", "build", "-o", filepath.Join(out, "terraform-provider-telescope"), ".")
	cmd.Dir = src
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH="+strings.TrimSpace(string(arch)))
	if b, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("build the provider in %s: %v: %s", src, err, b)
	}
	rc := "provider_installation {\n  dev_overrides {\n    \"iamtelescope/telescope\" = \"/opt/provider\"\n  }\n  direct {}\n}\n"
	return os.WriteFile(filepath.Join(out, "terraformrc"), []byte(rc), 0o644)
}

func (terraformTask) Execute(ctx context.Context, in *terraformpb.Input) (*terraformpb.Output, error) {
	tc := in.GetTelescope()
	token := in.GetPrepared().GetApiToken()
	if tc.GetHost() == "" || token == "" {
		return nil, errors.New("telescope dependency missing")
	}
	api, err := tele.Dial(tc.GetHost(), tc.GetGrpcPort(), token)
	if err != nil {
		return nil, err
	}
	defer api.Close()

	cwd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	work, err := os.MkdirTemp(cwd, "terraform-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(work)

	r := &run{ctx: ctx, image: in.GetImage(), network: "container:" + tc.GetContainerName(), token: token, work: work, api: api, host: tc.GetHost(), grpcPort: tc.GetGrpcPort()}
	if r.image == "" {
		r.image = defaultImage
	}
	if src := os.Getenv(providerEnv); src != "" {
		r.provider = filepath.Join(work, "provider")
		if err := buildProvider(ctx, src, r.provider); err != nil {
			return nil, err
		}
		sdk.Logger().Info("provider built from a checkout", "dir", src)
	} else {
		sdk.Logger().Info("provider from the registry", "hint", providerEnv+" builds it from a checkout")
	}

	if err := r.prepare(); err != nil {
		return nil, err
	}
	if err := r.applyAndPlan(); err != nil {
		return nil, err
	}
	if err := r.labelRemovedOutside(); err != nil {
		return nil, err
	}
	if err := r.importAndPlan(); err != nil {
		return nil, err
	}
	if err := r.destroy(); err != nil {
		return nil, err
	}
	sdk.Logger().Info("terraform checked", "checks", r.passed)
	return &terraformpb.Output{ChecksPassed: int32(r.passed)}, nil
}

func (r *run) prepare() error {
	_, err := r.api.Connections.Create(r.ctx, &telescopev1.CreateConnectionRequest{Connection: &telescopev1.Connection{
		Slug: existing, Name: "Made outside Terraform",
		Config: &telescopev1.Connection_Docker{Docker: &telescopev1.DockerConnection{Address: "unix:///var/run/docker.sock"}},
	}})
	if err != nil {
		return fmt.Errorf("create %s: %w", existing, err)
	}
	if err := r.writeDir("main", mainTF); err != nil {
		return err
	}
	return r.writeDir("import", importTF)
}

func (r *run) applyAndPlan() error {
	if err := r.init("main"); err != nil {
		return err
	}
	if _, err := r.must("main", "apply", "-auto-approve"); err != nil {
		return err
	}
	if err := r.emptyPlan("main", "a plan after apply is empty"); err != nil {
		return err
	}

	g, err := r.api.Groups.Get(r.ctx, &telescopev1.GetGroupRequest{Slug: "tf-ops"})
	if err != nil {
		return fmt.Errorf("get the group: %w", err)
	}
	if err := r.check("the group carries the label", g.GetManager() == label, "manager %q", g.GetManager()); err != nil {
		return err
	}
	gr, err := r.guardrails()
	if err != nil {
		return err
	}
	if err := r.check("guardrails of a connection made outside are taken over",
		gr.GetManager() == label && gr.GetTimeout().AsDuration() == 45*time.Second && gr.GetMaxConcurrent() == 7,
		"manager %q timeout %s max_concurrent %d", gr.GetManager(), gr.GetTimeout().AsDuration(), gr.GetMaxConcurrent()); err != nil {
		return err
	}

	secret, err := r.must("main", "output", "-raw", "token")
	if err != nil {
		return err
	}
	who, err := r.whoAmI(strings.TrimSpace(secret))
	if err != nil {
		return fmt.Errorf("the token Terraform made: %w", err)
	}
	return r.check("the token Terraform made works", who == "tf-ci", "whoami %q", who)
}

func (r *run) labelRemovedOutside() error {
	if _, err := r.api.Groups.Update(r.ctx, &telescopev1.UpdateGroupRequest{
		Group:         &telescopev1.Group{Slug: "tf-ops", Manager: proto.String("")},
		UpdateMask:    &fieldmaskpb.FieldMask{Paths: []string{"manager"}},
		IgnoreManager: true,
	}); err != nil {
		return fmt.Errorf("remove the label of the group: %w", err)
	}
	code, out, err := r.terraform("main", "plan", "-detailed-exitcode")
	if err != nil {
		return err
	}
	if err := r.check("a label removed outside Terraform is a change in the plan", code == 2 && strings.Contains(out, "managed_by"), "plan exit %d, want 2:\n%s", code, out); err != nil {
		return err
	}
	if _, err := r.must("main", "apply", "-auto-approve"); err != nil {
		return err
	}
	g, err := r.api.Groups.Get(r.ctx, &telescopev1.GetGroupRequest{Slug: "tf-ops"})
	if err != nil {
		return fmt.Errorf("get the group: %w", err)
	}
	return r.check("the next apply puts the label back", g.GetManager() == label, "manager %q", g.GetManager())
}

func (r *run) importAndPlan() error {
	if err := r.init("import"); err != nil {
		return err
	}
	imports := [][2]string{
		{"telescope_group.ops", "tf-ops"},
		{"telescope_role.reader", "connection/tf-reader"},
		{"telescope_role_binding.ops_reader", "connection/tf-docker/group/tf-ops/tf-reader"},
		{"telescope_saved_view.recent", "tf-containers/recent"},
	}
	for _, im := range imports {
		if _, err := r.must("import", "import", im[0], im[1]); err != nil {
			return err
		}
	}
	if err := r.emptyPlan("import", "a plan after import is empty"); err != nil {
		return err
	}
	for _, im := range imports {
		if _, err := r.must("import", "state", "rm", im[0]); err != nil {
			return err
		}
	}
	return nil
}

func (r *run) destroy() error {
	secret, err := r.must("main", "output", "-raw", "token")
	if err != nil {
		return err
	}
	secret = strings.TrimSpace(secret)
	if _, err := r.must("main", "destroy", "-auto-approve"); err != nil {
		return err
	}

	gone := map[string]func() error{
		"connection tf-docker": func() error {
			_, err := r.api.Connections.Get(r.ctx, &telescopev1.GetConnectionRequest{Slug: "tf-docker"})
			return err
		},
		"source tf-containers": func() error {
			_, err := r.api.Sources.Get(r.ctx, &telescopev1.GetSourceRequest{Slug: "tf-containers"})
			return err
		},
		"role tf-reader": func() error {
			_, err := r.api.Roles.Get(r.ctx, &telescopev1.GetRoleRequest{Kind: telescopev1.ResourceKind_RESOURCE_KIND_CONNECTION, Slug: "tf-reader"})
			return err
		},
		"group tf-ops": func() error {
			_, err := r.api.Groups.Get(r.ctx, &telescopev1.GetGroupRequest{Slug: "tf-ops"})
			return err
		},
		"service account tf-ci": func() error {
			_, err := r.api.ServiceAccounts.Get(r.ctx, &telescopev1.GetServiceAccountRequest{Slug: "tf-ci"})
			return err
		},
	}
	for what, get := range gone {
		err := get()
		if err := r.check(what+" is gone after destroy", errors.Is(err, client.ErrNotFound), "get: %v", err); err != nil {
			return err
		}
	}
	_, err = r.whoAmI(secret)
	if err := r.check("the token Terraform made no longer works", err != nil, "whoami still answers"); err != nil {
		return err
	}

	gr, err := r.guardrails()
	if err != nil {
		return err
	}
	if err := r.check("guardrails keep their values and lose only the label",
		gr.GetManager() == "" && gr.GetTimeout().AsDuration() == 45*time.Second && gr.GetMaxConcurrent() == 7,
		"manager %q timeout %s max_concurrent %d", gr.GetManager(), gr.GetTimeout().AsDuration(), gr.GetMaxConcurrent()); err != nil {
		return err
	}
	st, err := r.api.SystemSettings.Get(r.ctx, &telescopev1.GetSystemSettingsRequest{})
	if err != nil {
		return fmt.Errorf("get system settings: %w", err)
	}
	return r.check("system settings keep their values and lose only the label",
		st.GetManager() == "" && st.GetMcpAccess() == telescopev1.McpAccess_MCP_ACCESS_EVERYONE,
		"manager %q mcp_access %s", st.GetManager(), st.GetMcpAccess())
}

func (r *run) whoAmI(token string) (string, error) {
	c, err := tele.Dial(r.host, r.grpcPort, token)
	if err != nil {
		return "", err
	}
	defer c.Close()
	who, err := c.Identity.WhoAmI(r.ctx, &telescopev1.WhoAmiRequest{})
	if err != nil {
		return "", err
	}
	return who.GetName(), nil
}

func (r *run) guardrails() (*telescopev1.Guardrails, error) {
	gr, err := r.api.Guardrails.Get(r.ctx, &telescopev1.GetGuardrailsRequest{Resource: &telescopev1.Resource{
		Kind: telescopev1.ResourceKind_RESOURCE_KIND_CONNECTION, Name: existing,
	}})
	if err != nil {
		return nil, fmt.Errorf("get the guardrails of %s: %w", existing, err)
	}
	return gr, nil
}

func main() {
	sdk.RunProto[*terraformpb.Input, *terraformpb.Output](terraformTask{})
}
