import { DefinitionList, Flex, Icon, Label, Text } from '@gravity-ui/uikit'
import { Check } from '@gravity-ui/icons'
import { DataTable, type DataTableColumn } from '@/components/table/DataTable'

import { severityFromRules, type ColumnDraft } from '@/api/sources'
import { Section } from '@/components/layout/Section'
import { KindBadge } from '@/pages/connections/KindIcon'
import { severityColor } from './severityColors'
import { SourceTypeBadge } from './SourceTypeBadge'
import { FlyqlHighlight } from '@/components/common/FlyqlHighlight'
import {
    DEFAULT_GRAPH_PARALLEL_QUERIES,
    graphWindowText,
    hasFixedSchema,
    isTableKind,
    splitColumnList,
    type SourceDraft,
} from './sourceDraft'
import styles from './SourceSummary.module.css'

function NotSet() {
    return (
        <Text variant="body-1" color="hint">
            not set
        </Text>
    )
}

/** The flags, each its own sortable column with a read-only switch. */
const FLAGS: { id: keyof ColumnDraft; name: string }[] = [
    { id: 'autocomplete', name: 'Autocomplete' },
    { id: 'suggest', name: 'Suggest' },
    { id: 'jsonstring', name: 'JSON string' },
    { id: 'group_by', name: 'Group by' },
    { id: 'facet', name: 'Facet' },
]

/**
 * A column flag, read-only.
 *
 * A switch per flag meant four coloured tracks on every row -- the table read as
 * a block of green with the actual column names lost in it.
 *
 * The off state is blank rather than a dash: with four flag columns and most of
 * them off, a dash in every empty cell is what the checks had to compete with.
 * Nothing there means the marks are the only thing in the column, which is what
 * makes them findable.
 */
function FlagMark({ on, label }: { on: boolean; label: string }) {
    if (!on) {
        return <span className={styles.flag} title={`${label}: off`} />
    }
    return (
        <span className={styles.flag} title={`${label}: on`}>
            <Icon data={Check} size={16} className={styles.flagOn} />
        </span>
    )
}

const COLUMN_TABLE: DataTableColumn<ColumnDraft>[] = [
    { id: 'name', name: 'Name', meta: { sort: true } },
    { id: 'display_name', name: 'Display name', meta: { sort: true }, template: (c) => c.display_name || '—' },
    { id: 'type', name: 'Type', meta: { sort: true } },
    ...FLAGS.map<DataTableColumn<ColumnDraft>>((flag) => ({
        id: flag.id,
        name: flag.name,
        meta: { sort: true },
        align: 'center',
        template: (column) => <FlagMark on={Boolean(column[flag.id])} label={`${column.name}: ${flag.name}`} />,
    })),
    { id: 'values', name: 'Values', meta: { sort: true }, template: (c) => c.values || '—' },
]

const graphRows = (draft: SourceDraft) =>
    draft.sourceType === 'logs'
        ? [
              { name: 'Graph in one query up to', value: graphWindowText(draft.graphWindowSeconds) },
              {
                  name: 'Parallel graph queries',
                  value: String(draft.graphParallelQueries ?? DEFAULT_GRAPH_PARALLEL_QUERIES),
              },
          ]
        : []

/**
 * Human labels for the target fields each kind actually uses.
 *
 * `flyql` marks a value that is a FlyQL expression rather than a plain string,
 * so it can be shown the way the editor shows it instead of as flat text.
 */
function targetRows(draft: SourceDraft): { name: string; value: string; flyql?: 'query' | 'columns' }[] {
    switch (draft.kind) {
        case 'clickhouse':
            return [
                { name: 'Database', value: draft.database },
                { name: 'Table', value: draft.table },
                { name: 'Query settings', value: draft.settings },
                ...graphRows(draft),
            ]
        case 'starrocks':
            return [
                { name: 'Catalog', value: draft.catalog },
                { name: 'Database', value: draft.database },
                { name: 'Table', value: draft.table },
                { name: 'Query hints', value: draft.settings },
                ...graphRows(draft),
            ]
        case 'kubernetes':
            return [
                { name: 'Namespace label selector', value: draft.namespaceLabelSelector },
                { name: 'Namespace field selector', value: draft.namespaceFieldSelector },
                { name: 'Namespace FlyQL filter', value: draft.namespace, flyql: 'query' },
                { name: 'Pod label selector', value: draft.podLabelSelector },
                { name: 'Pod field selector', value: draft.podFieldSelector },
                { name: 'Max streams', value: draft.maxStreams },
            ]
        default:
            return []
    }
}

