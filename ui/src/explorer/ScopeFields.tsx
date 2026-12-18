import { useRef, useState } from 'react'
import { Button, Checkbox, Icon, Label, Popup, Spin, Switch, Text, TextInput, Tooltip } from '@gravity-ui/uikit'
import { ChevronDown, ChevronRight, Hierarchy, Magnifier, TriangleExclamation, Xmark } from '@gravity-ui/icons'

import { fetchScopeValues } from '@/api/explorer'
import type { ScopeField, Source } from '@/api/sources'
import { useRemoteSearch } from '@/app/useRemoteSearch'
import { focusScopeField, handleScopeKey, SCOPE_ITEM } from './scopeKeyboard'
import {
    formatScopeSelection,
    joinScopeValues,
    listScopeLabels,
    missingScopeFields,
    parentSelection,
    scopeLabel,
    splitScopeValues,
} from './scopeSelection'
import styles from './ScopeFields.module.css'

const countFormat = new Intl.NumberFormat()

/** A list this short says nothing about how many values there are. */
const VALUES_WITHOUT_TOTAL = 10

interface ScopeFieldsProps {
    source: Source
    value: Record<string, string>
    onChange: (name: string, value: string) => void
    open: boolean
    onOpenChange: (open: boolean) => void
    /** Enter: run the query with what is chosen. */
    onApply: () => void
}

/** The scope of a ClickHouse source: one button, and a section per field in its popup. */
export function ScopeFields({ source, value, onChange, open, onOpenChange, onApply }: ScopeFieldsProps) {
    const anchor = useRef<HTMLButtonElement>(null)
    /** Fields whose "Filter by" is off. Kept here, as the popup forgets on close. */
    const [unfiltered, setUnfiltered] = useState<string[]>([])
    const missing = missingScopeFields(source, value)
    const panel = useRef<HTMLDivElement>(null)
    const focusField = () => focusScopeField(panel.current, missing[0])

    return (
        <>
            <Button ref={anchor} view="outlined" selected={open} onClick={() => onOpenChange(!open)} qa="open-scope">
                <Button.Icon>
                    <Icon data={Hierarchy} size={16} />
                </Button.Icon>
                {missing.length > 0 ? 'Scope' : `Scope: ${formatScopeSelection(source, value)}`}
            </Button>
            {missing.length > 0 && (
                <Label size="s" theme="warning" icon={<Icon data={TriangleExclamation} size={14} />} qa="scope-missing">
                    Choose {listScopeLabels(source, missing)}
                </Label>
            )}
            <Popup
                open={open}
                anchorElement={anchor.current}
                placement="bottom-start"
                offset={4}
                onOpenChange={onOpenChange}
                onTransitionIn={focusField}
            >
                <div
                    ref={panel}
                    className={styles.panel}
                    data-qa="scope-popup"
                    onKeyDown={(event) => handleScopeKey(event, missing.length > 0 ? focusField : onApply)}
                >
                    {source.scope.map((field) => (
                        <FieldSection
                            key={field.column}
                            source={source}
                            field={field}
                            value={value}
                            onSelect={(next) => onChange(field.column, joinScopeValues(next))}
                            filtered={!unfiltered.includes(field.column)}
                            onFilteredChange={(on) =>
                                setUnfiltered((current) =>
                                    on ? current.filter((name) => name !== field.column) : [...current, field.column],
                                )
                            }
                        />
                    ))}
                </div>
            </Popup>
        </>
    )
}

interface FieldSectionProps {
    source: Source
    field: ScopeField
    value: Record<string, string>
    onSelect: (next: string[]) => void
    /** Only the values found under what is chosen in the fields above. */
    filtered: boolean
    onFilteredChange: (filtered: boolean) => void
}

