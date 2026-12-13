import { Icon, Label } from '@gravity-ui/uikit'
import { TriangleExclamation } from '@gravity-ui/icons'

import { exceedsLimit, matchWarning } from './streamsMatch'
import type { StreamsSummary } from './useStreamsSummary'
import styles from './StreamsMatchLabel.module.css'

interface StreamsMatchLabelProps {
    result: StreamsSummary | null
    error: string
    /** The source's ceiling on streams per query. */
    limit: number
}

/**
 * Says when the current scope is worth a second look, and stays out of the way
 * otherwise.
 *
 * One component for both places it appears — beside the Scope button, and in
 * the scope panel's own header — so the two cannot drift in wording or in when
 * they fire.
 *
 * Not interactive: the button next to it is the thing to click, and a second
 * clickable element beside it makes it unclear which one is the control.
 */
export function StreamsMatchLabel({ result, error, limit }: StreamsMatchLabelProps) {
    const message = matchWarning(result, error, limit)
    if (message === '') {
        return null
    }
    // Danger, not warning, once the ceiling is crossed: this is not advice
    // about cost any more, it is a query that will be refused.
    const blocking = error !== '' || exceedsLimit(result, limit)
    return (
        <Label
            className={styles.label}
            size="s"
            theme={blocking ? 'danger' : 'warning'}
            icon={<Icon data={TriangleExclamation} size={14} />}
            title={message}
            qa="streams-match"
        >
            {message}
        </Label>
    )
}
