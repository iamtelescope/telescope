import { useCallback, useState } from 'react'
import { Button } from '@gravity-ui/uikit'
import { Plus } from '@gravity-ui/icons'

import {
    deleteOverride,
    listOverrides,
    type GuardrailOverride,
    type GuardrailResourceKind,
    type Limits,
} from '@/api/guardrails'
import type { ListParams } from '@/api/listing'
import { useNotify, useResponseToast } from '@/app/useResponseToast'
import { useServerList } from '@/app/useServerList'
import { ConfirmDialog } from '@/components/common/ConfirmDialog'
import { OverrideDialog } from './OverrideDialog'
import { OverridesTable } from './OverridesTable'

interface EntityOverridesProps {
    kind: GuardrailResourceKind
    slug: string
    /** The resource's own limits, for "as on" in the dialog. */
    base: Limits
    canEdit: boolean
}

/**
 * The people and service accounts with their own limits on a connection or a
 * source. Shown only to those who may edit it or hold view_guardrail_usage --
 * someone else's override is not a reader's business.
 */
export function EntityOverrides({ kind, slug, base, canEdit }: EntityOverridesProps) {
    const toast = useResponseToast()
    const notify = useNotify()
    const [dialog, setDialog] = useState<{ editing: GuardrailOverride | null } | null>(null)
    const [removing, setRemoving] = useState<GuardrailOverride | null>(null)
    const [busy, setBusy] = useState(false)

    const fetch = useCallback(
        (params: ListParams, signal: AbortSignal) => listOverrides(kind, slug, params, signal),
        [kind, slug],
    )
    const list = useServerList({ table: 'guardrail-overrides', fetch, defaultSort: '', sortKeys: [], inUrl: false })

    const onEdit = useCallback((o: GuardrailOverride) => setDialog({ editing: o }), [])
    const onDelete = useCallback((o: GuardrailOverride) => setRemoving(o), [])

    const remove = async () => {
        if (!removing) {
            return
        }
        setBusy(true)
        const response = await deleteOverride(kind, slug, removing.subject)
        setBusy(false)
        if (!response.result) {
            toast(response)
            return
        }
        setRemoving(null)
        notify('Override removed')
        list.reload()
    }

    return (
        <>
            <OverridesTable
                title="Overrides"
                note="A person or service account with its own per-user limits here. An override on a source never lifts a limit of its connection."
                actions={
                    canEdit && (
                        <Button view="outlined" onClick={() => setDialog({ editing: null })} qa="override-add">
                            <Button.Icon>
                                <Plus />
                            </Button.Icon>
                            Add override
                        </Button>
                    )
                }
                list={list}
                first="subject"
                qa="guardrails-overrides"
                emptyText="No overrides"
                onEdit={canEdit ? onEdit : undefined}
                onDelete={canEdit ? onDelete : undefined}
            />
            {dialog && (
                <OverrideDialog
                    kind={kind}
                    slug={slug}
                    base={base}
                    editing={dialog.editing}
                    onUnmanaged={(editing) => {
                        setDialog({ editing })
                        list.reload()
                    }}
                    onClose={() => setDialog(null)}
                    onSaved={() => {
                        notify(dialog.editing ? 'Override saved' : 'Override added')
                        setDialog(null)
                        list.reload()
                    }}
                />
            )}
            <ConfirmDialog
                open={removing !== null}
                caption="Remove the override?"
                confirmText="Remove"
                loading={busy}
                onConfirm={() => void remove()}
                onClose={() => setRemoving(null)}
            >
                {removing?.subject.name} goes back to the {kind}&apos;s own limits.
            </ConfirmDialog>
        </>
    )
}
