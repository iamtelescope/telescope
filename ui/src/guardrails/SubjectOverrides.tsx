import { useCallback } from 'react'
import { Flex } from '@gravity-ui/uikit'

import { listSubjectOverrides, type GuardrailSubjectKind } from '@/api/guardrails'
import type { ListParams } from '@/api/listing'
import { canManageSystemGuardrails, canReadSystemGuardrails } from '@/api/types'
import { useCurrentUser } from '@/app/BootstrapProvider'
import { useServerList } from '@/app/useServerList'
import { OverridesTable, OverridesTableSkeleton } from './OverridesTable'
import { SubjectSystemOverride, SubjectSystemOverrideSkeleton } from './SystemGuardrails'

const NOTE = (name: string) =>
    `Connections and sources where ${name} has its own per-user limits. They are changed on the Guardrails tab of each.`

export function SubjectOverridesSkeleton({ name }: { name: string }) {
    const me = useCurrentUser()
    return (
        <Flex direction="column" gap="spacing-2">
            {canReadSystemGuardrails(me) && <SubjectSystemOverrideSkeleton name={name} />}
            <OverridesTableSkeleton title="Guardrail overrides" note={NOTE(name)} first="resource" />
        </Flex>
    )
}

/**
 * A person's or service account's limits: its system override, for those who
 * may read the system guardrails, and its overrides on the connections and
 * sources the reader may edit -- or all of them with view_guardrail_usage.
 * Those are changed on the Guardrails tab of each connection or source.
 */
export function SubjectOverrides({ kind, name }: { kind: GuardrailSubjectKind; name: string }) {
    const me = useCurrentUser()
    const fetch = useCallback(
        (params: ListParams, signal: AbortSignal) => listSubjectOverrides(kind, name, params, signal),
        [kind, name],
    )
    const list = useServerList({
        table: 'subject-guardrail-overrides',
        fetch,
        defaultSort: '',
        sortKeys: [],
        inUrl: false,
    })
    return (
        <Flex direction="column" gap="spacing-2">
            {canReadSystemGuardrails(me) && (
                <SubjectSystemOverride kind={kind} name={name} canEdit={canManageSystemGuardrails(me)} />
            )}
            <OverridesTable
                title="Guardrail overrides"
                note={NOTE(name)}
                list={list}
                first="resource"
                qa="subject-guardrail-overrides"
                emptyText="No overrides you can see"
            />
        </Flex>
    )
}