interface SourceSummaryProps {
    draft: SourceDraft
    /** The draft holds only a connection slug, so the caller supplies the name. */
    connectionName?: string
    /** Richer rendering of the same thing — a link, on the detail page. */
    connectionNode?: React.ReactNode
    extras?: { name: string; value: React.ReactNode }[]
    /**
     * Two columns on a wide screen -- configuration left, columns right. Off by
     * default because the wizard's review is 900px wide and cannot afford it.
     */
    split?: boolean
}

/**
 * One presentation of a source's configuration, shared by the wizard's review
 * step and the detail page so the two cannot drift apart.
 */
export function SourceSummary({ draft, connectionName, connectionNode, extras, split }: SourceSummaryProps) {
    const fixedSchema = hasFixedSchema(draft.kind)
    const ruled = severityFromRules(draft.kind)
    const chosen = splitColumnList(draft.defaultChosenColumns)
    const rules = draft.severityRules

    return (
        <div className={split ? `${styles.layout} ${styles.split}` : styles.layout}>
            <div className={styles.blocks}>
                {/* Two independent columns rather than grid rows: a row would
                    align its cells to the taller one, so a short block would sit
                    on a band of empty card. Down a column each block starts where
                    the last one ended. */}
                <div className={styles.column}>
                    <Section title="Common">
                        <DefinitionList responsive>
                            <DefinitionList.Item name="Name">{draft.name || <NotSet />}</DefinitionList.Item>
                            <DefinitionList.Item name="Slug">
                                {draft.slug ? <Text variant="code-inline-2">{draft.slug}</Text> : <NotSet />}
                            </DefinitionList.Item>
                            <DefinitionList.Item name="Description">
                                {draft.description || <NotSet />}
                            </DefinitionList.Item>
                            {extras?.map((row) => (
                                <DefinitionList.Item key={row.name} name={row.name}>
                                    {row.value}
                                </DefinitionList.Item>
                            ))}
                        </DefinitionList>
                    </Section>

                    <Section title="Target">
                        <DefinitionList responsive>
                            <DefinitionList.Item name="Kind">
                                {draft.kind ? <KindBadge kind={draft.kind} /> : <NotSet />}
                            </DefinitionList.Item>
                            {isTableKind(draft.kind) && (
                                <DefinitionList.Item name="Type">
                                    <SourceTypeBadge type={draft.sourceType} />
                                </DefinitionList.Item>
                            )}
                            <DefinitionList.Item name="Connection">
                                {connectionNode ?? connectionName ?? <NotSet />}
                            </DefinitionList.Item>
                            {targetRows(draft).map((row) => (
                                <DefinitionList.Item key={row.name} name={row.name}>
                                    {!row.value ? (
                                        <NotSet />
                                    ) : row.flyql ? (
                                        <FlyqlHighlight value={row.value} mode={row.flyql} />
                                    ) : (
                                        row.value
                                    )}
                                </DefinitionList.Item>
                            ))}
                        </DefinitionList>
                    </Section>
                </div>

                <div className={styles.column}>
                    <Section title="Settings">
                        <DefinitionList responsive>
                            <DefinitionList.Item name="Time column">
                                {draft.timeColumn || <NotSet />}
                            </DefinitionList.Item>
                            {!fixedSchema && (
                                <DefinitionList.Item name="Date column">
                                    {draft.dateColumn || <NotSet />}
                                </DefinitionList.Item>
                            )}
                            {!ruled && draft.sourceType !== 'generic' && (
                                <DefinitionList.Item name="Severity column">
                                    {draft.severityColumn || <NotSet />}
                                </DefinitionList.Item>
                            )}
                            {!hasFixedSchema(draft.kind) && draft.sourceType !== 'generic' && (
                                <DefinitionList.Item name="Order by">
                                    {draft.orderBy ? <Text variant="code-1">{draft.orderBy}</Text> : 'Newest first'}
                                </DefinitionList.Item>
                            )}
                            <DefinitionList.Item name="Row filter">
                                {draft.rowFilter ? <Text variant="code-1">{draft.rowFilter}</Text> : 'None'}
                            </DefinitionList.Item>
                            <DefinitionList.Item name="Default chosen columns">
                                {/* Highlighted rather than chipped: this is a
                                    FlyQL column expression, and it can carry
                                    transformers (`body|json`) that chips would
                                    flatten into meaningless text. Shown as the
                                    editor would show it. */}
                                {chosen.length === 0 ? (
                                    <NotSet />
                                ) : (
                                    <FlyqlHighlight value={draft.defaultChosenColumns} />
                                )}
                            </DefinitionList.Item>
                            <DefinitionList.Item name="Execute query on open">
                                <Label theme={draft.executeQueryOnOpen ? 'success' : 'unknown'}>
                                    {draft.executeQueryOnOpen ? 'Enabled' : 'Disabled'}
                                </Label>
                            </DefinitionList.Item>
                        </DefinitionList>
                    </Section>

                    {draft.scope.length > 0 && (
                        <Section title="Scope">
                            <DefinitionList responsive>
                                {draft.scope.map((field) => (
                                    <DefinitionList.Item key={field.column} name={field.column}>
                                        {[
                                            field.required ? 'required' : 'optional',
                                            field.values === 'source'
                                                ? `values from ${field.source}.${field.source_column}`
                                                : field.values === 'list'
                                                  ? (field.list ?? []).join(', ')
                                                  : 'typed by hand',
                                            field.source_case && `in ${field.source_case} case`,
                                            field.source_filter && `where ${field.source_filter}`,
                                            field.depends_on && `depends on ${field.depends_on}`,
                                            field.allow_other && 'other values allowed',
                                        ]
                                            .filter(Boolean)
                                            .join('; ')}
                                    </DefinitionList.Item>
                                ))}
                            </DefinitionList>
                        </Section>
                    )}

                    {ruled && (
                        <Section title="Severity rules">
                            {!rules || (rules.extract.length === 0 && rules.remap.length === 0) ? (
                                <Text variant="body-1" color="secondary">
                                    None — severity is left empty.
                                </Text>
                            ) : (
                                <DefinitionList responsive>
                                    <DefinitionList.Item name="Extraction">
                                        {rules.extract.length === 0 ? (
                                            <NotSet />
                                        ) : (
                                            <Flex direction="column" gap="spacing-1">
                                                {rules.extract.map((rule, i) => (
                                                    <Flex key={i} gap="spacing-2" alignItems="center">
                                                        <Text variant="code-inline-1" color="secondary">
                                                            #{i + 1}
                                                        </Text>
                                                        <Text variant="code-inline-2">
                                                            {rule.type === 'json'
                                                                ? JSON.stringify(rule.path ?? [])
                                                                : `${rule.case_insensitive ? 'i' : ''}/${rule.pattern}/${rule.group ?? 0}`}
                                                        </Text>
                                                    </Flex>
                                                ))}
                                            </Flex>
                                        )}
                                    </DefinitionList.Item>
                                    <DefinitionList.Item name="Remapping">
                                        {rules.remap.length === 0 ? (
                                            <NotSet />
                                        ) : (
                                            <Flex direction="column" gap="spacing-1">
                                                {rules.remap.map((rule, i) => (
                                                    <Flex key={i} gap="spacing-2" alignItems="center">
                                                        <Text variant="code-inline-1" color="secondary">
                                                            #{i + 1}
                                                        </Text>
                                                        <Text variant="code-inline-2">
                                                            {rule.case_insensitive ? 'i' : ''}/{rule.pattern}/
                                                        </Text>
                                                        <Text variant="body-1" color="secondary">
                                                            →
                                                        </Text>
                                                        <span
                                                            className={styles.swatch}
                                                            style={{ background: severityColor(rule.value) }}
                                                        />
                                                        <Text variant="code-inline-2">{rule.value}</Text>
                                                    </Flex>
                                                ))}
                                            </Flex>
                                        )}
                                    </DefinitionList.Item>
                                </DefinitionList>
                            )}
                        </Section>
                    )}
                </div>
            </div>

            {/* flush only when the table is there: the empty note needs the inset. */}
            <Section title={`Columns (${draft.columns.length})`} flush={draft.columns.length > 0}>
                {draft.columns.length === 0 ? (
                    <Text variant="body-1" color="secondary">
                        None configured.
                    </Text>
                ) : (
                    <DataTable
                        data={draft.columns}
                        columns={COLUMN_TABLE}
                        getRowId={(row) => row.name}
                        className={styles.table}
                    />
                )}
            </Section>
        </div>
    )
}
