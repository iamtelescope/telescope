package main

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/iamtelescope/telescope-e2e/internal/dock"
)

type applied struct {
	Kind    string `json:"kind"`
	Address string `json:"address"`
	Status  string `json:"status"`
	Note    string `json:"note"`
}

type appliedList struct {
	Items []applied `json:"items"`
}

type declared struct {
	*resources
	conn, src, view, group, sa, role string
	env                              map[string]string
}

func (r *run) declare(readUser, readPassword string) error {
	x := &resources{run: r, readUser: readUser, readPassword: readPassword, suffix: fmt.Sprint(time.Now().UnixNano() % 1_000_000)}
	d := &declared{resources: x, conn: "cli-ap-conn-" + x.suffix, src: "cli-ap-src-" + x.suffix, view: "cli-ap-view-" + x.suffix,
		group: "cli-ap-group-" + x.suffix, sa: "cli-ap-sa-" + x.suffix, role: "cli-ap-role-" + x.suffix,
		env: map[string]string{"TELESCOPE_SECRET_CH": readPassword}}
	defer d.cleanup()
	manifest, err := d.manifest()
	if err != nil {
		return err
	}
	if err := d.createAll(manifest); err != nil {
		return err
	}
	if err := d.roundTrips(); err != nil {
		return err
	}
	if err := d.change(manifest); err != nil {
		return err
	}
	if err := d.edits(); err != nil {
		return err
	}
	return d.wideRefs()
}

func (d *declared) cleanup() {
	for _, args := range [][]string{
		{"binding", "delete", "--resource", "source/" + d.src, "--subject", "group/" + d.group, "--role", d.role, "--yes"},
		{"view", "delete", d.view, "--source", d.src, "--yes"},
		{"source", "delete", d.src, "--yes"},
		{"connection", "delete", d.conn, "--yes"},
		{"role", "delete", d.role, "--kind", "source", "--yes"},
		{"group", "delete", d.group, "--yes"},
		{"serviceaccount", "delete", d.sa, "--yes"},
	} {
		_, _ = d.dev("", args...)
	}
}

func (d *declared) apply(stdin, command string, args ...string) (result, appliedList, error) {
	res, err := d.cli(stdin, d.env, append([]string{command, "-f", "-", "-o", "json", "--context", "dev"}, args...)...)
	if err != nil {
		return res, appliedList{}, err
	}
	var out appliedList
	_, _ = parse(res.stdout, &out)
	return res, out, nil
}

func (l appliedList) statuses() string {
	var parts []string
	for _, it := range l.Items {
		parts = append(parts, it.Kind+"="+it.Status)
	}
	return strings.Join(parts, " ")
}

func (l appliedList) all(status string, except ...string) bool {
	for _, it := range l.Items {
		if it.Status != status && !slices.Contains(except, it.Kind) {
			return false
		}
	}
	return len(l.Items) > 0
}

func (d *declared) copyOf(kind string, args ...string) (string, error) {
	yaml, err := d.must("", append(args, "-o", "yaml")...)
	if err != nil {
		return "", err
	}
	lines := strings.Split(yaml, "\n")
	for i, l := range lines {
		switch {
		case kind == "Role" && strings.HasPrefix(l, "    slug: "):
			lines[i] = "    slug: " + d.role
		case kind == "Role" && strings.HasPrefix(l, "    name: "):
			lines[i] = "    name: CLI apply " + d.suffix
		case kind == "Source" && strings.HasPrefix(l, "    slug: "):
			lines[i] = "    slug: " + d.src
		case kind == "Source" && strings.HasPrefix(l, "    connection: "):
			lines[i] = "    connection: " + d.conn
		case kind == "Source" && strings.HasPrefix(l, "    name: "):
			lines[i] = "    name: CLI apply " + d.suffix
		}
	}
	return strings.Join(lines, "\n"), nil
}

