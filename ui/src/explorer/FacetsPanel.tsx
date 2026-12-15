import { useCallback, useRef, useState, type PointerEvent as ReactPointerEvent } from 'react'
import { Alert, Button, Checkbox, Flex, Icon, Link, Skeleton, Text, TextInput, Tooltip } from '@gravity-ui/uikit'
import { useNavigate } from 'react-router-dom'
import { ChevronDown, ChevronRight, Magnifier, Xmark } from '@gravity-ui/icons'

import type { FacetColumnResult, FacetsResult, FacetValueResult } from '@/api/explorer'
import { TopProgress } from '@/components/common/TopProgress'
import { severityColor } from '@/pages/sources/severityColors'
import {
    clampFacetPanelWidth,
    excludeFacetValue,
    facetOtherRows,
    facetShownValues,
    facetValueState,
    matchesColumnSearch,
    onlyFacetValue,
    selectedValuesMissing,
    toggleFacetValue,
    visibleFacetValues,
    type FacetColumnInfo,
    type SelectedFacet,
} from './facets'
import { FacetsToggle } from './FacetsToggle'
import styles from './FacetsPanel.module.css'

interface FacetsPanelProps {
    open: boolean
    columns: FacetColumnInfo[]
    facets: FacetsResult | null
    loading: boolean
    error: string
    severityColumn: string
    /** Where the severity rules of the source are shown, when its severity comes from them. */
    severityRulesHref: string | null
    width: number
    onWidthChange: (width: number) => void
    selected: SelectedFacet[]
    onSelectedChange: (selected: SelectedFacet[]) => void
    onClose: () => void
}

const countFormat = new Intl.NumberFormat()

export function FacetsPanel({
    open,
    columns,
    facets,
    loading,
    error,
    severityColumn,
    severityRulesHref,
    width,
    onWidthChange,
    selected,
    onSelectedChange,
    onClose,
}: FacetsPanelProps) {
    const [search, setSearch] = useState('')
    const [resizing, setResizing] = useState(false)
    const byName = new Map((facets?.columns ?? []).map((c) => [c.name, c]))
    const shownColumns = columns.filter((c) => matchesColumnSearch(c, search))

    return (
        <aside
            className={styles.root}
            style={open ? { width: `${width}%` } : undefined}
            data-open={open}
            data-resizing={resizing}
            inert={!open}
            data-qa="explorer-facets"
        >
            <Flex direction="column" gap="spacing-2" className={styles.body} style={{ width: `${width}cqw` }}>
                {open && loading && <TopProgress qa="explorer-facets-progress" />}
                <div className={styles.top}>
                    <FacetsToggle open onToggle={onClose} />
                </div>
                {!(loading && facets === null) && (
                    <TextInput
                        size="m"
                        placeholder="Search facets"
                        startContent={<Icon data={Magnifier} size={16} className={styles.searchIconM} />}
                        value={search}
                        onUpdate={setSearch}
                        hasClear
                        qa="explorer-facets-search"
                    />
                )}
                {error && <Alert theme="warning" title="Failed to load facets" message={error} />}
                {loading && facets === null ? (
                    <Skeleton className={styles.skeleton} qa="explorer-facets-skeleton" />
                ) : (
                    <>
                        <div className={styles.columns}>
                            {shownColumns.map((column) => (
                                <FacetColumn
                                    key={column.name}
                                    column={column}
                                    facet={byName.get(column.name)}
                                    severity={column.name === severityColumn}
                                    severityRulesHref={severityRulesHref}
                                    selected={selected}
                                    onSelectedChange={onSelectedChange}
                                />
                            ))}
                        </div>
                        {shownColumns.length === 0 && (
                            <Text color="secondary" className={styles.empty}>
                                No facet matches the search.
                            </Text>
                        )}
                    </>
                )}
            </Flex>
            <Resizer width={width} onWidthChange={onWidthChange} onResizingChange={setResizing} />
        </aside>
    )
}

