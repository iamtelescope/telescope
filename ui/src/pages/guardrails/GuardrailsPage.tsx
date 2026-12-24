import { useCallback, useEffect, useRef, useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import { Button, Flex, Icon, Select, Switch, Tab, TabList, TabProvider, type IconData } from '@gravity-ui/uikit'
import { ArrowsRotateRight, Database, Gear, ListUl, PlugConnection, Speedometer, Pulse } from '@gravity-ui/icons'

import { listGuardrails, listGuardrailUsage, type GuardrailResourceKind } from '@/api/guardrails'
import type { ListParams } from '@/api/listing'
import {
    canManageSystemGuardrails,
    canManageSystemSettings,
    canReadSystemGuardrails,
    canViewGuardrailUsage,
} from '@/api/types'
import { useCurrentUser } from '@/app/BootstrapProvider'
import { readStorage, writeStorage } from '@/app/storage'
import { useServerList } from '@/app/useServerList'
import { Page, usePageLoading } from '@/components/layout/Page'
import { SystemGuardrails } from '@/guardrails/SystemGuardrails'
import { UsageTable } from '@/guardrails/UsageTable'
import { ConfiguredTable } from './ConfiguredTable'
import { McpAccessCard } from './McpAccessCard'
import styles from './GuardrailsPage.module.css'

const AUTO_REFRESH_MS = 5000
const AUTO_REFRESH_KEY = 'telescope-guardrail-usage-auto-refresh'

function KindOption({ icon, text }: { icon: IconData; text: string }) {
    return (
        <Flex as="span" inline gap="spacing-2" alignItems="center">
            <Icon data={icon} size={14} />
            {text}
        </Flex>
    )
}

const KIND_OPTIONS = [
    { value: '', content: 'Any' },
    { value: 'connection', content: <KindOption icon={PlugConnection} text="Connections" /> },
    { value: 'source', content: <KindOption icon={Database} text="Sources" /> },
]

type GuardrailsTab = 'configured' | 'usage' | 'system'

/**
 * The limits of the whole installation. "Guardrails" and "In use now" are for
 * view_guardrail_usage: what is set on every connection and source, and what
 * is held right now. "System" is the limits on calls to Telescope itself and
 * who may use MCP; each of its cards shows to those who may read it.
 */
export function GuardrailsPage() {
    const me = useCurrentUser()
    const [searchParams, setSearchParams] = useSearchParams()
    const seesUsage = canViewGuardrailUsage(me)
    const seesSystem = canReadSystemGuardrails(me) || canManageSystemSettings(me)
    const first: GuardrailsTab = seesUsage ? 'configured' : 'system'
    const urlTab = searchParams.get('tab')
    const tab: GuardrailsTab =
        urlTab === 'system' && seesSystem ? 'system' : urlTab === 'usage' && seesUsage ? 'usage' : first

    // Latched on first visit and never cleared: a tab once opened stays
    // mounted and hidden, so switching back does not refetch it.
    const opened = useRef(new Set<GuardrailsTab>())
    opened.current.add(tab)

    return (
        <Page
            crumbs={[{ text: 'Guardrails', icon: Speedometer }]}
            tabs={
                <TabProvider
                    value={tab}
                    onUpdate={(next) =>
                        // Only the tab changes: the Limits table keeps its filter
                        // and page in the URL while another tab is open.
                        setSearchParams((current) => {
                            const out = new URLSearchParams(current)
                            if (next === first) {
                                out.delete('tab')
                            } else {
                                out.set('tab', next)
                            }
                            return out
                        })
                    }
                >
                    <TabList>
                        {seesUsage && (
                            <Tab value="configured" icon={<Icon data={ListUl} size={14} />}>
                                Guardrails
                            </Tab>
                        )}
                        {seesUsage && (
                            <Tab value="usage" icon={<Icon data={Pulse} size={14} />}>
                                In use now
                            </Tab>
                        )}
                        {seesSystem && (
                            <Tab value="system" icon={<Icon data={Gear} size={14} />} qa="guardrails-tab-system">
                                System
                            </Tab>
                        )}
                    </TabList>
                </TabProvider>
            }
        >
            {opened.current.has('configured') && (
                <div className={tab === 'configured' ? undefined : styles.hidden}>
                    <Configured />
                </div>
            )}
            {opened.current.has('usage') && (
                <div className={tab === 'usage' ? undefined : styles.hidden}>
                    <InUseNow />
                </div>
            )}
            {opened.current.has('system') && (
                <div className={tab === 'system' ? styles.block : styles.hidden}>
                    {canReadSystemGuardrails(me) && <SystemGuardrails canEdit={canManageSystemGuardrails(me)} />}
                    {canManageSystemSettings(me) && <McpAccessCard />}
                </div>
            )}
        </Page>
    )
}

function Configured() {
    const [searchParams, setSearchParams] = useSearchParams()
    const rawKind = searchParams.get('kind')
    const kind: GuardrailResourceKind | '' = rawKind === 'connection' || rawKind === 'source' ? rawKind : ''

    const fetch = useCallback(
        (params: ListParams, signal: AbortSignal) => listGuardrails({ ...params, kind: kind || undefined }, signal),
        [kind],
    )
    const list = useServerList({ table: 'guardrails', fetch, defaultSort: '', sortKeys: [] })
    usePageLoading(list.loading)

    return (
        <ConfiguredTable
            list={list}
            filtered={kind !== ''}
            filters={
                <Select
                    value={[kind]}
                    options={KIND_OPTIONS}
                    width={160}
                    onUpdate={(next) =>
                        setSearchParams(
                            (current) => {
                                const out = new URLSearchParams(current)
                                if (next[0]) {
                                    out.set('kind', next[0])
                                } else {
                                    out.delete('kind')
                                }
                                out.delete('page')
                                return out
                            },
                            { replace: true },
                        )
                    }
                    qa="guardrails-kind"
                />
            }
        />
    )
}

function InUseNow() {
    const [auto, setAuto] = useState(() => readStorage(AUTO_REFRESH_KEY) === '1')
    const fetch = useCallback(
        (params: ListParams, signal: AbortSignal) => listGuardrailUsage({ ...params }, signal),
        [],
    )
    const list = useServerList({ table: 'guardrail-usage', fetch, defaultSort: '', sortKeys: [], inUrl: false })
    usePageLoading(list.loading)

    const reload = useRef(list.reload)
    reload.current = list.reload
    useEffect(() => {
        if (!auto) {
            return
        }
        const timer = window.setInterval(() => reload.current(), AUTO_REFRESH_MS)
        return () => window.clearInterval(timer)
    }, [auto])

    return (
        <div className={styles.block}>
            <div className={styles.header}>
                <Switch
                    checked={auto}
                    onUpdate={(next) => {
                        setAuto(next)
                        writeStorage(AUTO_REFRESH_KEY, next ? '1' : '0')
                    }}
                    content="Refresh every 5 s"
                    qa="guardrail-usage-auto-refresh"
                />
                <Button view="flat" onClick={list.reload} qa="guardrail-usage-refresh">
                    <Button.Icon>
                        <ArrowsRotateRight />
                    </Button.Icon>
                    Refresh
                </Button>
            </div>
            <UsageTable list={list} showResource qa="guardrail-usage-table" />
        </div>
    )
}
