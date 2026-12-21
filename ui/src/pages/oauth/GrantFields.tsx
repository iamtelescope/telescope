import { useMemo, type Dispatch, type SetStateAction } from 'react'
import {
    Checkbox,
    Flex,
    Label,
    RadioGroup,
    SegmentedRadioGroup,
    Select,
    Skeleton,
    Text,
    TextInput,
} from '@gravity-ui/uikit'

import type { ConsentPermission, ConsentSet, GrantSet } from '@/api/oauth'
import { listSources } from '@/api/sources'
import { REMOTE_SEARCH_LIMIT, useRemoteSearch } from '@/app/useRemoteSearch'
import { renderWithLoadMore } from '@/components/common/LoadMoreRow'
import { FormField } from '@/components/form/FormField'
import {
    defaultUntil,
    groupPermissions,
    setSummary,
    setTitle,
    untilChoices,
    type GrantDraft,
    type UntilChoice,
} from './consent'
import styles from './ConsentPage.module.css'

/** The server fields whose errors these controls show. */
export const GRANT_FIELDS = ['name', 'set', 'raw_query', 'sources', 'until']

function PermissionRow({ permission, qa }: { permission: ConsentPermission; qa: string }) {
    return (
        <li className={permission.missing ? styles.missing : undefined} data-qa={`${qa}-permission-${permission.name}`}>
            <Flex gap="spacing-2" alignItems="baseline" wrap>
                <Text variant="code-1">{permission.name}</Text>
                <Text variant="body-1" color="secondary" className={styles.description}>
                    {permission.description}
                </Text>
                {permission.dangerous && <Label theme="warning">Dangerous</Label>}
                {permission.missing && <Label theme="unknown">You do not have it</Label>}
            </Flex>
        </li>
    )
}

function SetOption({ name }: { name: GrantSet }) {
    return (
        <Flex direction="column" className={styles.setOption}>
            <Text variant="body-2">{setTitle(name)}</Text>
            <Text variant="body-1" color="secondary">
                {setSummary(name)}
            </Text>
        </Flex>
    )
}

interface GrantFieldsProps {
    sets: ConsentSet[]
    draft: GrantDraft
    setDraft: Dispatch<SetStateAction<GrantDraft>>
    errors: Record<string, string>
    /** Called when the set changes: the errors of the other set say nothing about this one. */
    onSetChange: () => void
    defaultTtl: number
    maxTtl: number
    /** The start of every `qa` of the form: the consent screen and the edit dialog are told apart in a test. */
    qa: string
    /** What the name is when the field is left empty; with none the name is required. */
    namePlaceholder?: string
    /** The end of access the connection has now, offered next to the usual lengths. */
    keep?: UntilChoice
    /** Names of sources the draft starts with, for the picker before its list is loaded. */
    knownSources?: Record<string, string>
}

/**
 * What an MCP connection may do: its name, the set of permissions, raw SQL,
 * the sources and the end of access. One form for the consent screen, where a
 * connection is made, and for the dialog that changes one.
 */
