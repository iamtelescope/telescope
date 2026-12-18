import { useState, type FormEvent, type ReactNode } from 'react'
import {
    Button,
    Card,
    Checkbox,
    Flex,
    Icon,
    SegmentedRadioGroup,
    Select,
    Text,
    TextInput,
    type IconData,
} from '@gravity-ui/uikit'
import { Check, Database, FaceRobot, Globe, PlugConnection, Plus, TrashBin, Xmark } from '@gravity-ui/icons'

import {
    getPermissionCatalog,
    type ApiToken,
    type CreateTokenInput,
    type PermissionCatalog,
    type ScopeKind,
    type TokenMode,
} from '@/api/apitokens'
import { listConnections } from '@/api/connections'
import { listServiceAccounts } from '@/api/serviceAccounts'
import type { UIResponse } from '@/api/http'
import { unshownRefusals } from '@/api/refusal'
import { slugError, slugify } from '@/api/slug'
import { listSources } from '@/api/sources'
import { useAbortableEffect } from '@/app/useAbortableEffect'
import { REMOTE_SEARCH_LIMIT, useRemoteSearch } from '@/app/useRemoteSearch'
import { useResponseToast } from '@/app/useResponseToast'
import { renderWithLoadMore } from '@/components/common/LoadMoreRow'
import { SubmitButton } from '@/components/common/SubmitButton'
import { FormField } from '@/components/form/FormField'
import { KindIcon } from '@/pages/connections/KindIcon'
import { DEFAULT_EXPIRY, EXPIRY_OPTIONS, expiryFor } from './tokenScopes'
import styles from './TokenForm.module.css'

/** The server fields whose errors the form shows on a control. */
const SHOWN_FIELDS = ['name', 'slug', 'expires_at', 'mode', 'scopes']

interface ScopeDraft {
    id: number
    kind: ScopeKind
    /** A source, connection or service account slug; '' for every object of the kind. */
    object: string
    permissions: string[]
}

const KIND_OPTIONS: { value: ScopeKind; content: string }[] = [
    { value: 'source', content: 'Source' },
    { value: 'connection', content: 'Connection' },
    { value: 'service_account', content: 'Service account' },
    { value: 'global', content: 'Global' },
]

const renderKind = (option: { value: string; content?: ReactNode }) => (
    <Flex gap="spacing-2" alignItems="center">
        <Icon data={KIND_ICONS[option.value as ScopeKind]} size={16} />
        {option.content}
    </Flex>
)

interface TokenFormProps {
    /** Whose token this is, in the sentence under the mode switch: "you", "this service account". */
    owner: string
    create: (input: CreateTokenInput) => Promise<UIResponse<ApiToken>>
    onCreated: (token: ApiToken) => void
    onCancel: () => void
}

/**
 * Creating a token: a name, an expiry (90 days unless changed), and either the
 * owner's full access or a list of scopes. A scoped token can never reach
 * further than its owner -- the server intersects the two -- so the form offers
 * everything the catalog has and lets the server refuse what the owner lacks.
 */
