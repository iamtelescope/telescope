package postgres

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/georgysavva/scany/v2/pgxscan"

	"github.com/iamtelescope/telescope/internal/store"
)

const k8sBatchSize = 1000

// A pod row and its container rows are one unit. The upsert skips pods whose
// row_hash is unchanged, which makes a half-applied batch unrepairable by
// retry: the pod committed with its new hash, its containers were deleted, the
// reinsert failed, and re-sending the same pod no longer selects it -- it
// falls out of RETURNING, syncK8sContainers is never reached, and the retry
// reports success over a pod that has lost its containers. Those log streams
// are then undiscoverable until something unrelated changes the pod.
//
// Wrapping each batch means a failure rolls the hash back too, so the next
// attempt sees the pod as changed again and rebuilds its containers.
//
// The snapshot path (ReplaceK8sContextPods) already runs inside its own
// transaction and calls this on the tx-bound store, where beginning another
// one is not supported -- there the caller owns atomicity and the batches join
// its transaction.
func (s *Store) UpsertK8sPods(ctx context.Context, sourceID int64, kctx string, pods []store.K8sPod) error {
	for start := 0; start < len(pods); start += k8sBatchSize {
		end := min(start+k8sBatchSize, len(pods))
		batch := pods[start:end]

		if s.pool == nil {
			if err := s.upsertK8sPodBatch(ctx, sourceID, kctx, batch); err != nil {
				return err
			}
			continue
		}
		if err := s.WithTx(ctx, func(tx store.Store) error {
			return tx.(*Store).upsertK8sPodBatch(ctx, sourceID, kctx, batch)
		}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) upsertK8sPodBatch(ctx context.Context, sourceID int64, kctx string, pods []store.K8sPod) error {
	if len(pods) == 0 {
		return nil
	}
	n := len(pods)
	namespaces := make([]string, n)
	names := make([]string, n)
	phases := make([]string, n)
	nodes := make([]string, n)
	startedAt := make([]*time.Time, n)
	labels := make([]string, n)
	annotations := make([]string, n)
	hashes := make([][]byte, n)
	workloadKinds := make([]*string, n)
	workloadNames := make([]*string, n)
	for i, p := range pods {
		namespaces[i] = p.Namespace
		names[i] = p.Name
		phases[i] = p.Phase
		nodes[i] = p.Node
		startedAt[i] = p.StartedAt
		labels[i] = jsonOrEmptyObject(p.Labels)
		annotations[i] = jsonOrEmptyObject(p.Annotations)
		hashes[i] = p.RowHash
		workloadKinds[i] = p.WorkloadKind
		workloadNames[i] = p.WorkloadName
	}

	var changed []store.K8sPodKey
	err := pgxscan.Select(ctx, s.q, &changed, `
		INSERT INTO k8s_pod (
			source_id, context, namespace, name, phase, node,
			started_at, labels, annotations, row_hash,
			workload_kind, workload_name, seen_at
		)
		SELECT $1, $2, u.namespace, u.name, u.phase, u.node,
		       u.started_at, u.labels::jsonb, u.annotations::jsonb, u.row_hash,
		       u.workload_kind, u.workload_name, now()
		FROM unnest(
			$3::text[], $4::text[], $5::text[], $6::text[],
			$7::timestamptz[], $8::text[], $9::text[], $10::bytea[],
			$11::text[], $12::text[]
		) AS u(namespace, name, phase, node, started_at, labels, annotations, row_hash,
		       workload_kind, workload_name)
		ON CONFLICT (source_id, context, namespace, name) DO UPDATE SET
			phase         = EXCLUDED.phase,
			node          = EXCLUDED.node,
			started_at    = EXCLUDED.started_at,
			labels        = EXCLUDED.labels,
			annotations   = EXCLUDED.annotations,
			row_hash      = EXCLUDED.row_hash,
			workload_kind = EXCLUDED.workload_kind,
			workload_name = EXCLUDED.workload_name,
			seen_at       = now()
		WHERE k8s_pod.row_hash IS DISTINCT FROM EXCLUDED.row_hash
		RETURNING namespace, name`,
		sourceID, kctx, namespaces, names, phases, nodes,
		startedAt, labels, annotations, hashes, workloadKinds, workloadNames)
	if err != nil {
		return mapErr(err)
	}
	if len(changed) == 0 {
		return nil
	}
	return s.syncK8sContainers(ctx, sourceID, kctx, changed, pods)
}

func (s *Store) syncK8sContainers(ctx context.Context, sourceID int64, kctx string, changed []store.K8sPodKey, pods []store.K8sPod) error {
	changedSet := make(map[store.K8sPodKey]struct{}, len(changed))
	for _, k := range changed {
		changedSet[k] = struct{}{}
	}

	chNamespaces := make([]string, 0, len(changed))
	chPods := make([]string, 0, len(changed))
	for _, k := range changed {
		chNamespaces = append(chNamespaces, k.Namespace)
		chPods = append(chPods, k.Name)
	}
	if _, err := s.q.Exec(ctx, `
		DELETE FROM k8s_container
		WHERE source_id = $1 AND context = $2
		  AND (namespace, pod) IN (SELECT * FROM unnest($3::text[], $4::text[]))`,
		sourceID, kctx, chNamespaces, chPods); err != nil {
		return mapErr(err)
	}

	var cns, cpods, cnames, cstates []string
	var cfinished, cprevious []*time.Time
	for _, p := range pods {
		if _, ok := changedSet[store.K8sPodKey{Namespace: p.Namespace, Name: p.Name}]; !ok {
			continue
		}
		for _, c := range p.Containers {
			cns = append(cns, p.Namespace)
			cpods = append(cpods, p.Name)
			cnames = append(cnames, c.Name)
			cstates = append(cstates, c.State)
			cfinished = append(cfinished, c.FinishedAt)
			cprevious = append(cprevious, c.PreviousFinishedAt)
		}
	}
	if len(cnames) == 0 {
		return nil
	}
	if _, err := s.q.Exec(ctx, `
		INSERT INTO k8s_container (source_id, context, namespace, pod, name,
			state, finished_at, previous_finished_at)
		SELECT $1, $2, u.namespace, u.pod, u.name, u.state, u.finished_at, u.previous_finished_at
		FROM unnest($3::text[], $4::text[], $5::text[], $6::text[], $7::timestamptz[], $8::timestamptz[])
			AS u(namespace, pod, name, state, finished_at, previous_finished_at)
		ON CONFLICT DO NOTHING`,
		sourceID, kctx, cns, cpods, cnames, cstates, cfinished, cprevious); err != nil {
		return mapErr(err)
	}
	return nil
}

func (s *Store) DeleteK8sPods(ctx context.Context, sourceID int64, kctx string, keys []store.K8sPodKey) error {
	if len(keys) == 0 {
		return nil
	}
	namespaces := make([]string, len(keys))
	names := make([]string, len(keys))
	for i, k := range keys {
		namespaces[i] = k.Namespace
		names[i] = k.Name
	}
	if _, err := s.q.Exec(ctx, `
		DELETE FROM k8s_pod
		WHERE source_id = $1 AND context = $2
		  AND (namespace, name) IN (SELECT * FROM unnest($3::text[], $4::text[]))`,
		sourceID, kctx, namespaces, names); err != nil {
		return mapErr(err)
	}
	return nil
}

func (s *Store) ReplaceK8sContextPods(ctx context.Context, sourceID int64, kctx string, pods []store.K8sPod) error {
	return s.WithTx(ctx, func(tx store.Store) error {
		ps := tx.(*Store)
		if err := ps.UpsertK8sPods(ctx, sourceID, kctx, pods); err != nil {
			return err
		}
		namespaces := make([]string, len(pods))
		names := make([]string, len(pods))
		for i, p := range pods {
			namespaces[i] = p.Namespace
			names[i] = p.Name
		}
		_, err := ps.q.Exec(ctx, `
			DELETE FROM k8s_pod
			WHERE source_id = $1 AND context = $2
			  AND (namespace, name) NOT IN (SELECT * FROM unnest($3::text[], $4::text[]))`,
			sourceID, kctx, namespaces, names)
		return mapErr(err)
	})
}

func (s *Store) ReplaceK8sContextNamespaces(ctx context.Context, sourceID int64, kctx string, names []string) error {
	return s.WithTx(ctx, func(tx store.Store) error {
		ps := tx.(*Store)
		if _, err := ps.q.Exec(ctx, `
			INSERT INTO k8s_namespace (source_id, context, name)
			SELECT $1, $2, u.name FROM unnest($3::text[]) AS u(name)
			ON CONFLICT DO NOTHING`, sourceID, kctx, names); err != nil {
			return mapErr(err)
		}
		_, err := ps.q.Exec(ctx, `
			DELETE FROM k8s_namespace
			WHERE source_id = $1 AND context = $2 AND name <> ALL($3::text[])`,
			sourceID, kctx, names)
		return mapErr(err)
	})
}

func (s *Store) UpsertK8sNamespaces(ctx context.Context, sourceID int64, kctx string, names []string) error {
	if len(names) == 0 {
		return nil
	}
	_, err := s.q.Exec(ctx, `
		INSERT INTO k8s_namespace (source_id, context, name)
		SELECT $1, $2, u.name FROM unnest($3::text[]) AS u(name)
		ON CONFLICT DO NOTHING`, sourceID, kctx, names)
	return mapErr(err)
}

func (s *Store) DeleteK8sNamespaces(ctx context.Context, sourceID int64, kctx string, names []string) error {
	if len(names) == 0 {
		return nil
	}
	_, err := s.q.Exec(ctx, `
		DELETE FROM k8s_namespace
		WHERE source_id = $1 AND context = $2 AND name = ANY($3::text[])`,
		sourceID, kctx, names)
	return mapErr(err)
}

func (s *Store) ListK8sNamespaces(ctx context.Context, sourceID int64, contexts []string) ([]store.K8sNamespaceRecord, error) {
	var rows []store.K8sNamespaceRecord
	if err := pgxscan.Select(ctx, s.q, &rows, `
		SELECT context, name FROM k8s_namespace
		WHERE source_id = $1
		  AND (COALESCE(cardinality($2::text[]), 0) = 0 OR context = ANY($2::text[]))
		ORDER BY context, name`, sourceID, contexts); err != nil {
		return nil, mapErr(err)
	}
	return rows, nil
}

func (s *Store) UpsertK8sContextState(ctx context.Context, st store.K8sContextState) error {
	_, err := s.q.Exec(ctx, `
		INSERT INTO k8s_context_state (source_id, context, state, synced_at, error, generation)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (source_id, context) DO UPDATE SET
			state      = EXCLUDED.state,
			synced_at  = COALESCE(EXCLUDED.synced_at, k8s_context_state.synced_at),
			error      = EXCLUDED.error,
			generation = EXCLUDED.generation`,
		st.SourceID, st.Context, st.State, st.SyncedAt, st.Error, st.Generation)
	return mapErr(err)
}

func (s *Store) ListK8sContextStates(ctx context.Context, sourceID int64) ([]store.K8sContextState, error) {
	var rows []store.K8sContextState
	if err := pgxscan.Select(ctx, s.q, &rows, `
		SELECT source_id, context, state, synced_at, error, generation,
		       watch_failures, write_failures, last_event_at
		FROM k8s_context_state WHERE source_id = $1 ORDER BY context`, sourceID); err != nil {
		return nil, mapErr(err)
	}
	return rows, nil
}

func (s *Store) AddK8sContextCounters(ctx context.Context, sourceID int64, kctx string, add store.K8sCollectorCounters) error {
	_, err := s.q.Exec(ctx, `
		UPDATE k8s_context_state SET
			watch_failures = watch_failures + $3,
			write_failures = write_failures + $4,
			last_event_at  = GREATEST(last_event_at, $5::timestamptz)
		WHERE source_id = $1 AND context = $2`,
		sourceID, kctx, add.WatchFailures, add.WriteFailures, add.LastEventAt)
	return mapErr(err)
}

func (s *Store) CountK8sContexts(ctx context.Context, sourceID int64) ([]store.K8sContextCounts, error) {
	var rows []store.K8sContextCounts
	if err := pgxscan.Select(ctx, s.q, &rows, `
		SELECT st.context,
		       COALESCE(ns.total, 0)::int AS namespaces,
		       COALESCE(p.total, 0)::int  AS pods,
		       COALESCE(c.total, 0)::int  AS containers
		FROM k8s_context_state st
		LEFT JOIN (
			SELECT context, count(*) AS total
			FROM k8s_namespace WHERE source_id = $1 GROUP BY context
		) ns ON ns.context = st.context
		LEFT JOIN (
			SELECT p.context, count(*) AS total
			FROM k8s_pod p
			JOIN k8s_namespace n
			  ON n.source_id = p.source_id AND n.context = p.context AND n.name = p.namespace
			WHERE p.source_id = $1 GROUP BY p.context
		) p ON p.context = st.context
		LEFT JOIN (
			SELECT c.context, count(*) AS total
			FROM k8s_container c
			JOIN k8s_namespace n
			  ON n.source_id = c.source_id AND n.context = c.context AND n.name = c.namespace
			WHERE c.source_id = $1 GROUP BY c.context
		) c ON c.context = st.context
		WHERE st.source_id = $1
		ORDER BY st.context`, sourceID); err != nil {
		return nil, mapErr(err)
	}
	return rows, nil
}

var k8sPodSortColumns = map[store.K8sPodSort]string{
	store.K8sPodSortContext:   "p.context",
	store.K8sPodSortNamespace: "p.namespace",
	store.K8sPodSortPod:       "p.name",
	store.K8sPodSortPhase:     "p.phase",
	store.K8sPodSortNode:      "p.node",
	store.K8sPodSortWorkload:  "COALESCE(p.workload_name, '')",
}

func (s *Store) ListK8sPodsPage(ctx context.Context, in store.K8sPodListParams) ([]store.K8sPodListRow, int, error) {
	if len(in.Contexts) == 0 {
		return []store.K8sPodListRow{}, 0, nil
	}
	var args sqlArgs
	from := `
		FROM k8s_pod p
		JOIN k8s_namespace n
		  ON n.source_id = p.source_id AND n.context = p.context AND n.name = p.namespace` +
		whereSQL(
			"p.source_id = "+args.add(in.SourceID),
			"p.context = ANY("+args.add(in.Contexts)+"::text[])",
			searchClause(&args, in.Search, "p.context", "p.namespace", "p.name", "p.phase", "p.node", "p.workload_name"),
		)

	var total int
	if err := s.q.QueryRow(ctx, `SELECT count(*)`+from, args...).Scan(&total); err != nil {
		return nil, 0, mapErr(err)
	}
	if total == 0 {
		return []store.K8sPodListRow{}, 0, nil
	}
	column, ok := k8sPodSortColumns[in.Sort]
	if !ok {
		column = "p.context"
	}
	query := `
		SELECT p.context, p.namespace, p.name AS pod, p.phase, p.node,
		       COALESCE(p.workload_kind, '') AS workload_kind,
		       COALESCE(p.workload_name, '') AS workload` +
		from + orderSQL("", column, in.Desc, "p.context, p.namespace, p.name") + windowSQL(&args, in.Window)
	rows := []store.K8sPodListRow{}
	if err := pgxscan.Select(ctx, s.q, &rows, query, args...); err != nil {
		return nil, 0, mapErr(err)
	}
	return rows, total, nil
}

func (s *Store) DeleteK8sSourceData(ctx context.Context, sourceID int64) error {
	for _, q := range []string{
		`DELETE FROM k8s_pod WHERE source_id = $1`,
		`DELETE FROM k8s_namespace WHERE source_id = $1`,
		`DELETE FROM k8s_context_state WHERE source_id = $1`,
	} {
		if _, err := s.q.Exec(ctx, q, sourceID); err != nil {
			return mapErr(err)
		}
	}
	return nil
}

func jsonOrEmptyObject(raw []byte) string {
	if len(raw) == 0 || string(raw) == "null" {
		return "{}"
	}
	return string(raw)
}

func scopeArgs(p store.K8sMatchParams) []any {
	ctxs := make([]string, len(p.ScopePaths))
	nss := make([]string, len(p.ScopePaths))
	wls := make([]string, len(p.ScopePaths))
	conts := make([]string, len(p.ScopePaths))
	for i, path := range p.ScopePaths {
		ctxs[i], nss[i], wls[i], conts[i] = path.Context, path.Namespace, path.Workload, path.Container
	}
	return []any{p.SourceID, p.Contexts, ctxs, nss, wls, conts}
}

const k8sMatchFrom = `
	FROM k8s_pod p
	JOIN k8s_namespace n
	       ON n.source_id = p.source_id AND n.context = p.context AND n.name = p.namespace
	JOIN k8s_container c
	       ON c.source_id = p.source_id AND c.context = p.context
	      AND c.namespace = p.namespace AND c.pod = p.name
	WHERE p.source_id = $1
	  AND (COALESCE(cardinality($2::text[]), 0) = 0 OR p.context = ANY($2::text[]))
	  AND (
	      COALESCE(cardinality($3::text[]), 0) = 0
	      OR EXISTS (
	          SELECT 1
	          FROM unnest($3::text[], $4::text[], $5::text[], $6::text[])
	               AS sel(ctx, ns, workload, container)
	          WHERE (sel.ctx = '*'       OR sel.ctx = p.context)
	            AND (sel.ns = '*'        OR sel.ns = p.namespace)
	            AND (sel.workload = '*'  OR sel.workload = COALESCE(p.workload_name, ''))
	            AND (sel.container = '*' OR sel.container = c.name)
	      )
	  )`

func (s *Store) MatchK8sPodContainers(ctx context.Context, p store.K8sMatchParams) ([]store.K8sPodContainer, store.K8sMatchSummary, error) {
	filter := ""
	if p.FilterSQL != "" {
		filter = "\n  AND (" + p.FilterSQL + ")"
	}

	var summary store.K8sMatchSummary
	err := pgxscan.Get(ctx, s.q, &summary, `
		SELECT count(*)::int AS containers,
		       count(DISTINCT (p.context, p.namespace, p.name))::int AS pods`+
		k8sMatchFrom+filter,
		scopeArgs(p)...)
	if err != nil {
		return nil, store.K8sMatchSummary{}, mapErr(err)
	}

	query := `
		SELECT p.context, p.namespace, p.name AS pod, c.name AS container,
		       p.phase, p.node, p.labels, p.annotations,
		       p.workload_kind, p.workload_name,
		       c.state, c.finished_at, c.previous_finished_at` +
		k8sMatchFrom + filter + `
		ORDER BY p.context, p.namespace, p.name, c.name`
	args := scopeArgs(p)
	if p.Limit > 0 {
		args = append(args, p.Limit)
		query += fmt.Sprintf(" LIMIT $%d", len(args))
	}
	if p.Offset > 0 {
		args = append(args, p.Offset)
		query += fmt.Sprintf(" OFFSET $%d", len(args))
	}

	var rows []store.K8sPodContainer
	if err := pgxscan.Select(ctx, s.q, &rows, query, args...); err != nil {
		return nil, store.K8sMatchSummary{}, mapErr(err)
	}
	return rows, summary, nil
}

func (s *Store) DistinctK8sJSONKeys(ctx context.Context, p store.K8sMatchParams, identifier, prefix string, limit int) ([]string, error) {
	filter := ""
	if p.FilterSQL != "" {
		filter = "\n  AND (" + p.FilterSQL + ")"
	}
	var keys []string
	err := pgxscan.Select(ctx, s.q, &keys, `
		SELECT DISTINCT k AS value`+
		strings.Replace(k8sMatchFrom, "\tWHERE p.source_id = $1",
			"\tCROSS JOIN LATERAL jsonb_object_keys("+identifier+") AS k\n\tWHERE p.source_id = $1", 1)+filter+`
		  AND jsonb_typeof(`+identifier+`) = 'object'
		  AND ($7 = '' OR k ILIKE '%' || $7 || '%')
		ORDER BY value
		LIMIT $8`,
		append(scopeArgs(p), prefix, limit)...)
	if err != nil {
		return nil, mapErr(err)
	}
	return keys, nil
}

func (s *Store) K8sScopeRows(ctx context.Context, p store.K8sMatchParams) ([]store.K8sScopeRow, error) {
	filter := ""
	if p.FilterSQL != "" {
		filter = "\n  AND (" + p.FilterSQL + ")"
	}
	var rows []store.K8sScopeRow
	err := pgxscan.Select(ctx, s.q, &rows, `
		SELECT p.context, p.namespace, p.workload_kind, p.workload_name,
		       count(DISTINCT p.name)::int AS pods,
		       count(*)::int               AS containers,
		       array_agg(DISTINCT c.name)  AS container_names`+
		k8sMatchFrom+filter+`
		GROUP BY p.context, p.namespace, p.workload_kind, p.workload_name
		ORDER BY p.context, p.namespace, p.workload_name
		LIMIT $7`,
		append(scopeArgs(p), store.K8sScopeRowLimit)...)
	if err != nil {
		return nil, mapErr(err)
	}
	return rows, nil
}

func (s *Store) K8sScopePage(ctx context.Context, p store.K8sMatchParams, level store.K8sScopeLevel) ([]store.K8sScopeRow, int, error) {
	filter := ""
	if p.FilterSQL != "" {
		filter = "\n  AND (" + p.FilterSQL + ")"
	}
	columns, group := "p.context, p.namespace, p.workload_kind, p.workload_name, array_agg(DISTINCT c.name) AS container_names",
		"p.context, p.namespace, p.workload_name, p.workload_kind"
	switch level {
	case store.K8sScopeNamespace:
		columns, group = "p.context, p.namespace", "p.context, p.namespace"
	case store.K8sScopeContext:
		columns, group = "p.context", "p.context"
	}

	var total int
	if err := s.q.QueryRow(ctx, `SELECT count(*) FROM (SELECT 1`+k8sMatchFrom+filter+`
		GROUP BY `+group+`) entries`, scopeArgs(p)...).Scan(&total); err != nil {
		return nil, 0, mapErr(err)
	}
	var rows []store.K8sScopeRow
	err := pgxscan.Select(ctx, s.q, &rows, `
		SELECT `+columns+`,
		       count(DISTINCT (p.namespace, p.name))::int AS pods,
		       count(*)::int                              AS containers`+
		k8sMatchFrom+filter+`
		GROUP BY `+group+`
		ORDER BY `+group+`
		LIMIT $7 OFFSET $8`,
		append(scopeArgs(p), p.Limit, p.Offset)...)
	if err != nil {
		return nil, 0, mapErr(err)
	}
	return rows, total, nil
}
