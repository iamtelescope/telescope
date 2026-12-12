import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Button, Menu, Popup, Select, Text, TextInput } from '@gravity-ui/uikit'
import { Calendar } from '@gravity-ui/icons'
import { RangeCalendar } from '@gravity-ui/date-components'
import { dateTime, type DateTime } from '@gravity-ui/date-utils'

import {
    availableTimeZones,
    getDateTimeString,
    getNiceRangeText,
    moveTimestampToTimeZone,
    relativeTimeRanges,
    tryGetRelativeOption,
    type RelativeRange,
    tryParseDateTimeString,
} from '@/sdk/datetimeRanges'
import styles from './DatetimePicker.module.css'

/** One of the two text fields, tracking whether the user has touched it. */
interface InputState {
    text: string
    /**
     * Untouched fields are carried over from the current range rather than
     * re-parsed, so switching only the timezone cannot mangle the other bound.
     */
    manualOverride: boolean
    error: string | null
}

export interface RangeSelection {
    from: number | string
    to: number | string
    timeZone: string
}

interface DatetimePickerProps {
    from: number | string
    to: number | string
    timeZone: string
    onRangeSelect: (range: RangeSelection) => void
    /** The presets beside the calendar; the explorer's minutes-to-a-day by default. */
    presets?: RelativeRange[]
}

function initInput(value: number | string, timeZone: string): InputState {
    return { text: getDateTimeString(value, timeZone), manualOverride: false, error: null }
}

