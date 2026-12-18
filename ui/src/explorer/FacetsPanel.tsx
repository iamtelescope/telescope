import {
    useCallback,
    useEffect,
    useRef,
    useState,
    type PointerEvent as ReactPointerEvent,
    type ReactNode,
    type UIEvent,
} from 'react'
import { Alert, Button, Checkbox, Flex, Icon, Link, Skeleton, Spin, Text, TextInput, Tooltip } from '@gravity-ui/uikit'
import { useNavigate } from 'react-router-dom'
import { ChevronDown, ChevronRight, ChevronsCollapseVertical, Magnifier, Xmark } from '@gravity-ui/icons'

import type { FacetColumnResult, FacetsResult } from '@/api/explorer'
import { TopProgress } from '@/components/common/TopProgress'
import { severityColor } from '@/pages/sources/severityColors'
import {
    clampFacetPanelWidth,
    compareNames,
    excludeFacetValue,
    facetDrawnValues,
    facetEffectiveCount,
    facetKeys,
    facetPath,
    facetSearchLimit,
    facetSearchMaxLength,
    facetShownKeys,
    facetShownValues,
    facetValueState,
    keysMatching,
    matchingFacetValues,
    matchesColumnSearch,
    nextFacetLimit,
    onlyFacetValue,
    sameFacet,
    selectedValuesMissing,
    toggleFacetValue,
    visibleFacetKeys,
    type FacetColumnInfo,
    type FacetRef,
    type FacetSearchMode,
    type SelectedFacet,
    type ShownFacetValue,
} from './facets'
import { useFacetValues, type FacetValuesSource } from './useFacetValues'
import { facetsCountComplete, facetsCounted, type FacetsCount } from './windowedFacets'
import { formatRoughSpan, formatSpan } from './windowText'
import { FacetsTools } from './FacetsSettings'
import { FacetsToggle } from './FacetsToggle'
import styles from './FacetsPanel.module.css'

interface FacetsPanelProps {
    open: boolean
    columns: FacetColumnInfo[]
    facets: FacetsResult | null
    valuesSource: FacetValuesSource
    loading: boolean
    error: string
    /** How far back the counts go, for a source whose server counts them part by part. */
    count: FacetsCount | null
    /** The facets are of this many rows on screen alone, until the count of the range lands. */
    ofRows: number | null
    searchMode: FacetSearchMode
    onSearchModeChange: (mode: FacetSearchMode) => void
    onCountMore: () => void
    /** The button of the diagnostics, at the right of the top row. */
    diagnostics?: ReactNode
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
    valuesSource,
    loading,
    error,
    count,
    ofRows,
    searchMode,
    onSearchModeChange,
    onCountMore,
    diagnostics,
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
    const [fold, setFold] = useState(0)
    const byName = new Map((facets?.columns ?? []).map((c) => [c.name, c]))
    const shownColumns = columns
        .filter((c) =>
            c.byKey && search.trim()
                ? facetKeys(c, facets?.columns ?? [], selected, search).length > 0
                : matchesColumnSearch(c, search),
        )
        .sort((a, b) => compareNames(a.displayName, b.displayName))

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
                    <FacetsTools
                        searchMode={searchMode}
                        onSearchModeChange={onSearchModeChange}
                        onCloseAll={() => setFold((current) => current + 1)}
                        diagnostics={diagnostics}
                    />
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
                {ofRows !== null && facets !== null && (
                    <Flex alignItems="center" gap="spacing-2" className={styles.span} qa="explorer-facets-of-rows">
                        {loading && <Spin size="xs" />}
                        <Text color="secondary" variant="body-1" ellipsis className={styles.spanText}>
                            Of the {countFormat.format(ofRows)} {ofRows === 1 ? 'row' : 'rows'} on the page
                            {loading ? ' · counting the range…' : ''}
                        </Text>
                    </Flex>
                )}
                {count && ofRows === null && facets !== null && facetsCounted(count) && !facetsCountComplete(count) && (
                    <Flex
                        alignItems="center"
                        justifyContent="space-between"
                        gap="spacing-2"
                        className={styles.span}
                        qa="explorer-facets-span"
                    >
                        <Text
                            color="secondary"
                            variant="body-1"
                            ellipsis
                            className={styles.spanText}
                            title={`${formatSpan(count.to - count.from)} of ${formatSpan(count.to - count.rangeFrom)}`}
                        >
                            Counted: the newest {formatRoughSpan(count.to - count.from)} of{' '}
                            {formatRoughSpan(count.to - count.rangeFrom)}
                        </Text>
                        {!count.running && !loading && (
                            <Button
                                view="flat-secondary"
                                size="s"
                                onClick={onCountMore}
                                qa="explorer-facets-count-more"
                            >
                                Count more
                            </Button>
                        )}
                    </Flex>
                )}
                {error && <Alert theme="warning" title="Failed to load facets" message={error} />}
                <div className={styles.list} data-of-rows={ofRows !== null && loading} data-qa="explorer-facets-list">
                    {loading && facets === null ? (
                        <Skeleton className={styles.skeleton} qa="explorer-facets-skeleton" />
                    ) : (
                        <>
                            <div className={styles.columns}>
                                {shownColumns.map((column) =>
                                    column.byKey ? (
                                        <FacetMapColumn
                                            key={column.name}
                                            column={column}
                                            facets={facets}
                                            valuesSource={valuesSource}
                                            search={search}
                                            fold={fold}
                                            selected={selected}
                                            onSelectedChange={onSelectedChange}
                                        />
                                    ) : (
                                        <FacetColumn
                                            key={column.name}
                                            facetRef={{ column: column.name }}
                                            displayName={column.displayName}
                                            facet={byName.get(column.name)}
                                            valuesSource={valuesSource}
                                            severity={column.name === severityColumn}
                                            severityRulesHref={severityRulesHref}
                                            fold={fold}
                                            selected={selected}
                                            onSelectedChange={onSelectedChange}
                                        />
                                    ),
                                )}
                            </div>
                            {shownColumns.length === 0 && (
                                <Text color="secondary" className={styles.empty}>
                                    No facet matches the search.
                                </Text>
                            )}
                        </>
                    )}
                </div>
            </Flex>
            <Resizer width={width} onWidthChange={onWidthChange} onResizingChange={setResizing} />
        </aside>
    )
}

