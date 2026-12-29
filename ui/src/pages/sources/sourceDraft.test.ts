import { describe, expect, it } from 'vitest'

import type { Source } from '@/api/sources'
import { DEFAULT_MAX_STREAMS, draftFromSource, graphWindowText, toPayload } from './sourceDraft'

const k8sSource = (data: Record<string, unknown>): Source =>
    ({
        id: 1,
        kind: 'kubernetes',
        slug: 'k8s',
        name: 'K8s',
        description: '',
        time_column: 'time',
        date_column: '',
        severity_column: 'severity',
        severity_rules: null,
        columns: {},
        default_chosen_columns: ['pod', 'body'],
        execute_query_on_open: true,
        support_raw_query: false,
        connection: { slug: 'k8s-conn', name: 'K8s' },
        data,
        permissions: [],
    }) as unknown as Source

describe('kubernetes source draft', () => {
    /*
     * The form is the only way these settings are ever set, so a field that
     * fails to survive the round trip is a setting that silently reverts the
     * next time anybody opens the source and saves it.
     */
    it('round-trips the selectors and the stream ceiling', () => {
        const data = {
            namespace_label_selector: 'team=payments',
            namespace_field_selector: 'metadata.name=prod',
            pod_label_selector: 'app=api',
            pod_field_selector: 'status.phase=Running',
            namespace: 'metadata.name ~ prod',
            max_streams: 250,
        }
        expect(toPayload(draftFromSource(k8sSource(data))).data).toMatchObject(data)
    })

    // A source saved before the setting existed carries no value. The server
    // applies the same default, so showing it is honest rather than a guess --
    // and the form must not write back a zero that reads as "no ceiling".
    it('shows the default ceiling for a source saved without one', () => {
        const draft = draftFromSource(k8sSource({}))
        expect(draft.maxStreams).toBe(String(DEFAULT_MAX_STREAMS))
        expect(toPayload(draft).data).toMatchObject({ max_streams: DEFAULT_MAX_STREAMS })
    })

    // Emptying the field hands the decision back to the server rather than
    // sending NaN, which would fail validation with an unhelpful message.
    it('sends zero for an emptied ceiling, letting the server default it', () => {
        const draft = { ...draftFromSource(k8sSource({})), maxStreams: '' }
        expect(toPayload(draft).data).toMatchObject({ max_streams: 0 })
    })

    it('sends no Kubernetes fields for another kind', () => {
        const draft = { ...draftFromSource(k8sSource({})), kind: 'clickhouse', database: 'logs', table: 'rows' }
        expect(toPayload(draft).data).toEqual({
            database: 'logs',
            table: 'rows',
            graph_window_seconds: 3600,
            graph_parallel_queries: 2,
        })
    })
})

describe('generic source draft', () => {
    it('sends no severity column, even one picked before the type was switched', () => {
        const draft = { ...draftFromSource(k8sSource({})), kind: 'clickhouse', severityColumn: 'level' }
        expect(toPayload({ ...draft, sourceType: 'logs' }).severity_column).toBe('level')
        expect(toPayload({ ...draft, sourceType: 'generic' }).severity_column).toBe('')
    })
})

describe('row filter', () => {
    it.each([
        ['clickhouse', 'logs'],
        ['clickhouse', 'generic'],
        ['starrocks', 'logs'],
        ['docker', 'logs'],
        ['kubernetes', 'logs'],
    ] as const)('survives an edit of a %s source of the type %s, and an empty one is not sent', (kind, type) => {
        const filter = "a = 'x' or b = 'y'"
        const draft = draftFromSource({ ...k8sSource({ row_filter: filter }), kind, type } as Source)
        expect(draft.rowFilter).toBe(filter)
        expect(toPayload({ ...draft, rowFilter: ` ${filter} ` }).data).toMatchObject({ row_filter: filter })
        expect(toPayload({ ...draft, rowFilter: ' ' }).data).not.toHaveProperty('row_filter')
    })
})

describe('graph window of a ClickHouse source', () => {
    const source = (data: Record<string, unknown>) =>
        ({ ...k8sSource(data), kind: 'clickhouse', type: 'logs' }) as Source

    it('survives an edit, a value that is not on the list too', () => {
        const draft = draftFromSource(
            source({ database: 'd', table: 't', graph_window_seconds: 7200, graph_parallel_queries: 4 }),
        )
        expect(toPayload(draft).data).toMatchObject({ graph_window_seconds: 7200, graph_parallel_queries: 4 })
        expect(graphWindowText(7200)).toBe('7200 seconds')
    })

    it('keeps the order by of the rows, and does not send an empty one', () => {
        const order = 'toStartOfHour(ts) DESC, ts DESC'
        const draft = draftFromSource(source({ database: 'd', table: 't', order_by: order }))
        expect(draft.orderBy).toBe(order)
        expect(toPayload({ ...draft, orderBy: ` ${order} ` }).data).toMatchObject({ order_by: order })
        expect(toPayload({ ...draft, orderBy: ' ' }).data).not.toHaveProperty('order_by')
        expect(toPayload({ ...draft, sourceType: 'generic' }).data).not.toHaveProperty('order_by')
    })

    it('is an hour for a source saved without it', () => {
        expect(draftFromSource(source({})).graphWindowSeconds).toBe(3600)
    })

    it('is not sent for a generic source, which has no graph', () => {
        const draft = draftFromSource({ ...source({}), type: 'generic' })
        expect(toPayload(draft).data).not.toHaveProperty('graph_window_seconds')
        expect(toPayload(draft).data).not.toHaveProperty('graph_parallel_queries')
    })
})
