import { useCallback } from 'react'
import { useToaster } from '@gravity-ui/uikit'

import type { UIResponse } from '@/api/http'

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

export function useResponseToast() {
    const toaster = useToaster()

    return useCallback(
        (response: UIResponse<unknown>) => {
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
            response.errors.forEach((error, index) => {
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
