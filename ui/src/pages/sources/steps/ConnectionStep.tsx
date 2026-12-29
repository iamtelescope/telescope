import { useEffect, useMemo, useState } from 'react'
import { Link as RouterLink } from 'react-router-dom'
import {
    Alert,
    Button,
    Flex,
    NumberInput,
    SegmentedRadioGroup,
    Select,
    Skeleton,
    Text,
    TextArea,
    TextInput,
} from '@gravity-ui/uikit'
import { ListUl } from '@gravity-ui/icons'

import { listConnectionDatabases, listConnectionTables, listConnections, type ConnectionKind } from '@/api/connections'
import type { SourceType } from '@/api/sources'
import { REMOTE_SEARCH_LIMIT, useRemoteSearch } from '@/app/useRemoteSearch'
import { renderWithLoadMore } from '@/components/common/LoadMoreRow'
import { FlyqlFilterField } from '@/components/form/FlyqlFilterField'
import { FormField } from '@/components/form/FormField'
import { KindBadge } from '@/pages/connections/KindIcon'
import {
    DEFAULT_GRAPH_PARALLEL_QUERIES,
    DEFAULT_GRAPH_WINDOW_SECONDS,
    DEFAULT_MAX_STREAMS,
    GRAPH_WINDOWS,
    graphWindowText,
    isTableKind,
    MAX_GRAPH_PARALLEL_QUERIES,
    type SourceDraft,
} from '../sourceDraft'
import { SourceTypeBadge } from '../SourceTypeBadge'
import { NamePicker } from './NamePicker'
import type { NamespacePreviewState } from '../useNamespacePreview'
import type { StepErrors } from './types'

/**
 * What a namespace exposes to the filter.
 *
 * The server runs this expression over the WHOLE Namespace object as the API
 * returns it (objToMap in the kubernetes datasource marshals it to JSON), so
 * every key is nested -- the name is `metadata.name`, not `name`. Suggesting the
 * flat keys sent people to filters that silently matched nothing and reported
 * "No namespaces found matching the filters".
 *
 * Nested rather than dotted strings so the editor can resolve each segment and
 * offer the children as you type through them.
 */
const NAMESPACE_SCHEMA = {
    metadata: {
        type: 'jsonstring',
        children: {
            // `autocomplete` even with no values: without it the editor reports
            // "autocompletion is disabled for this column" on every value.
            name: { type: 'string', autocomplete: true },
            labels: { type: 'jsonstring', autocomplete: true },
            annotations: { type: 'jsonstring', autocomplete: true },
            creationTimestamp: { type: 'string', autocomplete: true },
        },
    },
    status: {
        type: 'jsonstring',
        children: {
            phase: { type: 'string', autocomplete: true, values: ['Active', 'Terminating'] },
        },
    },
}

/** The least the step needs to show a connection and bind the source to it. */
export interface ConnectionChoice {
    slug: string
    name: string
    kind: ConnectionKind
}

interface ConnectionStepProps {
    draft: SourceDraft
    onChange: (patch: Partial<SourceDraft>) => void
    /**
     * The connection the draft is bound to, kept by the wizard: the options
     * hold only the current matches, and the pick must stay nameable when it
     * is not among them.
     */
    selected: ConnectionChoice | null
    onSelect: (choice: ConnectionChoice) => void
    errors: StepErrors
    /** Editing: the connection's kind is fixed, so only same-kind options show. */
    editing: boolean
    /** Editing a source whose connection the caller cannot read: left empty, it stays. */
    hidden: boolean
    namespaces: NamespacePreviewState
}

