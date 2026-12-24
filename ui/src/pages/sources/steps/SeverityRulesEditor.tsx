import { useEffect, useState } from 'react'
import { Button, Flex, NumberInput, Select, Switch, Text, TextInput } from '@gravity-ui/uikit'
import { ArrowRight, ListCheck, Plus } from '@gravity-ui/icons'

import { SEVERITY_LEVELS, type SeverityExtractRule, type SeverityRemapRule, type SeverityRules } from '@/api/sources'
import { FormField } from '@/components/form/FormField'
import { RepeatableBlock, RepeatableCard } from '@/components/form/RepeatableBlock'
import { severityColor } from '../severityColors'
import { missingSeverityDefaults } from '../severityDefaults'
import styles from './SeverityRulesEditor.module.css'

const EMPTY: SeverityRules = { extract: [], remap: [] }

const parsePath = (text: string): string[] =>
    text
        .split(',')
        .map((segment) => segment.trim())
        .filter(Boolean)

/**
 * The path box for a `json` extract rule.
 *
 * Holds the typed TEXT rather than deriving it from the parsed path. Deriving
 * it made the separator impossible to type: the moment you pressed `,` the
 * trailing empty segment was dropped, the array round-tripped back through
 * `join(',')`, and the comma disappeared from under the cursor — so only a
 * single segment could ever be entered.
 */
