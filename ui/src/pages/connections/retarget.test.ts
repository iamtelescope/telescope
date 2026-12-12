import { describe, expect, it } from 'vitest'

import type { Connection } from '@/api/connections'
import { changedDestination, destinationChanged, restoreDestination, secretReentry } from './retarget'

const stored: Connection = {
    kind: 'clickhouse',
    slug: 'prod',
    name: 'Prod',
    description: '',
    data: { host: 'ch', port: 8443, user: 'u', ssl: true, verify: true },
    secrets: { password: { set: true }, client_cert_key: { set: false } },
    created_at: '',
    updated_at: '',
    permissions: ['read', 'edit'],
}

describe('destinationChanged', () => {
    it('sees every destination field', () => {
        for (const change of [
            { host: 'evil' },
            { port: 9000 },
            { ssl: false },
            { verify: false },
            { ca_cert: 'PEM' },
            { server_host_name: 'x' },
        ]) {
            expect(destinationChanged('clickhouse', stored.data, { ...stored.data, ...change })).toBe(true)
        }
    })

    it('ignores the rest and the empty spellings', () => {
        expect(destinationChanged('clickhouse', stored.data, { ...stored.data, user: 'other' })).toBe(false)
        expect(
            destinationChanged('clickhouse', stored.data, { ...stored.data, ca_cert: '', server_host_name: '' }),
        ).toBe(false)
        expect(destinationChanged('clickhouse', stored.data, { ...stored.data, port: '8443' })).toBe(false)
    })

    it('only applies to the kinds that have a destination', () => {
        expect(destinationChanged('docker', { address: 'a' }, { address: 'b' })).toBe(false)
        expect(destinationChanged('clickhouse', undefined, stored.data)).toBe(false)
    })
})

describe('changedDestination', () => {
    it('names the changed fields in form order', () => {
        expect(changedDestination('clickhouse', stored.data, { ...stored.data, ssl: false, host: 'evil' })).toEqual([
            'host',
            'HTTPS',
        ])
        expect(changedDestination('clickhouse', stored.data, stored.data)).toEqual([])
    })
})

describe('restoreDestination', () => {
    it('puts the destination back and keeps the other edits', () => {
        const edited = { ...stored.data, host: 'evil', port: 1, user: 'other', ca_cert: 'PEM' }
        const restored = restoreDestination('clickhouse', stored.data, edited)
        expect(restored).toEqual({ ...stored.data, user: 'other' })
        expect(destinationChanged('clickhouse', stored.data, restored)).toBe(false)
    })
})

describe('kubernetes', () => {
    const cluster: Connection = {
        ...stored,
        kind: 'kubernetes',
        data: { auth_mode: 'credentials', server: 'https://api:6443', ca_data: 'CA', tls_server_name: 'api' },
        secrets: { token: { set: true }, client_key_data: { set: false }, kubeconfig: { set: false } },
    }

    it('names the moved cluster fields', () => {
        const moved = { ...cluster.data, server: 'https://evil:6443', ca_data: '', client_cert_data: 'CERT' }
        expect(changedDestination('kubernetes', cluster.data, moved)).toEqual(['server', 'CA certificate'])
        expect(secretReentry(cluster, moved, {}, 'token')).toBe('reenter')
        expect(secretReentry(cluster, moved, { token: 'typed' }, 'token')).toBe('none')
    })

    it('has no destination with a kubeconfig, or across a change of mode', () => {
        const kubeconfig = { auth_mode: 'kubeconfig' }
        expect(
            changedDestination('kubernetes', kubeconfig, { ...kubeconfig, kubeconfig_path: '~/.kube/config' }),
        ).toEqual([])
        expect(changedDestination('kubernetes', kubeconfig, cluster.data)).toEqual([])
        expect(changedDestination('kubernetes', cluster.data, kubeconfig)).toEqual([])
    })

    it('restores only the cluster fields', () => {
        const edited = { ...cluster.data, server: 'https://evil', max_concurrent_requests: 3 }
        expect(restoreDestination('kubernetes', cluster.data, edited)).toEqual({
            ...cluster.data,
            max_concurrent_requests: 3,
        })
    })
})

describe('secretReentry', () => {
    const moved = { ...stored.data, host: 'evil' }

    it('asks for a stored secret again when the address moves', () => {
        expect(secretReentry(stored, moved, {}, 'password')).toBe('reenter')
        expect(secretReentry(stored, stored.data, {}, 'password')).toBe('none')
    })

    it('is satisfied by a typed or an explicitly cleared value', () => {
        expect(secretReentry(stored, moved, { password: 'typed' }, 'password')).toBe('none')
        expect(secretReentry(stored, moved, { password: '' }, 'password')).toBe('none')
    })

    it('says nothing about a secret that is not stored', () => {
        expect(secretReentry(stored, moved, {}, 'client_cert_key')).toBe('none')
        expect(secretReentry(undefined, moved, {}, 'password')).toBe('none')
    })

    it('counts an unreadable secret as stored', () => {
        const unreadable = { ...stored, secrets: { password: { set: false, unreadable: true } } }
        expect(secretReentry(unreadable, moved, {}, 'password')).toBe('reenter')
    })

    it('lets the stored value travel for a holder of retarget', () => {
        const admin = { ...stored, permissions: [...stored.permissions, 'retarget'] }
        expect(secretReentry(admin, moved, {}, 'password')).toBe('carry')
    })
})
