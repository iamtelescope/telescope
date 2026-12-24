package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/iamtelescope/telescope-e2e/internal/dock"
	postgrescontainerpb "github.com/iamtelescope/telescope-e2e/tasks/postgres_container"
)

const kubernetesSourceSlug = "k8s-data-pipeline"

// The owner of the lease the fixture holds. Any value that is not the id of a
// running server works: the server only takes a lease that is its own or has
// expired.
const fixtureLeaseOwner = "docs-fixture"

/*
 * A kubeconfig that parses and points at nothing.
 *
 * It has to parse: the scope panel takes its list of contexts from the
 * kubeconfig, not from the database. The hosts are under .invalid, which never
 * resolves, so the collector of the server fails at DNS and no request leaves
 * the stand.
 */
var kubeContexts = []string{"prod-eu-west-1", "prod-us-east-1", "staging-eu-west-1"}

var demoKubeconfig = buildKubeconfig()

func buildKubeconfig() string {
	var b strings.Builder
	b.WriteString("apiVersion: v1\nkind: Config\ncurrent-context: " + kubeContexts[0] + "\nclusters:\n")
	for _, c := range kubeContexts {
		fmt.Fprintf(&b, "  - name: %s\n    cluster:\n      server: https://%s.k8s.invalid:6443\n", c, c)
	}
	b.WriteString("users:\n  - name: telescope\n    user:\n      token: not-a-real-token\ncontexts:\n")
	for _, c := range kubeContexts {
		fmt.Fprintf(&b, "  - name: %s\n    context:\n      cluster: %s\n      user: telescope\n", c, c)
	}
	return b.String()
}

type workload struct {
	namespace  string
	kind       string
	name       string
	replicas   int
	containers []string
}

// Named like a fleet somebody runs, because these names are photographed.
var fleet = []workload{
	{"payments", "Deployment", "payments-api", 3, []string{"api", "istio-proxy"}},
	{"payments", "Deployment", "payments-worker", 2, []string{"worker"}},
	{"payments", "StatefulSet", "payments-redis", 1, []string{"redis"}},
	{"checkout", "Deployment", "checkout-api", 3, []string{"api", "istio-proxy"}},
	{"checkout", "Deployment", "cart", 2, []string{"cart"}},
	{"data-pipeline", "Deployment", "airflow-scheduler", 1, []string{"scheduler"}},
	{"data-pipeline", "StatefulSet", "airflow-worker", 3, []string{"worker", "log-shipper"}},
	{"data-pipeline", "CronJob", "spark-nightly", 1, []string{"driver"}},
	{"ingress-nginx", "DaemonSet", "ingress-nginx-controller", 3, []string{"controller"}},
	{"monitoring", "StatefulSet", "prometheus", 2, []string{"prometheus", "config-reloader"}},
}

func psql(ctx context.Context, pg *postgrescontainerpb.Output, sql string) (string, error) {
	user, db := pg.GetUser(), pg.GetDatabase()
	if user == "" {
		user = "telescope"
	}
	if db == "" {
		db = "telescope"
	}
	return dock.ExecStdin(ctx, pg.GetContainerName(), sql,
		"psql", "-U", user, "-d", db, "-v", "ON_ERROR_STOP=1", "-q", "-At")
}

func quote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

/*
 * Fills the metadata tables of the Kubernetes demo source.
 *
 * The server only shows this metadata when every context has a state row whose
 * generation matches the configuration of the source. That value is a hash the
 * server computes, so it is not rebuilt here: the collector of the server
 * writes the state rows itself when it starts (and fails, because the clusters
 * do not resolve), and this task waits for them and keeps their generation.
 *
 * Then it takes the lease of the collector away. From that moment the server
 * can write nothing for this source -- every write of the collector is fenced
 * by the lease -- and the rows below stay as they are.
 */