interface FacetMapColumnProps {
    column: FacetColumnInfo
    /** "Close all" of the top row: each press has a new number. */
    fold: number
    facets: FacetsResult | null
    valuesSource: FacetValuesSource
    search: string
    selected: SelectedFacet[]
    onSelectedChange: (selected: SelectedFacet[]) => void
}

/** A Map column: its keys, each a facet of its own, closed until asked for. */
function FacetMapColumn({
    column,
    facets,
    valuesSource,
    search,
    fold,
    selected,
    onSelectedChange,
}: FacetMapColumnProps) {
    const [open, setOpen] = useState(true)
    const [folded, setFolded] = useState(fold)
    if (folded !== fold) {
        setFolded(fold)
        setOpen(false)
    }
    // The keys that are open now, and the presses of the button that closes them.
    const [openKeys, setOpenKeys] = useState<ReadonlySet<string>>(new Set())
    const [keysFold, setKeysFold] = useState(0)
    const onKeyOpen = useCallback((key: string, isOpen: boolean) => {
        setOpenKeys((current) => {
            if (current.has(key) === isOpen) {
                return current
            }
            const next = new Set(current)
            if (isOpen) {
                next.add(key)
            } else {
                next.delete(key)
            }
            return next
        })
    }, [])
    const [expanded, setExpanded] = useState(false)
    const [keySearch, setKeySearch] = useState('')
    const found = facetKeys(column, facets?.columns ?? [], selected, search)
    const keys = keysMatching(found, keySearch)
    const shown = visibleFacetKeys(
        column.name,
        keys,
        selected,
        expanded || search.trim() !== '' || keySearch.trim() !== '',
    )
    const hidden = keys.length - shown.length
    return (
        <section data-qa={`explorer-facet-${column.name}`}>
            <FacetHeader
                name={column.name}
                displayName={column.displayName}
                open={open}
                onToggle={() => setOpen(!open)}
                chosen={selected.filter((s) => s.column === column.name).length}
                onClear={() => onSelectedChange(selected.filter((s) => s.column !== column.name))}
                total={{ count: found.length, more: Boolean(facets?.more_keys?.includes(column.name)), of: 'key' }}
                action={
                    open &&
                    openKeys.size > 1 && (
                        <Tooltip content={`Close the keys of ${column.displayName}`}>
                            <Button
                                view="flat-secondary"
                                size="xs"
                                onClick={() => setKeysFold(keysFold + 1)}
                                aria-label={`Close the keys of ${column.displayName}`}
                                qa={`explorer-facet-${column.name}-close-keys`}
                            >
                                <Icon data={ChevronsCollapseVertical} size={12} />
                            </Button>
                        </Tooltip>
                    )
                }
            />
            <div hidden={!open} className={styles.keys} data-qa={`explorer-facet-${column.name}-keys`}>
                {found.length > facetShownKeys && (
                    <TextInput
                        size="s"
                        placeholder={`Search ${column.displayName} keys`}
                        startContent={<Icon data={Magnifier} size={14} className={styles.searchIcon} />}
                        value={keySearch}
                        onUpdate={setKeySearch}
                        hasClear
                        qa={`explorer-facet-${column.name}-key-search`}
                    />
                )}
                {shown.map(({ key, facet }) => (
                    <FacetColumn
                        key={key}
                        facetRef={{ column: column.name, key }}
                        displayName={key || '———'}
                        facet={facet}
                        valuesSource={valuesSource}
                        severity={false}
                        severityRulesHref={null}
                        fold={fold + keysFold}
                        onOpenChange={onKeyOpen}
                        selected={selected}
                        onSelectedChange={onSelectedChange}
                    />
                ))}
                {keys.length === 0 && (
                    <Text color="hint" className={styles.empty}>
                        {found.length > 0 ? 'No key matches the search.' : facets ? 'No keys' : 'No data'}
                    </Text>
                )}
                {hidden > 0 && (
                    <Button
                        view="flat-secondary"
                        size="s"
                        onClick={() => setExpanded(true)}
                        qa={`explorer-facet-${column.name}-all-keys`}
                    >
                        Show all {countFormat.format(keys.length)} keys
                    </Button>
                )}
                {hidden === 0 && facets?.more_keys?.includes(column.name) && (
                    <Text color="secondary" variant="caption-2" className={styles.other}>
                        Only the keys in the most rows are loaded
                    </Text>
                )}
            </div>
        </section>
    )
}