interface FacetColumnProps {
    column: FacetColumnInfo
    facet: FacetColumnResult | undefined
    severity: boolean
    severityRulesHref: string | null
    selected: SelectedFacet[]
    onSelectedChange: (selected: SelectedFacet[]) => void
}

function FacetColumn(props: FacetColumnProps) {
    const { column, selected, onSelectedChange } = props
    const [open, setOpen] = useState(true)
    const chosen = selected.filter((s) => s.column === column.name).length
    return (
        <section data-qa={`explorer-facet-${column.name}`}>
            <div className={styles.header}>
                <button
                    type="button"
                    className={styles.headerToggle}
                    aria-expanded={open}
                    onClick={() => setOpen(!open)}
                    title={column.name}
                >
                    <Icon data={open ? ChevronDown : ChevronRight} size={14} className={styles.arrow} />
                    <Text variant="subheader-2" ellipsis>
                        {column.displayName}
                    </Text>
                </button>
                {chosen > 0 && (
                    <>
                        <span className={styles.counter} data-qa={`explorer-facet-${column.name}-selected`}>
                            {chosen}
                        </span>
                        <Tooltip content={`Clear ${column.displayName}`}>
                            <Button
                                view="flat-secondary"
                                size="xs"
                                onClick={() => onSelectedChange(selected.filter((s) => s.column !== column.name))}
                                aria-label={`Clear ${column.displayName}`}
                                qa={`explorer-facet-${column.name}-clear`}
                            >
                                <Icon data={Xmark} size={12} />
                            </Button>
                        </Tooltip>
                    </>
                )}
            </div>
            <div hidden={!open}>
                <FacetValues {...props} />
            </div>
        </section>
    )
}

function FacetValues({ column, facet, severity, severityRulesHref, selected, onSelectedChange }: FacetColumnProps) {
    const [search, setSearch] = useState('')
    const navigate = useNavigate()

    const loaded = facet?.values ?? []
    const all = [...loaded, ...selectedValuesMissing(selected, column.name, loaded)]

    if (severity && severityRulesHref && loaded.length > 0 && loaded.every((v) => v.value === null)) {
        return (
            <Text color="secondary" className={styles.empty} qa="explorer-facet-no-severity">
                No line has a severity. It comes from the{' '}
                <Link
                    href={severityRulesHref}
                    onClick={(event) => {
                        if (event.metaKey || event.ctrlKey || event.shiftKey || event.button !== 0) {
                            return
                        }
                        event.preventDefault()
                        navigate(severityRulesHref)
                    }}
                >
                    severity rules
                </Link>{' '}
                of the source.
            </Text>
        )
    }

    if (all.length === 0) {
        return (
            <Text color="hint" className={styles.empty}>
                {facet ? 'No rows' : 'No data'}
            </Text>
        )
    }

    const { shown } = visibleFacetValues(all, search, true)
    const other = search || !facet ? 0 : facetOtherRows(facet, [])

    return (
        <Flex direction="column" className={styles.values}>
            {all.length > facetShownValues && (
                <TextInput
                    size="s"
                    placeholder={`Search ${column.displayName}`}
                    startContent={<Icon data={Magnifier} size={14} className={styles.searchIcon} />}
                    value={search}
                    onUpdate={setSearch}
                    hasClear
                    className={styles.valueSearch}
                    qa={`explorer-facet-${column.name}-search`}
                />
            )}
            <div className={styles.scroll} data-qa={`explorer-facet-${column.name}-values`}>
                {shown.map((value) => (
                    <FacetValueRow
                        key={value.value ?? '\u0000null'}
                        column={column}
                        value={value}
                        severity={severity}
                        selected={selected}
                        onSelectedChange={onSelectedChange}
                    />
                ))}
            </div>
            {shown.length === 0 && (
                <Text color="hint" className={styles.empty}>
                    No value matches the search.
                </Text>
            )}
            {other > 0 && (
                <Text color="secondary" variant="caption-2" className={styles.other}>
                    +{countFormat.format(other)} other{facet?.truncated ? ', more values not loaded' : ''}
                </Text>
            )}
        </Flex>
    )
}

