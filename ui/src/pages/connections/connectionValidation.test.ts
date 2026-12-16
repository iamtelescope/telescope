import { describe, expect, it } from 'vitest'

import type { Connection } from '@/api/connections'
import {
    kubeconfigProblem,
    stepOfErrors,
    validateNaming,
    validateTarget,
    withoutChanged,
    type ConnectionDraft,
} from './connectionValidation'

const modes = { kubeconfigEnabled: true, inCluster: true }
const pem = '-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----'

const draft = (patch: Partial<ConnectionDraft>): ConnectionDraft => ({
    kind: 'clickhouse',
    data: {},
    secrets: {},
    name: 'Prod',
    slug: 'prod',
    ...patch,
})

const fields = (patch: Partial<ConnectionDraft>, m = modes) => Object.keys(validateTarget(draft(patch), m)).sort()

describe('ClickHouse and StarRocks', () => {
    const data = { host: 'ch', port: 8123, user: 'default', ssl: false, verify: true }

    it('needs the host, the port and the user', () => {
        expect(fields({ data })).toEqual([])
        expect(fields({ data: { ...data, host: ' ', port: '', user: '' } })).toEqual(['host', 'port', 'user'])
        expect(fields({ kind: 'starrocks', data: { ...data, user: '' } })).toEqual(['user'])
    })

    it('checks the range of the port', () => {
        for (const port of [0, -1, 65536, 80.5]) {
            expect(fields({ data: { ...data, port } })).toEqual(['port'])
        }
    })

    it('stops a moved connection until its secret is entered again or cleared', () => {
        const connection: Connection = {
            kind: 'clickhouse',
            slug: 'prod',
            name: 'Prod',
            description: '',
            data,
            secrets: { password: { set: true } },
            created_at: '',
            updated_at: '',
            permissions: ['read', 'edit'],
        }
        const moved = { ...data, host: 'other' }
        expect(fields({ connection, data })).toEqual([])
        expect(fields({ connection, data: moved })).toEqual(['password'])
        expect(fields({ connection, data: moved, secrets: { password: 'x' } })).toEqual([])
        expect(fields({ connection, data: moved, secrets: { password: '' } })).toEqual([])
        const mayMove = { ...connection, permissions: ['read', 'edit', 'retarget'] }
        expect(fields({ connection: mayMove, data: moved })).toEqual([])
    })
})

describe('the other kinds', () => {
    it('needs a kind, and an address for Docker', () => {
        expect(fields({ kind: '' })).toEqual(['kind'])
        expect(fields({ kind: 'docker', data: { address: '' } })).toEqual(['address'])
        expect(fields({ kind: 'docker', data: { address: 'tcp://h:2375' } })).toEqual([])
    })
})

describe('Kubernetes', () => {
    const cluster = { auth_mode: 'credentials', server: 'https://k8s:6443', max_concurrent_requests: 20 }
    const k8s = (data: Record<string, unknown>, secrets = {}, m = modes) =>
        fields({ kind: 'kubernetes', data, secrets }, m)

    it('takes only an https address without credentials or a query', () => {
        expect(k8s(cluster, { token: 't' })).toEqual([])
        for (const server of ['', 'k8s:6443', 'http://k8s', 'https://u:p@k8s', 'https://k8s/?a=1', 'https://k8s/#a']) {
            expect(k8s({ ...cluster, server }, { token: 't' }), server).toEqual(['server'])
        }
    })

    it('takes a token or a certificate with its key', () => {
        expect(k8s(cluster)).toEqual(['client_cert_data', 'token'])
        expect(k8s({ ...cluster, client_cert_data: pem }, { client_key_data: 'k' })).toEqual([])
        expect(k8s({ ...cluster, client_cert_data: pem })).toEqual(['client_key_data'])
        expect(k8s(cluster, { client_key_data: 'k' })).toEqual(['client_cert_data'])
        expect(k8s({ ...cluster, client_cert_data: pem }, { token: 't' })).toEqual(['token'])
        expect(k8s({ ...cluster, ca_data: 'text' }, { token: 't' })).toEqual(['ca_data'])
    })

    it('takes a kubeconfig from a path or from its content', () => {
        const data = { auth_mode: 'kubeconfig', kubeconfig_path: '' }
        expect(k8s(data)).toEqual(['kubeconfig'])
        expect(k8s(data, { kubeconfig: 'apiVersion: v1' })).toEqual([])
        expect(k8s(data, { kubeconfig: 'hello' })).toEqual(['kubeconfig'])
        expect(k8s({ ...data, kubeconfig_path: '~/.kube/config' })).toEqual([])
        expect(kubeconfigProblem({ kubeconfig: '{"apiVersion":"v1"}' })).toBe('')
    })

    it('refuses a mode that the server does not have', () => {
        const none = { kubeconfigEnabled: false, inCluster: false }
        expect(k8s({ auth_mode: 'in_cluster' })).toEqual([])
        expect(k8s({ auth_mode: 'in_cluster' }, {}, none)).toEqual(['auth_mode'])
        expect(k8s({ auth_mode: 'kubeconfig' }, {}, none)).toEqual(['auth_mode'])
    })

    it('refuses an emptied parallelism, which the server cannot read', () => {
        for (const max_concurrent_requests of ['', 0, 1.5]) {
            expect(k8s({ auth_mode: 'in_cluster', max_concurrent_requests })).toEqual(['max_concurrent_requests'])
        }
    })
})

it('validateNaming needs a name, and a slug of the right shape if there is one', () => {
    expect(Object.keys(validateNaming(draft({ name: ' ', slug: 'Bad Slug' })))).toEqual(['name', 'slug'])
    expect(validateNaming(draft({ slug: '' }))).toEqual({})
})

it('stepOfErrors opens the first step with a refused field', () => {
    expect(stepOfErrors({ slug: 'x' })).toBe('naming')
    expect(stepOfErrors({ slug: 'x', host: 'x' })).toBe('target')
    expect(stepOfErrors({ data: 'x' })).toBe('target')
})

it('withoutChanged drops the errors of the edited values only', () => {
    const errors = { host: 'a', port: 'b' }
    expect(withoutChanged(errors, { host: '', port: 1 }, { host: 'ch', port: 1 })).toEqual({ port: 'b' })
})