interface FacetHeaderProps {
    name: string
    displayName: string
    open: boolean
    onToggle: () => void
    /** How many values are selected under it. */
    chosen: number
    onClear: () => void
    /** How many keys a Map column has, or how many values a facet has; `more` when not all are loaded. */
    total?: { count: number; more: boolean; of: 'key' | 'value' }
    /** A button of its own, before the total. */
    action?: ReactNode
}

function FacetHeader({ name, displayName, open, onToggle, chosen, onClear, total, action }: FacetHeaderProps) {
    const totalText = total ? `${countFormat.format(total.count)}${total.more ? '+' : ''}` : ''
    return (
        <div className={styles.header}>
            <button type="button" className={styles.headerToggle} aria-expanded={open} onClick={onToggle} title={name}>
                <Icon data={open ? ChevronDown : ChevronRight} size={14} className={styles.arrow} />
                <Text variant="subheader-2" ellipsis>
                    {displayName}
                </Text>
            </button>
            {chosen > 0 && (
                <>
                    <span className={styles.counter} data-qa={`explorer-facet-${name}-selected`}>
                        {chosen}
                    </span>
                    <Tooltip content={`Clear ${displayName}`}>
                        <Button
                            view="flat-secondary"
                            size="xs"
                            onClick={onClear}
                            aria-label={`Clear ${displayName}`}
                            qa={`explorer-facet-${name}-clear`}
                        >
                            <Icon data={Xmark} size={12} />
                        </Button>
                    </Tooltip>
                </>
            )}
            {action}
            {total && total.count > 0 && (
                <span
                    className={styles.total}
                    title={`${totalText} ${total.of}${total.count === 1 && !total.more ? '' : 's'}`}
                    data-qa={`explorer-facet-${name}-total`}
                >
                    {totalText}
                </span>
            )}
        </div>
    )
}

interface FacetColumnProps {
    facetRef: FacetRef
    displayName: string
    facet: FacetColumnResult | undefined
    valuesSource: FacetValuesSource
    severity: boolean
    severityRulesHref: string | null
    fold: number
    /** A key of a Map column says when it opens and closes. */
    onOpenChange?: (key: string, open: boolean) => void
    selected: SelectedFacet[]
    onSelectedChange: (selected: SelectedFacet[]) => void
}

