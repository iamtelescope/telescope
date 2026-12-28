---
title: Metadata collection
description: How Telescope collects Kubernetes metadata in the background, and how to run the collector as its own process
---

Kubernetes sources do not list pods from the API server when you run a query. A
background worker — the **poller** — watches every context a source can reach and
keeps that cluster's namespaces, pods, workloads and containers in PostgreSQL.
The scope panel, the stream counter and the query planner all read from that
record; only the log fetch itself talks to the API server.

This page describes the collector. For using the result, see
[Reading Kubernetes pod logs](/howto/kubernetes).

## Why it exists

Listing pods per query does not scale in the direction Telescope is used. Opening
the explorer, typing in a filter and watching autocomplete offer namespaces are
all interactive actions. With a listing per action, each of them is a fan-out
across every context of the connection before anything can be shown. A record
that is already there turns all of that into a database query, and leaves the
API server budget for fetching logs.

It also keeps two answers apart: an empty one and an uncollected one. A source
reports itself **not ready** until its first collection lands, rather than
returning nothing and letting you conclude the cluster is empty.

## What it does

One watcher runs per **(source, context)** pair. A reconcile loop wakes every
**30 seconds**, works out which watchers should exist, and starts or stops them
to match. Creating, editing or deleting a source or connection also nudges the
loop, so an edit is picked up without waiting for the next tick.

What is stored per source: namespaces, pods, containers, and one state row per
context. A container is stored with its state and the time its last runs ended:
from this a query knows which logs exist and which ended before its time range.
A deleted pod is removed from the record.

### Workloads

A pod's workload is derived from its own `ownerReferences`. A Deployment is
recovered by trimming the pod-template hash from the owning ReplicaSet's name, so
`api-7d9f8b6c54-xk2p9` is reported under `api` rather than under the ReplicaSet.

A pod with no controller — a bare pod, or one created by hand — has no workload.
It is stored as null and shown as **no workload** in the scope panel, and it is
selectable there like any other workload level.

### Per-context state

Each context a source touches carries one of:

| State      | Meaning                                                                                |
| ---------- | -------------------------------------------------------------------------------------- |
| `cold`     | Known, nothing collected yet                                                           |
| `syncing`  | The initial listing is in progress                                                     |
| `ready`    | Collected and being kept up to date                                                    |
| `degraded` | Was synced, and is now failing — the stored rows are still served, but they are ageing |
| `error`    | Never synced. Usually unreachable, unauthorized, or a bad context in the kubeconfig    |

`degraded` and `error` are the same failure at different times, and the
difference matters: `degraded` means you are looking at old but real data,
`error` means there is nothing to look at. The explorer surfaces pending and
failed contexts, and the source's [Status tab](/ui/source#status) lists the
failure reason per context.

### Configuration changes wipe the cache

The reconcile loop keys each watcher on the configuration that produced its rows:
the kubeconfig, the connection's context filter, and the source's namespace
filter, namespace label/field selectors and pod label/field selectors.

When any of those change, the watcher is stopped, **that source's collected rows
are deleted**, and collection restarts from an empty state. Expect a few seconds
of "not ready" after editing a source.

This is deliberate. A cache that is a mixture of two configurations is worse than
an empty one: it would offer namespaces the new filter excludes, and the only way
to find out would be to run a query. Changing **Max streams** does _not_ wipe
anything — it is not part of the key, because it does not change what was
collected.

## Where it runs

