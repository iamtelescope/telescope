import { useState } from 'react'
import {
    Alert,
    Button,
    Flex,
    Link,
    NumberInput,
    SegmentedRadioGroup,
    Text,
    TextArea,
    TextInput,
} from '@gravity-ui/uikit'

import {
    kubeconfigFromPath,
    kubernetesAuthMode,
    secretKeys,
    type ConnectionData,
    type KubernetesAuthMode,
} from '@/api/connections'
import { useAppConfig } from '@/app/BootstrapProvider'
import { FormField } from '@/components/form/FormField'
import { RetargetAlert } from '../RetargetAlert'
import { secretReentry } from '../retarget'
import { kubeconfigProblem } from '../connectionValidation'
import { defaultKubeconfigPath } from '../defaultKubeconfig'
import { SecretField } from '../SecretField'
import { ContextFilterField } from './ContextFilterField'
import { ContextChips } from '../ContextChips'
import { presenceOf, type KindFormProps } from './types'

function kubeconfigDefaults(): ConnectionData {
    return { auth_mode: 'kubeconfig', kubeconfig_path: '', context_filter: '' }
}

function credentialsDefaults(): ConnectionData {
    return { auth_mode: 'credentials', server: '', ca_data: '', tls_server_name: '', client_cert_data: '' }
}

function inClusterDefaults(): ConnectionData {
    return { auth_mode: 'in_cluster' }
}

function defaultsOf(mode: KubernetesAuthMode): ConnectionData {
    switch (mode) {
        case 'credentials':
            return credentialsDefaults()
        case 'in_cluster':
            return inClusterDefaults()
        default:
            return kubeconfigDefaults()
    }
}

/** The form starts in kubeconfig mode, unless the server config switches it off. */
export function kubernetesDefaults(kubeconfigEnabled: boolean): ConnectionData {
    const base = kubeconfigEnabled ? kubeconfigDefaults() : credentialsDefaults()
    return { ...base, max_concurrent_requests: 20 }
}

const kubeconfigDocsPath = '/ui/connection/kubernetes/#kubeconfig'

const authModes = [
    { value: 'kubeconfig', content: 'Kubeconfig' },
    { value: 'credentials', content: 'Cluster credentials' },
    { value: 'in_cluster', content: 'In-cluster' },
]

const modeHints: Record<KubernetesAuthMode, string> = {
    credentials:
        'One cluster, from its address and a token or a client certificate. Telescope follows no redirect, uses no proxy and runs no plugin for it.',
    kubeconfig:
        'Every cluster in a kubeconfig. Telescope uses the kubeconfig as it is, including any credential plugin it runs.',
    in_cluster:
        'The cluster Telescope runs in, with the ServiceAccount token of its pod. Telescope follows no redirect, uses no proxy and runs no plugin for it.',
}

