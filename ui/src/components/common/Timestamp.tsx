import { Text, Tooltip } from '@gravity-ui/uikit'

import { describeMoment, formatDateTime, relativeTime } from '@/app/datetime'

interface TimestampProps {
    value: string | number | null | undefined
    /** Says how long ago beside the time, for a value read as a distance: a last login. */
    relative?: boolean
}

// A component of its own, so the distance is counted when the tooltip opens
// and not when the page was drawn.
function Moment({ value }: { value: string | number }) {
    return (
        <>
            {describeMoment(value).map((line, i) => (
                <div key={i}>{line}</div>
            ))}
        </>
    )
}

/**
 * A moment in the reader's zone, with the distance, UTC and the zone's name in
 * a tooltip. Not for the explorer, where the reader picks the zone.
 */
export function Timestamp({ value, relative }: TimestampProps) {
    const text = formatDateTime(value)
    if (!text || value === null || value === undefined) {
        return null
    }
    return (
        <Tooltip content={<Moment value={value} />}>
            <span data-qa="timestamp">
                {text}
                {relative && <Text color="secondary"> {relativeTime(value)}</Text>}
            </span>
        </Tooltip>
    )
}