func seedKubernetesMetadata(ctx context.Context, pg *postgrescontainerpb.Output, slug string) error {
	if pg.GetContainerName() == "" {
		return fmt.Errorf("postgres dependency missing")
	}

	out, err := psql(ctx, pg, "SELECT id FROM sources WHERE slug = "+quote(slug))
	if err != nil {
		return err
	}
	id, err := strconv.ParseInt(strings.TrimSpace(out), 10, 64)
	if err != nil {
		return fmt.Errorf("source %s: no id (%q)", slug, out)
	}

	deadline := time.Now().Add(90 * time.Second)
	for {
		out, err := psql(ctx, pg, fmt.Sprintf(
			"SELECT count(*) FROM k8s_context_state WHERE source_id = %d AND generation <> ''", id))
		if err != nil {
			return err
		}
		if strings.TrimSpace(out) == strconv.Itoa(len(kubeContexts)) {
			break
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the collector wrote a state row for %s of %d contexts", strings.TrimSpace(out), len(kubeContexts))
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}

	var b strings.Builder
	b.WriteString("BEGIN;\n")
	fmt.Fprintf(&b, `INSERT INTO background_lease (kind, scope, owner, acquired_at, renewed_at, expires_at)
VALUES ('kubernetes-poller', 'source:%d', %s, now(), now(), now() + interval '1 day')
ON CONFLICT (kind, scope) DO UPDATE
SET owner = EXCLUDED.owner, renewed_at = EXCLUDED.renewed_at, expires_at = EXCLUDED.expires_at;
`, id, quote(fixtureLeaseOwner))
	fmt.Fprintf(&b, "UPDATE k8s_context_state SET state = 'ready', error = '', synced_at = now(), watch_failures = 0, write_failures = 0, last_event_at = now() WHERE source_id = %d;\n", id)
	fmt.Fprintf(&b, "DELETE FROM k8s_pod WHERE source_id = %d;\nDELETE FROM k8s_namespace WHERE source_id = %d;\n", id, id)

	for ci, kctx := range kubeContexts {
		seen := map[string]bool{}
		for wi, w := range fleet {
			// Staging runs a smaller copy of production.
			replicas := w.replicas
			if strings.HasPrefix(kctx, "staging") && replicas > 1 {
				replicas = 1
			}
			if !seen[w.namespace] {
				seen[w.namespace] = true
				fmt.Fprintf(&b, "INSERT INTO k8s_namespace (source_id, context, name) VALUES (%d, %s, %s);\n",
					id, quote(kctx), quote(w.namespace))
			}
			for r := 0; r < replicas; r++ {
				pod := podName(w, ci, wi, r)
				labels := fmt.Sprintf(`{"app.kubernetes.io/name": "%s", "team": "%s"}`, w.name, w.namespace)
				fmt.Fprintf(&b, `INSERT INTO k8s_pod (source_id, context, namespace, name, phase, node, started_at, labels, row_hash, workload_kind, workload_name)
VALUES (%d, %s, %s, %s, 'Running', %s, now() - interval '%d hours', %s::jsonb, decode(md5(%s), 'hex'), %s, %s);
`, id, quote(kctx), quote(w.namespace), quote(pod), quote(fmt.Sprintf("ip-10-%d-%d-%d", ci, wi, 10+r)),
					3+wi*7+r, quote(labels), quote(kctx+pod), quote(w.kind), quote(w.name))
				for _, c := range w.containers {
					fmt.Fprintf(&b, "INSERT INTO k8s_container (source_id, context, namespace, pod, name) VALUES (%d, %s, %s, %s, %s);\n",
						id, quote(kctx), quote(w.namespace), quote(pod), quote(c))
				}
			}
		}
	}
	b.WriteString("COMMIT;\n")
	if _, err := psql(ctx, pg, b.String()); err != nil {
		return err
	}

	// Read back after the collector had time for one more write: a count taken
	// from the statements above would still be reported if the server had
	// swept the rows away.
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(3 * time.Second):
	}
	out, err = psql(ctx, pg, fmt.Sprintf(`SELECT
  (SELECT count(*) FROM k8s_context_state WHERE source_id = %[1]d AND state = 'ready') || ' ' ||
  (SELECT count(*) FROM k8s_pod WHERE source_id = %[1]d) || ' ' ||
  (SELECT owner FROM background_lease WHERE kind = 'kubernetes-poller' AND scope = 'source:%[1]d')`, id))
	if err != nil {
		return err
	}
	parts := strings.Fields(out)
	if len(parts) != 3 || parts[0] != strconv.Itoa(len(kubeContexts)) || parts[1] == "0" || parts[2] != fixtureLeaseOwner {
		return fmt.Errorf("the seeded metadata did not stay: ready contexts, pods, lease owner = %q", out)
	}
	return nil
}

const podSuffix = "bcdfghjklmnpqrstvwxz2456789"

func podName(w workload, ci, wi, r int) string {
	switch w.kind {
	case "StatefulSet":
		return fmt.Sprintf("%s-%d", w.name, r)
	case "DaemonSet":
		return fmt.Sprintf("%s-%s", w.name, suffix(ci*131+wi*17+r*7, 5))
	case "CronJob":
		return fmt.Sprintf("%s-2912%d-%s", w.name, 4400+ci, suffix(ci*53+wi*11+r, 5))
	default:
		return fmt.Sprintf("%s-%s-%s", w.name, suffix(wi*97+ci*13, 9), suffix(ci*31+wi*19+r*23, 5))
	}
}

func suffix(seed, n int) string {
	out := make([]byte, n)
	x := uint32(seed)*2654435761 + 12345
	for i := range out {
		x = x*1664525 + 1013904223
		out[i] = podSuffix[int(x>>16)%len(podSuffix)]
	}
	return string(out)
}