export function KubernetesForm(props: KindFormProps) {
    const { connection, data, onDataChange, secrets, onSecretsChange, errors, disabled } = props
    const config = useAppConfig()
    const mode = kubernetesAuthMode(data)
    const kubeconfigOff = !config.kubeconfig.enabled
    const inClusterOff = !config.in_cluster
    const options = authModes.filter(
        (o) =>
            o.value === mode ||
            (o.value === 'kubeconfig' && !kubeconfigOff) ||
            (o.value === 'in_cluster' && !inClusterOff) ||
            o.value === 'credentials',
    )

    /*
     * Each mode has its own fields and secrets, and the server refuses those of
     * the other mode. Switching starts the new mode from what is stored, if the
     * connection is saved in it, and from empty fields if not; only the
     * parallelism is shared. Secrets typed for the old mode are dropped, and the
     * stored ones of the old mode are deleted by the server on save.
     */
    const switchMode = (next: KubernetesAuthMode) => {
        const stored = connection && kubernetesAuthMode(connection.data) === next ? { ...connection.data } : undefined
        const base = stored ?? defaultsOf(next)
        onDataChange({ ...base, max_concurrent_requests: data.max_concurrent_requests })
        const keep = secretKeys('kubernetes', base)
        onSecretsChange(Object.fromEntries(Object.entries(secrets).filter(([key]) => keep.includes(key))))
    }

    return (
        <Flex direction="column" gap="spacing-5">
            <FormField label="Auth mode" qa="kubernetes-auth-mode" error={errors.auth_mode}>
                {() => (
                    <Flex direction="column" gap="spacing-1">
                        {options.length > 1 && (
                            <SegmentedRadioGroup
                                value={mode}
                                onUpdate={(v) => switchMode(v as KubernetesAuthMode)}
                                options={options}
                                disabled={disabled}
                            />
                        )}
                        <Text variant="body-1" color="secondary">
                            {modeHints[mode]}
                        </Text>
                    </Flex>
                )}
            </FormField>

            {mode === 'credentials' && <ClusterFields {...props} />}
            {mode === 'kubeconfig' && kubeconfigOff && (
                <Alert
                    theme="danger"
                    view="filled"
                    qa="kubeconfig-mode-off"
                    title="The kubeconfig mode is switched off"
                    message="The server config switches the kubeconfig mode off (datasources.kubernetes.kubeconfig.enabled), so this connection does not work. Switch it to Cluster credentials, or delete it."
                />
            )}
            {mode === 'kubeconfig' && !kubeconfigOff && <KubeconfigFields {...props} />}
            {mode === 'in_cluster' &&
                (inClusterOff ? (
                    <Alert
                        theme="danger"
                        view="filled"
                        qa="in-cluster-unavailable"
                        title="The server does not run in a pod with a ServiceAccount token"
                        message="So this connection does not work. Enable inCluster.enabled in the Helm chart, or switch the connection to another mode."
                    />
                ) : (
                    <Alert
                        theme="warning"
                        view="filled"
                        qa="in-cluster-rights"
                        title="The rights of the Telescope server"
                        message="This connection reads the logs of every pod in the cluster with the ServiceAccount of the Telescope server. Whoever can use it can read them."
                    />
                ))}

            <Flex direction="column" gap="spacing-1">
                <FormField label="Max concurrent requests" error={errors.max_concurrent_requests}>
                    {(id) => (
                        <NumberInput
                            id={id}
                            value={
                                data.max_concurrent_requests === '' || data.max_concurrent_requests === undefined
                                    ? null
                                    : Number(data.max_concurrent_requests)
                            }
                            onUpdate={(v) => onDataChange({ ...data, max_concurrent_requests: v ?? '' })}
                            min={1}
                            step={1}
                            disabled={disabled}
                            validationState={errors.max_concurrent_requests ? 'invalid' : undefined}
                        />
                    )}
                </FormField>
                <Text variant="body-1" color="secondary">
                    Parallel log fetches per context. Lower values reduce load on the Kubernetes API server.
                </Text>
            </Flex>
        </Flex>
    )
}

type SignIn = 'token' | 'certificate'

