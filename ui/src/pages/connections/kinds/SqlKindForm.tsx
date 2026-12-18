import { useState } from 'react'
import { Flex, Switch, TextArea, TextInput } from '@gravity-ui/uikit'

import { FormField } from '@/components/form/FormField'
import { secretReentry } from '../retarget'
import { RetargetAlert } from '../RetargetAlert'
import { SecretField } from '../SecretField'
import { presenceOf, type KindFormProps } from './types'
import styles from './SqlKindForm.module.css'

export function sqlKindDefaults(): Record<string, unknown> {
    return {
        host: 'localhost',
        port: 8123,
        user: 'default',
        ssl: false,
        verify: true,
        ca_cert: '',
        client_cert: '',
        server_host_name: '',
    }
}

/** The fields of the Advanced TLS panel. */
const TLS_FIELDS = ['verify', 'ca_cert', 'client_cert', 'client_cert_key', 'server_host_name']

// clickhouse and starrocks take an identical field set; the only difference is
// the default port, which the caller supplies.
export function SqlKindForm({
    connection,
    data,
    onDataChange,
    secrets,
    onSecretsChange,
    errors,
    disabled,
}: KindFormProps) {
    const password = presenceOf(connection?.secrets, 'password')
    const clientCertKey = presenceOf(connection?.secrets, 'client_cert_key')
    const passwordReentry = secretReentry(connection, data, secrets, 'password')
    const clientCertKeyReentry = secretReentry(connection, data, secrets, 'client_cert_key')

    // Certificate keys are write-only, so the presence map is the only signal
    // that TLS is configured -- the value itself never comes back.
    //
    // Gated on ssl as well: without it a connection carrying stale TLS data but
    // plaintext transport would open the panel while its own switch sat
    // disabled, which reads as a bug.
    const [tlsOpen, setShowTls] = useState(
        Boolean(
            data.ssl &&
                (data.ca_cert ||
                    data.client_cert ||
                    data.server_host_name ||
                    clientCertKey.stored ||
                    clientCertKey.unreadable),
        ),
    )

    // An error on a field of the panel opens it: a closed panel would hide why
    // the form refuses to go on.
    const showTls = tlsOpen || Boolean(data.ssl && TLS_FIELDS.some((key) => errors[key]))

    const set = (key: string, value: unknown) => onDataChange({ ...data, [key]: value })
    const str = (key: string) => String(data[key] ?? '')

    return (
        <Flex direction="column" gap="spacing-5">
            {/* The key lives in the TLS panel, which HTTPS off closes -- and
                turning HTTPS off is itself a new destination -- so the alert
                says where the field is, or that clearing is the only way. */}
            <RetargetAlert
                connection={connection}
                data={data}
                onDataChange={onDataChange}
                secrets={secrets}
                onSecretsChange={onSecretsChange}
                keys={[
                    { key: 'password', label: 'password', clear: 'Clear the password' },
                    { key: 'client_cert_key', label: 'client certificate key', clear: 'Clear the key' },
                ]}
                hidden={
                    showTls
                        ? {}
                        : {
                              client_cert_key: data.ssl
                                  ? 'The key field is under Advanced TLS.'
                                  : 'Without HTTPS the key cannot be used: clear it.',
                          }
                }
                disabled={disabled}
            />

            {/* Host/port and user/password are each one address, so they read
                as one line. Port and password take the narrow track: a port is
                five digits and a password is masked, while a host and a user
                name are the parts worth the width. */}
            <div className={styles.pair}>
                <FormField label="Host" error={errors.host} required>
                    {(id) => (
                        <TextInput
                            id={id}
                            value={str('host')}
                            onUpdate={(v) => set('host', v)}
                            disabled={disabled}
                            validationState={errors.host ? 'invalid' : undefined}
                        />
                    )}
                </FormField>

                <FormField label="Port" error={errors.port} required>
                    {(id) => (
                        <TextInput
                            id={id}
                            type="number"
                            value={str('port')}
                            onUpdate={(v) => set('port', v === '' ? '' : Number(v))}
                            disabled={disabled}
                            validationState={errors.port ? 'invalid' : undefined}
                        />
                    )}
                </FormField>
            </div>

            <div className={styles.pair}>
                <FormField label="User" error={errors.user} required>
                    {(id) => (
                        <TextInput
                            id={id}
                            value={str('user')}
                            onUpdate={(v) => set('user', v)}
                            disabled={disabled}
                            validationState={errors.user ? 'invalid' : undefined}
                        />
                    )}
                </FormField>

                <SecretField
                    label="Password"
                    name="password"
                    secrets={secrets}
                    onSecretsChange={onSecretsChange}
                    stored={password.stored}
                    unreadable={password.unreadable}
                    error={errors.password}
                    reentry={passwordReentry}
                    disabled={disabled}
                />
            </div>

            {/*
             * HTTPS is the gate: everything in the advanced panel describes how
             * the TLS handshake behaves, so none of it means anything over a
             * plaintext connection. Turning HTTPS off therefore closes and
             * disables the panel rather than leaving dead fields on screen.
             */}
            <Flex gap="spacing-5" alignItems="center">
                <Switch
                    checked={Boolean(data.ssl)}
                    onUpdate={(v) => {
                        set('ssl', v)
                        if (!v) {
                            setShowTls(false)
                        }
                    }}
                    disabled={disabled}
                    content="HTTPS"
                />
                <Switch
                    checked={showTls}
                    onUpdate={setShowTls}
                    disabled={disabled || !data.ssl}
                    content="Advanced TLS"
                />
                {/* Rides the same row, but only once Advanced is on: it is a
                    stored field that defaults to enabled, so turning it off is
                    an advanced choice and should not be offered next to the
                    plain HTTPS toggle. */}
                {showTls && (
                    <Switch
                        checked={Boolean(data.verify)}
                        onUpdate={(v) => set('verify', v)}
                        disabled={disabled}
                        content="Verify certificate"
                    />
                )}
            </Flex>

            {showTls && (
                <Flex direction="column" gap="spacing-5">
                    <FormField label="CA certificate" error={errors.ca_cert}>
                        {(id) => (
                            <TextArea
                                id={id}
                                value={str('ca_cert')}
                                onUpdate={(v) => set('ca_cert', v)}
                                rows={4}
                                disabled={disabled}
                            />
                        )}
                    </FormField>

                    <FormField label="Client certificate" error={errors.client_cert}>
                        {(id) => (
                            <TextArea
                                id={id}
                                value={str('client_cert')}
                                onUpdate={(v) => set('client_cert', v)}
                                rows={4}
                                disabled={disabled}
                            />
                        )}
                    </FormField>

                    <SecretField
                        label="Client certificate key"
                        name="client_cert_key"
                        secrets={secrets}
                        onSecretsChange={onSecretsChange}
                        stored={clientCertKey.stored}
                        unreadable={clientCertKey.unreadable}
                        error={errors.client_cert_key}
                        control="textarea"
                        reentry={clientCertKeyReentry}
                        disabled={disabled}
                    />

                    <FormField label="Server host name" error={errors.server_host_name}>
                        {(id) => (
                            <TextInput
                                id={id}
                                value={str('server_host_name')}
                                onUpdate={(v) => set('server_host_name', v)}
                                disabled={disabled}
                            />
                        )}
                    </FormField>
                </Flex>
            )}
        </Flex>
    )
}
