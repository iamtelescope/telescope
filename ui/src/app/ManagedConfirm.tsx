import { useEffect, useRef, useState } from 'react'
import { Dialog, Text } from '@gravity-ui/uikit'

import { managedGate } from '@/api/managed'

interface Question {
    manager: string
    answer: (yes: boolean) => void
}

const qa = {
    dialog: 'managed-dialog',
    confirm: 'managed-dialog-confirm',
    cancel: 'managed-dialog-cancel',
}

/*
 * The one question for a change the server refused because another tool
 * manages the object. Mounted once, at the root; `http.ts` waits for the answer
 * and sends the request again on a yes.
 */
export function ManagedConfirm() {
    const [question, setQuestion] = useState<Question | null>(null)
    const pending = useRef<Question[]>([])

    useEffect(
        () =>
            managedGate.subscribe(
                (manager) =>
                    new Promise<boolean>((resolve) => {
                        const next: Question = { manager, answer: resolve }
                        setQuestion((current) => {
                            if (current) {
                                pending.current.push(next)
                                return current
                            }
                            return next
                        })
                    }),
            ),
        [],
    )

    const answer = (yes: boolean) => {
        question?.answer(yes)
        setQuestion(pending.current.shift() ?? null)
    }

    return (
        <Dialog
            open={question !== null}
            onOpenChange={(next) => !next && answer(false)}
            maxWidth="s"
            fullWidth
            qa={qa.dialog}
        >
            <Dialog.Header caption="Managed by another tool" />
            <Dialog.Body>
                <Text as="p">
                    This object is managed by <b>{question?.manager}</b>. A change made here can be undone the next time
                    that tool runs. Change it anyway?
                </Text>
            </Dialog.Body>
            <Dialog.Footer
                textButtonApply="Change anyway"
                textButtonCancel="Cancel"
                onClickButtonApply={() => answer(true)}
                onClickButtonCancel={() => answer(false)}
                propsButtonApply={{ qa: qa.confirm }}
                propsButtonCancel={{ qa: qa.cancel }}
            />
        </Dialog>
    )
}
