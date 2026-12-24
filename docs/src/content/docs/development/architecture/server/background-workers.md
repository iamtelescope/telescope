---
title: 'Background workers'
description: 'How a long-running job runs beside or instead of the web server, and how a lease keeps exactly one of them working.'
---

A background worker is a long-running job that is not a request: it runs beside the HTTP server in `serve`, or alone in a process of its own. This page describes the shape all workers share and how to add one.

## The workers

| Name                | What it does                                                                                            | Config key                              | Lease scope                   |
| ------------------- | ------------------------------------------------------------------------------------------------------- | --------------------------------------- | ----------------------------- |
| `kubernetes-poller` | Watches the clusters of every Kubernetes source and keeps their metadata (namespaces, pods) in Postgres | `datasources.kubernetes.workers.poller` | one per source: `source:<id>` |
| `audit-cleaner`     | Once an hour, deletes audit records that are past their retention                                       | `audit.cleaner`                         | one for all: `global`         |

The names are constants in `internal/app/workers.go` (`WorkerKubernetesPoller`, `WorkerAuditCleaner`). `registerWorkers` enters each one in the registry of the `Runtime`.

## The interface and the registry

```go
// internal/background
type Worker interface {
    Name() string
    Run(ctx context.Context) error
}
```

`Run` works until `ctx` is cancelled. `background.Registry` maps a name to a constructor (`Register`, `Names`, `Build`); a worker is built only when a process is about to run it. `Build` with an unknown name returns an error that lists the real names.

`background.InstanceID` is a UUID made when the process starts. It is the owner written into every lease the process takes.

## Config

Each worker has its own block, next to the feature that owns it. There is no shared `background:` section: workers have different failure tolerances, so one shared value would be wrong for some of them.

```yaml
datasources:
  kubernetes:
    workers:
      poller:
        mode: in-process # in-process | external | disabled

audit:
  cleaner:
    mode: in-process
```

Every block decodes into the same Go type, `config.WorkerConfig{Mode}`. `mode` is the only field. Config decoding is strict, so any other key in the block is a startup error.

**One enum, not `enabled` + `mode`.** Two overlapping fields produce combinations nobody can read. Three named states have no invalid pairs.

- `in-process` - `serve` runs the worker. The default, so a single-process install needs no second process.
- `external` - `serve` does not run it. A separate `telescope worker run <name>` process does.
- `disabled` - nobody runs it. `telescope worker run <name>` exits with an error.

**`mode` says who is meant to run the worker; the lease says who does.** Nothing reads `mode` to decide whether the work is happening.

## Where a worker runs

- **In `serve`.** `Application.Run` starts every worker whose mode is `in-process` (`Runtime.inProcessWorkers`), each in its own goroutine. `Application.Shutdown` cancels their context and waits for them until the shutdown deadline.
- **In its own process.** `telescope worker run <name>` builds a `Runtime` - tracing, cipher, store, secret resolver, registry - and no HTTP server, no auth and no embedded UI. It starts the worker whatever `mode` says, except `disabled`: an explicit command wins over the config file, otherwise the external process could not start on the setting that describes it. The name is required; there is no form that starts every worker. One process per worker gives each its own resources and its own restarts.
- `telescope worker list` prints each worker and its mode.

A worker process also starts the ops server when `ops.addr` is set, so it has its own `/metrics` - see [Observability](/development/architecture/server/observability).

The Helm chart has one Deployment. It runs one replica by default, with `maxSurge: 1` and `maxUnavailable: 0`, so an update starts the new pod before the old one stops. Every replica runs the workers in-process and the leases decide which replica does the work. `telescope worker run` is for a setup outside the chart.

## Leases

A worker that must not run twice takes a lease. One row answers both "who owns this work" and "is anyone doing it at all", so there is no separate heartbeat table.

```sql
CREATE TABLE background_lease (
    kind        TEXT NOT NULL,          -- 'kubernetes-poller'
    scope       TEXT NOT NULL,          -- 'source:42'
    owner       TEXT NOT NULL,          -- background.InstanceID
    acquired_at TIMESTAMPTZ NOT NULL,
    renewed_at  TIMESTAMPTZ NOT NULL,
    expires_at  TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (kind, scope)
);
```

The SQL is in `store/postgres/lease.go`; the helper a worker uses is `background.Leases` (`internal/background/lease.go`).

- **Acquire** - `Leases.Acquire(ctx, kind, scope)` runs `INSERT … ON CONFLICT (kind, scope) DO UPDATE … WHERE` the lease has expired or the owner is the same. A returned row means the work belongs to this process; no row means a live owner holds it. The answer is a `*background.Held`.
- **Renew** - `Held` renews on its own ticker: `UPDATE … WHERE kind = $1 AND scope = $2 AND owner = $3 AND expires_at > now()`. Zero rows means the lease is gone. `Held.Lost()` is then closed and the worker must stop that work at once. A renewal that fails with an error is tried again at the next tick; a lease that reaches its local expiry without a renewal is also lost.
- **Release** - `Held.Release` stops the renewal and deletes the row, so a rolling update hands the work over at once and does not wait for the TTL.

Timings are constants: the TTL is 90 seconds (`background.LeaseTTL`), renewal is every 30 seconds, and one renewal call may take 10 seconds at most. The lease survives a short loss of the database, and a dead holder shows up in under two minutes.

