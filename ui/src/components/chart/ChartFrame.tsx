import { Component, type ReactNode } from 'react'
import { Icon, PlaceholderContainer } from '@gravity-ui/uikit'
import { TriangleExclamation } from '@gravity-ui/icons'

import styles from './Chart.module.css'

interface ChartFrameState {
    message: string | null
}

/**
 * What both chart components stand in: a chart that throws while it renders
 * shows a placeholder in its own box and leaves the rest of the page alone.
 */
export class ChartFrame extends Component<{ children: ReactNode }, ChartFrameState> {
    state: ChartFrameState = { message: null }

    static getDerivedStateFromError(error: unknown): ChartFrameState {
        return { message: error instanceof Error ? error.message : String(error) }
    }

    render() {
        if (this.state.message === null) {
            return this.props.children
        }
        return (
            <PlaceholderContainer
                size="s"
                align="center"
                direction="column"
                image={<Icon data={TriangleExclamation} size={32} className={styles.errorIcon} />}
                title="Chart failed to render"
                description={this.state.message}
            />
        )
    }
}
