import assert from 'node:assert/strict'
import { test } from 'node:test'

import { checksums, formula } from './homebrew-formula.mjs'

const sum = (c) => c.repeat(64)

const file = [
    `${sum('a')}  telescopectl-1.2.3-darwin-arm64.tar.gz`,
    `${sum('b')}  telescopectl-1.2.3-darwin-amd64.tar.gz`,
    `${sum('c')}  telescopectl-1.2.3-linux-arm64.tar.gz`,
    `${sum('d')}  telescopectl-1.2.3-linux-amd64.tar.gz`,
    `${sum('e')}  telescopectl-1.2.3-windows-amd64.zip`,
    `${sum('f')}  telescopectl_1.2.3_amd64.deb`,
    '',
].join('\n')

test('each platform gets its archive and the checksum of it', () => {
    const text = formula('1.2.3', checksums(file))
    const url = (os, arch) =>
        `url "https://github.com/iamtelescope/telescope/releases/download/v1.2.3/telescopectl-1.2.3-${os}-${arch}.tar.gz"`
    for (const [os, arch, c] of [
        ['darwin', 'arm64', 'a'],
        ['darwin', 'amd64', 'b'],
        ['linux', 'arm64', 'c'],
        ['linux', 'amd64', 'd'],
    ]) {
        assert.match(text, new RegExp(`${url(os, arch).replaceAll('.', '\\.')}\\n\\s+sha256 "${sum(c)}"`))
    }
    assert.match(text, /^class Telescopectl < Formula$/m)
    assert.match(text, /^ {2}version "1\.2\.3"$/m)
    assert.doesNotMatch(text, /windows|\.deb/)
})

test('the arm build is under on_arm and the intel build under on_intel', () => {
    const text = formula('1.2.3', checksums(file))
    assert.match(text, /on_macos do\n {4}on_arm do\n.*darwin-arm64.*\n.*\n {4}end\n {4}on_intel do\n.*darwin-amd64/)
    assert.match(text, /on_linux do\n {4}on_arm do\n.*linux-arm64.*\n.*\n {4}end\n {4}on_intel do\n.*linux-amd64/)
})

test('a missing archive stops the formula', () => {
    const partial = file
        .split('\n')
        .filter((line) => !line.includes('linux-arm64'))
        .join('\n')
    assert.throws(() => formula('1.2.3', checksums(partial)), /linux-arm64/)
})
