import { Alert } from '@gravity-ui/uikit'

import type { MetadataStatus } from '@/api/explorer'
import { sinceText } from './collectorStatus'
import styles from './CollectorStalled.module.css'

/**
 * Says that nothing is filling this source's metadata, without taking the
 * explorer away.
 *
 * Deliberately a banner and not the blocking placeholder its sibling
 * `MetadataNotReady` puts up. A source whose collector died still has every pod
 * it knew about a minute ago, and most of them are still there — so blocking
 * would turn one background process falling over into a total logs outage. The
 * blocking case stays for a source with no collected metadata at all: nothing
 * to show is a different thing from something slightly old.
 */
export function CollectorStalled({ status }: { status: MetadataStatus }) {
    if (status.collector === 'running') {
        return null
    }

    const stale = status.collector === 'stale'
    // Not the same as "nothing is collecting": the server could not read the
    // lease, so it is reporting that it does not know rather than guessing.
    const unknown = status.collector === 'unknown'

    let title = 'Nothing is collecting this source'
    let message = `No collector has claimed this source. Scope and autocomplete show whatever was gathered before,
                   and stop reflecting the cluster. Check that a poller is running.`
    if (stale) {
        title = 'Metadata collection has stopped'
        message = `The collector last reported ${sinceText(status.collector_seen_at)}. Pods and namespaces below are as
                   of then, and newly created ones will not appear until it comes back.`
    } else if (unknown) {
        title = 'Collector status is unknown'
        message = `The collector's status could not be read, so whether metadata is still being gathered is unknown.
                   What is shown below may be out of date.`
    }

    return (
        <Alert
            className={styles.root}
            theme="warning"
            view="filled"
            title={title}
            message={message}
            qa="collector-stalled"
        />
    )
}