The local expiry is counted from the moment the statement is sent, not from the reply. Postgres starts the TTL when it executes the statement, so this puts the round trip inside the margin.

**Keyed by `(kind, scope)`, not by kind alone.** The scope of the poller is a source, so two processes do not fight: they divide the sources between them. A worker with one unit of work uses one scope (`global`).

**Absence is an answer.** No row for a source means nobody collects it, which is what the UI needs to say.

**Why a row and not an advisory lock.** Postgres advisory locks belong to a session, and the store runs on a pool, so the lock would stay with a connection that went back to the pool. A dedicated connection per watched source for the life of the process costs more than a row.

Renewal runs on its own ticker, not inside the work loop of the worker. The reconcile loop of the poller lists sources, resolves connections and parses kubeconfigs, and that can be slow. A lease whose lifetime depends on unrelated work is how a healthy owner loses it.

## Fenced writes

Renewal alone leaves a gap. A holder that stalls past its expiry learns of it only at its next renewal tick or local expiry timer. Until then it could write data that it collected before the stall, over the rows of the new holder.

`store.WithLease(ctx, fence, fn)` closes the gap. It opens a transaction, reads the lease row `FOR SHARE` with `owner = $3 AND expires_at > now()`, and runs `fn` only if the row is there. Otherwise it returns `store.ErrLeaseLost`. The check is made at the moment of the write, and Postgres decides it with one clock. The share lock also makes a takeover wait for a write that is in flight, so the first write of the new holder lands after the last write of the old one.

`Held.Fence()` gives the `store.LeaseFence` to pass. Every write of the poller goes through `WithLease`: the snapshot replace, the batched upserts and deletes, the context state and the removal of stale data. A flush refused with `ErrLeaseLost` ends the flush loop of that context.

## The Kubernetes poller

`kubernetes.Manager` (`internal/domain/datasources/kubernetes/poller_manager.go`) reconciles every 30 seconds (`pollerReconcileInterval`), and at once when a source or a connection is edited:

- It lists the Kubernetes sources and works out what each needs.
- For a source that is not running here, it tries to acquire the lease `kubernetes-poller` / `source:<id>`. Only with the lease does it start the watchers of the source.
- For a source that is gone or whose configuration changed, `stopSourceThen` stops the watchers, deletes the stale data while the lease is still held (fenced by it), and then releases the lease.
- When a lease is lost, the watchers of that source stop.

The collected metadata is read by every process that has a store, not only by the one that collects: `NewRuntime` installs the reader (`kubernetes.SetMetadataCache`).

### What the UI is told

The `metadata-status` response of a Kubernetes source carries the state of the collector, read from the lease of the source:

| `collector` | Meaning                            |
| ----------- | ---------------------------------- |
| `running`   | a lease that has not expired       |
| `stale`     | a lease is present and has expired |
| `absent`    | no lease                           |
| `unknown`   | the lease could not be read        |

`collector_seen_at` is the `renewed_at` of the lease.

`GET /ui/v1/sources/:slug/collection` has the detail behind it: the lease, and for
each context its state, error, row counts and counters. The counters
(`watch_failures`, `write_failures`, `last_event_at` in `k8s_context_state`) are
kept in memory by `pollStats` and added to the row by the next flush of the pods,
under the same lease; a flush that fails puts them back. `DeleteK8sSourceData`
removes the row, so a change of the configuration starts them from zero.

On `stale` and `absent` the explorer serves what is in the database and shows a banner that says how long collection has been down (`CollectorStalled`). It does not block: one background process that fails must not become a full outage of the logs, and a pod list that is five minutes old is mostly correct. The explorer blocks (`MetadataNotReady`) only for a source that has no collected metadata at all.

## The audit cleaner

`auditCleanerWorker` (`internal/app/worker_audit_cleaner.go`) runs once at start and then every hour. A run acquires the lease `audit-cleaner` / `global`, deletes the records past the retention of the `audit` config block, and releases the lease. When another process holds the lease, the run is skipped. Each run is counted with `background.CountRun` (`ok`, `skipped`, `error`), which feeds `telescope_worker_runs_total` and `telescope_worker_last_success_timestamp_seconds`.

## Adding a worker

1. **Write the worker**: a type with `Name()` and `Run(ctx)`. `Run` returns when `ctx` is cancelled. Put the logic in the domain package that owns it and the thin wrapper in `internal/app`, as `k8sPollerWorker` and `auditCleanerWorker` are.
2. **Config**: a `config.WorkerConfig` field in the config block of the feature, its defaults and its validation, and the entry in `config.schema.json`, the config reference and the Helm chart - see [Config and lifecycle](/development/architecture/server/config-and-lifecycle#what-keeps-the-schema-true).
3. **Register it** in `internal/app/workers.go`: a name constant, a line in `registerWorkers` and an entry in `workerConfigs`. `worker run`, `worker list` and `serve` then know it; no new subcommand is needed.
4. **Take a lease** with `background.NewLeases(store, logger).Acquire(ctx, <name>, <scope>)` when the work must not run twice. Choose the scope as the unit that two processes can divide. Stop the work when `Held.Lost()` closes, and release the lease when the work ends.
5. **Fence the writes** with `store.WithLease(ctx, held.Fence(), fn)` when a late write of an old holder would damage the data of the new one.
6. **Count the runs** of a periodic worker with `background.CountRun`.
