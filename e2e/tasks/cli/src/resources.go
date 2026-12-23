package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/iamtelescope/telescope-e2e/internal/dock"
)

type resources struct {
	*run
	readUser     string
	readPassword string
	suffix       string
}

func (r *resources) dev(stdin string, args ...string) (result, error) {
	return r.cli(stdin, nil, append(args, "--context", "dev")...)
}

func (r *resources) must(stdin string, args ...string) (string, error) {
	res, err := r.dev(stdin, args...)
	if err != nil {
		return "", err
	}
	if res.code != 0 {
		return "", fmt.Errorf("telescopectl %s: exit %d: %s%s", strings.Join(args, " "), res.code, res.stdout, res.stderr)
	}
	return strings.TrimSpace(res.stdout), nil
}

func (r *run) manageResources(readUser, readPassword string) error {
	x := &resources{run: r, readUser: readUser, readPassword: readPassword, suffix: fmt.Sprint(time.Now().UnixNano() % 1_000_000)}
	conn, src, sa := "cli-conn-"+x.suffix, "cli-src-"+x.suffix, "cli-sa-"+x.suffix
	defer func() {
		for _, args := range [][]string{
			{"serviceaccount", "delete", sa, "--yes"},
			{"source", "delete", src, "--yes"},
			{"connection", "delete", conn, "--yes"},
		} {
			_, _ = x.dev("", args...)
		}
	}()
	if err := x.connection(conn); err != nil {
		return err
	}
	if err := x.sourceFromAManifest(conn, src); err != nil {
		return err
	}
	if err := x.robot(src, sa); err != nil {
		return err
	}
	if err := x.audited(conn); err != nil {
		return err
	}
	for _, args := range [][]string{
		{"serviceaccount", "delete", sa},
		{"source", "delete", src},
		{"connection", "delete", conn},
	} {
		res, err := x.dev("", append(args, "-o", "json")...)
		if err != nil {
			return err
		}
		if err := r.check(strings.Join(args[:2], " ")+" without --yes asks for a confirmation and deletes nothing", res.code == 5, "exit %d %s", res.code, res.stdout); err != nil {
			return err
		}
		if _, err := x.must("", append(args, "--yes")...); err != nil {
			return err
		}
		res, err = x.dev("", args[0], "get", args[2], "-o", "json")
		if err != nil {
			return err
		}
		env, _ := parse(res.stdout, nil)
		if err := r.check(strings.Join(args[:2], " ")+" --yes deletes it", res.code == 1 && env.Error != nil && env.Error.Code == "not_found", "exit %d %s", res.code, res.stdout); err != nil {
			return err
		}
	}
	return nil
}

func (x *resources) connection(conn string) error {
	create := []string{"connection", "create", conn, "--kind", "clickhouse", "--name", "CLI " + x.suffix,
		"--host", "telescope-e2e-clickhouse", "--port", "8123", "--user", x.readUser, "--ssl=false", "--verify=false", "-o", "json"}
	stdin := ""
	if x.readPassword != "" {
		create = append(create, "--password-stdin")
		stdin = x.readPassword + "\n"
	}
	out, err := x.must(stdin, create...)
	if err != nil {
		return err
	}
	var made struct {
		Clickhouse struct {
			PasswordSet bool `json:"password_set"`
		} `json:"clickhouse"`
	}
	if _, err := parse(out, &made); err != nil {
		return err
	}
	if err := x.check("a connection made with the password from stdin keeps the password and never prints it",
		made.Clickhouse.PasswordSet == (x.readPassword != "") && (x.readPassword == "" || x.readPassword == x.readUser || !strings.Contains(out, `"`+x.readPassword+`"`)) && !strings.Contains(out, `"password": "`), "got %.400s", out); err != nil {
		return err
	}
	if _, err := x.must("", "connection", "test", conn); err != nil {
		return fmt.Errorf("the saved connection does not reach ClickHouse: %w", err)
	}
	dbs, err := x.must("", "connection", "databases", conn, "-o", "name")
	if err != nil {
		return err
	}
	if err := x.check("connection test passes and connection databases lists the e2e database", strings.Contains("\n"+dbs+"\n", "\nlogs\n"), "got %q", dbs); err != nil {
		return err
	}

	dry := "cli-dry-" + x.suffix
	res, err := x.dev("", "connection", "create", dry, "--kind", "clickhouse", "--name", "Dry", "--host", "telescope-e2e-clickhouse", "--port", "8123",
		"--user", x.readUser, "--ssl=false", "--verify=false", "--password-file", "/nonexistent/password", "--dry-run", "-o", "json")
	if err != nil {
		return err
	}
	if err := x.check("--dry-run passes on the server without reading the password file", res.code == 0, "exit %d %s%s", res.code, res.stdout, res.stderr); err != nil {
		return err
	}
	res, err = x.dev("", "connection", "get", dry, "-o", "json")
	if err != nil {
		return err
	}
	if err := x.check("--dry-run saved nothing", res.code == 1 && strings.Contains(res.stdout, `"not_found"`), "exit %d %s", res.code, res.stdout); err != nil {
		return err
	}

	manifest, err := x.must("", "connection", "get", conn, "-o", "yaml")
	if err != nil {
		return err
	}
	if err := x.check("get -o yaml gives a manifest without server fields or secrets",
		strings.HasPrefix(manifest, "apiVersion: telescope/v1\nkind: Connection\n") && !strings.Contains(manifest, "etag") && !strings.Contains(manifest, "password"),
		"got %s", manifest); err != nil {
		return err
	}
	changed := strings.Replace(manifest, "spec:\n", "spec:\n    description: from a manifest\n", 1)
	if _, err := x.must(changed, "connection", "update", conn, "-f", "-"); err != nil {
		return err
	}
	desc, err := x.must("", "connection", "get", conn, "--jq", ".data.description")
	if err != nil {
		return err
	}
	if _, err := x.must("", "connection", "test", conn); err != nil {
		return fmt.Errorf("the update from a manifest without the password lost it: %w", err)
	}
	return x.check("update -f changes the connection and keeps its password", desc == "from a manifest", "got %q", desc)
}

