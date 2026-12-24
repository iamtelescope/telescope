import { useState } from 'react'
import { Flex, RadioGroup, Skeleton, Text } from '@gravity-ui/uikit'
import { Check } from '@gravity-ui/icons'

import { getSystemSettings, updateSystemSettings, type McpAccess, type SystemSettings } from '@/api/systemSettings'
import { useAbortableEffect } from '@/app/useAbortableEffect'
import { useNotify, useResponseToast } from '@/app/useResponseToast'
import { unmanageSystemSettings } from '@/api/unmanage'
import { ManagedAlert } from '@/components/common/ManagedAlert'
import { SubmitButton } from '@/components/common/SubmitButton'
import { Section } from '@/components/layout/Section'
import styles from './GuardrailsPage.module.css'

const TITLE = 'MCP access'
const NOTE = 'Who may use MCP. A change reaches every server process within 5 seconds.'

const OPTIONS: { value: McpAccess; title: string; text: string }[] = [
    { value: 'everyone', title: 'Everyone', text: 'Every person and service account.' },
    {
        value: 'permission',
        title: 'With the permission',
        text: 'Only those with the global use_mcp permission. It is checked on the owner of the token.',
    },
    { value: 'off', title: 'Nobody', text: 'MCP is off.' },
]

function isMcpAccess(value: string): value is McpAccess {
    return OPTIONS.some((option) => option.value === value)
}

/** The card before its data: its heading and its three choices. */
export function McpAccessCardSkeleton() {
    return (
        <Section title={TITLE} note={NOTE}>
            <Flex direction="column" gap="spacing-2">
                {OPTIONS.map((option) => (
                    <Skeleton key={option.value} className={styles.skeletonRow} />
                ))}
            </Flex>
        </Section>
    )
}

/** The mcp_access system setting. Only for manage_system_settings. */
export function McpAccessCard() {
    const toast = useResponseToast()
    const notify = useNotify()
    const [settings, setSettings] = useState<SystemSettings | null>(null)
    const [choice, setChoice] = useState<McpAccess>('everyone')
    const [failed, setFailed] = useState(false)
    const [error, setError] = useState('')
    const [saving, setSaving] = useState(false)

    useAbortableEffect((signal) => {
        void (async () => {
            const response = await getSystemSettings(signal)
            if (response.aborted) {
                return
            }
            if (!response.result || !response.data) {
                setFailed(true)
                toast(response)
                return
            }
            setSettings(response.data)
            setChoice(response.data.mcp_access)
        })()
    }, [])

    if (failed) {
        return (
            <Section title={TITLE} note={NOTE}>
                <Text variant="body-1" color="secondary">
                    The setting could not be loaded.
                </Text>
            </Section>
        )
    }
    if (!settings) {
        return <McpAccessCardSkeleton />
    }

    const save = async () => {
        setError('')
        setSaving(true)
        const response = await updateSystemSettings({ mcp_access: choice })
        setSaving(false)
        if (response.result && !response.validation.result) {
            setError(response.validation.fields.mcp_access ?? '')
            toast(response, ['mcp_access'])
            return
        }
        if (!response.result || !response.data) {
            toast(response)
            return
        }
        setSettings(response.data)
        setChoice(response.data.mcp_access)
        notify('MCP access saved')
    }

    return (
        <Section
            title={TITLE}
            note={NOTE}
            qa="mcp-access"
            actions={
                <SubmitButton
                    view="action"
                    loading={saving}
                    disabled={choice === settings.mcp_access}
                    icon={<Check />}
                    onClick={() => void save()}
                    qa="mcp-access-save"
                >
                    Save
                </SubmitButton>
            }
        >
            <ManagedAlert
                manager={settings.manager}
                what="setting"
                unmanage={{
                    call: unmanageSystemSettings,
                    done: () => setSettings({ ...settings, manager: undefined }),
                }}
            />
            <Flex direction="column" gap="spacing-2">
                <RadioGroup
                    direction="vertical"
                    value={choice}
                    onUpdate={(next) => {
                        if (isMcpAccess(next)) {
                            setChoice(next)
                        }
                    }}
                    disabled={saving}
                    qa="mcp-access-choice"
                >
                    {OPTIONS.map((option) => (
                        <RadioGroup.Option key={option.value} value={option.value} qa={`mcp-access-${option.value}`}>
                            <Text variant="body-1">{option.title}</Text>{' '}
                            <Text variant="body-1" color="secondary">
                                {option.text}
                            </Text>
                        </RadioGroup.Option>
                    ))}
                </RadioGroup>
                {error && <Text color="danger">{error}</Text>}
            </Flex>
        </Section>
    )
}