function ClusterFields({ connection, data, onDataChange, secrets, onSecretsChange, errors, disabled }: KindFormProps) {
    const token = presenceOf(connection?.secrets, 'token')
    const clientKey = presenceOf(connection?.secrets, 'client_key_data')
    const storedCredentials = connection && kubernetesAuthMode(connection.data) === 'credentials'
    const storedSignIn: SignIn | undefined = !storedCredentials
        ? undefined
        : clientKey.stored || clientKey.unreadable || connection.data.client_cert_data
          ? 'certificate'
          : 'token'
    const [signIn, setSignIn] = useState<SignIn>(
        storedSignIn ?? (String(data.client_cert_data ?? '') ? 'certificate' : 'token'),
    )

    const set = (key: string, value: unknown) => onDataChange({ ...data, [key]: value })
    const str = (key: string) => String(data[key] ?? '')

    /*
     * The server takes a token or a client certificate, never both. Switching
     * away from a stored method clears its secret, so the save does not carry
     * both; switching back to it keeps the stored value again.
     */
    const switchSignIn = (next: SignIn) => {
        setSignIn(next)
        const out = { ...secrets }
        const drop = next === 'token' ? 'client_key_data' : 'token'
        const keep = next === 'token' ? 'token' : 'client_key_data'
        const stored = drop === 'token' ? token : clientKey
        if (stored.stored || stored.unreadable) {
            out[drop] = ''
        } else {
            delete out[drop]
        }
        if (out[keep] === '') {
            delete out[keep]
        }
        onSecretsChange(out)
        if (next === 'token') {
            onDataChange({ ...data, client_cert_data: '' })
        } else if (storedSignIn === 'certificate' && connection) {
            onDataChange({ ...data, client_cert_data: connection.data.client_cert_data ?? '' })
        }
    }

    return (
        <Flex direction="column" gap="spacing-5">
            <RetargetAlert
                connection={connection}
                data={data}
                onDataChange={onDataChange}
                secrets={secrets}
                onSecretsChange={onSecretsChange}
                keys={[
                    { key: 'token', label: 'token', clear: 'Clear the token' },
                    { key: 'client_key_data', label: 'client certificate key', clear: 'Clear the key' },
                ]}
                disabled={disabled}
            />

            <Flex direction="column" gap="spacing-1">
                <FormField label="Server" error={errors.server} required>
                    {(id) => (
                        <TextInput
                            id={id}
                            value={str('server')}
                            onUpdate={(v) => set('server', v)}
                            placeholder="https://api.example.com:6443"
                            disabled={disabled}
                            validationState={errors.server ? 'invalid' : undefined}
                        />
                    )}
                </FormField>
                <Text variant="body-1" color="secondary">
                    The address of the Kubernetes API server. Only https.
                </Text>
            </Flex>

            <Flex direction="column" gap="spacing-1">
                <FormField label="CA certificate" error={errors.ca_data}>
                    {(id) => (
                        <TextArea
                            id={id}
                            value={str('ca_data')}
                            onUpdate={(v) => set('ca_data', v)}
                            rows={4}
                            placeholder="-----BEGIN CERTIFICATE-----"
                            disabled={disabled}
                            validationState={errors.ca_data ? 'invalid' : undefined}
                        />
                    )}
                </FormField>
                <Text variant="body-1" color="secondary">
                    PEM. Leave empty to trust the system roots. The certificate is always checked.
                </Text>
            </Flex>

            <Flex direction="column" gap="spacing-1">
                <FormField label="TLS server name" error={errors.tls_server_name}>
                    {(id) => (
                        <TextInput
                            id={id}
                            value={str('tls_server_name')}
                            onUpdate={(v) => set('tls_server_name', v)}
                            disabled={disabled}
                        />
                    )}
                </FormField>
                <Text variant="body-1" color="secondary">
                    Optional. The name in the server certificate, when it differs from the host in Server.
                </Text>
            </Flex>

            <FormField label="Sign in with">
                {() => (
                    <SegmentedRadioGroup
                        value={signIn}
                        onUpdate={(v) => switchSignIn(v as SignIn)}
                        options={[
                            { value: 'token', content: 'Token' },
                            { value: 'certificate', content: 'Client certificate' },
                        ]}
                        disabled={disabled}
                    />
                )}
            </FormField>

            {signIn === 'token' ? (
                <SecretField
                    label="Token"
                    name="token"
                    secrets={secrets}
                    onSecretsChange={onSecretsChange}
                    stored={token.stored}
                    unreadable={token.unreadable}
                    error={errors.token}
                    reentry={secretReentry(connection, data, secrets, 'token')}
                    required={!token.stored}
                    disabled={disabled}
                />
            ) : (
                <>
                    <FormField label="Client certificate" error={errors.client_cert_data} required>
                        {(id) => (
                            <TextArea
                                id={id}
                                value={str('client_cert_data')}
                                onUpdate={(v) => set('client_cert_data', v)}
                                rows={4}
                                placeholder="-----BEGIN CERTIFICATE-----"
                                disabled={disabled}
                                validationState={errors.client_cert_data ? 'invalid' : undefined}
                            />
                        )}
                    </FormField>
                    <SecretField
                        label="Client certificate key"
                        name="client_key_data"
                        secrets={secrets}
                        onSecretsChange={onSecretsChange}
                        stored={clientKey.stored}
                        unreadable={clientKey.unreadable}
                        error={errors.client_key_data}
                        control="textarea"
                        reentry={secretReentry(connection, data, secrets, 'client_key_data')}
                        required={!clientKey.stored}
                        disabled={disabled}
                    />
                </>
            )}
        </Flex>
    )
}

type Source = 'content' | 'path'