function FacetColumn(props: FacetColumnProps) {
    const { facetRef, displayName, facet, fold, onOpenChange, selected, onSelectedChange } = props
    const path = facetPath(facetRef)
    const chosen = selected.filter((s) => sameFacet(s, facetRef)).length
    const [open, setOpen] = useState(facetRef.key === undefined || chosen > 0)
    // A Map column can have hundreds of keys: the values of one are drawn when it is first opened.
    const [drawn, setDrawn] = useState(open)
    const [folded, setFolded] = useState(fold)
    if (folded !== fold) {
        setFolded(fold)
        setOpen(false)
    }
    const key = facetRef.key
    useEffect(() => {
        if (key === undefined || !onOpenChange) {
            return
        }
        onOpenChange(key, open)
        return () => onOpenChange(key, false)
    }, [key, open, onOpenChange])
    return (
        <section className={styles.facet} data-fresh={Boolean(facet?.fresh)} data-qa={`explorer-facet-${path}`}>
            <FacetHeader
                name={path}
                displayName={displayName}
                open={open}
                onToggle={() => {
                    setOpen(!open)
                    setDrawn(true)
                }}
                chosen={chosen}
                onClear={() => onSelectedChange(selected.filter((s) => !sameFacet(s, facetRef)))}
                total={facet && { count: facet.values.length, more: facet.truncated, of: 'value' }}
            />
            <div hidden={!open}>{drawn && <FacetValues {...props} open={open} />}</div>
        </section>
    )
}

/** How long typing in the search of a facet waits before the server is asked. */
const searchDelayMs = 300

function FacetValues({
    facetRef,
    displayName,
    facet: first,
    valuesSource,
    open,
    severity,
    severityRulesHref,
    selected,
    onSelectedChange,
}: FacetColumnProps & { open: boolean }) {
    const [search, setSearch] = useState('')
    const [drawn, setDrawn] = useState(facetDrawnValues)
    // Both limits are of one run; the next one starts over.
    const [asked, setAsked] = useState({ run: -1, limit: 0 })
    const [askedFound, setAskedFound] = useState({ run: -1, search: '', limit: 0 })
    const navigate = useNavigate()

    const { run, mode } = valuesSource
    const needle = search.trim()
    const moreLimit = first?.truncated && asked.run === run ? asked.limit : 0
    const more = useFacetValues({
        source: valuesSource,
        facetRef,
        limit: moreLimit,
        search: '',
        enabled: open && needle === '',
    })
    const facet = (moreLimit > 0 && more.facet) || first

    // With every value loaded the search stays in the browser.
    const onServer = needle !== '' && Boolean(facet?.truncated)
    const foundLimit = askedFound.run === run && askedFound.search === needle ? askedFound.limit : facetSearchLimit
    const found = useFacetValues({
        source: valuesSource,
        facetRef,
        limit: onServer ? foundLimit : 0,
        search: needle,
        enabled: open,
        delay: searchDelayMs,
    })
    const foundFacet = onServer ? found.facet : null

    const loaded = facet?.values ?? []
    const missing = selectedValuesMissing(selected, facetRef, loaded, Boolean(facet?.truncated))
    const all: ShownFacetValue[] = [...loaded, ...missing]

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

    const shown: ShownFacetValue[] = foundFacet
        ? [
              ...foundFacet.values,
              ...matchingFacetValues(missing, needle, mode).filter(
                  (m) => !foundFacet.values.some((v) => v.value === m.value),
              ),
          ]
        : matchingFacetValues(all, needle, mode)
    const listed = needle ? foundFacet : facet
    const reading = onServer ? found : more
    const nextLimit = listed?.truncated ? nextFacetLimit(onServer ? foundLimit : moreLimit) : null
    const loadMore = () => {
        if (nextLimit === null) {
            return
        }
        // A list scrolled to its end has no scroll left to draw the next rows by.
        setDrawn((n) => n + facetDrawnValues)
        if (onServer) {
            setAskedFound({ run, search: needle, limit: nextLimit })
        } else {
            setAsked({ run, limit: nextLimit })
        }
    }
    const onScroll = (event: UIEvent<HTMLDivElement>) => {
        const { scrollTop, clientHeight, scrollHeight } = event.currentTarget
        if (drawn < shown.length && scrollTop + 2 * clientHeight >= scrollHeight) {
            setDrawn(drawn + facetDrawnValues)
        }
    }
    const qa = `explorer-facet-${facetPath(facetRef)}`

    return (
        <Flex direction="column" className={styles.values}>
            {all.length > facetShownValues && (
                <TextInput
                    size="s"
                    placeholder={mode === 'like' ? `${displayName} like: 45%, a_c` : `Search ${displayName}`}
                    startContent={<Icon data={Magnifier} size={14} className={styles.searchIcon} />}
                    value={search}
                    onUpdate={(value) => {
                        setSearch(value)
                        setDrawn(facetDrawnValues)
                    }}
                    controlProps={{ maxLength: facetSearchMaxLength }}
                    endContent={onServer && found.loading ? <Spin size="xs" /> : undefined}
                    hasClear
                    className={styles.valueSearch}
                    qa={`${qa}-search`}
                />
            )}
            <div className={styles.scroll} onScroll={onScroll} data-qa={`${qa}-values`}>
                {shown.slice(0, drawn).map((value) => (
                    <FacetValueRow
                        key={value.value ?? '\u0000null'}
                        facetRef={facetRef}
                        value={value}
                        severity={severity}
                        selected={selected}
                        onSelectedChange={onSelectedChange}
                    />
                ))}
            </div>
            {shown.length === 0 && !(onServer && !foundFacet) && (
                <Text color="hint" className={styles.empty}>
                    No value matches the search.
                </Text>
            )}
            {reading.error && (
                <Text color="danger" variant="caption-2" className={styles.other} qa={`${qa}-error`}>
                    {reading.error}
                </Text>
            )}
            {(listed || reading.error) && (
                <Flex alignItems="center" justifyContent="space-between" gap="spacing-1">
                    {listed && listed.other > 0 ? (
                        <Text color="secondary" variant="caption-2" className={styles.other} qa={`${qa}-other`}>
                            +{listed.narrowed_other !== undefined && `${countFormat.format(listed.narrowed_other)} / `}
                            {countFormat.format(listed.other)} other
                            {listed.truncated && nextLimit === null ? ', search for the rest' : ''}
                        </Text>
                    ) : (
                        <span />
                    )}
                    {reading.error ? (
                        <Button view="flat-secondary" size="s" onClick={reading.retry} qa={`${qa}-retry`}>
                            Try again
                        </Button>
                    ) : (
                        (nextLimit !== null || reading.loading) && (
                            <Button
                                view="flat-secondary"
                                size="s"
                                onClick={loadMore}
                                loading={reading.loading}
                                qa={`${qa}-more`}
                            >
                                Load more
                            </Button>
                        )
                    )}
                </Flex>
            )}
        </Flex>
    )
}