func (d *declared) manifest() (string, error) {
	role, err := d.copyOf("Role", "role", "get", "tlsc-viewer", "--kind", "source")
	if err != nil {
		return "", err
	}
	from, err := d.must("", "source", "list", "--all", "--jq", "[.data.items[] | select(.clickhouse) | .slug][0] // empty")
	if err != nil {
		return "", err
	}
	if from == "" {
		return "", fmt.Errorf("no ClickHouse source to copy")
	}
	source, err := d.copyOf("Source", "source", "get", from)
	if err != nil {
		return "", err
	}
	password := ""
	if d.readPassword != "" {
		password = "\n    password: {env: TELESCOPE_SECRET_CH}"
	}
	docs := []string{
		fmt.Sprintf("apiVersion: telescope/v1\nkind: Binding\nmetadata:\n  resource: source/%s\n  subject: group/%s\n  role: %s\n", d.src, d.group, d.role),
		fmt.Sprintf("apiVersion: telescope/v1\nkind: SavedView\nmetadata:\n  source: %s\n  slug: %s\nspec:\n  name: CLI apply view\n  scope: SAVED_VIEW_SCOPE_PERSONAL\n  limit: 50\n", d.src, d.view),
		source,
		fmt.Sprintf("apiVersion: telescope/v1\nkind: Connection\nmetadata:\n  slug: %s\nspec:\n  name: CLI apply %s\n  clickhouse:\n    host: telescope-e2e-clickhouse\n    port: 8123\n    ssl: false\n    verify: false\n    user: %s%s\n", d.conn, d.suffix, d.readUser, password),
		role,
		fmt.Sprintf("apiVersion: telescope/v1\nkind: Group\nmetadata:\n  slug: %s\nspec:\n  name: CLI apply group\n", d.group),
		fmt.Sprintf("apiVersion: telescope/v1\nkind: ServiceAccount\nmetadata:\n  slug: %s\nspec:\n  description: made by apply\n", d.sa),
	}
	return strings.Join(docs, "\n---\n"), nil
}

func (d *declared) createAll(manifest string) error {
	res, out, err := d.apply(manifest, "diff")
	if err != nil {
		return err
	}
	if err := d.check("diff of objects that do not exist exits 3 and marks each one for creation",
		res.code == 3 && len(out.Items) == 7 && out.all("create"), "exit %d %s %s", res.code, out.statuses(), res.stderr); err != nil {
		return err
	}
	res, out, err = d.apply(manifest, "apply", "--dry-run")
	if err != nil {
		return err
	}
	gone, err := d.dev("", "group", "get", d.group, "-o", "json")
	if err != nil {
		return err
	}
	partly := 0
	for _, it := range out.Items {
		if strings.Contains(it.Note, "is made by this apply") {
			partly++
		}
	}
	if err := d.check("apply --dry-run checks every object, says which checks are partial, and makes nothing",
		res.code == 0 && out.all("applied") && partly >= 2 && gone.code == 1, "exit %d %s %s%s; group get exit %d", res.code, out.statuses(), res.stdout, res.stderr, gone.code); err != nil {
		return err
	}
	res, out, err = d.apply(manifest, "apply")
	if err != nil {
		return err
	}
	var kinds []string
	for _, it := range out.Items {
		kinds = append(kinds, it.Kind)
	}
	order := []string{"Role", "Group", "ServiceAccount", "Connection", "Source", "SavedView", "Binding"}
	if err := d.check("apply creates seven objects of a file in the order of their dependencies, with no confirmation",
		res.code == 0 && out.all("applied") && slices.Equal(kinds, order), "exit %d %s %s%s", res.code, out.statuses(), res.stdout, res.stderr); err != nil {
		return err
	}
	if _, err := d.must("", "connection", "test", d.conn); err != nil {
		return fmt.Errorf("the connection made by apply does not reach ClickHouse: %w", err)
	}
	res, out, err = d.apply(manifest, "diff")
	if err != nil {
		return err
	}
	if err := d.check("diff right after apply finds no difference: the defaults and the order of columns of the server are none",
		res.code == 0 && out.all("unchanged", "Connection"), "exit %d %s %s%s", res.code, out.statuses(), res.stdout, res.stderr); err != nil {
		return err
	}
	if d.readPassword == "" {
		res, out, err = d.apply(manifest, "apply")
		if err != nil {
			return err
		}
		return d.check("apply of the same file again changes nothing", res.code == 0 && out.all("unchanged"), "exit %d %s %s", res.code, out.statuses(), res.stderr)
	}
	res, _, err = d.apply(manifest, "apply")
	if err != nil {
		return err
	}
	if err := d.check("a secret reference sends the secret again, which changes an existing object and needs a confirmation", res.code == 5, "exit %d %s", res.code, res.stdout); err != nil {
		return err
	}
	shown, err := d.cli(manifest, d.env, "diff", "-f", "-", "--context", "dev")
	if err != nil {
		return err
	}
	res, out, err = d.apply(manifest, "apply", "--yes")
	if err != nil {
		return err
	}
	return d.check("apply of the same file again, the secret too, leaves every object unchanged: the server compares the secret",
		res.code == 0 && out.all("unchanged"), "exit %d %s %s; diff before it: exit %d %s", res.code, out.statuses(), res.stderr, shown.code, shown.stdout)
}

