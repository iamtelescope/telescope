package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/iamtelescope/telescope-e2e/internal/ch"
	"github.com/iamtelescope/telescope-e2e/internal/dock"
	clipb "github.com/iamtelescope/telescope-e2e/tasks/cli"
)

const logMarker = "cli-e2e line"

type logs struct {
	*resources
	in    *clipb.Input
	table string
	next  int
}

func (r *run) readLogs(in *clipb.Input) error {
	x := &logs{resources: &resources{run: r, suffix: fmt.Sprint(time.Now().UnixNano() % 1_000_000)}, in: in}
	src, tbl, chc := in.GetSource(), in.GetSource().GetTable(), in.GetClickhouse()
	if chc.GetHost() == "" || tbl == "" {
		return fmt.Errorf("the ClickHouse dependency is missing")
	}
	short := "cli_logs_" + x.suffix
	x.table = src.GetDatabase() + "." + short
	admin := func(q string) error {
		_, err := ch.Exec(r.ctx, chc.GetHost(), int(chc.GetHttpPort()), "default", "", q)
		return err
	}
	if err := admin(fmt.Sprintf("CREATE TABLE %s AS %s.%s", x.table, src.GetDatabase(), tbl)); err != nil {
		return fmt.Errorf("create %s: %w", x.table, err)
	}
	defer func() { _ = admin("DROP TABLE IF EXISTS " + x.table) }()

	slug := "cli-logs-" + x.suffix
	if err := x.source(slug, short); err != nil {
		return err
	}
	defer func() { _, _ = x.dev("", "source", "delete", slug, "--yes") }()
	if err := x.write(3, -3*time.Minute); err != nil {
		return err
	}
	if err := x.query(slug); err != nil {
		return err
	}
	if err := x.counts(slug); err != nil {
		return err
	}
	if err := x.rowFilter(slug); err != nil {
		return err
	}
	return x.tail(slug)
}

func (x *logs) rowFilter(slug string) error {
	total := func(filter string) (string, error) {
		if _, err := x.must("", "source", "update", slug, "--row-filter", filter); err != nil {
			return "", err
		}
		return x.must("", append([]string{"logs", "histogram", slug, "--since", "10m", "--jq", ".data.total"}, logQuery[:2]...)...)
	}
	got, err := total("Body LIKE '% 2'")
	if err != nil {
		return err
	}
	if err := x.check("source update --row-filter narrows what the source gives", got == "1", "got %q", got); err != nil {
		return err
	}
	if got, err = total(""); err != nil {
		return err
	}
	return x.check("an empty --row-filter removes it", got == "3", "got %q", got)
}

func (x *logs) write(n int, offset time.Duration) error {
	base := time.Now().UTC().Add(offset)
	values := make([]string, 0, 2*n)
	for i := range n {
		ts := base.Add(time.Duration(i) * time.Second)
		values = append(values,
			fmt.Sprintf("(fromUnixTimestamp64Nano(toInt64(%d)), 'cli', 'INFO', 9, '%s %d')", ts.UnixNano(), logMarker, x.next),
			fmt.Sprintf("(fromUnixTimestamp64Nano(toInt64(%d)), 'cli-other', 'INFO', 9, 'other %d')", ts.Add(500*time.Millisecond).UnixNano(), x.next),
		)
		x.next++
	}
	q := fmt.Sprintf("INSERT INTO %s (Timestamp, ServiceName, SeverityText, SeverityNumber, Body) VALUES %s", x.table, strings.Join(values, ", "))
	src := x.in.GetSource()
	_, err := ch.Exec(x.ctx, x.in.GetClickhouse().GetHost(), int(x.in.GetClickhouse().GetHttpPort()), src.GetWriteUsername(), src.GetWritePassword(), q)
	return err
}

func (x *logs) source(slug, table string) error {
	from, err := x.must("", "source", "list", "--all", "--jq",
		fmt.Sprintf(`[.data.items[] | select(.clickhouse.database == %q and .clickhouse.table == %q) | .slug][0] // empty`, x.in.GetSource().GetDatabase(), x.in.GetSource().GetTable()))
	if err != nil {
		return err
	}
	if from == "" {
		return fmt.Errorf("no source over the seeded table")
	}
	manifest, err := x.must("", "source", "get", from, "-o", "yaml")
	if err != nil {
		return err
	}
	lines := strings.Split(manifest, "\n")
	for i, l := range lines {
		switch {
		case strings.HasPrefix(l, "    slug: "):
			lines[i] = "    slug: " + slug
		case strings.HasPrefix(l, "    name: "):
			lines[i] = "    name: CLI logs " + x.suffix
		case strings.HasPrefix(l, "        table: "):
			lines[i] = "        table: " + table
		}
	}
	_, err = x.must(strings.Join(lines, "\n"), "source", "create", "-f", "-")
	return err
}

var logQuery = []string{"-q", `ServiceName = "cli"`, "--columns", "Timestamp, Body, ServiceName"}

type logsPage struct {
	Columns []struct {
		Name string `json:"name"`
	} `json:"columns"`
	Items []struct {
		LogTime string         `json:"log_time"`
		Values  map[string]any `json:"values"`
	} `json:"items"`
	Truncated bool `json:"truncated"`
}

func (p logsPage) bodies() []string {
	var out []string
	for _, it := range p.Items {
		out = append(out, fmt.Sprint(it.Values["Body"]))
	}
	return out
}

