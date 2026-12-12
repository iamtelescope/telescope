import { useEffect, useState } from 'react'
import { Alert, Button, Flex } from '@gravity-ui/uikit'
import { PlugConnection } from '@gravity-ui/icons'

import type { TestVerdict } from './useConnectionTest'

interface TestConnectionPanelProps {
    loading: boolean
    verdict: TestVerdict | null
    note: string
    onRun: () => void
    disabled?: boolean
}

/** The action and its verdict, rendered inline at the foot of the form. */
export function TestConnectionPanel({ loading, verdict, note, onRun, disabled }: TestConnectionPanelProps) {
    // Dismissing hides the CURRENT verdict, not verdicts in general -- keyed on
    // the object so the next run always shows its own result.
    const [dismissed, setDismissed] = useState<TestVerdict | null>(null)
    useEffect(() => setDismissed(null), [verdict])

    return (
        <Flex direction="column" gap="spacing-3">
            <Flex justifyContent="flex-end">
                <Button view="outlined" qa="connection-test" onClick={onRun} loading={loading} disabled={disabled}>
                    <Button.Icon>
                        <PlugConnection />
                    </Button.Icon>
                    Test connectivity
                </Button>
            </Flex>

            {verdict && dismissed !== verdict && (
                <Alert
                    qa="connection-test-verdict"
                    theme={verdict.ok ? 'success' : 'danger'}
                    title={verdict.ok ? 'Connection succeeded' : 'Connection failed'}
                    message={verdict.ok ? note || undefined : verdict.message}
                    onClose={() => setDismissed(verdict)}
                />
            )}
        </Flex>
    )
}