func (d *declared) roundTrips() error {
	for _, get := range [][]string{
		{"connection", "get", d.conn},
		{"source", "get", d.src},
		{"view", "get", d.view, "--source", d.src},
		{"group", "get", d.group},
		{"serviceaccount", "get", d.sa},
		{"role", "get", d.role, "--kind", "source"},
		{"guardrails", "get", "source/" + d.src},
		{"guardrails", "system", "get"},
		{"settings", "get"},
	} {
		yaml, err := d.must("", append(get, "-o", "yaml")...)
		if err != nil {
			return err
		}
		res, out, err := d.apply(yaml, "apply")
		if err != nil {
			return err
		}
		what := strings.Join(get[:len(get)-1], " ")
		if get[len(get)-1] == "get" {
			what = strings.Join(get, " ")
		}
		if err := d.check(what+" -o yaml, then apply, is unchanged", res.code == 0 && len(out.Items) == 1 && out.all("unchanged"),
			"exit %d %s %s%s", res.code, out.statuses(), res.stdout, res.stderr); err != nil {
			return err
		}
		res, _, err = d.apply(yaml, "diff")
		if err != nil {
			return err
		}
		if err := d.check(what+" -o yaml, then diff, exits 0", res.code == 0, "exit %d %s%s", res.code, res.stdout, res.stderr); err != nil {
			return err
		}
	}
	return nil
}

func (d *declared) change(manifest string) error {
	changed := strings.Replace(manifest, "  name: CLI apply group\n", "  name: CLI apply group, renamed\n", 1)
	res, err := d.cli(changed, d.env, "diff", "-f", "-", "--context", "dev")
	if err != nil {
		return err
	}
	if err := d.check("diff shows the changed field of the changed object and exits 3",
		res.code == 3 && strings.Contains(res.stdout, "~ Group "+d.group) && strings.Contains(res.stdout, "+ name: CLI apply group, renamed"), "exit %d %s%s", res.code, res.stdout, res.stderr); err != nil {
		return err
	}
	refused := strings.Replace(manifest, "    connection: "+d.conn+"\n", "    connection: "+d.conn+"-missing\n", 1)
	res, out, err := d.apply(refused, "diff")
	if err != nil {
		return err
	}
	note := ""
	for _, it := range out.Items {
		if it.Kind == "Source" {
			note = it.Note
		}
	}
	if err := d.check("diff says that the server refused the dry run and why",
		res.code == 3 && strings.Contains(note, "the dry run on the server failed: "), "exit %d %s; note %q", res.code, out.statuses(), note); err != nil {
		return err
	}
	if _, _, err := d.apply(changed, "apply", "--yes"); err != nil {
		return err
	}
	name, err := d.must("", "group", "get", d.group, "--jq", ".data.name")
	if err != nil {
		return err
	}
	return d.check("apply --yes writes the change", name == "CLI apply group, renamed", "got %q", name)
}