function FieldSection({ source, field, value, onSelect, filtered, onFilteredChange }: FieldSectionProps) {
    const [expanded, setExpanded] = useState(true)
    const [problem, setProblem] = useState('')
    const byHand = field.values === 'any'
    const label = scopeLabel(source, field.column)
    const selected = splitScopeValues(value[field.column])
    const chosenAbove = parentSelection(source, field, value)
    const parents = filtered ? chosenAbove : {}

    const search = useRemoteSearch<string>(
        async (text, _offset, signal) => {
            const r = await fetchScopeValues(
                source.slug,
                { field: field.column, search: text, selected: parents },
                signal,
            )
            if (r.aborted) {
                return null
            }
            if (!r.result || !r.data || r.validation?.result === false) {
                setProblem(
                    [...r.errors, ...Object.values(r.validation?.fields ?? {})].join('; ') || 'Could not load values',
                )
                return null
            }
            setProblem('')
            return r.data
        },
        [source.slug, field.column, JSON.stringify(parents)],
        (v) => v,
        !byHand,
    )

    const typed = search.filter.trim()
    const found = byHand ? [] : search.items
    const loading = !byHand && search.loading
    // A chosen value past the first hundred stays in sight; a search shows only what it found.
    const rows = typed && !byHand ? found : [...selected.filter((v) => !found.includes(v)), ...found]
    const canUseTyped = typed !== '' && (byHand || field.allow_other === true) && !rows.includes(typed) && !loading
    const searchInput = useRef<HTMLInputElement>(null)

    const toggle = (item: string) => {
        if (!selected.includes(item)) {
            onSelect([...selected, item])
            return
        }
        onSelect(selected.filter((v) => v !== item))
        if (!found.includes(item)) {
            // Its row goes away, and the focus would go with it.
            searchInput.current?.focus()
        }
    }

    const pick = (item: string) => {
        if (!selected.includes(item)) {
            onSelect([...selected, item])
        }
        search.setFilter('')
    }

    const useTyped = () => {
        pick(typed)
        searchInput.current?.focus()
    }

    const onEnter = () => {
        const matching = rows.filter((item) => item.toLowerCase().includes(typed.toLowerCase()))
        if (byHand && canUseTyped) {
            useTyped()
        } else if (rows.includes(typed)) {
            pick(typed)
        } else if (typed && !loading && matching.length === 1) {
            pick(matching[0])
        } else if (canUseTyped && matching.length === 0) {
            // Nothing like it in the list: Enter adds what was typed.
            useTyped()
        }
    }

    return (
        <section data-qa={`scope-field-${field.column}`} data-column={field.column}>
            <div className={styles.header}>
                <button
                    type="button"
                    className={styles.headerToggle}
                    aria-expanded={expanded}
                    onClick={() => setExpanded(!expanded)}
                    title={field.column}
                >
                    <Icon data={expanded ? ChevronDown : ChevronRight} size={14} className={styles.arrow} />
                    <Text variant="subheader-2" ellipsis>
                        {label}
                    </Text>
                </button>
                {loading && <Spin size="xs" />}
                {field.required && selected.length === 0 && (
                    <Label size="xs" theme="warning" icon={<Icon data={TriangleExclamation} size={12} />}>
                        Required
                    </Label>
                )}
                {selected.length > 0 && (
                    <>
                        <span className={styles.counter}>{selected.length}</span>
                        <Tooltip content={`Clear ${label}`}>
                            <Button
                                view="flat-secondary"
                                size="xs"
                                onClick={() => onSelect([])}
                                aria-label={`Clear ${label}`}
                                qa={`scope-field-${field.column}-clear`}
                            >
                                <Icon data={Xmark} size={12} />
                            </Button>
                        </Tooltip>
                    </>
                )}
            </div>

            <div hidden={!expanded}>
                <div className={styles.values}>
                    {field.depends_on && (
                        <Switch
                            size="m"
                            className={styles.dependency}
                            checked={filtered}
                            onUpdate={onFilteredChange}
                            disabled={Object.keys(chosenAbove).length === 0}
                            qa={`scope-field-${field.column}-filtered`}
                        >
                            Filter by {scopeLabel(source, field.depends_on)}
                        </Switch>
                    )}
                    <TextInput
                        controlRef={searchInput}
                        size="s"
                        value={search.filter}
                        onUpdate={search.setFilter}
                        onKeyDown={(event) => event.key === 'Enter' && onEnter()}
                        placeholder={
                            byHand
                                ? 'Type a value and press Enter'
                                : field.allow_other
                                  ? `Search ${label}, or add a value`
                                  : `Search ${label}`
                        }
                        startContent={<Icon data={Magnifier} size={14} className={styles.searchIcon} />}
                        endContent={
                            canUseTyped && (
                                <Button
                                    view="flat-action"
                                    size="xs"
                                    onClick={useTyped}
                                    title={`Add ${typed}`}
                                    qa={`scope-field-${field.column}-add`}
                                >
                                    Add
                                </Button>
                            )
                        }
                        hasClear
                        className={styles.valueSearch}
                    />
                    {problem && (
                        <Text color="danger" variant="caption-2" className={styles.note}>
                            {problem}
                        </Text>
                    )}
                    <div className={styles.scroll}>
                        {rows.map((item) => (
                            <div
                                key={item}
                                {...{ [SCOPE_ITEM]: '' }}
                                className={styles.value}
                                onClick={(event) => {
                                    if (!(event.target as Element).closest('label, button')) {
                                        toggle(item)
                                    }
                                }}
                                title={item}
                            >
                                <Checkbox
                                    size="m"
                                    checked={selected.includes(item)}
                                    onUpdate={() => toggle(item)}
                                    controlProps={{ 'aria-label': item }}
                                />
                                <span className={styles.label}>
                                    <Text className={styles.valueText} ellipsis>
                                        {item}
                                    </Text>
                                </span>
                                <span className={styles.actions}>
                                    <Button
                                        view="flat"
                                        size="xs"
                                        onClick={() => onSelect([item])}
                                        title={`Only ${item}`}
                                    >
                                        Only
                                    </Button>
                                </span>
                            </div>
                        ))}
                    </div>
                    {rows.length === 0 && !loading && !problem && !byHand && (
                        <Text color="hint" className={styles.note}>
                            {!typed
                                ? 'No values'
                                : canUseTyped
                                  ? 'No value matches the search. Press Enter to add it.'
                                  : 'No value matches the search.'}
                        </Text>
                    )}
                    {!byHand && !problem && search.total > VALUES_WITHOUT_TOTAL && (
                        <Text
                            color="secondary"
                            variant="caption-2"
                            className={styles.note}
                            qa={`scope-field-${field.column}-total`}
                        >
                            {search.total > found.length
                                ? `${countFormat.format(found.length)} of ${countFormat.format(search.total)}, search for the rest`
                                : `${countFormat.format(search.total)} values`}
                        </Text>
                    )}
                </div>
            </div>
        </section>
    )
}
