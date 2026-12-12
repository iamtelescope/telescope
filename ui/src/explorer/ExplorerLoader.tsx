import { Card, Flex, Skeleton } from '@gravity-ui/uikit'

import { PageActions } from '@/components/layout/Page'
import styles from './ExplorerLoader.module.css'

/**
 * Placeholder shown while the source itself is being fetched, shaped like the
 * explorer it is about to become — action bar, scope selectors, two editors,
 * results card. A single grey block would reflow the whole page the moment the
 * real controls arrive.
 */
export function ExplorerLoader() {
    return (
        <Flex direction="column" gap="spacing-2" qa="explorer-loader">
            <Flex gap="spacing-2" alignItems="center">
                {/* Execute */}
                <Skeleton className={styles.button} style={{ width: 88 }} />
                {/* Rows, which carries its own value: "Rows: 1000". */}
                <Skeleton className={styles.button} style={{ width: 96 }} />
                {/* The time range, which is one button carrying its own label:
                    "Last 5 minutes [UTC]" and the like. */}
                <Skeleton className={styles.button} style={{ width: 220 }} />
                {/* Scope, for the kinds that have it. */}
                <Skeleton className={styles.button} style={{ width: 130 }} />
                <div className={styles.spacer} />
                {/* Settings, at the far end of its own row. */}
                <Skeleton className={styles.button} style={{ width: 96 }} />
            </Flex>

            {/* Share URL, Download, Views, filters toggle -- in the action bar,
                where the real ones land, so the bar does not fill in later. */}
            <PageActions>
                <Skeleton className={styles.button} style={{ width: 104 }} />
                <Skeleton className={styles.button} style={{ width: 104 }} />
                <Skeleton className={styles.button} style={{ width: 100 }} />
                <Skeleton className={styles.button} style={{ width: 76 }} />
            </PageActions>

            {/* Columns and query editors. */}
            <Skeleton className={styles.editor} />
            <Skeleton className={styles.editor} />

            {/* The histogram is on by default, so the placeholder holds its band
                too — otherwise the chart lands later and shoves the rows down. */}
            <Card view="outlined" className={styles.card}>
                <Skeleton className={styles.graph} />
            </Card>

            <Card view="outlined" className={styles.card}>
                <Skeleton className={styles.table} />
            </Card>
        </Flex>
    )
}