func (d *declared) edits() error {
	res, err := d.cli("", map[string]string{"EDITOR": `sed -i 's/timeout: .*/timeout: 17s/'`}, "edit", "guardrails/source/"+d.src, "--context", "dev")
	if err != nil {
		return err
	}
	timeout, err := d.must("", "guardrails", "get", "source/"+d.src, "--jq", ".data.timeout")
	if err != nil {
		return err
	}
	if err := d.check("edit guardrails/source/SLUG writes what the editor changed", res.code == 0 && timeout == "17s", "exit %d %s%s; timeout %q", res.code, res.stdout, res.stderr, timeout); err != nil {
		return err
	}
	editor := "/opt/cli/" + binary + " group update " + d.group + " --name meanwhile --context dev >/dev/null; sed -i 's/ name: .*/ name: Edited/'"
	res, err = d.cli("", map[string]string{"EDITOR": editor}, "edit", "group/"+d.group, "--context", "dev")
	if err != nil {
		return err
	}
	name, err := d.must("", "group", "get", d.group, "--jq", ".data.name")
	if err != nil {
		return err
	}
	if err := d.check("edit fails when the object changed while it was edited, and keeps the change made meanwhile",
		res.code == 1 && strings.Contains(res.stderr, "changed while you edited it") && name == "meanwhile", "exit %d %s%s; name %q", res.code, res.stdout, res.stderr, name); err != nil {
		return err
	}
	res, err = d.cli("", map[string]string{"EDITOR": `sed -i 's/ name: .*/ name: Edited/'`}, "edit", "group/"+d.group, "--context", "dev", "--force")
	if err != nil {
		return err
	}
	name, err = d.must("", "group", "get", d.group, "--jq", ".data.name")
	if err != nil {
		return err
	}
	return d.check("edit --force writes over it", res.code == 0 && name == "Edited", "exit %d %s%s; name %q", res.code, res.stdout, res.stderr, name)
}

func (d *declared) wideRefs() error {
	conn, err := d.must("", "connection", "get", d.conn, "-o", "yaml")
	if err != nil {
		return err
	}
	conn = strings.Replace(conn, "    clickhouse:\n", "    clickhouse:\n        password: {env: CH_PASS}\n", 1)
	env := map[string]string{"CH_PASS": d.readPassword}
	res, err := d.cli(conn, env, "diff", "-f", "-", "--context", "dev")
	if err != nil {
		return err
	}
	if err := d.check("a reference to a variable outside TELESCOPE_SECRET_* is refused", res.code == 2 && strings.Contains(res.stderr, "CH_PASS is not allowed"),
		"exit %d %s%s", res.code, res.stdout, res.stderr); err != nil {
		return err
	}
	const config = "/tmp/cfg/telescope/config.yaml"
	saved, err := dock.Exec(d.ctx, container, nil, "cat", config)
	if err != nil {
		return err
	}
	lines := strings.Split(saved, "\n")
	var wide []string
	for _, l := range lines {
		wide = append(wide, l)
		if strings.TrimSpace(l) == "- name: dev" {
			wide = append(wide, strings.Repeat(" ", strings.Index(l, "-")+2)+`allow-env: ["CH_*"]`)
		}
	}
	if len(wide) == len(lines) {
		return fmt.Errorf("no context dev in %s", saved)
	}
	if _, err := dock.ExecStdin(d.ctx, container, strings.Join(wide, "\n"), "sh", "-c", "cat > "+config); err != nil {
		return err
	}
	defer func() { _, _ = dock.ExecStdin(d.ctx, container, saved, "sh", "-c", "cat > "+config) }()
	res, err = d.cli(conn, env, "diff", "-f", "-", "--context", "dev")
	if err != nil {
		return err
	}
	return d.check("allow-env in the context allows that variable", res.code == 0 && strings.Contains(res.stdout, "{env: CH_PASS}"),
		"exit %d %s%s", res.code, res.stdout, res.stderr)
}
