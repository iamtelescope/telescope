---
title: How to read Kubernetes pod logs in Telescope?
description: Learn how to query and analyze logs from Kubernetes pods and containers
---

This guide explains how to query and analyze logs from Kubernetes pods and containers in Telescope.

## Setup

Before querying logs, you need to:

1. [Create a Kubernetes connection](/ui/connection/kubernetes)
2. [Create a Kubernetes source](/ui/source/kubernetes)

## Querying Kubernetes logs

### How it works

Navigate to **Logs** → **Your Source** to open the [explorer](/ui/explorer) for the desired logs.

Since the Kubernetes API only supports querying logs for specific pods, Telescope needs to get a list of pods before fetching logs. Here's how it works:

1. **Collect metadata**: a background poller keeps a record of the pods, namespaces and workloads each context holds. A source is not ready until that first collection lands for every context it touches — until then the explorer says so rather than returning an empty result.

2. **Execute query**: once the source is ready, press **Execute** to fetch logs. With nothing selected Telescope reads every pod in every namespace across every context the connection allows. This might return more data than you need.

### Narrowing queries

To read less than everything:

#### Scope selection

<img src="/_assets/ui/kubernetes_scope_light.png" alt="The scope panel of a Kubernetes source" class="shot-light" />
<img src="/_assets/ui/kubernetes_scope_dark.png" alt="The scope panel of a Kubernetes source" class="shot-dark" />

Press **Scope** to open the scope panel, which browses what the source actually
contains as four linked columns: context → namespace → workload → container.
Clicking a row narrows the columns to its right; ticking its checkbox selects it.

The two actions are separate on purpose. A click on a row only _focuses_ it:
you look inside one namespace while a different one stays selected. A click on
the focused row removes the focus, and the columns show everything again. The
containers column is the last one and has nothing to narrow, so there a click
on a row selects it. The number at the end of each row is how many log streams
the row holds.

A checkbox with a dash means that something below the row is selected, but not
the whole row. Ticking a row replaces what was selected below it: a namespace
ticked after two of its workloads means the whole namespace.

A selection is a set of whole paths, written
`context:namespace:workload:container`, with `*` for a level that was not
narrowed — `prod-eu:payments:*:*` is "everything in the payments namespace of
prod-eu". Because a path is whole, "namespace `default` of context A" cannot
also admit namespace `default` of context B.

A path always has four parts. It is read from the right, because a context name
can contain colons: in `arn:aws:eks:eu-west-1:1234:cluster/prod:payments:*:*`
the last three parts are the namespace, the workload and the container, and the
rest is the context.

`*` stays a live wildcard: a pod that appears later under a selected path is
read by the next query without touching the selection.

Selecting nothing means everything the connection allows. The strip below the
columns shows the selected paths as chips, each with a cross that removes it;
with nothing selected it shows one grey `*:*:*:*` chip.

Each column has its own filter box, and the workloads column additionally has a
kind multiselect — Deployment, StatefulSet, DaemonSet, Job, and any custom kinds
the source holds. The kind list offers every kind in the source rather than only
those in the branch currently in view, so a chosen kind cannot vanish from under
the selection.

Workloads are grouped by kind: Deployments, StatefulSets and DaemonSets first,
custom kinds after them, Jobs last. A cluster that runs CronJobs keeps one Job
for each run, and this order keeps them below the workloads you usually look
for. A pod without a controller is under **No workload**.

Nothing in the panel takes effect until you press **Apply**. Ticks, the container
filter and the column filters are all a draft: **Cancel**, or a click outside the
panel, discards them, and **Reset** clears the whole thing. The stream table and
the counter in the panel header preview the _draft_, while the counter beside the
**Scope** button shows what is actually applied — so the two differ exactly when
there is something to apply.

#### Container filtering

The scope panel answers "which branch of the fleet". For properties no list can
enumerate, the **Containers** field beside it takes a FlyQL expression, ANDed
with the selection:

| Field         | Meaning                                           |
| ------------- | ------------------------------------------------- |
| `container`   | Container name                                    |
| `pod`         | Pod name                                          |
| `status`      | Pod status (`Running`, `Pending`, …)              |
| `node`        | Node hosting the pod                              |
| `workload`    | Owning workload name; `null` for a bare pod       |
| `labels`      | Pod labels, addressed as `labels.<key>`           |
| `annotations` | Pod annotations, addressed as `annotations.<key>` |

For example, `container != "istio-proxy" and labels.app = "api"`.

`container` is worth singling out. Kubernetes serves logs one stream per
container, not per pod, so filtering containers is the most direct way to reduce
how much a query does — excluding a service-mesh sidecar can halve the work
without hiding a single pod. The scope panel's last column does the same thing
by selection rather than by expression.

:::note[Filters resolve against collected metadata]
The expression is evaluated in PostgreSQL against the metadata Telescope
collects in the background, not against live pod objects fetched per query. That
is what makes it fast, and it is why the field list above is exactly what can be
matched: paths outside it, such as `spec.containers.image`, are rejected rather
than silently matching nothing.
:::

#### Preview the streams

The lower half of the scope panel lists the log streams the current selection
resolves to — one row per container, with the context, namespace, workload and
pod it belongs to. It is paged, 15 rows to a page, and the counter in the panel
header always describes the whole match rather than the page, so the real
fan-out is visible before the query runs. The same counter sits beside the
**Scope** button.

