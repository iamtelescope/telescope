import { DIAGNOSTICS_CONTROL } from './QueryDiagnostics'
import type { WindowState } from './windowedGraph'
import { describeWindow } from './windowText'
import styles from './WindowProgress.module.css'

interface WindowProgressProps {
    windows: WindowState[]
    timeZone: string
    onSelect: (window: WindowState) => void
}

/**
 * One block for each request of the graph. Custom, because Gravity's Progress
 * has no separate steps. The newest window is on the right, as on the chart.
 */
export function WindowProgress({ windows, timeZone, onSelect }: WindowProgressProps) {
    const done = windows.filter(({ status }) => status === 'done').length
    return (
        <div
            className={styles.root}
            role="group"
            aria-label={`Counted windows: ${done} of ${windows.length}`}
            data-qa="window-progress"
            {...{ [DIAGNOSTICS_CONTROL]: '' }}
        >
            {[...windows].reverse().map((window) => (
                <button
                    key={window.from}
                    type="button"
                    className={`${styles.block} ${styles[window.status]}`}
                    title={describeWindow(window, timeZone)}
                    aria-label={describeWindow(window, timeZone)}
                    onClick={() => onSelect(window)}
                />
            ))}
        </div>
    )
}