export function TokenForm({ owner, create, onCreated, onCancel }: TokenFormProps) {
    const toast = useResponseToast()
    const [catalog, setCatalog] = useState<PermissionCatalog | null>(null)
    const [name, setName] = useState('')
    const [slug, setSlug] = useState('')
    // The slug follows the name until it is edited by hand.
    const [slugTouched, setSlugTouched] = useState(false)
    const changeName = (next: string) => {
        setName(next)
        if (!slugTouched) {
            setSlug(slugify(next))
        }
    }
    const [expiry, setExpiry] = useState<string>(DEFAULT_EXPIRY)
    const [mode, setMode] = useState<TokenMode>('full')
    const [scopes, setScopes] = useState<ScopeDraft[]>([])
    const [nextId, setNextId] = useState(1)
    const [errors, setErrors] = useState<Record<string, string>>({})
    const [submitting, setSubmitting] = useState(false)

    useAbortableEffect((signal) => {
        void getPermissionCatalog(signal).then((r) => {
            if (!r.aborted && r.result && r.data) {
                setCatalog(r.data)
            }
        })
    }, [])

    const addScope = () => {
        setScopes((current) => [...current, { id: nextId, kind: 'source', object: '', permissions: [] }])
        setNextId((n) => n + 1)
    }

    const updateScope = (id: number, patch: Partial<ScopeDraft>) =>
        setScopes((current) => current.map((s) => (s.id === id ? { ...s, ...patch } : s)))

    const switchMode = (next: string) => {
        setMode(next as TokenMode)
        if (next === 'scoped' && scopes.length === 0) {
            addScope()
        }
    }

    const handleSubmit = async (event?: FormEvent) => {
        event?.preventDefault()
        setErrors({})
        setSubmitting(true)
        const response = await create({
            slug: slug.trim(),
            name: name.trim(),
            mode,
            expires_at: expiryFor(expiry),
            scopes:
                mode === 'scoped' ? scopes.map(({ kind, object, permissions }) => ({ kind, object, permissions })) : [],
        })
        setSubmitting(false)
        // A validation failure comes back with result:true, and belongs on the
        // fields, not in a toast.
        if (response.result && !response.validation.result) {
            setErrors({
                ...response.validation.fields,
                form: unshownRefusals(response.validation, SHOWN_FIELDS).join(', '),
            })
            return
        }
        toast(response)
        if (response.result && response.data) {
            onCreated(response.data)
        }
    }

    return (
        <form onSubmit={handleSubmit}>
            <Flex direction="column" gap="spacing-5">
                <FormField label="Name" error={errors.name} required qa="token-name">
                    {(id) => (
                        <TextInput
                            id={id}
                            value={name}
                            onUpdate={changeName}
                            validationState={errors.name ? 'invalid' : undefined}
                            autoFocus
                        />
                    )}
                </FormField>
                <FormField label="Slug" error={errors.slug ?? slugError(slug)} qa="token-slug">
                    {(id) => (
                        <TextInput
                            id={id}
                            value={slug}
                            onUpdate={(next) => {
                                setSlugTouched(true)
                                setSlug(next)
                            }}
                            validationState={errors.slug || slugError(slug) ? 'invalid' : undefined}
                            note="Unique among your tokens and fixed once created. Left empty, one is made from the name."
                        />
                    )}
                </FormField>
                <FormField label="Expires in" error={errors.expires_at} qa="token-expiry">
                    {(id) => (
                        <Select
                            id={id}
                            value={[expiry]}
                            onUpdate={(value) => setExpiry(value[0])}
                            options={EXPIRY_OPTIONS.map((o) => ({ value: o.value, content: o.content }))}
                            width={200}
                        />
                    )}
                </FormField>
                <FormField label="Access" error={errors.mode} qa="token-mode">
                    {() => (
                        <Flex direction="column" gap="spacing-2">
                            <SegmentedRadioGroup value={mode} onUpdate={switchMode} width="max">
                                <SegmentedRadioGroup.Option value="full">Full access</SegmentedRadioGroup.Option>
                                <SegmentedRadioGroup.Option value="scoped">Scoped</SegmentedRadioGroup.Option>
                            </SegmentedRadioGroup>
                            <Text variant="body-1" color="secondary">
                                {mode === 'full'
                                    ? `The token can do everything ${owner} can, now and later.`
                                    : `The token can only do what the scopes below allow, and never more than ${owner} can.`}
                            </Text>
                        </Flex>
                    )}
                </FormField>
                {mode === 'scoped' && (
                    <Flex direction="column" gap="spacing-2" qa="token-scopes">
                        {scopes.map((scope) => (
                            <ScopeRow
                                key={scope.id}
                                scope={scope}
                                catalog={catalog}
                                onChange={(patch) => updateScope(scope.id, patch)}
                                onRemove={() => setScopes((current) => current.filter((s) => s.id !== scope.id))}
                            />
                        ))}
                        <Flex>
                            <Button view="outlined" size="s" onClick={addScope} qa="token-add-scope">
                                <Button.Icon>
                                    <Plus />
                                </Button.Icon>
                                Add scope
                            </Button>
                        </Flex>
                        {errors.scopes && (
                            <Text variant="body-1" className={styles.error}>
                                {errors.scopes}
                            </Text>
                        )}
                    </Flex>
                )}
                {errors.form && (
                    <Text variant="body-1" className={styles.error}>
                        {errors.form}
                    </Text>
                )}
                <Flex justifyContent="flex-end" gap="spacing-2">
                    <Button view="outlined" size="s" onClick={onCancel}>
                        <Button.Icon side="start">
                            <Xmark />
                        </Button.Icon>
                        Cancel
                    </Button>
                    <SubmitButton
                        view="action"
                        size="s"
                        type="submit"
                        loading={submitting}
                        icon={<Check />}
                        qa="token-submit"
                    >
                        Create
                    </SubmitButton>
                </Flex>
            </Flex>
        </form>
    )
}

interface ScopeRowProps {
    scope: ScopeDraft
    catalog: PermissionCatalog | null
    onChange: (patch: Partial<ScopeDraft>) => void
    onRemove: () => void
}

