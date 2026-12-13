import { Chart as GravityChart, type ChartData } from '@gravity-ui/charts'

// Not for a class name: the stylesheet carries the tooltip colours of the chart.
import './Chart.module.css'
import { ChartFrame } from './ChartFrame'

export type { ChartData }

/**
 * The chart of the app: `@gravity-ui/charts`, declarative, drawn as SVG. It
 * takes its theme, fonts and colours from UIKit by itself.
 *
 * Use it for everything except a dense time series -- see TimeSeriesChart for
 * that one case and for why it is a different engine.
 *
 * The chart fills its parent, which therefore needs a height of its own.
 */
export function Chart({ data }: { data: ChartData }) {
    return (
        <ChartFrame>
            {/* The texts of the chart itself. A number format takes its own
                `lang`: without it a value comes out as 0,5. */}
            <GravityChart data={data} lang="en" />
        </ChartFrame>
    )
}