export function GrantFields({
    sets,
    draft,
    setDraft,
    errors,
    onSetChange,
    defaultTtl,
    maxTtl,
    qa,
    namePlaceholder,
    keep,
    knownSources,
}: GrantFieldsProps) {
    const first = sets[0]
    const set = sets.find((s) => s.name === draft.set) ?? first
    const choices = useMemo(() => {
        const usual = untilChoices(set, maxTtl)
        return keep ? [keep, ...usual] : usual
    }, [set, maxTtl, keep])
    const granted = set.permissions.filter((p) => !p.optional)
    const optional = set.permissions.filter((p) => p.optional)

    const pickSet = (name: string) => {
        const next = sets.find((s) => s.name === name)
        if (!next) {
            return
        }
        onSetChange()
        // Raw SQL is asked for again on every switch: it must never ride along
        // from an earlier choice the reader has since moved away from.
        setDraft((d) => ({ ...d, set: next.name, rawQuery: false, until: defaultUntil(next, defaultTtl, maxTtl) }))
    }

    const sources = useRemoteSearch(
        async (q, offset, signal) => {
            const r = await listSources({ q, offset, limit: REMOTE_SEARCH_LIMIT }, signal)
            return r.result && r.data ? r.data : null
        },
        [],
        (s) => s.slug,
        set.picks_sources && draft.chosen,
    )

    return (
        <>
            <FormField label="Name" error={errors.name} required={!namePlaceholder} qa={`${qa}-name`}>
                {(id) => (
                    <Flex direction="column" gap="spacing-1">
                        <TextInput
                            id={id}
                            value={draft.name}
                            onUpdate={(name) => setDraft((d) => ({ ...d, name }))}
                            placeholder={namePlaceholder}
                            validationState={errors.name ? 'invalid' : undefined}
                        />
                        <Text variant="body-1" color="secondary">
                            How you tell this one from the others in Settings → MCP connections.
                        </Text>
                    </Flex>
                )}
            </FormField>

            <FormField label="What it may do" error={errors.set} qa={`${qa}-set`}>
                {() => (
                    <RadioGroup
                        value={draft.set}
                        onUpdate={pickSet}
                        direction="vertical"
                        options={sets.map((s) => ({
                            value: s.name,
                            content: <SetOption name={s.name} />,
                        }))}
                    />
                )}
            </FormField>

            <Flex direction="column" gap="spacing-3" qa={`${qa}-permissions`}>
                {groupPermissions(granted).map((group) => (
                    <Flex direction="column" gap="spacing-1" key={group.title}>
                        <Text variant="subheader-1">{group.title}</Text>
                        <ul className={styles.permissions}>
                            {group.items.map((p) => (
                                <PermissionRow key={`${p.kind}-${p.name}`} permission={p} qa={qa} />
                            ))}
                        </ul>
                    </Flex>
                ))}
            </Flex>

            {optional.map((p) => (
                <FormField
                    key={p.name}
                    label="Raw SQL"
                    error={p.name === 'raw_query' ? errors.raw_query : undefined}
                    qa={`${qa}-raw-query`}
                >
                    {(id) => (
                        <Flex direction="column" gap="spacing-2">
                            <Checkbox
                                id={id}
                                checked={draft.rawQuery}
                                disabled={p.missing}
                                onUpdate={(on) => setDraft((d) => ({ ...d, rawQuery: on }))}
                                content={
                                    <Flex gap="spacing-2" alignItems="center" wrap>
                                        <span>Also allow raw SQL queries</span>
                                        <Label theme="warning">Dangerous</Label>
                                        {p.missing && <Label theme="unknown">You do not have it</Label>}
                                    </Flex>
                                }
                            />
                            <Text variant="body-1" color="secondary">
                                {p.description}
                            </Text>
                        </Flex>
                    )}
                </FormField>
            ))}

            <FormField label="Sources" error={errors.sources} qa={`${qa}-sources`}>
                {(id) =>
                    set.picks_sources ? (
                        <Flex direction="column" gap="spacing-2">
                            <SegmentedRadioGroup
                                value={draft.chosen ? 'chosen' : 'all'}
                                onUpdate={(v) => setDraft((d) => ({ ...d, chosen: v === 'chosen' }))}
                                width="max"
                            >
                                <SegmentedRadioGroup.Option value="all">All sources</SegmentedRadioGroup.Option>
                                <SegmentedRadioGroup.Option value="chosen">Chosen sources</SegmentedRadioGroup.Option>
                            </SegmentedRadioGroup>
                            {draft.chosen && (
                                <Select
                                    id={id}
                                    qa={`${qa}-source-picker`}
                                    multiple
                                    hasClear
                                    width="max"
                                    placeholder="Choose sources"
                                    value={draft.sources}
                                    onUpdate={(value) => setDraft((d) => ({ ...d, sources: value }))}
                                    options={sources.withMore(
                                        sources.items.map((s) => ({ value: s.slug, content: s.name })),
                                    )}
                                    {...sources.selectProps}
                                    renderOption={renderWithLoadMore(sources)}
                                    renderSelectedOptions={([option]) =>
                                        option && (
                                            <>
                                                {sources.find(option.value)?.name ??
                                                    knownSources?.[option.value] ??
                                                    option.value}
                                            </>
                                        )
                                    }
                                    validationState={errors.sources ? 'invalid' : undefined}
                                />
                            )}
                        </Flex>
                    ) : (
                        <Text variant="body-1">
                            {set.name === 'full'
                                ? 'Everything you can reach now and later.'
                                : 'All sources and all connections.'}
                        </Text>
                    )
                }
            </FormField>

            <FormField label="Access until" error={errors.until} qa={`${qa}-until`}>
                {(id) => (
                    <Select
                        id={id}
                        value={[draft.until]}
                        onUpdate={(value) => setDraft((d) => ({ ...d, until: value[0] ?? d.until }))}
                        options={choices}
                        width={260}
                        validationState={errors.until ? 'invalid' : undefined}
                    />
                )}
            </FormField>
        </>
    )
}

/** The fields with their own labels, and bars only where the values go. */
export function GrantFieldsSkeleton() {
    const label = (text: string, width: number | string, height = 28) => (
        <div className={styles.skeletonField}>
            <Text variant="body-1">{text}</Text>
            <Skeleton width={width} height={height} />
        </div>
    )
    return (
        <>
            {label('Name', '100%')}
            {label('What it may do', '100%', 84)}
            <Skeleton width="100%" height={72} />
            {label('Sources', '100%')}
            {label('Access until', 260)}
        </>
    )
}
