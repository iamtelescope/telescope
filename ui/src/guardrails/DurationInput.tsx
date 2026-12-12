import { useState } from 'react'
import { Flex, NumberInput, Select } from '@gravity-ui/uikit'

import { DURATION_UNITS, joinDuration, splitDuration, type DurationUnit } from './limitsMath'
import styles from './GuardrailsPanel.module.css'

interface DurationInputProps {
    id?: string
    valueMs: number
    onChange: (ms: number) => void
    disabled?: boolean
    invalid?: boolean
    qa?: string
}

/**
 * A number and its unit. The unit is the reader's choice and is kept while they
 * type: re-deriving it from the value would turn "60 s" into "1 m" under the
 * cursor.
 */
export function DurationInput({ id, valueMs, onChange, disabled, invalid, qa }: DurationInputProps) {
    const initial = splitDuration(valueMs)
    const [unit, setUnit] = useState<DurationUnit>(initial.unit)
    const value = valueMs / joinDuration(1, unit)

    return (
        <Flex gap="spacing-2" alignItems="center" qa={qa}>
            <NumberInput
                id={id}
                className={styles.number}
                value={Number.isFinite(value) ? value : null}
                onUpdate={(next) => onChange(next === null ? 0 : joinDuration(next, unit))}
                min={0}
                allowDecimal
                disabled={disabled}
                validationState={invalid ? 'invalid' : undefined}
            />
            <Select
                className={styles.unit}
                value={[unit]}
                options={DURATION_UNITS}
                onUpdate={(next) => {
                    const nextUnit = next[0] as DurationUnit
                    setUnit(nextUnit)
                    onChange(joinDuration(value, nextUnit))
                }}
                disabled={disabled}
                qa={qa ? `${qa}-unit` : undefined}
            />
        </Flex>
    )
}
