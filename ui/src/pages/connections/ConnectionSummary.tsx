import { DefinitionList, Flex, Label, Text } from '@gravity-ui/uikit'

import type { ConnectionData } from '@/api/connections'
import { FlyqlHighlight } from '@/components/common/FlyqlHighlight'
import { Section } from '@/components/layout/Section'
import { fieldsForKind, secretsForKind, type FieldSpec } from './fieldSpecs'
import { KindBadge } from './KindIcon'
import styles from './ConnectionSummary.module.css'

/** What to say about one secret, decided by the caller. */
export interface SecretState {
    theme: 'success' | 'warning' | 'unknown' | 'info' | 'danger' | 'normal'
    text: string
    changedAt?: React.ReactNode
}

interface ConnectionSummaryProps {
    kind: string
    name: string
    description: string
    data: ConnectionData
    /** Per secret key. Omit a key to leave it out entirely. */
    secretStates: Record<string, SecretState>
    /** Extra rows for the Common block (id, timestamps) — detail page only. */
    commonExtras?: { name: string; value: React.ReactNode }[]
    /** Extra rows for the Target block — review step only. */
    targetExtras?: { name: string; value: React.ReactNode }[]
    secretsNote: string
}

function NotSet() {
    return (
        <Text variant="body-1" color="hint">
            not set
        </Text>
    )
}

function FieldValue({ data, spec }: { data: ConnectionData; spec: FieldSpec }) {
    const value = (data as Record<string, unknown>)?.[spec.key]
    if (spec.boolean) {
        return <Label theme={value ? 'success' : 'unknown'}>{value ? 'Enabled' : 'Disabled'}</Label>
    }
    if (value === null || value === undefined || value === '') {
        return <NotSet />
    }
    if (spec.block) {
        return <pre className={styles.blockValue}>{String(value)}</pre>
    }
    if (spec.flyql) {
        return <FlyqlHighlight value={String(value)} mode={spec.flyql} />
    }
    return <>{String(value)}</>
}

/**
 * Single presentation of a connection's configuration, shared by the detail
 * page and the wizard's review step so the two cannot drift apart. The only
 * difference is what each says about the secrets, which the caller supplies.
 */
export function ConnectionSummary({
    kind,
    name,
    description,
    data,
    secretStates,
    commonExtras,
    targetExtras,
    secretsNote,
}: ConnectionSummaryProps) {
    const secrets = secretsForKind(kind, data).filter((s) => secretStates[s.key])

    return (
        <Flex direction="column" gap="spacing-2">
            <Section title="Common">
                <DefinitionList responsive>
                    <DefinitionList.Item name="Name">{name || <NotSet />}</DefinitionList.Item>
                    <DefinitionList.Item name="Kind">
                        <KindBadge kind={kind} />
                    </DefinitionList.Item>
                    <DefinitionList.Item name="Description">{description || <NotSet />}</DefinitionList.Item>
                    {commonExtras?.map((row) => (
                        <DefinitionList.Item key={row.name} name={row.name}>
                            {row.value}
                        </DefinitionList.Item>
                    ))}
                </DefinitionList>
            </Section>

            <Section title="Target">
                <DefinitionList responsive>
                    {fieldsForKind(kind, data).map((spec) => (
                        <DefinitionList.Item key={spec.key} name={spec.label}>
                            <FieldValue data={data} spec={spec} />
                        </DefinitionList.Item>
                    ))}
                    {targetExtras?.map((row) => (
                        <DefinitionList.Item key={row.name} name={row.name}>
                            {row.value}
                        </DefinitionList.Item>
                    ))}
                </DefinitionList>
            </Section>

            {secrets.length > 0 && (
                <Section title="Secrets" note={secretsNote}>
                    <DefinitionList responsive>
                        {secrets.map(({ key, label }) => (
                            <DefinitionList.Item key={key} name={label}>
                                <Flex gap="spacing-2" alignItems="center">
                                    <Label theme={secretStates[key].theme}>{secretStates[key].text}</Label>
                                    {secretStates[key].changedAt && (
                                        <Text variant="body-1" color="secondary">
                                            changed {secretStates[key].changedAt}
                                        </Text>
                                    )}
                                </Flex>
                            </DefinitionList.Item>
                        ))}
                    </DefinitionList>
                </Section>
            )}
        </Flex>
    )
}