func (x *resources) sourceFromAManifest(conn, src string) error {
	from, err := x.must("", "source", "list", "--all", "--jq", "[.data.items[] | select(.clickhouse) | .slug][0] // empty")
	if err != nil {
		return err
	}
	if from == "" {
		return fmt.Errorf("no ClickHouse source to copy")
	}
	manifest, err := x.must("", "source", "get", from, "-o", "yaml")
	if err != nil {
		return err
	}
	lines := strings.Split(manifest, "\n")
	for i, l := range lines {
		switch {
		case strings.HasPrefix(l, "    slug: "):
			lines[i] = "    slug: " + src
		case strings.HasPrefix(l, "    connection: "):
			lines[i] = "    connection: " + conn
		case strings.HasPrefix(l, "    name: "):
			lines[i] = "    name: CLI source " + x.suffix
		}
	}
	out, err := x.must(strings.Join(lines, "\n"), "source", "create", "-f", "-", "-o", "json")
	if err != nil {
		return err
	}
	var made struct {
		Slug       string `json:"slug"`
		Connection string `json:"connection"`
		Clickhouse struct {
			Columns []json.RawMessage `json:"columns"`
		} `json:"clickhouse"`
	}
	if _, err := parse(out, &made); err != nil {
		return err
	}
	return x.check("a source from the manifest of another, with its columns, is created on the new connection",
		made.Slug == src && made.Connection == conn && len(made.Clickhouse.Columns) > 0, "got %.400s", out)
}

func (x *resources) robot(src, sa string) error {
	if _, err := x.must("", "serviceaccount", "create", sa, "--description", "made by telescopectl"); err != nil {
		return err
	}
	if _, err := x.must("", "binding", "create", "--resource", "source/"+src, "--subject", "service-account/"+sa, "--role", "tlsc-viewer"); err != nil {
		return err
	}
	res, err := x.dev("", "sa", "token", "create", sa, "--name", "e2e", "--mode", "full", "-o", "json")
	if err != nil {
		return err
	}
	count, err := x.must("", "sa", "token", "list", sa, "--jq", ".data.items | length")
	if err != nil {
		return err
	}
	if err := x.check("a key without --secret-file or --show-secret is refused before it is made", res.code == 2 && count == "0", "exit %d, %s keys", res.code, count); err != nil {
		return err
	}
	out, err := x.must("", "sa", "token", "create", sa, "--name", "e2e", "--mode", "full", "--secret-file", "/tmp/sa.key", "-o", "json")
	if err != nil {
		return err
	}
	raw, err := dock.Exec(x.ctx, container, nil, "cat", "/tmp/sa.key")
	if err != nil {
		return err
	}
	mode, err := dock.Exec(x.ctx, container, nil, "stat", "-c", "%a", "/tmp/sa.key")
	if err != nil {
		return err
	}
	key := strings.TrimSpace(string(raw))
	if err := x.check("--secret-file writes the key to a file only its owner reads, and the answer names the file",
		strings.HasPrefix(key, "tlsc_") && strings.TrimSpace(string(mode)) == "600" && strings.Contains(out, `"secret_file": "/tmp/sa.key"`) && !strings.Contains(out, key),
		"mode %q, answer %.300s", mode, out); err != nil {
		return err
	}
	who, err := x.cli("", map[string]string{"TELESCOPE_TOKEN": key}, "whoami", "--context", "dev", "--jq", ".data.name")
	if err != nil {
		return err
	}
	seen, err := x.cli("", map[string]string{"TELESCOPE_TOKEN": key}, "source", "list", "--context", "dev", "-o", "name")
	if err != nil {
		return err
	}
	return x.check("the key works for the service account and shows only the source its role is on",
		strings.TrimSpace(who.stdout) == sa && strings.TrimSpace(seen.stdout) == src, "whoami %q %s, sources %q %s", who.stdout, who.stderr, seen.stdout, seen.stderr)
}

func (x *resources) audited(conn string) error {
	out, err := x.must("", "audit", "list", "--since", "1h", "--filter", fmt.Sprintf("action='connection.create' and target_slug='%s'", conn),
		"--jq", "[.data.items[].user_agent] | join(\",\")")
	if err != nil {
		return err
	}
	return x.check("audit list shows the connection was made through telescopectl", strings.HasPrefix(out, "telescopectl/"), "got %q", out)
}