The poller is a background worker, and where it runs is configured under
[`datasources.kubernetes.workers.poller`](/setup/config#datasources):

| Mode         | Meaning                                                                                              |
| ------------ | ---------------------------------------------------------------------------------------------------- |
| `in-process` | `telescope serve` runs it itself. The default — a single-process install needs no extra moving parts |
| `external`   | `serve` does not run it; a separate process is expected to                                           |
| `disabled`   | Nobody runs it. Kubernetes sources will not become ready                                             |

Run it as its own process with:

```bash
telescope worker run kubernetes-poller
```

The command needs the same config file and the same `TELESCOPE_DB_PASSWORD` and
`TELESCOPE_ENCRYPTION_KEY` as the server — it reads connections, so it decrypts
kubeconfigs. It runs until interrupted.

`mode` describes intent and does not gate the command: `worker run` starts the
poller whatever the file says, except `disabled`. That exception aside, a worker
set to `external` could never be started by the external process the setting
describes.

To see what this binary can run and how it is configured:

```bash
telescope worker list
```

### Why run it separately

- **Restarts.** Rolling the web server does not interrupt collection, and a
  collector that needs restarting does not take the UI with it.
- **Resources.** Watching 300 contexts and serving HTTP have very different
  memory profiles; separate processes can be sized and limited separately.
- **Failure isolation.** A poller that dies stops being counted as alive, which
  the UI shows, instead of degrading a process that is also serving requests.

:::caution[Nothing checks that you actually started it]
Setting `mode: external` does not make collection happen — it only stops `serve`
from doing it. If no external process is running, Kubernetes sources will show
their collector as **Not running** and never become ready. The
[Status tab](/ui/source#status) is where to confirm it.
:::

## Two pollers, one source

Collection is claimed through a lease in the database, taken per **source**
rather than per worker. A poller reconciling a source it does not hold the lease
for simply moves on.

That has two consequences worth knowing:

- **Running more than one poller is safe, but it does not divide the work
  evenly.** Each source has exactly one collector writing its rows. A poller
  takes every source whose lease is free, so the first one up can hold them
  all; the others take a source over only when it is let go. One server is the
  recommended setup, and the Helm chart runs one replica by default.
- **A dead poller's sources are picked up automatically.** A lease is valid for
  90 seconds and renewed every 30, so it survives two missed renewals and lapses
  at the third — 90 seconds after the last one that succeeded. The next reconcile
  elsewhere takes it over, and the old holder stops its own workers at the same
  deadline rather than waiting to be told. A server that stops cleanly lets its
  leases go at once, so a rolling update hands its sources over without the
  wait.
- **A poller that lost its lease cannot write.** Every write of collected
  metadata checks the lease in the same transaction. A poller that stalled past
  its lease — a long pause, a node cut off from the cluster — has its writes
  refused and stops, so it never overwrites what the new holder collected.

The lease is also how Telescope knows whether collection is happening at all. A
config flag says where collection is _supposed_ to run, which is a promise that
goes stale the moment the process dies; the lease is written by whoever is
actually doing the work.

## Checking on it

<img src="/_assets/ui/kubernetes_status_light.png" alt="The Status tab of a Kubernetes source" class="shot-light" />
<img src="/_assets/ui/kubernetes_status_dark.png" alt="The Status tab of a Kubernetes source" class="shot-dark" />

A source's **Status** tab shows the collector's state, which process holds the
lease and when it renewed it, and a table of the contexts: the state of each, its
error, and how much was collected. The **Collected** tab lists the pods of the
contexts that are `ready` or `degraded`, and the **Collector** tab the failures of
each context. All three need only `read` on the
source, and none of them asks a cluster. See
[Source status](/ui/source#status).

The counters of the **Collector** tab are in the database, so they are the same
from every replica, and a restart does not reset them. They start from zero when
a change of the configuration deletes the collected data. The
[metrics](/setup/monitoring) of a process count the same failures since that
process started.

The collector state is one of:

| Shown as        | Meaning                                                                                                      |
| --------------- | ------------------------------------------------------------------------------------------------------------ |
| **Running**     | A lease is held and being renewed                                                                            |
| **Stopped**     | A lease exists but has not been renewed — its owner went away                                                |
| **Not running** | No lease at all. Nothing has ever collected this source, or `mode` is `disabled` and nothing else is running |

The explorer shows the same thing, but only to someone running a query and only
while it is wrong. The Status tab is where a collector that has been down for a
day is visible before anybody complains about stale pods.

## Related documentation

- [Reading Kubernetes pod logs](/howto/kubernetes) – using the collected metadata
- [Config file options](/setup/config#datasources) – the `datasources` section
- [Kubernetes source](/ui/source/kubernetes) – per-source settings, including Max streams
