import { describe, expect, it } from 'vitest'

import type { Source } from '@/api/sources'
import { DEFAULT_MAX_STREAMS, draftFromSource, toPayload } from './sourceDraft'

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
        expect(toPayload(draft).data).toEqual({ database: 'logs', table: 'rows' })
    })
})