interface FacetValueRowProps {
    column: FacetColumnInfo
    value: FacetValueResult
    severity: boolean
    selected: SelectedFacet[]
    onSelectedChange: (selected: SelectedFacet[]) => void
}

function FacetValueRow({ column, value, severity, selected, onSelectedChange }: FacetValueRowProps) {
    const state = facetValueState(selected, column.name, value.value)
    const empty = value.value === null || value.value === ''
    const label = value.value === null ? 'no value' : value.value === '' ? 'an empty value' : value.value
    const rows = `${countFormat.format(value.count)} rows`
    const toggle = () => onSelectedChange(toggleFacetValue(selected, column.name, value.value))
    return (
        <div
            className={styles.value}
            onClick={(event) => {
                if (!(event.target as Element).closest('label, button')) {
                    toggle()
                }
            }}
            data-qa="explorer-facet-value"
            data-state={state ?? 'none'}
            title={`${label}: ${rows}`}
        >
            <Checkbox
                size="m"
                checked={state === 'included'}
                indeterminate={state === 'excluded'}
                onUpdate={toggle}
                controlProps={{ 'aria-label': label }}
                qa="explorer-facet-check"
            />
            <span className={styles.label}>
                {severity && (
                    <span className={styles.swatch} style={{ backgroundColor: severityColor(value.value ?? '') }} />
                )}
                <Text
                    className={empty ? styles.emptyValue : styles.valueText}
                    ellipsis
                    color={state === 'excluded' ? 'secondary' : undefined}
                    qa="explorer-facet-label"
                >
                    {empty ? '———' : value.value}
                </Text>
            </span>
            <Text color="secondary" variant="caption-2" className={styles.count} qa="explorer-facet-count">
                {countFormat.format(value.count)}
            </Text>
            <span className={styles.actions}>
                <Button
                    view="flat"
                    size="xs"
                    onClick={() => onSelectedChange(onlyFacetValue(selected, column.name, value.value))}
                    title={`Only ${label}`}
                >
                    Only
                </Button>
                <Button
                    view="flat"
                    size="xs"
                    onClick={() => onSelectedChange(excludeFacetValue(selected, column.name, value.value))}
                    title={`Leave out ${label}`}
                >
                    Exclude
                </Button>
            </span>
        </div>
    )
}

/** Gravity has no split pane, so the panel's edge is a drag handle of its own. */
interface ResizerProps {
    width: number
    onWidthChange: (width: number) => void
    onResizingChange: (resizing: boolean) => void
}

function Resizer({ width, onWidthChange, onResizingChange }: ResizerProps) {
    const start = useRef<{ x: number; width: number; total: number } | null>(null)

    const onPointerDown = useCallback(
        (event: ReactPointerEvent<HTMLDivElement>) => {
            event.preventDefault()
            event.currentTarget.setPointerCapture(event.pointerId)
            const split = event.currentTarget.closest('[data-facets-split]')
            start.current = { x: event.clientX, width, total: split?.getBoundingClientRect().width || 1 }
            onResizingChange(true)
        },
        [width, onResizingChange],
    )
    const onPointerMove = useCallback(
        (event: ReactPointerEvent<HTMLDivElement>) => {
            if (start.current) {
                const moved = ((event.clientX - start.current.x) / start.current.total) * 100
                onWidthChange(clampFacetPanelWidth(start.current.width + moved))
            }
        },
        [onWidthChange],
    )
    const onPointerUp = useCallback(() => {
        start.current = null
        onResizingChange(false)
    }, [onResizingChange])

    return (
        <div
            className={styles.resizer}
            role="separator"
            aria-orientation="vertical"
            aria-label="Resize facets"
            onPointerDown={onPointerDown}
            onPointerMove={onPointerMove}
            onPointerUp={onPointerUp}
            onPointerCancel={onPointerUp}
            data-qa="explorer-facets-resizer"
        />
    )
}