function KubeconfigFields({
    connection,
    data,
    onDataChange,
    secrets,
    onSecretsChange,
    errors,
    testedContexts,
    contextFilter,
    disabled,
}: KindFormProps) {
    const config = useAppConfig()
    const allowedPaths = config.kubeconfig.allowed_paths
    const defaultPath = defaultKubeconfigPath(allowedPaths)
    const kubeconfig = presenceOf(connection?.secrets, 'kubeconfig')
    const touched = Object.prototype.hasOwnProperty.call(secrets, 'kubeconfig')
    const storedInMode = connection !== undefined && kubernetesAuthMode(connection.data) === 'kubeconfig'
    const storedPath =
        storedInMode && kubeconfigFromPath(connection.data) ? String(connection.data.kubeconfig_path) : ''
    const storedContent = storedInMode && !storedPath && (kubeconfig.stored || kubeconfig.unreadable)
    const [source, setSource] = useState<Source>(kubeconfigFromPath(data) ? 'path' : 'content')
    const sources = [
        { value: 'content', content: 'Pasted content' },
        ...(allowedPaths.length > 0 || source === 'path' ? [{ value: 'path', content: 'File on the server' }] : []),
    ]

    const set = (key: string, value: unknown) => onDataChange({ ...data, [key]: value })

    /*
     * The server takes a path or content, never both. A path drops whatever was
     * typed as content; on save the server deletes the stored content too.
     * Coming back to content keeps the stored content again.
     */
    const switchSource = (next: Source) => {
        setSource(next)
        const out = { ...secrets }
        delete out.kubeconfig
        onSecretsChange(out)
        onDataChange({ ...data, kubeconfig_path: next === 'path' ? storedPath : '' })
    }

    const keepingStored = storedContent && kubeconfig.stored && !touched

    // An empty path is refused as a missing kubeconfig, whichever way it was to come.
    const pathError = errors.kubeconfig_path ?? errors.kubeconfig

    const docs = config.show_docs_url ? `${config.docs_url.replace(/\/+$/, '')}${kubeconfigDocsPath}` : ''

    return (
        <Flex direction="column" gap="spacing-5">
            <Alert
                theme="warning"
                view="filled"
                qa="kubeconfig-full-trust"
                title="A kubeconfig is trusted in full"
                message={
                    <>
                        Whoever creates or edits this connection acts as the Telescope server: a kubeconfig can run
                        commands on the server (credential plugins), read its files and use its proxy. Use Cluster
                        credentials when you do not need this.{' '}
                        {docs && (
                            <Link href={docs} target="_blank" rel="noopener noreferrer">
                                How this works
                            </Link>
                        )}
                    </>
                }
            />

            {kubeconfig.unreadable && storedContent && source === 'content' && (
                <Alert
                    theme="warning"
                    message="The stored kubeconfig cannot be read. Provide it again to repair this connection."
                />
            )}

            {sources.length > 1 && (
                <FormField label="Kubeconfig from">
                    {() => (
                        <SegmentedRadioGroup
                            value={source}
                            onUpdate={(v) => switchSource(v as Source)}
                            options={sources}
                            disabled={disabled}
                        />
                    )}
                </FormField>
            )}

            {source === 'path' ? (
                <Flex direction="column" gap="spacing-1">
                    <FormField label="Kubeconfig path" error={pathError} required>
                        {(id) => (
                            <Flex gap="spacing-2">
                                <TextInput
                                    id={id}
                                    value={String(data.kubeconfig_path ?? '')}
                                    onUpdate={(v) => set('kubeconfig_path', v)}
                                    placeholder={allowedPaths[0] ?? '~/.kube/config'}
                                    disabled={disabled}
                                    validationState={pathError ? 'invalid' : undefined}
                                />
                                {defaultPath && (
                                    <Button
                                        view="outlined"
                                        disabled={disabled || data.kubeconfig_path === defaultPath}
                                        onClick={() => set('kubeconfig_path', defaultPath)}
                                        qa="kubeconfig-default-path"
                                    >
                                        Use default kubeconfig
                                    </Button>
                                )}
                            </Flex>
                        )}
                    </FormField>
                    <Text variant="body-1" color="secondary">
                        {allowedPaths.length > 0
                            ? `A file the Telescope server can read. The server config allows: ${allowedPaths.join(', ')}.`
                            : 'The server config allows no path (datasources.kubernetes.kubeconfig.allowed_paths).'}
                        {storedContent && ' The stored kubeconfig content is deleted when you save.'}
                    </Text>
                </Flex>
            ) : (
                <Flex direction="column" gap="spacing-1">
                    <SecretField
                        label="Kubeconfig YAML content"
                        name="kubeconfig"
                        secrets={secrets}
                        onSecretsChange={onSecretsChange}
                        stored={storedContent && kubeconfig.stored}
                        unreadable={storedContent && kubeconfig.unreadable}
                        error={errors.kubeconfig ?? kubeconfigProblem(secrets)}
                        required={!keepingStored}
                        control="textarea"
                        placeholder="Paste the complete kubeconfig file content here"
                        clearable={false}
                        disabled={disabled}
                    />
                    <Text variant="body-1" color="secondary">
                        The complete kubeconfig file content, including certificates and keys.
                    </Text>
                </Flex>
            )}

            <Flex direction="column" gap="spacing-1">
                {contextFilter && (
                    <>
                        <ContextFilterField
                            value={contextFilter.text}
                            onChange={contextFilter.setText}
                            error={errors.context_filter}
                            contexts={testedContexts}
                        />
                        <ContextChips filter={contextFilter} />
                    </>
                )}
                <Text variant="body-1" color="secondary">
                    Optional. Leave empty to use every context.
                </Text>
            </Flex>
        </Flex>
    )
}
