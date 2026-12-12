import { Alert, Text } from '@gravity-ui/uikit'

import type { FlyqlDiagnostic } from '@/sdk/flyqlValidator'
import styles from './FlyqlDiagnostics.module.css'

/**
 * A caret line under the offending span, e.g.
 *
 *   level = "error" andd service
 *                       ^^^^
 */
function caretLine(diagnostic: FlyqlDiagnostic): string {
    if (!diagnostic.range || !diagnostic.input) {
        return ''
    }
    const start = diagnostic.range.start
    const end = diagnostic.range.end ?? start + 1
    return ' '.repeat(start) + '^'.repeat(Math.max(1, end - start))
}

interface FlyqlDiagnosticsProps {
    diagnostics: FlyqlDiagnostic[]
}

/**
 * Pre-flight FlyQL errors, shown in place of running the query. Renders the
 * input back with the bad span underlined, because the editors are single-line
 * and a column offset alone is not something anyone can act on.
 */
export function FlyqlDiagnostics({ diagnostics }: FlyqlDiagnosticsProps) {
    if (diagnostics.length === 0) {
        return null
    }

    return (
        <Alert
            theme="danger"
            view="outlined"
            qa="flyql-diagnostics"
            message={
                <div className={styles.list}>
                    {diagnostics.map((diagnostic, index) => (
                        <div key={index} className={styles.item}>
                            <Text variant="caption-2" color="secondary" className={styles.section}>
                                {diagnostic.section}
                                {diagnostic.range ? ` · pos ${diagnostic.range.start + 1}` : ''}
                            </Text>
                            {diagnostic.input && (
                                <pre className={styles.input}>
                                    {diagnostic.input}
                                    {caretLine(diagnostic) && (
                                        <>
                                            {'\n'}
                                            <span className={styles.caret}>{caretLine(diagnostic)}</span>
                                        </>
                                    )}
                                </pre>
                            )}
                            <Text variant="body-1" color="danger">
                                {diagnostic.message}
                            </Text>
                        </div>
                    ))}
                </div>
            }
        />
    )
}