function PathInput({ id, path, onChange }: { id: string; path: string[]; onChange: (path: string[]) => void }) {
    const [text, setText] = useState(() => path.join(','))

    // Re-seed only when the rule changed from somewhere other than this box --
    // a rule added or removed above it, or a draft loaded for editing. Comparing
    // the PARSED text is what keeps a half-typed `log,` from being rewritten.
    useEffect(() => {
        if (parsePath(text).join(',') !== path.join(',')) {
            setText(path.join(','))
        }
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [path])

    return (
        <TextInput
            id={id}
            value={text}
            onUpdate={(next) => {
                setText(next)
                onChange(parsePath(next))
            }}
            placeholder="log,level"
        />
    )
}

interface SeverityRulesEditorProps {
    value: SeverityRules | null
    onChange: (rules: SeverityRules) => void
}

/**
 * Docker and Kubernetes have no severity column: the level is dug out of the
 * log body. `extract` rules find it, `remap` rules normalise whatever was found
 * onto Telescope's levels.
 */
export function SeverityRulesEditor({ value, onChange }: SeverityRulesEditorProps) {
    const rules = value ?? EMPTY
    const missingDefaults = missingSeverityDefaults(rules.remap)

    const setExtract = (extract: SeverityExtractRule[]) => onChange({ ...rules, extract })
    const setRemap = (remap: SeverityRemapRule[]) => onChange({ ...rules, remap })

    const patchExtract = (index: number, next: SeverityExtractRule) =>
        setExtract(rules.extract.map((r, i) => (i === index ? next : r)))

    const patchRemap = (index: number, patch: Partial<SeverityRemapRule>) =>
        setRemap(rules.remap.map((r, i) => (i === index ? { ...r, ...patch } : r)))

    // Switching type swaps which keys the rule carries; a rule holding both
    // `path` and `pattern` would be ambiguous on the wire.
    const changeType = (index: number, type: 'json' | 'regex') => {
        patchExtract(
            index,
            type === 'json'
                ? { type: 'json', path: [] }
                : { type: 'regex', pattern: '', group: 0, case_insensitive: false },
        )
    }

    return (
        <Flex direction="column" gap="spacing-5">
            <RepeatableBlock
                title="Severity extraction"
                note="Pulls a level out of the body, before JSON parsing. Rules are tried in order."
                actions={
                    <Button view="outlined" onClick={() => setExtract([...rules.extract, { type: 'json', path: [] }])}>
                        <Button.Icon>
                            <Plus />
                        </Button.Icon>
                        Add rule
                    </Button>
                }
            >
                {rules.extract.length === 0 ? (
                    <Text variant="body-1" color="secondary" className={styles.empty}>
                        No extraction rules — no severity is read from the log lines.
                    </Text>
                ) : (
                    <Flex direction="column" gap="spacing-2">
                        {rules.extract.map((rule, index) => (
                            <RepeatableCard
                                key={index}
                                removeLabel={`Remove rule ${index + 1}`}
                                onRemove={() => setExtract(rules.extract.filter((_, i) => i !== index))}
                            >
                                <Flex direction="column" gap="spacing-4">
                                    <Text variant="subheader-1">Rule {index + 1}</Text>

                                    <FormField label="Rule type" required>
                                        {() => (
                                            <Select
                                                value={[rule.type]}
                                                onUpdate={(v) =>
                                                    changeType(index, (v[0] as 'json' | 'regex') ?? 'json')
                                                }
                                                options={[
                                                    { value: 'json', content: 'Field' },
                                                    { value: 'regex', content: 'Regex' },
                                                ]}
                                                width="max"
                                            />
                                        )}
                                    </FormField>

                                    {rule.type === 'json' ? (
                                        <Flex direction="column" gap="spacing-1">
                                            <FormField label="Path" required>
                                                {(id) => (
                                                    <PathInput
                                                        id={id}
                                                        path={rule.path}
                                                        onChange={(path) => patchExtract(index, { type: 'json', path })}
                                                    />
                                                )}
                                            </FormField>
                                            <Text variant="body-1" color="secondary">
                                                Comma-separated path to a nested field, e.g. <code>log,level</code>.
                                            </Text>
                                        </Flex>
                                    ) : (
                                        <>
                                            <Flex direction="column" gap="spacing-1">
                                                <FormField label="Regex pattern" required>
                                                    {(id) => (
                                                        <TextInput
                                                            id={id}
                                                            value={rule.pattern}
                                                            onUpdate={(v) =>
                                                                patchExtract(index, { ...rule, pattern: v })
                                                            }
                                                            placeholder="\\[(\\w+)\\]"
                                                        />
                                                    )}
                                                </FormField>
                                                <Text variant="body-1" color="secondary">
                                                    Matched against the log message.
                                                </Text>
                                            </Flex>
                                            <Flex direction="column" gap="spacing-1">
                                                <FormField label="Capture group">
                                                    {(id) => (
                                                        <NumberInput
                                                            id={id}
                                                            value={rule.group ?? 0}
                                                            onUpdate={(v) =>
                                                                patchExtract(index, { ...rule, group: v ?? 0 })
                                                            }
                                                            min={0}
                                                            max={10}
                                                        />
                                                    )}
                                                </FormField>
                                                <Text variant="body-1" color="secondary">
                                                    0 is the whole match; 1 and up are capture groups.
                                                </Text>
                                            </Flex>
                                            <Switch
                                                checked={rule.case_insensitive ?? false}
                                                onUpdate={(v) => patchExtract(index, { ...rule, case_insensitive: v })}
                                            >
                                                Case-insensitive
                                            </Switch>
                                        </>
                                    )}
                                </Flex>
                            </RepeatableCard>
                        ))}
                    </Flex>
                )}
            </RepeatableBlock>

            <RepeatableBlock
                title="Severity remapping"
                note="Optional. Maps whatever was extracted onto a known level."
                actions={
                    <>
                        <Button
                            view="outlined"
                            disabled={missingDefaults.length === 0}
                            onClick={() => setRemap([...rules.remap, ...missingDefaults])}
                            qa="severity-remap-defaults"
                        >
                            <Button.Icon>
                                <ListCheck />
                            </Button.Icon>
                            Add defaults
                        </Button>
                        <Button
                            view="outlined"
                            onClick={() =>
                                setRemap([...rules.remap, { pattern: '', value: '', case_insensitive: false }])
                            }
                            qa="severity-remap-add"
                        >
                            <Button.Icon>
                                <Plus />
                            </Button.Icon>
                            Add mapping
                        </Button>
                    </>
                }
            >
                {rules.extract.length === 0 && rules.remap.length > 0 && (
                    <Text variant="body-1" color="warning" qa="severity-remap-no-extract">
                        Mappings need an extraction rule: without one there is nothing to map.
                    </Text>
                )}

                {rules.remap.length === 0 ? (
                    <Text variant="body-1" color="secondary" className={styles.empty}>
                        No remappings — extracted values are used as-is.
                    </Text>
                ) : (
                    <Flex direction="column" gap="spacing-2">
                        {rules.remap.map((rule, index) => (
                            <RepeatableCard
                                key={index}
                                removeLabel={`Remove mapping ${index + 1}`}
                                onRemove={() => setRemap(rules.remap.filter((_, i) => i !== index))}
                                qa="severity-remap-rule"
                            >
                                <Flex direction="column" gap="spacing-3">
                                    <Flex gap="spacing-2" alignItems="center">
                                        <TextInput
                                            value={rule.pattern}
                                            onUpdate={(v) => patchRemap(index, { pattern: v })}
                                            placeholder="warn.* or error"
                                        />
                                        <ArrowRight className={styles.arrow} />
                                        <Select
                                            value={rule.value ? [rule.value] : []}
                                            onUpdate={(v) => patchRemap(index, { value: v[0] ?? '' })}
                                            options={SEVERITY_LEVELS.map((level) => ({
                                                value: level,
                                                content: level,
                                            }))}
                                            placeholder="Select severity"
                                            width="max"
                                            renderOption={(option) => (
                                                <Flex gap="spacing-2" alignItems="center">
                                                    <span
                                                        className={styles.swatch}
                                                        style={{ background: severityColor(option.value) }}
                                                    />
                                                    {option.value}
                                                </Flex>
                                            )}
                                            renderSelectedOptions={([option]) =>
                                                option && (
                                                    <Flex gap="spacing-2" alignItems="center">
                                                        <span
                                                            className={styles.swatch}
                                                            style={{ background: severityColor(option.value) }}
                                                        />
                                                        {option.value}
                                                    </Flex>
                                                )
                                            }
                                        />
                                    </Flex>
                                    <Switch
                                        checked={rule.case_insensitive}
                                        onUpdate={(v) => patchRemap(index, { case_insensitive: v })}
                                    >
                                        Case-insensitive
                                    </Switch>
                                </Flex>
                            </RepeatableCard>
                        ))}
                    </Flex>
                )}
            </RepeatableBlock>
        </Flex>
    )
}
