// The Homebrew formula of telescopectl for one release, made from the
// checksums file of its archives.
//
//   node .github/scripts/homebrew-formula.mjs 1.2.3 dist/telescopectl-1.2.3-checksums.txt
//
// The formula downloads the archives of the GitHub release, so it is written
// only after the release exists.
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'

const REPOSITORY = 'https://github.com/iamtelescope/telescope'

const TARGETS = [
    { os: 'darwin', arch: 'arm64' },
    { os: 'darwin', arch: 'amd64' },
    { os: 'linux', arch: 'arm64' },
    { os: 'linux', arch: 'amd64' },
]

export function checksums(text) {
    const found = new Map()
    for (const line of text.split('\n')) {
        const match = line.trim().match(/^([0-9a-f]{64})\s+\*?(\S+)$/)
        if (match) {
            found.set(match[2], match[1])
        }
    }
    return found
}

export function formula(version, sums) {
    const archive = ({ os, arch }) => {
        const name = `telescopectl-${version}-${os}-${arch}.tar.gz`
        const sha256 = sums.get(name)
        if (!sha256) {
            throw new Error(`no checksum for ${name}`)
        }
        return [`      url "${REPOSITORY}/releases/download/v${version}/${name}"`, `      sha256 "${sha256}"`]
    }
    const block = (os) =>
        TARGETS.filter((t) => t.os === os).flatMap((t) => [
            `    ${t.arch === 'arm64' ? 'on_arm' : 'on_intel'} do`,
            ...archive(t),
            '    end',
        ])
    return [
        'class Telescopectl < Formula',
        '  desc "Command line client of Telescope, the log explorer"',
        '  homepage "https://iamtelescope.net"',
        `  version "${version}"`,
        '  license "MIT"',
        '',
        '  on_macos do',
        ...block('darwin'),
        '  end',
        '',
        '  on_linux do',
        ...block('linux'),
        '  end',
        '',
        '  def install',
        '    bin.install "telescopectl"',
        '  end',
        '',
        '  test do',
        '    assert_match version.to_s, shell_output("#{bin}/telescopectl version --client -o json")',
        '  end',
        'end',
        '',
    ].join('\n')
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
    const [version, file] = process.argv.slice(2)
    if (!version || !file) {
        console.error('usage: homebrew-formula.mjs <version> <checksums file>')
        process.exit(2)
    }
    process.stdout.write(formula(version, checksums(readFileSync(file, 'utf8'))))
}