interface FacetValueRowProps {
    facetRef: FacetRef
    value: ShownFacetValue
    severity: boolean
    selected: SelectedFacet[]
    onSelectedChange: (selected: SelectedFacet[]) => void
}

function FacetValueRow({ facetRef, value, severity, selected, onSelectedChange }: FacetValueRowProps) {
    const state = facetValueState(selected, facetRef, value.value)
    const empty = value.value === null || value.value === ''
    const label = value.value === null ? 'no value' : value.value === '' ? 'an empty value' : value.value
    const effective = value.unknown ? null : facetEffectiveCount(value)
    const rows =
        effective === null
            ? 'rows not counted'
            : value.narrowed === undefined
              ? `${countFormat.format(value.count)} rows`
              : `${countFormat.format(effective)} of ${countFormat.format(value.count)} rows`
    const toggle = () => onSelectedChange(toggleFacetValue(selected, facetRef, value.value))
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
            data-none={effective === 0}
            data-fresh={Boolean(value.fresh)}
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
            <span className={styles.count}>
                {value.narrowed !== undefined && (
                    <>
                        <Text variant="caption-2" qa="explorer-facet-narrowed">
                            {countFormat.format(value.narrowed)}
                        </Text>
                        <Text color="hint" variant="caption-2">
                            {' / '}
                        </Text>
                    </>
                )}
                <Text
                    color={value.narrowed === undefined ? 'secondary' : 'hint'}
                    variant="caption-2"
                    qa="explorer-facet-count"
                >
                    {value.unknown ? '' : countFormat.format(value.count)}
                </Text>
            </span>
            <span className={styles.actions}>
                <Button
                    view="flat"
                    size="xs"
                    onClick={() => onSelectedChange(onlyFacetValue(selected, facetRef, value.value))}
                    title={`Only ${label}`}
                >
                    Only
                </Button>
                <Button
                    view="flat"
                    size="xs"
                    onClick={() => onSelectedChange(excludeFacetValue(selected, facetRef, value.value))}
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
