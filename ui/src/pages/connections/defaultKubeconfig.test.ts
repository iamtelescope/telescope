import { describe, expect, it } from 'vitest'

import { defaultKubeconfigPath } from './defaultKubeconfig'

describe('defaultKubeconfigPath', () => {
    it('takes the first path that is not a mask', () => {
        expect(defaultKubeconfigPath(['/etc/telescope/*.yaml', '~/.kube/config', '/srv/kube/config'])).toBe(
            '~/.kube/config',
        )
    })

    it('has none when every entry is a mask or the list is empty', () => {
        expect(defaultKubeconfigPath(['/a/*', '/a/?', '/a/[bc]', '/a/\\*'])).toBeUndefined()
        expect(defaultKubeconfigPath([])).toBeUndefined()
    })
})
