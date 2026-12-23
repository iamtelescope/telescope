import { useCallback } from 'react'
import { useToaster } from '@gravity-ui/uikit'

import { partial, type BatchResult } from '@/api/batch'
import type { UIResponse } from '@/api/http'
import { unshownRefusals } from '@/api/refusal'

/**
 * A plain success toast for things that happen entirely client-side and so
 * have no server envelope to report -- confirming an action the user cannot
 * otherwise see the result of.
 */
export function useNotify() {
    const toaster = useToaster()

    return useCallback(
        (message: string) => {
            toaster.add({
                name: `notify-${Date.now()}`,
                title: 'Success',
                content: message,
                theme: 'success',
                autoHiding: 3000,
            })
        },
        [toaster],
    )
}

/** The same for a failure that has no place of its own on the page. */
export function useErrorToast() {
    const toaster = useToaster()

    return useCallback(
        (message: string) => {
            toaster.add({
                name: `error-${Date.now()}`,
                title: 'Error',
                content: message,
                theme: 'danger',
                autoHiding: 6000,
            })
        },
        [toaster],
    )
}

/**
 * Says what the server answered. A refused save belongs on the fields of the
 * form, so a form names the fields it shows in `shown`; the rest of the refusal
 * is said here, and nothing the server refused goes unsaid.
 */
export function useResponseToast() {
    const toaster = useToaster()

    return useCallback(
        (response: UIResponse<unknown>, shown: readonly string[] = []) => {
            // A system guardrail refusal has its own notice, shown once.
            if (response.aborted || response.systemLimit) {
                return
            }
            response.messages.forEach((message, index) => {
                toaster.add({
                    name: `message-${Date.now()}-${index}`,
                    title: 'Success',
                    content: message,
                    theme: 'success',
                    autoHiding: 3000,
                })
            })
            const refusals = response.result ? unshownRefusals(response.validation, shown) : []
            ;[...response.errors, ...refusals].forEach((error, index) => {
                toaster.add({
                    name: `error-${Date.now()}-${index}`,
                    title: 'Error',
                    content: error,
                    theme: 'danger',
                    autoHiding: 6000,
                })
            })
        },
        [toaster],
    )
}

/**
 * Says how a batch of one-by-one changes ended: the answer of the last one
 * sent, and, when it stopped part way, how many of them were made.
 */
export function useBatchReport() {
    const toaster = useToaster()
    const toast = useResponseToast()

    return useCallback(
        (batch: BatchResult, verb: string, noun: string) => {
            if (batch.last) {
                toast(batch.last)
            }
            if (partial(batch)) {
                toaster.add({
                    name: `batch-${Date.now()}`,
                    title: `${verb} ${batch.done} of ${batch.total} ${noun}`,
                    content: 'The rest were not changed.',
                    theme: 'warning',
                    autoHiding: 6000,
                })
            }
        },
        [toaster, toast],
    )
}