/** A scope target in the picker; `type` is the datasource kind, for sources and connections. */
interface ScopeObject {
    slug: string
    name: string
    type?: string
}

async function searchObjects(
    kind: ScopeKind,
    q: string,
    offset: number,
    signal: AbortSignal,
): Promise<{ items: ScopeObject[]; total: number } | null> {
    const params = { q, offset, limit: REMOTE_SEARCH_LIMIT }
    if (kind === 'service_account') {
        const r = await listServiceAccounts(params, signal)
        return r.result && r.data
            ? { items: r.data.items.map((a) => ({ slug: a.slug, name: a.slug })), total: r.data.total }
            : null
    }
    const r = kind === 'connection' ? await listConnections(params, signal) : await listSources(params, signal)
    return r.result && r.data
        ? {
              items: r.data.items.map((row) => ({ slug: row.slug, name: row.name, type: row.kind })),
              total: r.data.total,
          }
        : null
}

/** The mark each scope kind wears, as the navigation draws it. */
const KIND_ICONS: Record<ScopeKind, IconData> = {
    source: Database,
    connection: PlugConnection,
    service_account: FaceRobot,
    global: Globe,
}

const EVERYTHING: Record<ScopeKind, string> = {
    source: 'All sources',
    connection: 'All connections',
    service_account: 'All service accounts',
    global: '',
}

/**
 * A scope's target: a source or connection with its datasource logo, or "All
 * sources" / "All connections" with the kind's own mark, the one the
 * navigation uses for the whole list.
 */
function ObjectLabel({ kind, type, name }: { kind: ScopeKind; type?: string; name: string }) {
    return (
        <Flex gap="spacing-2" alignItems="center">
            {type ? <KindIcon kind={type} size={16} /> : <Icon data={KIND_ICONS[kind]} size={16} />}
            {name}
        </Flex>
    )
}

/** One scope: what it applies to, and the permissions it grants there. */
function ScopeRow({ scope, catalog, onChange, onRemove }: ScopeRowProps) {
    const objects = useRemoteSearch(
        (q, offset, signal) => searchObjects(scope.kind, q, offset, signal),
        [scope.kind],
        (o) => o.slug,
        scope.kind !== 'global',
    )
    const everything = EVERYTHING[scope.kind]
    const objectOptions = [
        { value: '', content: everything },
        ...objects.items.map((o) => ({ value: o.slug, content: o.name, data: { type: o.type } })),
    ]
    const labelFor = (value: string) => {
        if (value === '') {
            return <ObjectLabel kind={scope.kind} name={everything} />
        }
        const found = objects.find(value)
        return <ObjectLabel kind={scope.kind} type={found?.type} name={found?.name ?? value} />
    }
    const permissions = catalog?.[scope.kind] ?? []

    const toggle = (perm: string, on: boolean) =>
        onChange({
            permissions: on ? [...scope.permissions, perm] : scope.permissions.filter((p) => p !== perm),
        })

    return (
        <Card view="outlined" className={styles.scope}>
            <Flex direction="column" gap="spacing-3">
                <Flex gap="spacing-2" alignItems="center" wrap>
                    <Select
                        qa="scope-kind"
                        value={[scope.kind]}
                        onUpdate={(value) => onChange({ kind: value[0] as ScopeKind, object: '', permissions: [] })}
                        options={KIND_OPTIONS}
                        renderOption={renderKind}
                        renderSelectedOptions={([option]) => option && renderKind(option)}
                        width={150}
                    />
                    {scope.kind !== 'global' && (
                        <Select
                            qa="scope-object"
                            value={[scope.object]}
                            onUpdate={(value) => onChange({ object: value[0] ?? '' })}
                            options={objects.withMore(objectOptions)}
                            {...objects.selectProps}
                            renderOption={renderWithLoadMore(objects, (option) => labelFor(option.value))}
                            renderSelectedOptions={([option]) => option && labelFor(option.value)}
                            width={240}
                        />
                    )}
                    <Button view="flat" size="s" onClick={onRemove} className={styles.remove} aria-label="Remove scope">
                        <Button.Icon>
                            <TrashBin />
                        </Button.Icon>
                    </Button>
                </Flex>
                <Flex gap="spacing-3" wrap>
                    {permissions.map((p) => (
                        <span key={p.name} title={p.description}>
                            <Checkbox
                                qa={`scope-permission-${p.name}`}
                                checked={scope.permissions.includes(p.name)}
                                onUpdate={(on) => toggle(p.name, on)}
                                content={p.name}
                            />
                        </span>
                    ))}
                </Flex>
            </Flex>
        </Card>
    )
}