export function DatetimePicker({
    from,
    to,
    timeZone,
    onRangeSelect,
    presets = relativeTimeRanges,
}: DatetimePickerProps) {
    const [open, setOpen] = useState(false)
    const anchor = useRef<HTMLButtonElement>(null)

    const [inputFrom, setInputFrom] = useState<InputState>(() => initInput(from, timeZone))
    const [inputTo, setInputTo] = useState<InputState>(() => initInput(to, timeZone))
    const [selectedTimeZone, setSelectedTimeZone] = useState(timeZone)

    /**
     * Reset to the live range whenever the panel opens, and whenever the range
     * changes underneath it — a histogram drag or a preset both land here, and
     * the fields should show what is actually applied rather than a stale edit.
     */
    useEffect(() => {
        setInputFrom(initInput(from, timeZone))
        setInputTo(initInput(to, timeZone))
        setSelectedTimeZone(timeZone)
    }, [from, to, timeZone, open])

    // Marked against the fields, not the applied range, so the tick follows a
    // staged preset the same way the calendar highlight follows staged days.
    const activePreset = tryGetRelativeOption(inputFrom.text, inputTo.text, presets)

    const apply = useCallback(() => {
        // An untouched field keeps its current instant, moved into whatever
        // zone is now selected; a touched one is parsed as typed.
        const resolve = (input: InputState, current: number | string) => {
            if (!input.manualOverride) {
                return { result: moveTimestampToTimeZone(current, timeZone, selectedTimeZone), error: null }
            }
            return tryParseDateTimeString(input.text, selectedTimeZone)
        }

        const parsedFrom = resolve(inputFrom, from)
        const parsedTo = resolve(inputTo, to)

        setInputFrom((current) => ({ ...current, error: parsedFrom.error }))
        setInputTo((current) => ({ ...current, error: parsedTo.error }))

        if (parsedFrom.result === null || parsedTo.result === null) {
            return
        }

        onRangeSelect({ from: parsedFrom.result, to: parsedTo.result, timeZone: selectedTimeZone })
        setOpen(false)
    }, [inputFrom, inputTo, from, to, timeZone, selectedTimeZone, onRangeSelect])

    // Like a day selection: the preset fills the fields and waits for Apply,
    // leaving room to adjust one bound or switch the zone first.
    const selectPreset = (preset: { from: string; to: string }) => {
        setInputFrom({ text: preset.from, manualOverride: true, error: null })
        setInputTo({ text: preset.to, manualOverride: true, error: null })
    }

    /**
     * The calendar highlights what the FIELDS say, not what is applied, so a
     * staged selection stays visible until Apply. A relative bound resolves to
     * an expression rather than an instant and has no days to highlight.
     */
    // Read in the zone selected in this panel, so the highlighted days match the
    // day boundaries `selectDays` writes.
    const calendarValue = useMemo(() => {
        const start = tryParseDateTimeString(inputFrom.text, selectedTimeZone).result
        const end = tryParseDateTimeString(inputTo.text, selectedTimeZone).result
        if (typeof start !== 'number' || typeof end !== 'number') {
            return null
        }
        return {
            start: dateTime({ input: start, timeZone: selectedTimeZone }),
            end: dateTime({ input: end, timeZone: selectedTimeZone }),
        }
    }, [inputFrom.text, inputTo.text, selectedTimeZone])

    /**
     * A day selection only fills the two fields; Apply is what runs it. Picking
     * days is usually the first half of an edit — the times still want refining,
     * or the other bound retyping — and closing the panel on the first click
     * threw that away and re-ran the query.
     */
    const selectDays = (value: { start: DateTime; end: DateTime }) => {
        const start = value.start.startOf('day').valueOf()
        const end = value.end.endOf('day').valueOf()
        setInputFrom({ text: getDateTimeString(start, selectedTimeZone), manualOverride: true, error: null })
        setInputTo({ text: getDateTimeString(end, selectedTimeZone), manualOverride: true, error: null })
    }

    return (
        <>
            {/* `selected` while its popup is open, matching Settings: the two
                are the same kind of control, and the highlight is what tells
                you which popup the one on screen belongs to. */}
            <Button ref={anchor} view="outlined" selected={open} onClick={() => setOpen(!open)} qa="datetime-picker">
                <Button.Icon>
                    <Calendar />
                </Button.Icon>
                {getNiceRangeText(from, to, timeZone, presets)} [{timeZone}]
            </Button>

            <Popup
                open={open}
                anchorElement={anchor.current}
                placement="bottom-start"
                offset={4}
                onOpenChange={setOpen}
            >
                <div className={styles.panel} data-qa="datetime-picker-popup">
                    <div className={styles.fields}>
                        <div className={styles.field}>
                            <Text variant="subheader-1">From</Text>
                            <TextInput
                                value={inputFrom.text}
                                onUpdate={(text) => setInputFrom({ text, manualOverride: true, error: null })}
                                validationState={inputFrom.error ? 'invalid' : undefined}
                                errorMessage={inputFrom.error ?? undefined}
                                qa="datetime-from"
                            />
                        </div>

                        <div className={styles.field}>
                            <Text variant="subheader-1">To</Text>
                            <TextInput
                                value={inputTo.text}
                                onUpdate={(text) => setInputTo({ text, manualOverride: true, error: null })}
                                validationState={inputTo.error ? 'invalid' : undefined}
                                errorMessage={inputTo.error ?? undefined}
                                qa="datetime-to"
                            />
                        </div>

                        <div className={styles.field}>
                            <Text variant="subheader-1">Timezone</Text>
                            <Select
                                value={[selectedTimeZone]}
                                onUpdate={(value) => setSelectedTimeZone(value[0])}
                                options={availableTimeZones.map((zone) => ({ value: zone, content: zone }))}
                                filterable
                                width="max"
                                qa="datetime-timezone"
                            />
                        </div>

                        <Button view="action" onClick={apply} qa="datetime-apply">
                            Apply
                        </Button>
                    </div>

                    <div className={styles.calendar}>
                        <RangeCalendar
                            value={calendarValue}
                            onUpdate={selectDays}
                            timeZone={selectedTimeZone}
                            // The range can run to the end of today, and no
                            // further: there are no logs in the future, so
                            // later days are not selectable.
                            maxValue={dateTime({ timeZone: selectedTimeZone }).endOf('day')}
                        />
                    </div>

                    <Menu inline className={styles.presets} qa="datetime-presets">
                        {presets.map((preset) => (
                            <Menu.Item
                                key={preset.label}
                                selected={activePreset?.label === preset.label}
                                onClick={() => selectPreset(preset)}
                            >
                                {preset.label}
                            </Menu.Item>
                        ))}
                    </Menu>
                </div>
            </Popup>
        </>
    )
}