func (x *logs) page(args ...string) (logsPage, envelope, error) {
	res, err := x.dev("", args...)
	if err != nil {
		return logsPage{}, envelope{}, err
	}
	var p logsPage
	env, err := parse(res.stdout, &p)
	if err != nil {
		return p, env, err
	}
	if res.code != 0 {
		return p, env, fmt.Errorf("telescopectl %s: exit %d: %s%s", strings.Join(args, " "), res.code, res.stdout, res.stderr)
	}
	return p, env, nil
}

func (x *logs) query(slug string) error {
	args := append([]string{"logs", "query", slug, "--since", "10m", "-o", "json"}, logQuery...)
	all, _, err := x.page(args...)
	if err != nil {
		return err
	}
	want := []string{logMarker + " 2", logMarker + " 1", logMarker + " 0"}
	if err := x.check("logs query reads the rows of the filter, newest first, with the columns asked for",
		strings.Join(all.bodies(), "|") == strings.Join(want, "|") && len(all.Columns) == 3 && !all.Truncated, "got %v %+v", all.bodies(), all.Columns); err != nil {
		return err
	}
	first, env, err := x.page(append(args, "--limit", "2")...)
	if err != nil {
		return err
	}
	if err := x.check("a page shorter than the window says so and gives the command of the next page",
		len(first.Items) == 2 && first.Truncated && len(env.Next) == 1 && env.Next[0][0] == "telescopectl", "got %v, next %v", first.bodies(), env.Next); err != nil {
		return err
	}
	rest, _, err := x.page(env.Next[0][1:]...)
	if err != nil {
		return err
	}
	if err := x.check("the next page has the rest of the window", strings.Join(rest.bodies(), "|") == logMarker+" 0", "got %v", rest.bodies()); err != nil {
		return err
	}
	link, err := x.must("", append([]string{"logs", "query", slug, "--since", "10m", "--url"}, logQuery...)...)
	if err != nil {
		return err
	}
	if err := x.check("--url gives the same query in the web interface", strings.HasPrefix(link, server+"/explore/logs/"+slug+"?") &&
		strings.Contains(link, "from=now-600s") && strings.Contains(link, "query=ServiceName"), "got %q", link); err != nil {
		return err
	}
	csv, err := x.must("", append([]string{"logs", "export", slug, "--since", "10m", "--format", "csv", "--page-size", "1"}, logQuery...)...)
	if err != nil {
		return err
	}
	lines := strings.Split(csv, "\n")
	return x.check("logs export writes every page as CSV, a page per row here", len(lines) == 4 && lines[0] == "log_time,Timestamp,Body,ServiceName" &&
		strings.Contains(lines[3], logMarker+" 0"), "got %q", csv)
}

func (x *logs) counts(slug string) error {
	total, err := x.must("", append([]string{"logs", "histogram", slug, "--since", "10m", "--jq", ".data.total"}, logQuery[:2]...)...)
	if err != nil {
		return err
	}
	if err := x.check("logs histogram counts the rows of the filter", total == "3", "got %q", total); err != nil {
		return err
	}
	values, err := x.must("", "logs", "values", slug, "ServiceName", "--since", "10m", "--search", "cli", "-o", "name")
	if err != nil {
		return err
	}
	if err := x.check("logs values offers the values of a column", strings.Contains("\n"+values+"\n", "\ncli\n"), "got %q", values); err != nil {
		return err
	}
	res, err := x.dev("", "logs", "validate", slug, "-q", "NoSuchColumn = 1", "-o", "json")
	if err != nil {
		return err
	}
	return x.check("logs validate fails on an unknown column and names it", res.code == 1 && strings.Contains(res.stdout, "NoSuchColumn"), "exit %d %s", res.code, res.stdout)
}

func (x *logs) tail(slug string) error {
	args := []string{"exec", "-e", "XDG_CONFIG_HOME=/tmp/cfg", container, "/opt/cli/" + binary,
		"logs", "tail", slug, "--context", "dev", "--from", "now-5m", "-o", "ndjson"}
	args = append(args, logQuery...)
	cmd := exec.CommandContext(x.ctx, "docker", args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	defer func() { _ = cmd.Process.Kill() }()
	rows := make(chan string, 64)
	go func() {
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			rows <- sc.Text()
		}
		close(rows)
	}()
	var got []string
	wrote := false
	deadline := time.After(45 * time.Second)
	for len(got) < 5 {
		select {
		case line, ok := <-rows:
			if !ok {
				return fmt.Errorf("logs tail ended after %v: %s", got, stderr.String())
			}
			var row struct {
				Values map[string]any `json:"values"`
			}
			if err := json.Unmarshal([]byte(line), &row); err != nil {
				return fmt.Errorf("logs tail printed a line that is not JSON: %q", line)
			}
			got = append(got, fmt.Sprint(row.Values["Body"]))
			if len(got) == 3 && !wrote {
				if err := x.write(2, 0); err != nil {
					return err
				}
				wrote = true
			}
		case <-deadline:
			return fmt.Errorf("logs tail gave %v in 45s: %s", got, stderr.String())
		}
	}
	want := []string{logMarker + " 0", logMarker + " 1", logMarker + " 2", logMarker + " 3", logMarker + " 4"}
	if err := x.check("logs tail gives the rows of the window, oldest first, then the rows written while it follows",
		strings.Join(got, "|") == strings.Join(want, "|"), "got %v", got); err != nil {
		return err
	}
	if _, err := dock.Exec(x.ctx, container, nil, "pkill", "-INT", "-f", "logs tail"); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return x.check("Ctrl-C ends logs tail with success", err == nil, "%v: %s", err, stderr.String())
	case <-time.After(15 * time.Second):
		return fmt.Errorf("logs tail did not end after Ctrl-C")
	}
}
