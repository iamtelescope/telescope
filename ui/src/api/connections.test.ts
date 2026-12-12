import { describe, expect, it } from 'vitest'

import { kubeconfigFromPath, kubernetesAuthMode, secretKeys } from './connections'

describe('secretKeys', () => {
    it('keeps the secrets of the Kubernetes auth mode', () => {
        expect(secretKeys('kubernetes', { auth_mode: 'credentials' })).toEqual(['token', 'client_key_data'])
        expect(secretKeys('kubernetes', { auth_mode: 'kubeconfig' })).toEqual(['kubeconfig'])
        expect(secretKeys('kubernetes', { auth_mode: 'in_cluster' })).toEqual([])
    })

    it('reads every auth mode, and a missing one as kubeconfig', () => {
        expect(kubernetesAuthMode({ auth_mode: 'in_cluster' })).toBe('in_cluster')
        expect(kubernetesAuthMode({ auth_mode: 'credentials' })).toBe('credentials')
        expect(kubernetesAuthMode({})).toBe('kubeconfig')
        expect(kubeconfigFromPath({ auth_mode: 'in_cluster', kubeconfig_path: '~/.kube/config' })).toBe(false)
    })

    it('has no kubeconfig secret when the kubeconfig is a path', () => {
        const path = { auth_mode: 'kubeconfig', kubeconfig_path: '~/.kube/config' }
        expect(kubeconfigFromPath(path)).toBe(true)
        expect(secretKeys('kubernetes', path)).toEqual([])
    })

    it('reads an empty path as pasted content, as the server does', () => {
        const empty = { auth_mode: 'kubeconfig', kubeconfig_path: '' }
        expect(kubeconfigFromPath(empty)).toBe(false)
        expect(secretKeys('kubernetes', empty)).toEqual(['kubeconfig'])
    })
})