export function ConnectionStep({
    draft,
    onChange,
    selected,
    onSelect,
    errors,
    editing,
    hidden,
    namespaces,
}: ConnectionStepProps) {
    // Changing kind mid-edit would invalidate every column below, so on edit the
    // list is narrowed to connections of the same kind.
    const kind = editing && draft.kind ? (draft.kind as ConnectionKind) : undefined

    // Only connections a source may be bound to: the server refuses the rest on
    // save, so offering them would only defer the error. Fetched a page at a
    // time as the list is scrolled, and searched by what is typed.
    const search = useRemoteSearch(
        async (q, offset, signal) => {
            const r = await listConnections({ q, offset, access: 'use', kind, limit: REMOTE_SEARCH_LIMIT }, signal)
            return r.result && r.data
                ? {
                      items: r.data.items.map((c) => ({ slug: c.slug, name: c.name, kind: c.kind })),
                      total: r.data.total,
                  }
                : null
        },
        [kind],
        (c) => c.slug,
    )
    const matches = search.items

    /**
     * Whether the caller can bind to anything at all -- known from the first
     * unfiltered answer. Without it an empty search result and "you have no
     * connections" would look identical. A failed answer says nothing either
     * way, so it shows the control rather than the warning.
     */
    const [anyUsable, setAnyUsable] = useState<boolean | null>(null)
    useEffect(() => {
        if (!search.loading && search.filter.trim() === '') {
            setAnyUsable(search.failed || search.total > 0)
        }
    }, [search.loading, search.filter, search.failed, search.total])

    const options = useMemo(() => {
        const rows = matches
        // The current pick stays selectable even when the search hides it --
        // Select draws nothing for a value with no matching option.
        const withSelected = selected && !rows.some((c) => c.slug === selected.slug) ? [selected, ...rows] : rows
        return withSelected.map((c) => ({ value: c.slug, content: c.name, data: { kind: c.kind, name: c.name } }))
    }, [matches, selected])

    const selectConnection = (slug: string) => {
        const chosen = search.find(slug) ?? (selected && selected.slug === slug ? selected : undefined)
        if (!chosen) {
            return
        }
        onSelect(chosen)
        // A different kind means a different target shape; clear what no longer
        // applies rather than smuggling stale values into the payload.
        const kindChanged = chosen.kind !== draft.kind
        onChange({
            connectionSlug: chosen.slug,
            kind: chosen.kind,
            ...(kindChanged
                ? {
                      catalog: 'default_catalog',
                      database: '',
                      table: '',
                      settings: '',
                      orderBy: '',
                      rowFilter: '',
                      graphWindowSeconds: DEFAULT_GRAPH_WINDOW_SECONDS,
                      graphParallelQueries: DEFAULT_GRAPH_PARALLEL_QUERIES,
                      namespaceLabelSelector: '',
                      namespaceFieldSelector: '',
                      namespace: '',
                      columns: [],
                      sourceType: 'logs' as const,
                      scope: [],
                  }
                : {}),
        })
    }

    const catalog = draft.kind === 'starrocks' ? draft.catalog.trim() : undefined

    // The label is known before the list is, so the skeleton carries it and only
    // the control itself is a placeholder.
    if (anyUsable === null) {
        return (
            <Flex direction="column" gap="spacing-5">
                <FormField label="Connection" required>
                    {() => <Skeleton style={{ height: 28 }} />}
                </FormField>
            </Flex>
        )
    }

    if (!anyUsable && !selected) {
        return (
            <Alert
                theme="warning"
                title="No connections available"
                message={
                    <Flex direction="column" gap="spacing-1">
                        <Text variant="body-1">A source reads through a connection, and you have none yet.</Text>
                        <RouterLink to="/connections/-/new">Create a connection</RouterLink>
                        <RouterLink to="/connections">Or request access to an existing one</RouterLink>
                    </Flex>
                }
            />
        )
    }

    return (
        <Flex direction="column" gap="spacing-5">
            <FormField label="Connection" error={errors.connection} required>
                {() => (
                    <Select
                        qa="source-connection"
                        value={draft.connectionSlug ? [draft.connectionSlug] : []}
                        onUpdate={(v) => selectConnection(v[0] ?? '')}
                        options={search.withMore(options)}
                        placeholder={hidden ? 'Unchanged (you cannot see this connection)' : 'Select a connection…'}
                        {...search.selectProps}
                        filterPlaceholder="Search…"
                        width="max"
                        renderOption={renderWithLoadMore(search, (option) => (
                            <KindBadge kind={String(option.data?.kind)} label={String(option.data?.name)} />
                        ))}
                        renderSelectedOptions={([option]) =>
                            option && <KindBadge kind={String(option.data?.kind)} label={String(option.data?.name)} />
                        }
                    />
                )}
            </FormField>

            {editing && (
                <Text variant="body-1" color="secondary">
                    Only {draft.kind} connections are listed: changing the kind would invalidate this source's columns.
                </Text>
            )}

            {isTableKind(draft.kind) && (
                <Flex direction="column" gap="spacing-1">
                    <FormField label="Type" error={errors.type} required>
                        {() => (
                            <SegmentedRadioGroup<SourceType>
                                qa="source-type"
                                value={draft.sourceType}
                                onUpdate={(v) => onChange({ sourceType: v })}
                                disabled={editing}
                            >
                                <SegmentedRadioGroup.Option value="logs">
                                    <SourceTypeBadge type="logs" />
                                </SegmentedRadioGroup.Option>
                                <SegmentedRadioGroup.Option value="generic">
                                    <SourceTypeBadge type="generic" />
                                </SegmentedRadioGroup.Option>
                            </SegmentedRadioGroup>
                        )}
                    </FormField>
                    <Text variant="body-1" color="secondary">
                        {draft.sourceType === 'generic'
                            ? 'A table of any data, the time column is optional. Other sources can take the values of their scope from it.'
                            : 'A table of logs, with a time column.'}
                    </Text>
                </Flex>
            )}

            {draft.kind === 'starrocks' && (
                <FormField label="Catalog" error={errors.catalog} required>
                    {(id) => (
                        <TextInput
                            id={id}
                            value={draft.catalog}
                            onUpdate={(v) => onChange({ catalog: v })}
                            validationState={errors.catalog ? 'invalid' : undefined}
                        />
                    )}
                </FormField>
            )}

            {isTableKind(draft.kind) && (
                <>
                    <FormField label="Database" error={errors.database} required>
                        {(id) => (
                            <NamePicker
                                id={id}
                                qa="source-database"
                                value={draft.database}
                                onChange={(v) => onChange(v === draft.database ? {} : { database: v, table: '' })}
                                invalid={Boolean(errors.database)}
                                load={
                                    draft.connectionSlug
                                        ? (params, signal) =>
                                              listConnectionDatabases(
                                                  draft.connectionSlug,
                                                  { ...params, catalog },
                                                  signal,
                                              )
                                        : null
                                }
                                deps={[draft.connectionSlug, catalog]}
                                noun="databases"
                                waiting="Select a connection first"
                            />
                        )}
                    </FormField>
                    <FormField label="Table" error={errors.table} required>
                        {(id) => (
                            <NamePicker
                                id={id}
                                qa="source-table"
                                value={draft.table}
                                onChange={(v) => onChange({ table: v })}
                                invalid={Boolean(errors.table)}
                                load={
                                    draft.connectionSlug && draft.database.trim()
                                        ? (params, signal) =>
                                              listConnectionTables(
                                                  draft.connectionSlug,
                                                  { ...params, catalog, database: draft.database.trim() },
                                                  signal,
                                              )
                                        : null
                                }
                                deps={[draft.connectionSlug, catalog, draft.database.trim()]}
                                noun="tables"
                                waiting="Select a database first"
                            />
                        )}
                    </FormField>
                    <Flex direction="column" gap="spacing-1">
                        <FormField
                            label={draft.kind === 'starrocks' ? 'Query hints' : 'Query settings'}
                            error={errors.settings}
                        >
                            {(id) => (
                                <TextArea
                                    id={id}
                                    value={draft.settings}
                                    onUpdate={(v) => onChange({ settings: v })}
                                    rows={3}
                                    placeholder={
                                        draft.kind === 'starrocks'
                                            ? "query_mem_limit=2147483648, time_zone='UTC'"
                                            : 'use_query_cache = true, max_parallel_replicas = 1'
                                    }
                                />
                            )}
                        </FormField>
                        <Text variant="body-1" color="secondary">
                            {draft.kind === 'starrocks'
                                ? 'StarRocks query hints, as comma-separated key=value pairs. The timeout is a guardrail, not a hint.'
                                : 'ClickHouse SETTINGS clause, as comma-separated key=value pairs. The timeout is a guardrail, not a setting.'}
                        </Text>
                    </Flex>
                </>
            )}

            {isTableKind(draft.kind) && draft.sourceType === 'logs' && (
                <Flex direction="column" gap="spacing-1">
                    <FormField label="Graph in one query up to" error={errors.graph_window_seconds}>
                        {() => (
                            <Select
                                qa="source-graph-window"
                                value={[String(draft.graphWindowSeconds)]}
                                onUpdate={([v]) => onChange({ graphWindowSeconds: Number(v) })}
                                options={[
                                    ...new Set([...GRAPH_WINDOWS.map((w) => w.seconds), draft.graphWindowSeconds]),
                                ]
                                    .sort((a, b) => a - b)
                                    .map((seconds) => ({ value: String(seconds), content: graphWindowText(seconds) }))}
                                width="max"
                            />
                        )}
                    </FormField>
                    <Text variant="body-1" color="secondary">
                        A longer time range is split into several queries, and the graph fills in from the newest logs
                        to the oldest. Choose less for a large table.
                    </Text>
                </Flex>
            )}

            {isTableKind(draft.kind) && draft.sourceType === 'logs' && (
                <Flex direction="column" gap="spacing-1">
                    <FormField label="Parallel graph queries" error={errors.graph_parallel_queries}>
                        {(id) => (
                            <NumberInput
                                id={id}
                                qa="source-graph-parallel"
                                value={draft.graphParallelQueries}
                                onUpdate={(v) => onChange({ graphParallelQueries: v })}
                                placeholder={String(DEFAULT_GRAPH_PARALLEL_QUERIES)}
                                min={1}
                                max={MAX_GRAPH_PARALLEL_QUERIES}
                            />
                        )}
                    </FormField>
                    <Text variant="body-1" color="secondary">
                        How many queries of one split graph run at the same time. Each counts towards the guardrails.
                    </Text>
                </Flex>
            )}

            {draft.kind === 'kubernetes' && (
                <>
                    <Flex direction="column" gap="spacing-1">
                        <FormField label="Namespace label selector" error={errors.namespace_label_selector}>
                            {(id) => (
                                <TextInput
                                    id={id}
                                    value={draft.namespaceLabelSelector}
                                    onUpdate={(v) => onChange({ namespaceLabelSelector: v })}
                                    placeholder="env=prod,team=backend"
                                />
                            )}
                        </FormField>
                        <Text variant="body-1" color="secondary">
                            Kubernetes label selector, applied server-side.
                        </Text>
                    </Flex>
                    <Flex direction="column" gap="spacing-1">
                        <FormField label="Namespace field selector" error={errors.namespace_field_selector}>
                            {(id) => (
                                <TextInput
                                    id={id}
                                    value={draft.namespaceFieldSelector}
                                    onUpdate={(v) => onChange({ namespaceFieldSelector: v })}
                                    placeholder="metadata.name=default"
                                />
                            )}
                        </FormField>
                        <Text variant="body-1" color="secondary">
                            Kubernetes field selector, applied server-side.
                        </Text>
                    </Flex>
                    <Flex direction="column" gap="spacing-1">
                        <FormField label="Pod label selector" error={errors.pod_label_selector}>
                            {(id) => (
                                <TextInput
                                    id={id}
                                    value={draft.podLabelSelector}
                                    onUpdate={(v) => onChange({ podLabelSelector: v })}
                                    placeholder="app=api,tier!=batch"
                                />
                            )}
                        </FormField>
                        <Text variant="body-1" color="secondary">
                            Kubernetes label selector, applied by the metadata collector. Pods excluded here are never
                            collected, so they cannot be queried from this source.
                        </Text>
                    </Flex>
                    <Flex direction="column" gap="spacing-1">
                        <FormField label="Pod field selector" error={errors.pod_field_selector}>
                            {(id) => (
                                <TextInput
                                    id={id}
                                    value={draft.podFieldSelector}
                                    onUpdate={(v) => onChange({ podFieldSelector: v })}
                                    placeholder="status.phase=Running"
                                />
                            )}
                        </FormField>
                        <Text variant="body-1" color="secondary">
                            Kubernetes field selector, applied by the metadata collector.
                        </Text>
                    </Flex>
                    <Flex direction="column" gap="spacing-1">
                        <FormField label="Max streams" error={errors.max_streams}>
                            {(id) => (
                                <TextInput
                                    id={id}
                                    type="number"
                                    value={draft.maxStreams}
                                    onUpdate={(v) => onChange({ maxStreams: v })}
                                    placeholder={String(DEFAULT_MAX_STREAMS)}
                                />
                            )}
                        </FormField>
                        <Text variant="body-1" color="secondary">
                            The most log streams one query may read. Kubernetes serves logs one stream per container and
                            has no batch endpoint, so this is how many connections a single run opens against the
                            cluster. A query resolving to more is refused before any of them is made. Distinct from the
                            connection&rsquo;s max concurrent requests, which bounds how many are in flight at once.
                        </Text>
                    </Flex>
                    <Flex direction="column" gap="spacing-1">
                        <FlyqlFilterField
                            label="Namespace FlyQL filter"
                            value={draft.namespace}
                            onChange={(v) => onChange({ namespace: v })}
                            columns={NAMESPACE_SCHEMA}
                            error={errors.namespace ?? namespaces.fieldErrors.namespace}
                            placeholder="metadata.name ~ prod or metadata.name = default"
                        />
                        <Text variant="body-1" color="secondary">
                            Applied client-side, after the selectors above have narrowed the list.
                        </Text>
                    </Flex>
                    <Flex direction="column" gap="spacing-3">
                        <Flex justifyContent="flex-end" alignItems="center" gap="spacing-3">
                            <Text variant="body-1" color="secondary">
                                Asks every cluster of the connection, for up to 30 seconds.
                            </Text>
                            <Button
                                view="outlined"
                                qa="source-show-namespaces"
                                disabled={!draft.connectionSlug}
                                loading={namespaces.loading}
                                onClick={namespaces.load}
                            >
                                <Button.Icon>
                                    <ListUl />
                                </Button.Icon>
                                Show namespaces
                            </Button>
                        </Flex>
                        {namespaces.error && (
                            <Alert
                                qa="source-namespaces-error"
                                theme="danger"
                                title="The namespaces could not be read"
                                message={namespaces.error}
                            />
                        )}
                    </Flex>
                </>
            )}
        </Flex>
    )
}
