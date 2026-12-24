import { useState, type ReactElement } from 'react'
import { Alert, Flex, Text } from '@gravity-ui/uikit'

import type { UIResponse } from '@/api/http'
import { unshownRefusals } from '@/api/refusal'
import { useResponseToast } from '@/app/useResponseToast'
import { ConfirmDialog } from './ConfirmDialog'

/** How the label of one object is removed. Given only to who may edit the object. */
export interface Unmanage {
    call: () => Promise<UIResponse<unknown>>
    /** The label is gone: show the object without it. What was typed in a form stays. */
    done: () => void
}

interface UnmanageControlProps {
    manager: string
    /** What the object is, for the sentence: "connection", "role binding", ... */
    what: string
    unmanage: Unmanage
    trigger: (ask: () => void) => ReactElement
}

/** The control that takes an object from the tool that manages it, with its question. */
export function UnmanageControl({ manager, what, unmanage, trigger }: UnmanageControlProps) {
    const toast = useResponseToast()
    const [open, setOpen] = useState(false)
    const [busy, setBusy] = useState(false)
    /** Why the server said no. Here and not in a toast: the question is still open. */
    const [refused, setRefused] = useState<string[]>([])

    const ask = () => {
        setRefused([])
        setOpen(true)
    }

    const remove = async () => {
        setBusy(true)
        setRefused([])
        const response = await unmanage.call()
        setBusy(false)
        if (response.result && response.validation.result) {
            toast(response)
            setOpen(false)
            unmanage.done()
            return
        }
        if (!response.aborted && !response.systemLimit) {
            setRefused([...response.errors, ...unshownRefusals(response.validation)])
        }
    }

    return (
        <>
            {trigger(ask)}
            <ConfirmDialog
                open={open}
                caption={`Remove from ${manager} management?`}
                confirmText="Remove"
                loading={busy}
                onConfirm={() => void remove()}
                onClose={() => setOpen(false)}
            >
                <Flex direction="column" gap="spacing-3">
                    <Text variant="body-1">
                        Only the label goes: the {what} stays as it is, and Telescope no longer asks before a change of
                        it.
                    </Text>
                    <Text variant="body-1">
                        If the {what} stays in the code of {manager}, the next run puts the label back. With Terraform,
                        remove it from the code and from the state too: <code>terraform state rm</code> or a{' '}
                        <code>removed</code> block.
                    </Text>
                    {refused.length > 0 && (
                        <Alert
                            theme="danger"
                            title="The label was not removed"
                            message={
                                <Flex direction="column" gap="spacing-1">
                                    {refused.map((message) => (
                                        <span key={message}>{message}</span>
                                    ))}
                                </Flex>
                            }
                            qa="unmanage-refused"
                        />
                    )}
                </Flex>
            </ConfirmDialog>
        </>
    )
}