The **Labels** and **Annotations** cells show a number. Click it to see the
keys and values of that pod.

A label with a warning sign appears beside the counter in two cases. It is
yellow when the selection holds more than 10 pods: each container is one
connection to the cluster. It is red when the selection holds more streams than
the source's [Max streams](/ui/source/kubernetes), because the server refuses
such a query unless a condition in the query narrows it.

#### Saved views

You can save the scope selection as a saved view and reuse it later without reconfiguring each time.

### Executing the query

After setting up all filters, press **Execute** to fetch logs. For Kubernetes sources, Telescope:

1. Uses a single query to fetch both graph data and log data
2. Fetches all logs in the desired time range, from the containers of the scope that the query can match
3. Sorts the logs
4. Strips the list by the configured limit
5. Returns the results to the frontend

:::caution
Kubernetes sources can potentially return large amounts of log data. Use time ranges and pod filters carefully to avoid overwhelming the system.

Logs are buffered in memory with no overall byte ceiling. Telescope reads
everything the window returns before it sorts and cuts to the row limit, so a
small limit does not bound how much is read. A wide time range, a very long log
line or a hostile log producer can exhaust the memory of the Telescope process,
and that takes it away from every user at once. Keep time ranges narrow, cap
concurrent requests, and give the pod or container a memory limit so the
damage is a restart rather than a stalled host.
:::

### Which logs can be read

Telescope reads what `kubectl logs` can read at that moment. Kubernetes keeps
logs as files on the node of the pod, not in the cluster, and removes them on
its own schedule.

| Log                                                 | Read by Telescope                                                                        |
| --------------------------------------------------- | ---------------------------------------------------------------------------------------- |
| A running container                                 | Yes                                                                                      |
| Init containers, sidecars and ephemeral containers  | Yes. Each is a stream of its own                                                         |
| A finished container, for example of a Job          | Yes, while the pod object exists                                                         |
| The run before the last restart (`kubectl logs -p`) | Yes, when it ended inside the time range. Its lines come before those of the current run |
| Earlier runs                                        | No                                                                                       |
| Files that the kubelet has already rotated          | No. By default a file rotates at 10 MiB, and only the newest one can be read             |
| A deleted pod                                       | No. This includes a pod of a StatefulSet that was replaced under the same name           |

A container that finished before the start of the time range is not read, so a
completed init container costs no request. It still counts against
[Max streams](/ui/source/kubernetes).

When a pod is deleted while a query runs, the answer is marked as partial and
names the pod.

To keep the logs of deleted pods, collect them into a database such as
ClickHouse and read them from there.

## Available columns

See the [list of available columns](/ui/source/kubernetes#step-2-columns) in the Kubernetes source configuration guide.

## Performance considerations

### Concurrent requests

The **Max concurrent requests** setting of the [Kubernetes connection](/ui/connection/kubernetes) controls parallelism per-context when fetching logs from multiple pods. Higher values provide faster results but increase cluster API load.

Adjust this value based on:

- Cluster size and number of pods typically queried
- Kubernetes API server capacity
- Network latency between Telescope and cluster

### Collected metadata

Telescope does not list pods per query. A background poller watches each context
the connection allows and keeps its namespaces, pods, workloads and containers in
PostgreSQL; the scope panel, the stream counter and the query itself all read
from that record. Only the log fetch itself goes to the Kubernetes API.

This is why a source reports itself unready until the first collection lands: an
empty scope panel would otherwise be indistinguishable from a cluster with
nothing in it. A newly created pod appears once the watch delivers it, which is
normally within seconds.

Editing a source's namespace or pod selectors, or the connection's context
filter, discards that source's collected rows and re-collects from scratch —
a few seconds of "not ready" — so the record can never be a mixture of two
configurations. Changing **Max streams** does not.

The collector runs inside `telescope serve` by default and can be moved to its
own process. If a source is stuck unready, or its pods look stale, its
**Status** tab says whether anything is collecting it at all. See
[Metadata collection](/concepts/metadata-collection).

## Best practices

1. **Narrow containers, not just pods**: one container is one apiserver request, so excluding sidecars is the cheapest saving available
2. **Check the counter before executing**: the stream count on the **Scope** button is how many connections a run opens when the query has no condition on a container column; above the source's [Max streams](/ui/source/kubernetes) ceiling the query is refused, and the explorer says so before you press Execute. A condition in the query on `context`, `namespace`, `pod`, `container`, `node`, `status`, `labels` or `annotations` lowers the number: only the containers that it can match are read
3. **Time ranges**: Keep time ranges reasonable (e.g., last 30 minutes, last hour)
   - Large time ranges can overload the Kubernetes API and Telescope backend
   - For historical log analysis, consider scraping logs to a ClickHouse database instead
4. **Connection reuse**: Share one Kubernetes connection across multiple sources
5. **Concurrency tuning**: Adjust **Max concurrent requests** based on cluster size and query patterns

## Related documentation

- [Kubernetes connection](/concepts/connection#kubernetes-connection)
- [Kubernetes source](/concepts/source#kubernetes-source)
- [Metadata collection](/concepts/metadata-collection) – the background poller behind the scope panel
- [Querying](/concepts/querying)
